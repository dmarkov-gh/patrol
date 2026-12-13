package patrol

import (
	"context"
	"errors"
	"maps"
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
