// Package bus is the bus feature: the deliveries and subscriptions between members, their sweep and their pruning.
package bus

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"patrol/sdk"
	"patrol/sdk/bus"
	"patrol/sdk/journal"
	"patrol/sdk/page"
	"patrol/sdk/store"
)

// Name is the bus feature.
const Name = "bus"

const (
	needEvents     = "events"
	kindsSay       = "say.*"
	pageDeliveries = "deliveries"
)

// Row is the feature's built-in row.
func Row() sdk.Entry {
	const order = 60

	return sdk.Entry{
		Caps:      []sdk.Capability{sdk.CapStoreOwn, sdk.CapStoreRead},
		Order:     order,
		Class:     sdk.ClassCore,
		What:      "The deliveries and subscriptions between members, their sweep and pruning",
		Icon:      sdk.IconSend,
		Needs:     []string{needEvents},
		Publishes: sdk.Kinds("bus.pruned", journal.Say, kindsSay),
		Settings: []string{"queued_grace", "delivery_attempts", "subscription_failures", "delivery_keep",
			"delivery_failed_keep", "action_ttl", "settled_window", "live_result", "closed_window"},
		Pages:  []string{pageDeliveries, "subscriptions"},
		Grants: grants(),
		Seats:  []sdk.Seat{{Agent: "coder"}},
	}
}

func grants() []sdk.Grant {
	session, reviewChat, rollout := sdk.GrantSet(sdk.SetSession), sdk.GrantSession(sdk.SessionReviewChat), sdk.GrantSession(sdk.SessionRollout)

	return []sdk.Grant{
		{Verb: "say", To: []string{session, reviewChat, rollout}},
		{Verb: "reply", To: []string{session, reviewChat, rollout, sdk.GrantSeat("coder", Name)}},
	}
}

// The reclaim classes of the feature.
const (
	classDeliveryFiles = "delivery-files"
	classDeliveries    = "deliveries"
	classSubscriptions = "subscriptions"
)

const (
	routePatrol = "patrol"

	// userName is the actor of the user's Cancel.
	userName = "user"

	tableDelivery     = "delivery"
	tableSubscription = "subscription"

	defaultDeliveryKeep = 7 * 24 * time.Hour
)

// Host is what the module reads of the core.
type Host interface {
	sdk.CoreHost
	bus.Lookup
	page.Boards
	store.Pruner
}

// Config is what the module reads of the site: the work dir, the attempts limit and the keeps and TTLs (0: defaults).
type Config struct {
	Work     string
	Attempts int

	DeliveryKeep, DeliveryFailedKeep time.Duration
	CallTTL, ActionTTL               time.Duration
}

// Bus is the module over h.
type Bus struct {
	h Host
	c Config
}

// New is the module over h.
func New(h Host, c Config) *Bus { return &Bus{h: h, c: c} }

func job(spec *sdk.JobSpec) sdk.Job { return sdk.Job{JobSpec: *spec} }

// Declaration is the module with no run bound; the core's job order places its jobs.
func Declaration() sdk.Module {
	return sdk.Module{Name: Name, Feature: Row(), Section: func() any { return DefaultSection() },
		Jobs: []sdk.Job{
			job(&sdk.JobSpec{ID: JobBusPrune, Rank: 220, Class: sdk.JobClassLocal,
				Every: 10 * time.Minute, Timeout: 30 * time.Second,
				Label: "Bus prune",
				Does:  []string{"drops settled deliveries", "drops closed subscriptions"}}),
			job(&sdk.JobSpec{ID: JobBus, Rank: 340, Class: sdk.JobClassLocal,
				Every: time.Minute, Timeout: 30 * time.Second,
				Label: "Bus",
				Does:  []string{"closes ended deliveries", "fails deliveries out of attempts", "lists failed rows"}}),
		},
		Reclaim: []sdk.Reclaim{
			{Class: classDeliveryFiles, What: "delivery file dirs with no delivery row", Owns: sdk.Owned{Entries: []string{"bus/deliveries"}}},
			{Class: classDeliveries, What: "settled, failed and cancelled deliveries past their keep, but an item's or task's",
				Owns: sdk.Owned{Tables: []string{"delivery"}}},
			{Class: classSubscriptions, What: "closed subscriptions past their keep", Owns: sdk.Owned{Tables: []string{"subscription"}}},
		},
		Commands: append(sdk.PageCommandsWith([]sdk.Arg{sdk.Field("id", sdk.ArgID)}, CmdDeliveryRetry, CmdDeliveryCancel,
			CmdDeliveryDelete, CmdSubscriptionRetry, CmdSubscriptionCancel),
			sdk.PageCommand(sdk.CmdDeliveryRead, sdk.Field("ids", sdk.ArgIDs)).OnTailnet()),
		Sections: []sdk.BoardSection{{Key: pageDeliveries, Routes: []string{routePatrol}, Kinds: []string{journal.Say, kindsSay}}},
	}
}

