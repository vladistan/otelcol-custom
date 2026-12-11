// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package pvereceiver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"path"
	"sort"
	"strconv"
	"sync"
	"time"

	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/pmetric"
	"go.uber.org/zap"
)

const (
	metricAgentUp       = "pve.guest.agent.up"
	metricAgentPing     = "pve.guest.agent.ping.duration"
	metricAgentOSInfo   = "pve.guest.agent.os.info"
	metricAgentIPInfo   = "pve.guest.agent.ip.info"
	metricAgentReadAge  = "pve.guest.agent.read.age"
	familyIPv4          = "ipv4"
	familyIPv6          = "ipv6"
	agentSweepGuestKind = "qemu"
)

// agentScraper pings the guest agent of every running QEMU guest of one node and reads its OS and addresses.
// A bounded pool of workers probes the guests, and the sweep ends at its deadline however many probes hang.
type agentScraper struct {
	logger         *zap.Logger
	client         *apiClient
	node           string
	timeout        time.Duration
	sweepTimeout   time.Duration
	maxConcurrency int
	retain         time.Duration
	exclude        []string
	maxAddresses   int
	// ping sends the ping call; a field so a test can stand in for a call that outlives its sweep.
	ping func(ctx context.Context, vmid int) error

	mu sync.Mutex
	// inflight holds the guests whose probe is still running; a new sweep skips them.
	inflight map[int]bool

	// warned and readWarned hold the guests whose failure was logged. Only the sweep goroutine touches them.
	warned     map[int]bool
	readWarned map[int]bool
	// lastRead holds the last whole read of each guest, for the sweeps in which its agent does not answer.
	lastRead map[int]*agentRead
}

// agentRead is one whole read of a guest: its OS attributes and addresses, and when it was made.
type agentRead struct {
	osAttrs []string
	addrs   []agentAddress
	at      time.Time
}

func newAgentScraper(logger *zap.Logger, cfg *Config, client *apiClient, node string) *agentScraper {
	s := &agentScraper{
		logger:         logger,
		client:         client,
		node:           node,
		timeout:        cfg.Agent.Timeout,
		sweepTimeout:   cfg.Agent.SweepTimeout,
		maxConcurrency: max(cfg.Agent.MaxConcurrency, 1),
		retain:         cfg.Agent.RetainLastFor,
		exclude:        cfg.Agent.ExcludeInterfaces,
		maxAddresses:   cfg.Agent.MaxAddressesPerGuest,
		inflight:       map[int]bool{},
		warned:         map[int]bool{},
		readWarned:     map[int]bool{},
		lastRead:       map[int]*agentRead{},
	}
	if s.sweepTimeout <= 0 {
		s.sweepTimeout = cfg.Agent.CollectionInterval / 2
	}
	s.ping = s.pingGuest
	return s
}

func (s *agentScraper) nodePath(format string, args ...any) string {
	return "/nodes/" + url.PathEscape(s.node) + fmt.Sprintf(format, args...)
}

func (s *agentScraper) pingGuest(ctx context.Context, vmid int) error {
	return s.client.post(ctx, s.nodePath("/qemu/%d/agent/ping", vmid), s.timeout, &struct{}{})
}

// guestResult is what one probe of one guest found.
type guestResult struct {
	guest   guestEntry
	pingErr error
	ping    time.Duration
	osAttrs []string
	osErr   error
	addrs   []agentAddress
	ipErr   error
}

// refused reports whether the API refused the token on any call of the probe.
func (r guestResult) refused() bool {
	return isAuthError(r.pingErr) || isAuthError(r.osErr) || isAuthError(r.ipErr)
}

