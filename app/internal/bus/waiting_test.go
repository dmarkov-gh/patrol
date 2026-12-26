package bus_test

import (
	"slices"
	"testing"
	"time"

	"patrol/internal/bus"
)

func TestWaitingLeavesMessages(t *testing.T) {
	t.Parallel()

	db, ctx := open(t), t.Context()
	now := time.Now().Unix()
	row := func(kind string, expects bus.Expects, at, notBefore int64) int64 {
		return ins(t, db, &bus.Row{Channel: bus.ChannelNote, Recipient: "user", Sender: "keeper", Kind: kind,
			Expects: expects, Transport: bus.TransportDelivered, At: at, NotBefore: notBefore})
	}

	due := row(bus.KindAction, bus.ExpectsAnswer, 1, now-60)
	plain := row(bus.KindAction, bus.ExpectsAnswer, 5, 0)

	row(bus.KindAction, bus.ExpectsAnswer, 1, now+3600)
	row(bus.KindMessage, bus.ExpectsAck, 1, 0)

	res, err := db.ExecContext(ctx, `INSERT INTO area_run (area, kind, started) VALUES ('designer', 'chat', 1)`)
	if err != nil {
		t.Fatal(err)
	}

	run, err := res.LastInsertId()
	if err != nil {
		t.Fatal(err)
	}

	area := ins(t, db, &bus.Row{Channel: bus.ChannelNote, Recipient: "user", Sender: "area", AboutRun: run,
		Kind: bus.KindAction, Expects: bus.ExpectsAnswer, Transport: bus.TransportDelivered, At: 2})
	task := ins(t, db, &bus.Row{Channel: bus.ChannelNote, Recipient: "user", Sender: "ACME-1", Task: "ACME-1",
		Kind: bus.KindAction, Expects: bus.ExpectsAnswer, Transport: bus.TransportDelivered, At: 3})

	offer := ins(t, db, &bus.Row{Channel: bus.ChannelNote, Recipient: "user", Sender: "keeper", Ref: "offer:1",
		Kind: bus.KindInstruction, Expects: bus.ExpectsAnswer, Transport: bus.TransportDelivered, At: 4})

	got, err := bus.Waiting(ctx, db)
	if err != nil {
		t.Fatal(err)
	}

	want := []bus.WaitingRow{
		{ID: area, Since: 2, Kind: bus.KindAction, Sender: "designer"},
		{ID: task, Since: 3, Kind: bus.KindAction, Sender: "planner", Task: true},
		{ID: offer, Since: 4, Kind: bus.KindInstruction, Sender: "keeper", Offer: true},
		{ID: plain, Since: 5, Kind: bus.KindAction, Sender: "keeper"},
		{ID: due, Since: now - 60, Kind: bus.KindAction, Sender: "keeper"},
	}
	if !slices.Equal(got, want) {
		t.Errorf("waiting %+v, want %+v", got, want)
	}
}
