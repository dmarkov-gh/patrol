package patrol

import (
	"context"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"go.yaml.in/yaml/v3"

	"patrol/internal/bus"
	"patrol/internal/config"
	"patrol/internal/dashboard"
	"patrol/internal/journal"
	"patrol/internal/leader"
	"patrol/internal/paths"
	"patrol/internal/queue"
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

// limitsDoc holds each live key and the plain tasks.slots, every value once.
const limitsDoc = `issues: {parallel: 11, live_pages: 23, steps: {code: {parallel: 12}, checks: {parallel: 13, cpus: 14, commands: 15, memory: 16}}}
tasks: {slots: 17, part_parallel: 18, steps: {test: {parallel: 19}}}
reviews: {slots: 21, steps: {review: {parallel: 22}}}
`

// yamlRows are the leaves of n by path, each set.
func yamlRows(n *yaml.Node, path string) []web.ConfigRow {
	if n.Kind != yaml.MappingNode {
		return []web.ConfigRow{{Key: path, Value: n.Value, Set: true}}
	}

	var out []web.ConfigRow
	for i := 0; i+1 < len(n.Content); i += 2 {
		out = append(out, yamlRows(n.Content[i+1], strings.TrimPrefix(path+"."+n.Content[i].Value, "."))...)
	}

	return out
}

// fileView is the view of what the file sets.
func (w *configWatch) fileView() (*web.ConfigView, error) {
	body, err := os.ReadFile(w.path)
	if err != nil {
		return nil, err
	}

	var doc yaml.Node
	if err := yaml.Unmarshal(body, &doc); err != nil {
		return nil, err
	}

	v, top := &web.ConfigView{}, doc.Content[0]
	for i := 0; i+1 < len(top.Content); i += 2 {
		v.Sections = append(v.Sections, web.ConfigSection{Name: top.Content[i].Value, Rows: yamlRows(top.Content[i+1], "")})
	}

	return v, nil
}

func (w *configWatch) limits() (issues *queue.Config, leaders *leader.Config, err error) {
	y, err := config.Load(w.path)()
	if err != nil {
		return nil, nil, err
	}

	if issues, err = ReadIssues(w.p.manifest, y); err != nil {
		return nil, nil, err
	}

	leaders, err = ReadLeaders(w.p.manifest, y)

	return issues, leaders, err
}

// startLive is a patrol start over the file as it is, with a runner and live keys.
func (w *configWatch) startLive() (published *int) {
	w.t.Helper()

	issues, leaders, err := w.limits()
	noErrT(w.t, err)

	loaded, err := w.fileView()
	noErrT(w.t, err)

	published = new(int)
	w.p.runner = nil
	w.p.tracker = tracker.New(w.p.db)
	w.p.cfg.Issues, w.p.cfg.Leaders = *issues, *leaders
	w.p.runner = w.p.newRunner()
	w.p.SetConfigViews(func() (*web.ConfigView, error) { return loaded, nil }, w.fileView)
	w.p.SetLiveConfig(w.limits, w.p.manifest.Live, func(*web.ConfigView) { *published++ })
	w.p.noteSettings(w.t.Context())

	return published
}

func TestCheckConfigFileAppliesLimits(t *testing.T) {
	t.Parallel()

	w, _ := newConfigWatch(t)
	at := time.Now().Truncate(time.Second)
	body := limitsDoc
	// write saves the file with old replaced, at a new time.
	write := func(old, value string) {
		t.Helper()

		if !strings.Contains(body, old) {
			t.Fatalf("no %q in %s", old, body)
		}

		body, at = strings.Replace(body, old, value, 1), at.Add(time.Minute)
		w.edit(body, at)
	}

	w.edit(body, at)
	published := w.startLive()
	r, steps := w.p.runner, maps.Clone(w.p.cfg.Issues.Steps)
	issueStep := func(step string) func() int { return func() int { return r.Levels().StepLimit(step) } }

	write("slots: 17", "slots: 117")

	for _, row := range []struct {
		value string
		got   func() int
	}{
		{"11", func() int { return r.Limit(tracker.KindIssue) }},
		{"12", issueStep(tracker.StepCode)},
		{"13", issueStep(tracker.StepChecks)},
		{"14", func() int { return r.Levels().Steps[tracker.StepChecks].CPUs }},
		{"15", func() int { return r.Levels().CommandLimit() }},
		{"16", func() int { return r.Levels().MemoryLimit() }},
		{"18", func() int { return r.Limit(tracker.KindPart) }},
		{"19", func() int { return r.Running().StepLimits[tracker.KindPart][tracker.StepTest] }},
		{"21", w.p.reviewSlots},
		{"22", func() int { return r.Running().StepLimits[tracker.KindReview][tracker.StepReview] }},
		{"23", func() int { return r.Levels().LivePages }},
	} {
		if got := strconv.Itoa(row.got()); got != row.value {
			t.Fatalf("limit %s before its edit, want %s", got, row.value)
		}

		write(": "+row.value, ": 1"+row.value)
		w.run()

		if got := strconv.Itoa(row.got()); got != "1"+row.value {
			t.Errorf("limit %s after the edit of %s, want 1%s", got, row.value, row.value)
		}

		w.wantPending("tasks.slots")
	}

	write("code: {parallel: 112}", "groom: {parallel: 5}")
	w.run()

	if l := w.p.levels(); l.StepLimit(tracker.StepCode) != 0 || l.StepLimit(tracker.StepGroom) != 5 || l.TakesSlot(tracker.StepGroom) {
		t.Errorf("steps %+v, want no code limit, groom at 5 and still off the slots", l.Steps)
	}

	was, n := r.Running(), *published
	w.msg = "bad"

	write(": 111", ": 1")
	w.run()

	if r.Running() != was || *published != n {
		t.Error("a refused file changed the limits")
	}

	if !maps.Equal(w.p.cfg.Issues.Steps, steps) {
		t.Errorf("the loaded steps changed: %+v", w.p.cfg.Issues.Steps)
	}
}

func TestCheckConfigFileJournalsOnce(t *testing.T) {
	t.Parallel()

	w, _ := newConfigWatch(t)
	ctx, at := t.Context(), time.Now().Truncate(time.Second)
	// wants checks the config.changed events and the advice messages so far.
	wants := func(messages int, keys ...string) {
		t.Helper()
		noErrT(t, (&bus.Subs{DB: w.p.db, Now: time.Now}).Deliver(ctx))

		events, err := journal.List(ctx, w.p.db, &journal.Query{Kinds: []string{tracker.EventConfigChanged}})
		noErrT(t, err)

		got := make([]string, len(events))
		for i := range events {
			got[i], _, _ = strings.Cut(events[i].Text, ":")
		}

		slices.Sort(got)

		rows, err := bus.MessagesTo(ctx, w.p.db, "keeper", 10, false, time.Now().Unix())
		noErrT(t, err)

		if !slices.Equal(got, keys) || len(rows) != messages {
			t.Fatalf("events %v, %d messages; want %v, %d", got, len(rows), keys, messages)
		}
	}

	w.edit(limitsDoc, at)
	w.p.SetConfigViews(w.fileView, w.fileView)
	w.run()

	if w.p.cfgSeen != nil {
		t.Error("a pass before the start's settings keeps the file as seen")
	}

	w.startLive()

	for _, key := range []string{"issues.parallel", "tasks.slots"} {
		section, name, _ := strings.Cut(key, ".")
		_, err := bus.SubscribeOn(ctx, w.p.db, &bus.Subscription{Subscriber: "keeper", Kind: tracker.EventConfigChanged,
			Match: map[string][]string{"section": {section}, "key": {name}, "new": {"9"}}, Text: AdvicePrefix + key}, at.Unix())
		noErrT(t, err)
	}

	w.edit(strings.NewReplacer("parallel: 11", "parallel: 9", "slots: 17", "slots: 9").Replace(limitsDoc), at.Add(time.Minute))
	w.run()
	w.run()
	wants(1, "issues.parallel") // the advice on the plain key waits for the reload
	w.wantPending("tasks.slots")

	w.startLive()
	wants(2, "issues.parallel", "tasks.slots")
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
