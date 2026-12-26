// Package bus is the bus service a feature reads, retries and prunes deliveries through.
package bus

import (
	"context"
	"time"

	"patrol/internal/bus"
	"patrol/internal/features"
	"patrol/internal/store"
)

type (
	// Lookup resolves what a sweep keeps.
	Lookup = bus.Lookup
	// SweepLimits bound a sweep.
	SweepLimits = bus.SweepLimits
	// SessionInbox is the session channel's inbox.
	SessionInbox = bus.SessionInbox
	// RunInbox is the run channel's inbox.
	RunInbox = bus.RunInbox
	// UserInbox is the user's inbox.
	UserInbox = bus.UserInbox
	// FailedRow is one failed delivery.
	FailedRow = bus.FailedRow
	// Subscription is one subscription.
	Subscription = bus.Subscription
	// HuntMessage is where a bug hunt's message stands.
	HuntMessage = bus.HuntMessage
	// Querier is the database handle the service reads and writes through.
	Querier = store.Querier
)

// What the bus passes and reports.
const (
	Unpassed     = bus.Unpassed
	EventRunDone = bus.EventRunDone
)

// Sweep deletes the rows the limits allow and counts them by kind.
func Sweep(ctx context.Context, q Querier, l Lookup, lim SweepLimits, now int64) (map[string]int64, error) {
	return bus.Sweep(ctx, features.Service(q, features.Deletes), l, lim, now)
}

// SweepDirs deletes the delivery folders in work without a row.
func SweepDirs(ctx context.Context, q Querier, work string) (int, error) {
	return bus.SweepDirs(ctx, features.Service(q, features.Deletes), work)
}

// OrphanDirs lists the delivery folders in work without a row.
func OrphanDirs(ctx context.Context, q Querier, work string) ([]string, error) {
	return bus.OrphanDirs(ctx, features.Service(q, features.Reads), work)
}

// Stale counts the rows Prune would delete.
func Stale(ctx context.Context, q Querier, settledBefore, failedBefore int64) (int64, error) {
	return bus.Stale(ctx, features.Service(q, features.Reads), settledBefore, failedBefore)
}

// Prune deletes the settled rows before settledBefore and the failed before failedBefore.
func Prune(ctx context.Context, q Querier, settledBefore, failedBefore int64) (int64, error) {
	return bus.Prune(ctx, features.Service(q, features.Deletes), settledBefore, failedBefore)
}

// StaleClosed counts the rows PruneClosed would delete.
func StaleClosed(ctx context.Context, db features.Conn, before int64) (int64, error) {
	return bus.StaleClosed(ctx, features.ServiceDB(db, features.Reads), before)
}

// PruneClosed deletes the closed rows before before.
func PruneClosed(ctx context.Context, db features.Conn, before int64) (int64, error) {
	return bus.PruneClosed(ctx, features.ServiceDB(db, features.Deletes), before)
}

// FailedRows lists the failed deliveries.
func FailedRows(ctx context.Context, q Querier) ([]FailedRow, error) {
	return bus.FailedRows(ctx, features.Service(q, features.Reads))
}

// FailedSubscriptions lists the failed subscriptions.
func FailedSubscriptions(ctx context.Context, q Querier) ([]Subscription, error) {
	return bus.FailedSubscriptions(ctx, features.Service(q, features.Reads))
}

// Retry requeues the failed delivery id.
func Retry(ctx context.Context, q Querier, id int64) (bool, error) {
	return bus.Retry(ctx, features.Service(q, features.Writes), id)
}

// Cancel cancels the delivery id for by at at.
func Cancel(ctx context.Context, q Querier, id int64, by string, at int64) (bool, error) {
	return bus.Cancel(ctx, features.Service(q, features.Writes), id, by, at)
}

// Delete deletes the delivery id.
func Delete(ctx context.Context, q Querier, id int64) (bool, error) {
	return bus.Delete(ctx, features.Service(q, features.Deletes), id)
}

// RetrySubscription requeues the failed subscription id.
func RetrySubscription(ctx context.Context, q Querier, id int64) (bool, error) {
	return bus.RetrySubscription(ctx, features.Service(q, features.Writes), id)
}

// QueueHunt queues bug hunt id for agent in q's transaction and returns the message's id; text names what it reads.
func QueueHunt(ctx context.Context, q Querier, agent string, id int64, text string, at time.Time) (int64, error) {
	return bus.QueueHunt(ctx, features.Service(q, features.Writes), agent, id, text, at)
}

// HuntMessageAt reads the hunt message id; false once its row is gone.
func HuntMessageAt(ctx context.Context, q Querier, id int64) (m HuntMessage, found bool, err error) {
	return bus.HuntMessageAt(ctx, features.Service(q, features.Reads), id)
}

// CancelSubscription cancels the subscription id at at.
func CancelSubscription(ctx context.Context, q Querier, id, at int64) (bool, error) {
	return bus.CancelSubscription(ctx, features.Service(q, features.Writes), id, at)
}
