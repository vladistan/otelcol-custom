// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package flowlogexporter

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2"
	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/consumer/consumererror"
	"go.opentelemetry.io/collector/exporter"
	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/plog"
	"go.uber.org/zap"
)

// maxUnknownAddresses bounds the set of exporter addresses that have had their one warning.
const maxUnknownAddresses = 4096

var errNotConnected = errors.New("not connected to ClickHouse yet")

// logsExporter writes the records of a netflow pipeline to the flow table.
type logsExporter struct {
	cfg  *Config
	log  *zap.Logger
	tel  *telemetry
	m    *mapper
	dial func(context.Context) (conn, error)
	// withToken puts the deduplication token of an insert on the context of its batch.
	withToken func(ctx context.Context, token string) context.Context

	mu     sync.RWMutex
	c      conn
	lost   bool // c was dropped after a connection error and must be dialled again
	cancel context.CancelFunc
	wg     sync.WaitGroup

	warnedSchema atomic.Bool
	unknownMu    sync.Mutex
	unknownSeen  map[string]struct{}
}

func newLogsExporter(cfg *Config, set exporter.Settings, collector string, dial func(context.Context) (conn, error)) (*logsExporter, error) {
	tel, err := newTelemetry(set.TelemetrySettings)
	if err != nil {
		return nil, err
	}
	e := &logsExporter{cfg: cfg, log: set.Logger, tel: tel, dial: dial, withToken: dedupContext, unknownSeen: map[string]struct{}{}}
	e.m = newMapper(cfg, collector,
		func(reason string) { tel.mappingWarning(context.Background(), reason) },
		e.noteUnknownExporter)
	return e, nil
}

// noteUnknownExporter counts a record from an address that is not in routers and warns once per address.
func (e *logsExporter) noteUnknownExporter(addr string) {
	e.tel.unknownExporter.Add(context.Background(), 1)
	e.unknownMu.Lock()
	defer e.unknownMu.Unlock()
	if _, seen := e.unknownSeen[addr]; seen || len(e.unknownSeen) >= maxUnknownAddresses {
		return
	}
	e.unknownSeen[addr] = struct{}{}
	e.log.Warn("flow records from an exporter address that is not in routers; account, region and direction stay empty",
		zap.String("exporter", addr))
}

// start returns at once. It warns about an empty password and connects in the background, so a
// ClickHouse that is down at start does not stop the collector.
func (e *logsExporter) start(ctx context.Context, _ component.Host) error {
	if e.cfg.Password == "" {
		if v := e.cfg.PasswordVariable; v != "" {
			e.log.Warn("the ClickHouse password is empty; the environment variable "+v+" is not set or is empty", zap.String("variable", v))
		} else {
			e.log.Warn("the ClickHouse password is empty; check the environment variable that the password setting reads (set password_variable to name it here)")
		}
		e.tel.configWarning(ctx, warnEmptyPassword)
	}
	bg, cancel := context.WithCancel(context.Background())
	e.cancel = cancel
	e.wg.Add(1)
	go e.connectLoop(bg)
	return nil
}

func (e *logsExporter) shutdown(context.Context) error {
	if e.cancel != nil {
		e.cancel()
	}
	e.wg.Wait()
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.c == nil {
		return nil
	}
	err := e.c.Close()
	e.c = nil
	return err
}