// Module is Declaration with the runs and the classes' keeps set.
func (b *Bus) Module() sdk.Module {
	m := Declaration()
	runs := map[string]func(context.Context) error{
		JobBusPrune: func(ctx context.Context) error { return b.h.Prune(ctx, Name) },
		JobBus:      b.sweep,
	}

	for i := range m.Jobs {
		m.Jobs[i].Run = runs[m.Jobs[i].ID]
	}

	for i := range m.Commands {
		name := m.Commands[i].Name

		run := func(ctx context.Context, arg string) error { return b.row(ctx, name, arg) }
		if name == sdk.CmdDeliveryRead {
			run = b.deliveryRead
		}

		m.Commands[i].Run = func(ctx context.Context, arg string) (bool, error) { return false, run(ctx, arg) }
	}

	m.Reclaim[0].Held = func(ctx context.Context, _ time.Time, _ time.Duration) (sdk.Held, error) {
		return b.heldDeliveryFiles(ctx)
	}
	m.Reclaim[0].Drop = func(ctx context.Context, _ time.Time, _ time.Duration) (string, error) {
		n, err := bus.SweepDirs(ctx, b.h.Store(Name).Write(), b.c.Work)

		return sdk.SweepText(n, "delivery file dirs"), err
	}

	b.rowClasses(m.Reclaim[1:])

	return m
}

// rowClasses sets the deliveries and subscriptions classes of rec, in Declaration's order.
func (b *Bus) rowClasses(rec []sdk.Reclaim) {
	rec[0].Keep = cmp.Or(b.c.DeliveryKeep, defaultDeliveryKeep)

	failedKeep := cmp.Or(b.c.DeliveryFailedKeep, defaultDeliveryKeep)

	// A fresh start's negative keep takes the failed and cancelled rows too.
	failedAt := func(now time.Time, keep time.Duration) int64 {
		if keep < 0 {
			return now.Add(-keep).Unix()
		}

		return now.Add(-failedKeep).Unix()
	}

	rec[0].Held = func(ctx context.Context, now time.Time, keep time.Duration) (sdk.Held, error) {
		n, err := bus.Stale(ctx, b.h.Store(Name).Write(), now.Add(-keep).Unix(), failedAt(now, keep))

		return sdk.Held{Count: int(n)}, err
	}
	rec[0].Drop = func(ctx context.Context, now time.Time, keep time.Duration) (string, error) {
		n, err := bus.Prune(ctx, b.h.Store(Name).Write(), now.Add(-keep).Unix(), failedAt(now, keep))

		return sdk.SweepText(int(n), "settled and failed deliveries"), err
	}

	rec[1].Keep = sdk.RowKeep
	rec[1].Held = func(ctx context.Context, now time.Time, keep time.Duration) (sdk.Held, error) {
		n, err := bus.StaleClosed(ctx, b.h.Store(Name).Write(), now.Add(-keep).Unix())

		return sdk.Held{Count: int(n)}, err
	}
	rec[1].Drop = func(ctx context.Context, now time.Time, keep time.Duration) (string, error) {
		n, err := bus.PruneClosed(ctx, b.h.Store(Name).Write(), now.Add(-keep).Unix())

		return sdk.SweepText(int(n), "closed subscriptions"), err
	}
}

