package patrol

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"patrol/internal/journal"
	"patrol/internal/selfrelease"
	"patrol/internal/web"
)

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

	p := pullsPatrol(t)
	p.journalSelfRelease(t.Context(), selfrelease.NewEvent(selfrelease.KindPushed,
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

	if err := p.closeReleased(t.Context(), gh); err == nil {
		t.Fatal("a failed close is not reported")
	}

	if err := p.closeReleased(t.Context(), gh); err != nil {
		t.Fatal(err)
	}

	done := calls
	if err := p.closeReleased(t.Context(), gh); err != nil || calls != done {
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
		want      *web.ReleaseText
		main      string
	}{
		{name: "none", tag: "v1.0.1"},
		{name: "written", tag: "v1.0.1", events: []journal.Event{started, written},
			want: &web.ReleaseText{State: "written", At: 2, ID: 2, Text: "- One"}, main: "a"},
		{name: "failed again keeps the text", tag: "v1.0.1", events: []journal.Event{started, written, failed},
			want: &web.ReleaseText{State: "failed", Why: "timeout", At: 3, ID: 2, Text: "- One"}, main: "a"},
		{name: "running", tag: "v1.0.1", events: []journal.Event{started}, running: true,
			want: &web.ReleaseText{State: "started", At: 1}},
		{name: "cut off", tag: "v1.0.1", events: []journal.Event{started},
			want: &web.ReleaseText{State: "failed", Why: whyTextCut, At: 1}},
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
		name string
		run  askDetacher
		kind string
		text string
	}{
		{name: "answered", run: askDetacher{log: answerLog(t, map[string]any{"text": "## Board\n\n- Rows\n"})},
			kind: selfrelease.KindTextWritten, text: "## Board\n\n- Rows"},
		{name: "no answer", kind: selfrelease.KindTextFailed},
		{name: "no launch", run: askDetacher{err: errors.New("no launch")}, kind: selfrelease.KindTextFailed},
	} {
		p := askingPatrol(t)
		def := "---\nname: editor\ntools: Read, StructuredOutput\n---\nbody\n"
		noErr(t, os.WriteFile(filepath.Join(p.paths.Root, ".claude", "agents", "editor.md"), []byte(def), 0o600))

		p.writeReleaseText(t.Context(), &c.run, &selfrelease.Text{Tag: "v1.0.1", Main: "a"}, []string{"Newer", "Older"}, time.Millisecond)

		events, err := journal.List(t.Context(), p.db, &journal.Query{Kinds: append(selfrelease.Kinds(), selfrelease.TextKinds()...)})
		noErr(t, err)

		if len(events) != 1 || events[0].Kind != c.kind {
			t.Fatalf("%s: events %+v", c.name, events)
		}

		var got selfrelease.Text

		noErr(t, json.Unmarshal(events[0].Payload, &got))

		if got.Text != c.text || (got.Why == "") != (c.text != "") || got.Tag != "v1.0.1" || got.Main != "a" {
			t.Errorf("%s: %+v", c.name, got)
		}

		k := slices.Index(c.run.args, "--disallowedTools")
		if k < 0 || k+1 >= len(c.run.args) {
			t.Fatalf("%s: args %v", c.name, c.run.args)
		}

		for _, tool := range []string{"Read", "Edit", "Write"} {
			if !slices.Contains(strings.Split(c.run.args[k+1], ","), tool) {
				t.Errorf("%s: %s is not dropped: %v", c.name, tool, c.run.args)
			}
		}

		newer, older := strings.Index(c.run.prompt, "- Newer"), strings.Index(c.run.prompt, "- Older")
		if !strings.HasPrefix(c.run.got.Name, "ask:editor:") || newer < 0 || older < newer {
			t.Errorf("%s: session %+v, prompt %q", c.name, c.run.got, c.run.prompt)
		}
	}
}

func TestReleaseToPublish(t *testing.T) {
	t.Parallel()

	now := time.Unix(1_000_000, 0)
	passed, failed := selfrelease.CheckPassed, selfrelease.CheckFailed

	for _, c := range []struct {
		name           string
		run            web.ReleaseRun
		publish, retry bool
	}{
		{name: "passed", run: web.ReleaseRun{State: statePushed, Notes: "n", Check: passed}, publish: true},
		{name: "red", run: web.ReleaseRun{State: statePushed, Notes: "n", Check: failed}, retry: true},
		{name: "unsettled", run: web.ReleaseRun{State: statePushed, Notes: "n", Check: selfrelease.CheckRunning}},
		{name: "unsettled, a day old", run: web.ReleaseRun{State: statePushed, Notes: "n", At: -90_000}, retry: true},
		{name: "publish failed", run: web.ReleaseRun{State: statePushed, Notes: "n", Check: passed, PageWhy: "502"}, retry: true},
		{name: "published", run: web.ReleaseRun{State: statePushed, Notes: "n", Check: passed, Page: "p"}},
		{name: "no notes", run: web.ReleaseRun{State: statePushed, Check: passed}},
		{name: "not pushed", run: web.ReleaseRun{State: "failed", Notes: "n", Check: passed}},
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