// connectLoop dials until it succeeds, backing off up to 30 seconds, and warns once.
func (e *logsExporter) connectLoop(ctx context.Context) {
	defer e.wg.Done()
	delay := 500 * time.Millisecond
	warned := false
	for {
		c, err := e.dial(ctx)
		if err == nil {
			e.mu.Lock()
			e.c = c
			e.mu.Unlock()
			return
		}
		if !warned {
			e.log.Warn("cannot reach ClickHouse; connecting in the background, rows wait in the queue",
				zap.String("endpoint", e.cfg.Endpoint), zap.Error(err))
			warned = true
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
		delay = min(delay*2, 30*time.Second)
	}
}

func (e *logsExporter) conn() conn {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.c
}

// insertGroup is the rows of one insert. A cloud file has a token that makes a redelivery of the same
// insert a no-op in the table; netflow rows have none.
type insertGroup struct {
	rows  []row
	token string
}

// pushLogs maps the records of one batch and inserts each group of rows in one native batch.
func (e *logsExporter) pushLogs(ctx context.Context, ld plog.Logs) error {
	for _, g := range e.groups(ctx, ld) {
		if err := e.insertWithRetry(ctx, g); err != nil {
			return err
		}
	}
	return nil
}

// groups maps the records. A decoded cloud file gives one group per set of name columns its rows fill,
// so that no insert sends an empty name; all netflow rows share one group, placed last.
func (e *logsExporter) groups(ctx context.Context, ld plog.Logs) []insertGroup {
	var out []insertGroup
	var flows []row
	var invalid int64
	for i := range ld.ResourceLogs().Len() {
		rl := ld.ResourceLogs().At(i)
		cloud := cloudProvider(rl.Resource()) != ""
		byNames := map[string][]row{}
		for j := range rl.ScopeLogs().Len() {
			records := rl.ScopeLogs().At(j).LogRecords()
			for k := range records.Len() {
				var r row
				var ok bool
				if cloud {
					r, ok = e.m.mapCloud(rl.Resource(), records.At(k))
				} else {
					r, ok = e.m.mapRecord(records.At(k))
				}
				switch {
				case !ok:
					invalid++
				case cloud:
					key := nameSet(r)
					byNames[key] = append(byNames[key], r)
				default:
					flows = append(flows, r)
				}
			}
		}
		out = append(out, cloudGroups(rl.Resource().Attributes(), byNames)...)
	}
	if len(flows) > 0 {
		out = append(out, insertGroup{rows: flows})
	}
	if invalid > 0 {
		e.tel.drop(ctx, invalid, dropInvalid)
	}
	return out
}

// cloudGroups orders the groups of one file by the number of name columns, then by name, and gives
// each a token made of the file and the name set.
func cloudGroups(res pcommon.Map, byNames map[string][]row) []insertGroup {
	keys := make([]string, 0, len(byNames))
	for k := range byNames {
		keys = append(keys, k)
	}
	count := func(k string) int {
		if k == "" {
			return 0
		}
		return strings.Count(k, ",") + 1
	}
	sort.Slice(keys, func(i, j int) bool {
		if ci, cj := count(keys[i]), count(keys[j]); ci != cj {
			return ci < cj
		}
		return keys[i] < keys[j]
	})
	groups := make([]insertGroup, 0, len(keys))
	for _, k := range keys {
		groups = append(groups, insertGroup{rows: byNames[k], token: dedupToken(res, k)})
	}
	return groups
}

// dedupToken identifies one insert of one file: the bucket, key and write time of the file and the
// name columns of the insert. It is empty when the file has no key, because nothing then names it.
func dedupToken(res pcommon.Map, names string) string {
	bucket, key := strAttr(res, "aws.s3.bucket"), strAttr(res, "aws.s3.key")
	if key == "" {
		return ""
	}
	h := sha256.New()
	for _, part := range []string{bucket, key, strAttr(res, "aws.s3.last_modified"), names} {
		h.Write([]byte(part))
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))
}

// dedupContext sets the deduplication token of the insert on the context of its batch.
func dedupContext(ctx context.Context, token string) context.Context {
	return clickhouse.Context(ctx, clickhouse.WithSettings(clickhouse.Settings{"insert_deduplication_token": token}))
}

