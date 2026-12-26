package issues

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"patrol/internal/journal"
	"patrol/sdk"
	"patrol/sdk/selfrelease"
)

// releaseRepo is a checkout of main tagged v1.0.0, with one commit since the tag unless released.
func releaseRepo(t *testing.T, released bool) (root, tagged string) {
	t.Helper()

	root = t.TempDir()
	git := func(args ...string) string {
		argv := append([]string{"-C", root, "-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false",
			"-c", "tag.gpgsign=false"}, args...)

		out, err := exec.CommandContext(t.Context(), "git", argv...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}

		return strings.TrimSpace(string(out))
	}

	git("init", "-q", "-b", "main")
	git("commit", "-q", "--allow-empty", "-m", "base")
	git("tag", "v1.0.0")
	tagged = git("rev-parse", "HEAD")

	if !released {
		if err := os.WriteFile(filepath.Join(root, "new"), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}

		git("add", "new")
		git("commit", "-q", "-m", "Add new")
	}

	return root, tagged
}

func command(t *testing.T, i *Issues, name, arg string) error {
	t.Helper()

	m := i.Module()

	k := slices.IndexFunc(m.Commands, func(c sdk.Command) bool { return c.Name == name })
	if k < 0 {
		t.Fatalf("no command %s", name)
	}

	_, err := m.Commands[k].Run(t.Context(), arg)

	return err
}

func kinds(t *testing.T, h *fakeHost) []string {
	t.Helper()

	events, err := journal.List(t.Context(), h.db, &journal.Query{Kinds: append(selfrelease.Kinds(), selfrelease.TextKinds()...)})
	if err != nil {
		t.Fatal(err)
	}

	out := make([]string, 0, len(events))
	for k := range events {
		out = append(out, events[k].Kind)
	}

	return out
}

func TestReleaseGoroutines(t *testing.T) {
	t.Parallel()

	h, work := newHost(t)
	root, _ := releaseRepo(t, false)
	i := New(h, Config{Work: work, Root: root})

	for _, c := range []struct {
		name, arg, started string
		busy               error
		journaled          []string
	}{
		// A tag that is no version is refused, so the release touches nothing.
		{CmdRelease, "nope", "GoDrained release nope", errReleaseRunning, []string{"patrol.release-refused"}},
		{CmdReleaseText, "", "GoCut release text", errTextRunning,
			[]string{"patrol.release-refused", selfrelease.KindTextStarted, selfrelease.KindTextFailed}},
	} {
		h.calls, h.held = nil, nil

		first, second := command(t, i, c.name, c.arg), command(t, i, c.name, c.arg)
		if first != nil || !errors.Is(second, c.busy) || !slices.Equal(h.calls, []string{c.started}) {
			t.Fatalf("%s: %v, then %v, calls %v", c.name, first, second, h.calls)
		}

		h.held[0]()

		if got := kinds(t, h); !slices.Equal(got, c.journaled) {
			t.Errorf("%s: events %v, want %v", c.name, got, c.journaled)
		}

		if err := command(t, i, c.name, c.arg); err != nil {
			t.Errorf("%s after the run ended: %v", c.name, err)
		}
	}

	done, _ := releaseRepo(t, true)
	idle := New(h, Config{Work: work, Root: done})

	for range 2 {
		if err := command(t, idle, CmdReleaseText, ""); !errors.Is(err, errNothingToRelease) {
			t.Errorf("a text with nothing to release: %v", err)
		}
	}
}