// sweep probes the running guests with the worker pool. A guest not done at the sweep deadline, or still
// being probed from an earlier sweep, reports up 0. A 401 or 403 ends the sweep and is returned, and so is
// a cancelled context; any other failure only gives the guest up 0.
func (s *agentScraper) sweep(ctx context.Context, now time.Time) (pmetric.Metrics, error) {
	md := pmetric.NewMetrics()
	var list struct {
		Data []guestEntry `json:"data"`
	}
	if err := s.client.get(ctx, s.nodePath("/%s", agentSweepGuestKind), s.timeout, false, &list); err != nil {
		return md, fmt.Errorf("list qemu guests: %w", err)
	}
	guests := make([]guestEntry, 0, len(list.Data))
	for _, g := range list.Data {
		if g.Status == "running" {
			guests = append(guests, g)
		}
	}
	sort.Slice(guests, func(i, j int) bool { return guests[i].VMID < guests[j].VMID })
	s.forgetStopped(guests)

	sweepCtx, cancel := context.WithTimeout(ctx, s.sweepTimeout)
	defer cancel()
	done := s.probeAll(sweepCtx, cancel, guests)
	if err := ctx.Err(); err != nil {
		return md, err
	}

	b := newMetricBuilder(md, pcommon.NewTimestampFromTime(now))
	for _, g := range guests {
		r, ok := done[g.VMID]
		if ok && sweepCtx.Err() != nil && cutByDeadline(r.pingErr) {
			ok = false
		}
		if !ok {
			b.gauge(metricAgentUp, "1", 0, guestAttrs(s.node, g)...)
			s.emitRetained(b, g, now)
			continue
		}
		if err := s.emit(b, r, now); err != nil {
			return md, err
		}
	}
	return md, nil
}

// cutByDeadline reports whether a probe ended because its sweep did.
func cutByDeadline(err error) bool {
	return err != nil && (errors.Is(err, context.Canceled) || isTimeout(err))
}

func guestAttrs(node string, g guestEntry) []string {
	return []string{"pve.vmid", strconv.Itoa(g.VMID), "pve.node", node, "name", g.Name}
}

// probeAll runs the probes with at most maxConcurrency at a time and returns the results that arrived before
// ctx ended. A refused token cancels the rest. A guest whose earlier probe still runs is left out.
func (s *agentScraper) probeAll(ctx context.Context, cancel context.CancelFunc, guests []guestEntry) map[int]guestResult {
	var todo []guestEntry
	for _, g := range guests {
		if !s.isInflight(g.VMID) {
			todo = append(todo, g)
		}
	}
	results := make(chan guestResult, len(todo))
	queue := make(chan guestEntry)
	for range min(s.maxConcurrency, len(todo)) {
		go func() {
			for g := range queue {
				if ctx.Err() != nil {
					continue
				}
				r := s.probeInflight(ctx, g)
				results <- r
				if r.refused() {
					cancel() // before the next guest is taken, so a refused token ends the sweep at once
				}
			}
		}()
	}
	go func() {
		defer close(queue)
		for _, g := range todo {
			select {
			case queue <- g:
			case <-ctx.Done():
				return
			}
		}
	}()

	done := map[int]guestResult{}
	for len(done) < len(todo) {
		select {
		case r := <-results:
			done[r.guest.VMID] = r
			if r.refused() {
				cancel()
			}
			continue
		case <-ctx.Done():
		}
		break
	}
	for { // take what is already there
		select {
		case r := <-results:
			done[r.guest.VMID] = r
			continue
		default:
		}
		break
	}
	return done
}

// probeInflight probes one guest and marks it in flight meanwhile, even if the probe panics.
func (s *agentScraper) probeInflight(ctx context.Context, g guestEntry) guestResult {
	s.setInflight(g.VMID, true)
	defer s.setInflight(g.VMID, false)
	return s.probe(ctx, g)
}

func (s *agentScraper) isInflight(vmid int) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.inflight[vmid]
}

func (s *agentScraper) setInflight(vmid int, running bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if running {
		s.inflight[vmid] = true
		return
	}
	delete(s.inflight, vmid)
}

// forgetStopped drops the failure memory and the last read of guests that are no longer running.
func (s *agentScraper) forgetStopped(running []guestEntry) {
	alive := map[int]bool{}
	for _, g := range running {
		alive[g.VMID] = true
	}
	for _, memory := range []map[int]bool{s.warned, s.readWarned} {
		for vmid := range memory {
			if !alive[vmid] {
				delete(memory, vmid)
			}
		}
	}
	for vmid := range s.lastRead {
		if !alive[vmid] {
			delete(s.lastRead, vmid)
		}
	}
}

