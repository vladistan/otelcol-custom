// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package windows // import "github.com/open-telemetry/opentelemetry-collector-contrib/pkg/stanza/operator/input/windows"

import (
	"time"

	"go.uber.org/zap"
)

const (
	reopenMinWait = time.Second
	reopenMaxWait = 5 * time.Minute
)

// reopener closes a subscription after a failed read and reopens it from the
// bookmark. The wait before each reopen doubles from reopenMinWait to
// reopenMaxWait and returns to reopenMinWait after a successful read.
type reopener struct {
	logger            *zap.Logger
	channel           string
	query             string
	closeSubscription func() error
	openSubscription  func() error
	now               func() time.Time
	wait              time.Duration
	retryAt           time.Time
	isWaiting         bool
}

func newReopener(logger *zap.Logger, channel string, query *string, closeSubscription, openSubscription func() error) *reopener {
	r := &reopener{
		logger:            logger,
		channel:           channel,
		closeSubscription: closeSubscription,
		openSubscription:  openSubscription,
		now:               time.Now,
		wait:              reopenMinWait,
	}
	if query != nil {
		r.query = *query
	}
	return r
}

// tryReopenIfDue reports whether the subscription can be read. While a reopen
// is pending it returns false until the wait has passed and the reopen succeeds.
func (r *reopener) tryReopenIfDue() bool {
	if !r.isWaiting {
		return true
	}
	if r.now().Before(r.retryAt) {
		return false
	}
	if err := r.openSubscription(); err != nil {
		r.schedule("Failed to reopen subscription", err)
		return false
	}
	r.isWaiting = false
	return true
}

// handleReadFailure closes the subscription and schedules the reopen.
func (r *reopener) handleReadFailure(err error) {
	if closeErr := r.closeSubscription(); closeErr != nil {
		r.logger.Error("Failed to close subscription before reopen", r.logFields(closeErr)...)
	}
	r.schedule("Reopening subscription after read error", err)
}

// resetWait returns the wait to its minimum after a successful read.
func (r *reopener) resetWait() {
	r.wait = reopenMinWait
}

func (r *reopener) schedule(message string, err error) {
	r.logger.Warn(message, append(r.logFields(err), zap.Duration("retry_in", r.wait))...)
	r.retryAt = r.now().Add(r.wait)
	r.wait = min(r.wait*2, reopenMaxWait)
	r.isWaiting = true
}

func (r *reopener) logFields(err error) []zap.Field {
	return []zap.Field{zap.String("channel", r.channel), zap.String("query", r.query), zap.Error(err)}
}