func TestReleaseBlockKeepsStateOnReadFailure(t *testing.T) {
	t.Parallel()

	h, work := newHost(t)
	root, tagged := releaseRepo(t, false)
	i := New(h, Config{Work: work, Root: root})

	i.record(t.Context(), selfrelease.NewEvent(selfrelease.KindPushed,
		&selfrelease.Run{Tag: "v1.0.0", SHA: tagged, Notes: "n", Check: selfrelease.CheckFailed}))
	i.record(t.Context(), selfrelease.NewTextEvent(selfrelease.KindTextWritten,
		&selfrelease.Text{Tag: "v1.0.0", Main: tagged, Text: "- One"}))

	m := i.Module()
	sec := m.Sections[slices.IndexFunc(m.Sections, func(s sdk.BoardSection) bool { return s.Key == keyRelease })]
	// The request that asks for the block is already gone.
	gone, cancel := context.WithCancel(t.Context())
	cancel()

	build := func() *PatrolRelease {
		v, err := sec.Build(gone)

		r, ok := v.(*PatrolRelease)
		if err != nil || !ok || r == nil {
			t.Fatalf("block %+v, %v", v, err)
		}

		return r
	}
	failed := func() []bool {
		return []bool{h.readErrs[keyRelease+"_run"] != nil, h.readErrs[keyRelease+"_text"] != nil}
	}

	r := build()
	if r.Tag != "v1.0.0" || r.Count != 1 || r.Run == nil || !r.Run.PageRetry || r.Text == nil || r.Text.Behind != 1 ||
		slices.Contains(failed(), true) {
		t.Errorf("block %+v, errors %v", r, h.readErrs)
	}

	if err := h.db.Close(); err != nil {
		t.Fatal(err)
	}

	r = build()
	if r.Tag != "v1.0.0" || r.Count != 1 || r.Run != nil || r.Text != nil || slices.Contains(failed(), false) {
		t.Errorf("block with no journal %+v, errors %v", r, h.readErrs)
	}

	i.c.Root = filepath.Join(root, "missing")
	if v, err := i.releaseBlock(t.Context()); err == nil {
		t.Errorf("a failed state read: block %+v and no error", v)
	}
}

func TestLastRunTakesItsCheck(t *testing.T) {
	t.Parallel()

	ev := func(at int64, kind string, run selfrelease.Run) journal.Event {
		e := selfrelease.NewEvent(kind, &run)
		e.At = at

		return *e
	}
	events := []journal.Event{
		ev(1, selfrelease.KindPushed, selfrelease.Run{Tag: "v1.0.1", SHA: "a", Check: selfrelease.CheckPending}),
		ev(2, selfrelease.KindChecked, selfrelease.Run{Tag: "v1.0.1", SHA: "a", Check: selfrelease.CheckPassed, URL: "u1"}),
		ev(3, selfrelease.KindStarted, selfrelease.Run{Tag: "v1.0.2", SHA: "b"}),
		ev(4, selfrelease.KindPushed, selfrelease.Run{Tag: "v1.0.2", SHA: "b", Check: selfrelease.CheckPending}),
		ev(5, selfrelease.KindChecked, selfrelease.Run{Tag: "v1.0.2", SHA: "b", Check: selfrelease.CheckRunning, URL: "u2"}),
	}

	run := releaseRuns(events)[0]
	if run.Tag != "v1.0.2" || run.State != statePushed || run.Check != selfrelease.CheckRunning ||
		run.URL != "u2" || run.At != 4 {
		t.Errorf("run %+v", run)
	}

	if run = releaseRuns(events[:4])[0]; run.Check != selfrelease.CheckPending || run.URL != "" {
		t.Errorf("a check of an older commit: %+v", run)
	}

	checkOverlays(t, append(slices.Clone(events),
		ev(6, selfrelease.KindPublishFailed, selfrelease.Run{Tag: "v1.0.1", SHA: "a", Why: "502"}),
		ev(7, selfrelease.KindChecked, selfrelease.Run{Tag: "v1.0.1", SHA: "a", Check: selfrelease.CheckFailed, URL: "u3"}),
		ev(8, selfrelease.KindPublished, selfrelease.Run{Tag: "v1.0.2", SHA: "b", Page: "p2"}),
	))

	if len(releaseRuns(nil)) != 0 {
		t.Error("a run with no events")
	}

	for _, running := range []bool{true, false} {
		run = releaseRuns(events[:3])[0]
		cutOff(run, running)

		if want := map[bool]string{true: "started", false: "failed"}[running]; run.State != want || (!running && run.Why == "") {
			t.Errorf("a started run, running %v: %+v", running, run)
		}
	}
}