// probe pings one guest and, when the ping worked, reads its OS and addresses. It only collects; the sweep
// goroutine turns the result into metrics and log lines.
func (s *agentScraper) probe(ctx context.Context, g guestEntry) guestResult {
	r := guestResult{guest: g}
	began := time.Now()
	r.pingErr = s.ping(ctx, g.VMID)
	r.ping = time.Since(began)
	if r.pingErr != nil {
		return r
	}
	r.osAttrs, r.osErr = s.readOS(ctx, g)
	r.addrs, r.ipErr = s.readAddresses(ctx, g)
	return r
}

// emit writes the points of one probe. It returns the error that ends the sweep: a refused token.
func (s *agentScraper) emit(b *metricBuilder, r guestResult, now time.Time) error {
	g := r.guest
	base := guestAttrs(s.node, g)
	if r.pingErr != nil {
		if isAuthError(r.pingErr) {
			return r.pingErr
		}
		b.gauge(metricAgentUp, "1", 0, base...)
		s.noteFailure(g, r.pingErr)
		s.emitRetained(b, g, now)
		return nil
	}
	delete(s.warned, g.VMID)
	b.gauge(metricAgentUp, "1", 1, base...)
	b.gauge(metricAgentPing, "s", r.ping.Seconds(), base...)

	for _, err := range []error{r.osErr, r.ipErr} {
		if isAuthError(err) {
			return err
		}
	}
	s.noteReadFailure(g, r.osErr, r.ipErr)
	if r.osErr == nil {
		b.gauge(metricAgentOSInfo, "1", 1, append(append([]string(nil), base...), r.osAttrs...)...)
	}
	if r.ipErr == nil {
		for _, a := range r.addrs {
			b.gauge(metricAgentIPInfo, "1", 1, append(append([]string(nil), base...), "interface", a.iface, "ip", a.ip, "family", a.family)...)
		}
	}
	if r.osErr == nil && r.ipErr == nil {
		b.gauge(metricAgentReadAge, "s", 0, base...)
		s.lastRead[g.VMID] = &agentRead{osAttrs: r.osAttrs, addrs: r.addrs, at: now}
	}
	return nil
}

// emitRetained writes the last whole read of a guest whose agent does not answer, with its age. The read ends
// after retain_last_for, and nothing is written for a guest that has none.
func (s *agentScraper) emitRetained(b *metricBuilder, g guestEntry, now time.Time) {
	last, ok := s.lastRead[g.VMID]
	if !ok {
		return
	}
	age := now.Sub(last.at)
	if age > s.retain {
		delete(s.lastRead, g.VMID)
		return
	}
	base := guestAttrs(s.node, g)
	b.gauge(metricAgentOSInfo, "1", 1, append(append([]string(nil), base...), last.osAttrs...)...)
	for _, a := range last.addrs {
		b.gauge(metricAgentIPInfo, "1", 1, append(append([]string(nil), base...), "interface", a.iface, "ip", a.ip, "family", a.family)...)
	}
	b.gauge(metricAgentReadAge, "s", max(age.Seconds(), 0), base...)
}

// noteReadFailure logs a read of the OS or the addresses that failed. An error answer or a read cut by the
// sweep deadline is routine; a payload that cannot be read is logged once, then again after a good read.
func (s *agentScraper) noteReadFailure(g guestEntry, osErr, ipErr error) {
	if osErr == nil && ipErr == nil {
		delete(s.readWarned, g.VMID)
		return
	}
	var apiErr *apiError
	for _, err := range []error{osErr, ipErr} {
		if err == nil {
			continue
		}
		if errors.As(err, &apiErr) || cutByDeadline(err) || s.readWarned[g.VMID] {
			s.logger.Debug("guest agent read failed", zap.Int("vmid", g.VMID), zap.Error(err))
			continue
		}
		s.readWarned[g.VMID] = true
		s.logger.Warn("guest agent answer cannot be read", zap.Int("vmid", g.VMID), zap.String("name", g.Name), zap.Error(err))
	}
}