// insertWithRetry inserts the rows and, on a failure that can pass, retries with back-off until the
// configured time is spent. The batch is then dropped and counted. A schema error drops at once.
func (e *logsExporter) insertWithRetry(ctx context.Context, g insertGroup) error {
	rows := g.rows
	bo := e.cfg.BackOffConfig
	start, interval := time.Now(), bo.InitialInterval
	for {
		err := e.insert(ctx, rows, g.token)
		if err == nil {
			e.tel.inserted.Add(ctx, int64(len(rows)))
			e.warnedSchema.Store(false)
			return nil
		}
		if isSchemaError(err) {
			e.tel.drop(ctx, int64(len(rows)), dropSchema)
			if e.warnedSchema.CompareAndSwap(false, true) {
				e.log.Warn("the flow table does not take the rows; dropping them", zap.Int("rows", len(rows)), zap.Error(err))
			}
			return consumererror.NewPermanent(err)
		}
		if !bo.Enabled || ctx.Err() != nil || time.Since(start)+interval > bo.MaxElapsedTime {
			e.tel.drop(ctx, int64(len(rows)), dropInsertFailed)
			e.log.Warn("insert failed; dropping the rows", zap.Int("rows", len(rows)), zap.Error(err))
			return consumererror.NewPermanent(err)
		}
		select {
		case <-ctx.Done():
		case <-time.After(interval):
		}
		interval = min(time.Duration(float64(interval)*bo.Multiplier), bo.MaxInterval)
	}
}

// insert sends the rows in one prepared batch that names only the columns some row fills.
func (e *logsExporter) insert(ctx context.Context, rows []row, token string) error {
	if token != "" {
		ctx = e.withToken(ctx, token)
	}
	c, err := e.connOrRedial(ctx)
	if err != nil {
		return err
	}
	cols := usedColumns(rows)
	b, err := c.PrepareBatch(ctx, e.statement(cols))
	if err != nil {
		e.dropIfConnError(c, err)
		return fmt.Errorf("prepare: %w", err)
	}
	defer func() { _ = b.Close() }()
	for _, r := range rows {
		values := make([]any, len(cols))
		for i, col := range cols {
			if v, ok := r[col.name]; ok {
				values[i] = v
			} else {
				values[i] = col.kind.zero()
			}
		}
		if err := b.Append(values...); err != nil {
			return errAppend{err}
		}
	}
	if err := b.Send(); err != nil {
		e.dropIfConnError(c, err)
		return fmt.Errorf("send: %w", err)
	}
	return nil
}

// connOrRedial returns the connection. After a connection error it dials a fresh one; before the
// first connect it returns errNotConnected, because connectLoop owns that dial.
func (e *logsExporter) connOrRedial(ctx context.Context) (conn, error) {
	if c := e.conn(); c != nil {
		return c, nil
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.c != nil {
		return e.c, nil
	}
	if !e.lost {
		return nil, errNotConnected
	}
	c, err := e.dial(ctx)
	if err != nil {
		return nil, fmt.Errorf("redial: %w", err)
	}
	e.c, e.lost = c, false
	return c, nil
}

// dropIfConnError closes c and forgets it when err is not an answer from the server, so the next
// attempt opens a fresh connection.
func (e *logsExporter) dropIfConnError(c conn, err error) {
	if !isConnError(err) {
		return
	}
	e.mu.Lock()
	if e.c == c {
		e.c, e.lost = nil, true
	}
	e.mu.Unlock()
	_ = c.Close()
}

// usedColumns are the table columns, in table order, that at least one row fills.
func usedColumns(rows []row) []column {
	var cols []column
	for _, col := range tableColumns {
		for _, r := range rows {
			if _, ok := r[col.name]; ok {
				cols = append(cols, col)
				break
			}
		}
	}
	return cols
}

func (e *logsExporter) statement(cols []column) string {
	names := make([]string, len(cols))
	for i, col := range cols {
		names[i] = "`" + col.name + "`"
	}
	return fmt.Sprintf("INSERT INTO `%s`.`%s` (%s)", e.cfg.Database, e.cfg.Table, strings.Join(names, ", "))
}

// queueGuard turns a full sending queue into a counted drop, so the receiver is never refused.
type queueGuard struct {
	exporter.Logs
	tel *telemetry
}

func (q *queueGuard) ConsumeLogs(ctx context.Context, ld plog.Logs) error {
	err := q.Logs.ConsumeLogs(ctx, ld)
	if err != nil && strings.Contains(err.Error(), "sending queue is full") {
		q.tel.drop(ctx, int64(ld.LogRecordCount()), dropQueueFull)
		return nil
	}
	return err
}
