package patrol

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"patrol/internal/bus"
	"patrol/internal/config"
	"patrol/internal/dashboard"
	"patrol/internal/paths"
	"patrol/internal/tracker"
	"patrol/internal/web"
)

var errFakeRefusal = errors.New("exit 1")

// configWatch drives CheckConfigFile with a fake check that refuses with msg while msg is set.
type configWatch struct {
	t     *testing.T
	p     *Patrol
	path  string
	msg   string
	calls int
}

func newConfigWatch(t *testing.T) (w *configWatch, errs func() int) {
	t.Helper()

	p, events := sidebarErrorPatrol(t)
	p.paths = &paths.Paths{Root: t.TempDir()}
	w = &configWatch{t: t, p: p, path: config.File(p.paths.Root)}
	p.configCheck = func(context.Context) (string, error) {
		w.calls++

		if w.msg == "" {
			return "", nil
		}

		return w.msg, errFakeRefusal
	}

	return w, func() int { return len(events()) }
}

func (w *configWatch) edit(body string, at time.Time) {
	w.t.Helper()

	if err := os.MkdirAll(filepath.Dir(w.path), 0o755); err != nil {
		w.t.Fatal(err)
	}

	if err := os.WriteFile(w.path, []byte(body), 0o600); err != nil {
		w.t.Fatal(err)
	}

	if err := os.Chtimes(w.path, at, at); err != nil {
		w.t.Fatal(err)
	}
}

func (w *configWatch) run() {
	w.t.Helper()

	if err := w.p.CheckConfigFile(w.t.Context()); err != nil {
		w.t.Fatal(err)
	}
}

func (w *configWatch) wantProblem(sub string, calls int) {
	w.t.Helper()

	pr := callProblem(w.p, failConfig)
	if (sub == "") != (pr == nil) || (pr != nil && !strings.Contains(pr.Text, sub)) || w.calls != calls {
		w.t.Fatalf("problem %v, calls %d; want %q, %d", pr, w.calls, sub, calls)
	}
}

// view is a config view whose one key holds the file's body.
func (w *configWatch) view() (*web.ConfigView, error) {
	body, err := os.ReadFile(w.path)
	if err != nil {
		return nil, err
	}

	return &web.ConfigView{Sections: []web.ConfigSection{{Name: "issues",
		Rows: []web.ConfigRow{{Key: "cpus", Value: string(body), Set: true}}}}}, nil
}

func (w *configWatch) wantPending(keys ...string) {
	w.t.Helper()

	var got []string

	w.p.board.View(func(b *dashboard.Board) { got = b.ConfigPending })

	if !slices.Equal(got, keys) {
		w.t.Fatalf("pending %v, want %v", got, keys)
	}
}

func TestCheckConfigFilePending(t *testing.T) {
	t.Parallel()

	w, _ := newConfigWatch(t)
	now := time.Now().Truncate(time.Second)
	// start is a patrol start over the file as it is.
	start := func() {
		loaded, err := w.view()
		if err != nil {
			t.Fatal(err)
		}

		w.p.tracker = tracker.New(w.p.db)
		w.p.SetConfigViews(func() (*web.ConfigView, error) { return loaded, nil }, w.view)
		w.p.noteSettings(t.Context())
	}

	w.edit("5", now)
	start()
	w.run()
	w.wantPending()

	w.edit("9", now.Add(time.Minute))
	w.run()
	w.wantPending("issues.cpus")

	w.edit("5", now.Add(2*time.Minute))
	w.run()
	w.wantPending()

	w.edit("7", now.Add(3*time.Minute))
	w.run()

	w.msg = "bad"

	w.edit("77", now.Add(4*time.Minute))
	w.run()
	w.wantPending()

	w.msg = ""
	w.p.cfgSeen = nil

	start()
	w.run()
	w.wantPending()
}

func TestStartEndsOvertakenAdvice(t *testing.T) {
	t.Parallel()

	w, _ := newConfigWatch(t)
	ctx, now := t.Context(), time.Now().Truncate(time.Second)
	w.p.tracker = tracker.New(w.p.db)
	// start is a patrol start with the key holding value, then a delivery pass.
	start := func(value string) {
		t.Helper()
		w.edit(value, now)
		w.p.SetConfigViews(w.view, w.view)
		w.p.noteSettings(ctx)

		if err := (&bus.Subs{DB: w.p.db, Now: time.Now}).Deliver(ctx); err != nil {
			t.Fatal(err)
		}
	}
	// applied is the subscription of a recommendation of 9, and wants the messages the agent has by then.
	applied := func() {
		t.Helper()

		_, err := bus.SubscribeOn(ctx, w.p.db, &bus.Subscription{Subscriber: "keeper", Kind: tracker.EventConfigChanged,
			Match: map[string][]string{"section": {"issues"}, "key": {"cpus"}, "new": {"9"}},
			Text:  AdvicePrefix + "cpus"}, time.Now().Unix())
		if err != nil {
			t.Fatal(err)
		}
	}
	wants := func(messages, open int) {
		t.Helper()

		rows, err := bus.MessagesTo(ctx, w.p.db, "keeper", 10, false, time.Now().Unix())
		if err != nil {
			t.Fatal(err)
		}

		subs, err := (&bus.Subs{DB: w.p.db}).SubscriptionsOf(ctx, "keeper")
		if err != nil {
			t.Fatal(err)
		}

		if len(rows) != messages || len(subs) != open {
			t.Fatalf("messages %d, open %d; want %d, %d", len(rows), len(subs), messages, open)
		}
	}

	start("5")
	applied()
	start("5") // put back before the reload
	wants(0, 0)
	start("9")
	wants(0, 0)

	start("5")
	applied()
	start("9")
	wants(1, 0)

	start("5")
	applied()
	w.edit("9", now)
	w.p.noteSettings(ctx) // the value is applied and no pass ran yet
	wants(1, 1)
}

func TestCheckConfigFile(t *testing.T) {
	t.Parallel()

	w, errs := newConfigWatch(t)
	now := time.Now().Truncate(time.Second)

	w.run()
	w.wantProblem("", 0) // no file: nothing is checked

	w.msg = "needs cycle"

	w.edit("a", now)
	w.run()
	w.run() // unchanged: no check
	w.wantProblem("needs cycle", 1)

	if n := errs(); n != 1 {
		t.Fatalf("%d patrol.error, want 1", n)
	}

	w.msg = "other refusal"

	w.edit("ab", now.Add(time.Minute))
	w.run()
	w.wantProblem("other refusal", 2)

	w.msg = ""

	w.edit("abc", now.Add(2*time.Minute))
	w.run()
	w.wantProblem("", 3)
}