// checkOverlays checks that each run takes the newest check and publish of its own commit.
func checkOverlays(t *testing.T, events []journal.Event) {
	t.Helper()

	runs := releaseRuns(events)
	if len(runs) != 2 || runs[0].Check != selfrelease.CheckRunning || runs[0].URL != "u2" || runs[0].Page != "p2" ||
		runs[0].PageWhy != "" || runs[1].Check != selfrelease.CheckFailed || runs[1].URL != "u3" ||
		runs[1].PageWhy != "502" || runs[1].Page != "" {
		t.Errorf("overlays: %+v %+v", runs[0], runs[1])
	}
}

func TestClosePullsRetry(t *testing.T) {
	t.Parallel()

	h, _ := newHost(t)
	i := New(h, Config{})
	i.record(t.Context(), selfrelease.NewEvent(selfrelease.KindPushed,
		&selfrelease.Run{Tag: "v1.0.1", SHA: "a", Pulls: []int{1, 2}}))

	comments, patches, calls := map[string]int{}, map[string]int{}, 0
	fail := true
	gh := func(_ context.Context, _ string, args ...string) ([]byte, error) {
		calls++
		path := args[1]

		switch {
		case slices.Contains(args, "--paginate"):
			if comments[path] > 0 {
				return []byte("Released in v1.0.1.\n"), nil
			}
		case slices.Contains(args, "-f") && slices.Contains(args, "PATCH"):
			if fail && strings.HasSuffix(path, "/2") {
				fail = false

				return nil, errors.New("gh: HTTP 502")
			}

			patches[path]++
		case slices.Contains(args, "-f"):
			comments[path]++
		}

		return []byte("open\n"), nil
	}

	if err := i.closeReleased(t.Context(), gh); err == nil {
		t.Fatal("a failed close is not reported")
	}

	if err := i.closeReleased(t.Context(), gh); err != nil {
		t.Fatal(err)
	}

	done := calls
	if err := i.closeReleased(t.Context(), gh); err != nil || calls != done {
		t.Errorf("closed pull requests read again: %d calls, %v", calls-done, err)
	}

	once := func(m map[string]int) bool {
		return len(m) == 2 && !slices.ContainsFunc(slices.Collect(maps.Values(m)), func(n int) bool { return n != 1 })
	}
	if !once(comments) || !once(patches) {
		t.Errorf("comments %v, closes %v", comments, patches)
	}
}

func TestReleaseText(t *testing.T) {
	t.Parallel()

	ev := func(seq int64, kind string, text selfrelease.Text) journal.Event {
		e := selfrelease.NewTextEvent(kind, &text)
		e.Seq, e.At = seq, seq

		return *e
	}
	started := ev(1, selfrelease.KindTextStarted, selfrelease.Text{Tag: "v1.0.1", Main: "a"})
	written := ev(2, selfrelease.KindTextWritten, selfrelease.Text{Tag: "v1.0.1", Main: "a", Text: "- One"})
	failed := ev(3, selfrelease.KindTextFailed, selfrelease.Text{Tag: "v1.0.1", Main: "b", Why: "timeout"})

	for _, c := range []struct {
		name, tag string
		events    []journal.Event
		running   bool
		want      *ReleaseText
		main      string
	}{
		{name: "none", tag: "v1.0.1"},
		{name: "written", tag: "v1.0.1", events: []journal.Event{started, written},
			want: &ReleaseText{State: "written", At: 2, ID: 2, Text: "- One"}, main: "a"},
		{name: "failed again keeps the text", tag: "v1.0.1", events: []journal.Event{started, written, failed},
			want: &ReleaseText{State: "failed", Why: "timeout", At: 3, ID: 2, Text: "- One"}, main: "a"},
		{name: "running", tag: "v1.0.1", events: []journal.Event{started}, running: true,
			want: &ReleaseText{State: "started", At: 1}},
		{name: "cut off", tag: "v1.0.1", events: []journal.Event{started},
			want: &ReleaseText{State: "failed", Why: whyTextCut, At: 1}},
		{name: "an earlier tag's", tag: "v1.0.2", events: []journal.Event{started, written}},
	} {
		got, main := releaseText(c.events, c.tag, c.running)
		if !reflect.DeepEqual(got, c.want) || main != c.main {
			t.Errorf("%s: %+v of %q, want %+v", c.name, got, main, c.want)
		}
	}
}