// sweep ends the open rows that cannot finish, then lists the failed rows on the board.
func (b *Bus) sweep(ctx context.Context) error {
	lim := bus.SweepLimits{Attempts: b.c.Attempts, CallTTL: b.c.CallTTL, ActionTTL: b.c.ActionTTL}
	counts, err := bus.Sweep(ctx, b.h.Store(Name).Write(), b.h, lim, time.Now().Unix())

	for _, reason := range slices.Sorted(maps.Keys(counts)) {
		if n := counts[reason]; n > 0 {
			b.h.Board().Sayf("  bus: %d deliveries ended: %s", n, reason)
		}
	}

	return errors.Join(err, b.listFailures(ctx))
}

// listFailures puts the failed delivery and subscription rows on the board.
func (b *Bus) listFailures(ctx context.Context) error {
	rows, err := bus.FailedRows(ctx, b.h.Store(Name).Write())
	if err != nil {
		return err
	}

	subs, err := bus.FailedSubscriptions(ctx, b.h.Store(Name).Write())
	if err != nil {
		return err
	}

	list := make([]page.BusFailure, 0, len(rows)+len(subs))

	for i := range rows {
		r := &rows[i]
		list = append(list, page.BusFailure{Table: tableDelivery, ID: r.ID, At: cmp.Or(r.FailedAt, r.At),
			What: fmt.Sprintf("delivery %d to %s", r.ID, r.Recipient),
			Why:  fmt.Sprintf("%s (from %s)", cmp.Or(r.LastError, "failed"), r.Sender)})
	}

	for i := range subs {
		s := &subs[i]
		list = append(list, page.BusFailure{Table: tableSubscription, ID: s.ID, At: cmp.Or(s.ClosedAt, s.Created),
			What: fmt.Sprintf("subscription %d of %s", s.ID, s.Subscriber),
			Why:  fmt.Sprintf("to %q failed after %d failures: %s", s.Kind, s.Failures, s.Reason)})
	}

	b.h.Board().SetBusFailures(list)

	return nil
}

// row runs `delivery-retry|delivery-cancel|delivery-delete|subscription-retry|subscription-cancel ID`; retries need a failed row.
func (b *Bus) row(ctx context.Context, cmd, arg string) error {
	id, err := strconv.ParseInt(arg, 10, 64)
	if err != nil || id <= 0 {
		return fmt.Errorf("bad argument %q", arg)
	}

	db, now := b.h.Store(Name).Write(), time.Now().Unix()

	switch cmd {
	case CmdDeliveryRetry:
		_, err = bus.Retry(ctx, db, id)
	case CmdDeliveryCancel:
		_, err = bus.Cancel(ctx, db, id, userName, now)
	case CmdDeliveryDelete:
		_, err = bus.Delete(ctx, db, id)
	case CmdSubscriptionRetry:
		_, err = bus.RetrySubscription(ctx, db, id)
	case CmdSubscriptionCancel:
		_, err = bus.CancelSubscription(ctx, db, id, now)
	}

	return errors.Join(err, b.listFailures(ctx))
}

// deliveryRead takes the user's messages `delivery-read ID…` names to read, as the user marks them.
func (b *Bus) deliveryRead(ctx context.Context, arg string) error {
	var ids []int64

	for f := range strings.FieldsSeq(arg) {
		id, err := strconv.ParseInt(f, 10, 64)
		if err != nil {
			return fmt.Errorf("bad argument %q", arg)
		}

		ids = append(ids, id)
	}

	if _, err := (bus.UserInbox{}).Read(ctx, b.h.Store(Name).Write(), ids, time.Now().Unix()); err != nil {
		return err
	}

	b.h.Push()

	return nil
}

// heldDeliveryFiles counts the delivery file dirs with no row and their bytes.
func (b *Bus) heldDeliveryFiles(ctx context.Context) (sdk.Held, error) {
	dirs, err := bus.OrphanDirs(ctx, b.h.Store(Name).Write(), b.c.Work)
	if err != nil {
		return sdk.Held{}, err
	}

	held := sdk.Held{Count: len(dirs)}

	for _, d := range dirs {
		_ = filepath.WalkDir(d, func(_ string, de fs.DirEntry, werr error) error {
			if werr != nil || de.IsDir() {
				return nil //nolint:nilerr // an unreadable entry counts as no bytes
			}

			if info, ierr := de.Info(); ierr == nil {
				held.Bytes += info.Size()
			}

			return nil
		})
	}

	return held, nil
}