// noteFailure logs the first failure of a guest: an agent that is not running is a state, not a warning.
func (s *agentScraper) noteFailure(g guestEntry, err error) {
	if isAgentNotRunning(err) || s.warned[g.VMID] {
		return
	}
	s.warned[g.VMID] = true
	s.logger.Warn("guest agent ping failed", zap.Int("vmid", g.VMID), zap.String("name", g.Name), zap.Error(err))
}

// agentGet reads one guest agent call; the answer holds the payload under data.result.
func (s *agentScraper) agentGet(ctx context.Context, vmid int, call string, out any) error {
	var env struct {
		Data struct {
			Result json.RawMessage `json:"result"`
		} `json:"data"`
	}
	if err := s.client.get(ctx, s.nodePath("/qemu/%d/agent/%s", vmid, call), s.timeout, false, &env); err != nil {
		return err
	}
	if len(env.Data.Result) == 0 || string(env.Data.Result) == "null" {
		return nil
	}
	return json.Unmarshal(env.Data.Result, out)
}

// readOS returns the os.info point attributes of a guest, with the empty ones left out. os.name is the
// pretty name, else the name, as the stopgap script reads it.
func (s *agentScraper) readOS(ctx context.Context, g guestEntry) ([]string, error) {
	var info struct {
		ID            string `json:"id"`
		Name          string `json:"name"`
		Pretty        string `json:"pretty-name"`
		VersionID     string `json:"version-id"`
		Version       string `json:"version"`
		KernelRelease string `json:"kernel-release"`
	}
	if err := s.agentGet(ctx, g.VMID, "get-osinfo", &info); err != nil {
		return nil, err
	}
	name := info.Pretty
	if name == "" {
		name = info.Name
	}
	version := info.VersionID
	if version == "" {
		version = info.Version
	}
	var attrs []string
	for _, kv := range [][2]string{{"os.id", info.ID}, {"os.name", name}, {"os.version", version}, {"kernel", info.KernelRelease}} {
		if kv[1] != "" {
			attrs = append(attrs, kv[0], kv[1])
		}
	}
	return attrs, nil
}

type agentAddress struct {
	iface, ip, family string
}

// readAddresses returns the addresses of a guest that the filters keep, sorted by interface and address and
// cut at max_addresses_per_guest.
func (s *agentScraper) readAddresses(ctx context.Context, g guestEntry) ([]agentAddress, error) {
	var ifaces []struct {
		Name      string `json:"name"`
		Addresses []struct {
			IP string `json:"ip-address"`
		} `json:"ip-addresses"`
	}
	if err := s.agentGet(ctx, g.VMID, "network-get-interfaces", &ifaces); err != nil {
		return nil, err
	}
	seen := map[agentAddress]bool{}
	var out []agentAddress
	for _, iface := range ifaces {
		if s.excluded(iface.Name) {
			continue
		}
		for _, a := range iface.Addresses {
			ip, err := netip.ParseAddr(a.IP)
			if err != nil || ip.IsLoopback() || ip.IsLinkLocalUnicast() {
				continue
			}
			family := familyIPv6
			if ip.Unmap().Is4() {
				family = familyIPv4
			}
			entry := agentAddress{iface: iface.Name, ip: ip.Unmap().String(), family: family}
			if !seen[entry] {
				seen[entry] = true
				out = append(out, entry)
			}
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].iface != out[j].iface {
			return out[i].iface < out[j].iface
		}
		return out[i].ip < out[j].ip
	})
	if len(out) > s.maxAddresses {
		out = out[:s.maxAddresses]
	}
	return out, nil
}

func (s *agentScraper) excluded(iface string) bool {
	for _, pattern := range s.exclude {
		if ok, _ := path.Match(pattern, iface); ok {
			return true
		}
	}
	return false
}