func TestWriteReleaseText(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		name, answer string
		err          error
		kind, text   string
	}{
		{name: "answered", answer: `{"text":"## Board\n\n- Rows\n"}`, kind: selfrelease.KindTextWritten, text: "## Board\n\n- Rows"},
		{name: "no answer", kind: selfrelease.KindTextFailed},
		{name: "no launch", err: errors.New("no launch"), kind: selfrelease.KindTextFailed},
	} {
		h, _ := newHost(t)
		h.answer, h.answerErr = c.answer, c.err

		New(h, Config{}).editorText(t.Context(), &selfrelease.Text{Tag: "v1.0.1", Main: "a"}, []string{"Newer", "Older"})

		events, err := journal.List(t.Context(), h.db, &journal.Query{Kinds: selfrelease.TextKinds()})
		if err != nil || len(events) != 1 || events[0].Kind != c.kind {
			t.Fatalf("%s: events %+v, %v", c.name, events, err)
		}

		var got selfrelease.Text
		if err = json.Unmarshal(events[0].Payload, &got); err != nil {
			t.Fatal(err)
		}

		if got.Text != c.text || (got.Why == "") != (c.text != "") || got.Tag != "v1.0.1" || got.Main != "a" {
			t.Errorf("%s: %+v", c.name, got)
		}

		newer, older := strings.Index(h.asked[1], "- Newer"), strings.Index(h.asked[1], "- Older")
		if h.asked[0] != agentEditor || newer < 0 || older < newer {
			t.Errorf("%s: asked %q", c.name, h.asked)
		}
	}
}

func TestReleaseToPublish(t *testing.T) {
	t.Parallel()

	now := time.Unix(1_000_000, 0)
	passed, failed := selfrelease.CheckPassed, selfrelease.CheckFailed

	for _, c := range []struct {
		name           string
		run            ReleaseRun
		publish, retry bool
	}{
		{name: "passed", run: ReleaseRun{State: statePushed, Notes: "n", Check: passed}, publish: true},
		{name: "red", run: ReleaseRun{State: statePushed, Notes: "n", Check: failed}, retry: true},
		{name: "unsettled", run: ReleaseRun{State: statePushed, Notes: "n", Check: selfrelease.CheckRunning}},
		{name: "unsettled, a day old", run: ReleaseRun{State: statePushed, Notes: "n", At: -90_000}, retry: true},
		{name: "publish failed", run: ReleaseRun{State: statePushed, Notes: "n", Check: passed, PageWhy: "502"}, retry: true},
		{name: "published", run: ReleaseRun{State: statePushed, Notes: "n", Check: passed, Page: "p"}},
		{name: "no notes", run: ReleaseRun{State: statePushed, Check: passed}},
		{name: "not pushed", run: ReleaseRun{State: "failed", Notes: "n", Check: passed}},
	} {
		c.run.At += now.Unix()

		if publish, retry := toPublish(&c.run), pageRetry(&c.run, now); publish != c.publish || retry != c.retry {
			t.Errorf("%s: publish %v, retry %v", c.name, publish, retry)
		}
	}

	// Notes come from the run's own events.
	runs := releaseRuns([]journal.Event{
		*selfrelease.NewEvent(selfrelease.KindPushed, &selfrelease.Run{Tag: "v1.0.1", SHA: "a", Notes: "n", Check: passed}),
		*selfrelease.NewEvent(selfrelease.KindPushed, &selfrelease.Run{Tag: "v1.0.2", SHA: "b", Notes: "n"}),
	})
	if len(runs) != 2 || toPublish(runs[0]) || !toPublish(runs[1]) {
		t.Errorf("an earlier run after a newer push: %+v", runs)
	}
}
