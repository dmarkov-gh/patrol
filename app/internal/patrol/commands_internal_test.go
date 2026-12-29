package patrol

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"patrol/features/docker"
	errorsfeature "patrol/features/errors"
	sessionsfeature "patrol/features/sessions"
	"patrol/internal/area"
	"patrol/internal/arearun"
	"patrol/internal/card"
	"patrol/internal/checks"
	"patrol/internal/config"
	"patrol/internal/dashboard"
	"patrol/internal/dispatch"
	"patrol/internal/featurelist"
	"patrol/internal/issueflow"
	"patrol/internal/journal"
	"patrol/internal/kube/kubetest"
	"patrol/internal/mrwatch"
	"patrol/internal/paths"
	"patrol/internal/preview"
	"patrol/internal/proc"
	"patrol/internal/profile"
	"patrol/internal/release"
	"patrol/internal/reviews"
	"patrol/internal/roles/rolestest"
	"patrol/internal/rollouts"
	"patrol/internal/scheduler"
	"patrol/internal/session"
	"patrol/internal/standby"
	"patrol/internal/store/storetest"
	"patrol/internal/supervise"
	"patrol/internal/taskitem"
	"patrol/internal/tasks"
	"patrol/internal/testkit"
	"patrol/internal/tracker"
	"patrol/internal/web"
)

func TestCutPick(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		name    string
		words   string
		browser bool
		want    session.ChatPick
		rest    string
		bad     bool
	}{
		{name: "none", words: "/research x y", browser: true, rest: "/research x y"},
		{name: "all", words: "model=opus effort=high browser=chrome why now", browser: true,
			want: session.ChatPick{Tier: tracker.Tier{Model: "opus", Effort: "high"}, Browser: session.BrowserChrome}, rest: "why now"},
		{name: "tier only", words: "model=haiku", want: session.ChatPick{Tier: tracker.Tier{Model: "haiku"}}},
		{name: "agent chat tail", words: "effort=low", want: session.ChatPick{Tier: tracker.Tier{Effort: "low"}}},
		{name: "session new", words: "effort=low session=new", want: session.ChatPick{Tier: tracker.Tier{Effort: "low"}, Fresh: true}},
		{name: "session old", words: "session=old", bad: true},
		{name: "browser refused", words: "browser=cmux", bad: true},
		{name: "bad browser", words: "browser=firefox", browser: true, bad: true},
		{name: "unknown key", words: "color=red", browser: true, bad: true},
	} {
		got, rest, err := session.CutPick(strings.Fields(c.words), c.browser)
		if c.bad {
			if !errors.Is(err, session.ErrPick) {
				t.Errorf("%s: err %v, want ErrPick", c.name, err)
			}

			continue
		}

		if err != nil || got != c.want || strings.Join(rest, " ") != c.rest {
			t.Errorf("%s: got %+v %q, %v; want %+v %q", c.name, got, rest, err, c.want, c.rest)
		}
	}

	head, pick, err := headPick("designer model=opus", false)
	if err != nil || head != "designer" || pick.Tier.Model != "opus" {
		t.Errorf("headPick: %q %+v %v", head, pick, err)
	}

	if _, _, err = headPick("designer stray", false); !errors.Is(err, session.ErrPick) {
		t.Errorf("headPick with a stray word: %v", err)
	}
}

func TestUntrack(t *testing.T) {
	t.Parallel()

	p := pauseTestPatrol(t)
	url := "https://gitlab.example/x/charts/-/merge_requests/7"
	ctx := t.Context()
	row := card.Row{Repo: "x/charts", Branch: "DEMO-1", URL: url}

	if err := p.cards.Create(ctx, &card.Card{Key: "DEMO-1", Title: "t", Worktrees: []card.Row{row}}, "goal\n"); err != nil {
		t.Fatal(err)
	}

	p.board.Update(func(n *dashboard.Board) { n.Releases = []release.Release{{URL: url}, {URL: url + "0"}} })

	if _, err := p.command(ctx, "untrack", "not a url"); err == nil {
		t.Error("bad argument accepted")
	}

	if _, err := p.command(ctx, "untrack", url); err != nil {
		t.Fatal(err)
	}

	if _, seen, _ := p.markTime(ctx, "released:"+url); !seen {
		t.Error("no released mark")
	}

	p.board.View(func(n *dashboard.Board) {
		if len(n.Releases) != 1 || n.Releases[0].URL != url+"0" {
			t.Errorf("releases %v", n.Releases)
		}
	})

	checkJournal(t, p, "DEMO-1", tasks.Event{Kind: "deploy", Who: "user", Text: "untracked !7 charts"})

	untrackWaitingPart(t, p)
}

// untrackWaitingPart untracks the MR of a part that waits at rollout.
func untrackWaitingPart(t *testing.T, p *Patrol) {
	t.Helper()

	ctx := t.Context()
	p.sessions = session.New(p.paths, p.db).WithRoles(rolestest.Must())
	p.tracker = tracker.New(p.db)
	p.runner = issueflow.Build(p.paths, p.tracker, p.sessions, &issueflow.Config{})

	row := card.Row{Repo: "grp/svc", Branch: "AB-1-api", URL: rolloutMR}
	noErr(t, p.cards.Create(ctx, &card.Card{Key: "AB-1", Title: "t", Worktrees: []card.Row{row}}, ""))
	item, err := p.tasks.AddItem(ctx, "AB-1", &taskitem.Item{Kind: taskitem.KindRollout, Env: "prod", Service: "svc", Text: "logs"})
	noErr(t, err)

	part, _ := rolloutPart(t, p, true, rollouts.OK)

	_, err = p.command(ctx, "untrack", rolloutMR)
	noErr(t, err)

	i, err := p.tracker.Get(ctx, part)
	noErr(t, err)

	steps, err := p.tracker.Steps(ctx, part, 0)
	noErr(t, err)

	if last := steps[len(steps)-1]; i.State != tracker.StateDone || last.Step != tracker.StepRollout || last.Result != tracker.ResSkipped {
		t.Errorf("part %s, last step %s %s, want done with the rollout skipped", i.State, last.Step, last.Result)
	}

	items, err := p.tasks.Items(ctx, "AB-1")
	noErr(t, err)

	k := slices.IndexFunc(items, func(it taskitem.Item) bool { return it.ID == item })
	if k < 0 || items[k].State != taskitem.StateDropped {
		t.Errorf("items %+v, want the prod rollout item dropped", items)
	}
}

func checkJournal(t *testing.T, p *Patrol, key string, want tasks.Event) {
	t.Helper()

	got, _ := p.tasks.Journal(t.Context(), key, 5)
	if len(got) == 0 || got[len(got)-1].Kind != want.Kind || got[len(got)-1].Who != want.Who || got[len(got)-1].Text != want.Text {
		t.Errorf("journal %v, want it to end with %v", got, want)
	}
}

func TestExtendRollout(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()

	db, err := storetest.Open(t, &paths.Paths{Root: dir, Work: filepath.Join(dir, "_work"), Run: filepath.Join(dir, ".run"), DB: filepath.Join(dir, "patrol.db")})
	if err != nil {
		t.Fatal(err)
	}

	p := &Patrol{
		manifest: testManifest(),
		cfg:      &Config{Tuning: *DefaultTuning(), Release: release.Settings{Rollout: release.Rollout{Checks: map[string][]string{"later": {"6h"}}}}},
		rollouts: rollouts.NewRepository(db),
	}
	ctx, now := t.Context(), time.Now()
	offsets := []rollouts.Offset{{Name: "0m"}}

	served := func(ref string) int64 {
		id, err := p.rollouts.Open(ctx, &rollouts.Deploy{Repo: "gitlab/acme/x", Service: ref, Env: "prod", Ref: ref, SHA: "abc"}, nil, now)
		if err == nil {
			err = p.rollouts.Wait(ctx, id)
		}

		if err == nil {
			err = p.rollouts.Run(ctx, id, now, offsets)
		}

		if err == nil {
			err = p.rollouts.Start(ctx, id, "0m", now)
		}

		if err == nil {
			err = p.rollouts.Record(ctx, id, "0m", rollouts.OK, "fine", now)
		}

		if err != nil {
			t.Fatal(err)
		}

		return id
	}

	branch, tag := served("feature-x"), served("v1.2.3")

	if err := p.extendRollout(ctx, branch); !errors.Is(err, rollouts.ErrState) {
		t.Errorf("branch rollout: %v", err)
	}

	if err := p.extendRollout(ctx, tag); err != nil {
		t.Errorf("tag rollout: %v", err)
	}
}

func TestShow(t *testing.T) {
	t.Parallel()

	p := &Patrol{manifest: testManifest(), cfg: &Config{Tuning: *DefaultTuning()}, web: &web.Server{}}
	ctx := t.Context()

	useOuter(p)

	for _, bad := range []string{"task/KEY?x=1", "a b", "a%zz", "tasks#x", "<b>"} {
		if _, err := p.command(ctx, "show", bad); err == nil {
			t.Errorf("show %q accepted", bad)
		}
	}

	if route, seq, _ := p.focused(); route != "" || seq != 0 {
		t.Errorf("focus %q #%d after bad routes", route, seq)
	}

	for i, route := range []string{"task/DEMO-7", "task/DEMO-7", "reviews/3", "reviews/4"} {
		if _, err := p.command(ctx, "show", route); err != nil {
			t.Fatal(err)
		}

		if got, seq, exact := p.focused(); got != route || seq != int64(i+1) || !exact {
			t.Errorf("focus %q #%d exact %v, want %q #%d true", got, seq, exact, route, i+1)
		}
	}

	if _, err := p.command(ctx, "show", "patrol/feature/events/calls/kind%3Dgit%26status%3Dfailed"); err != nil {
		t.Fatal(err)
	}

	if got, _, _ := p.focused(); got != "patrol/feature/events/calls/kind=git&status=failed" {
		t.Errorf("focus %q, want the decoded filter route", got)
	}
}

func TestPage(t *testing.T) {
	t.Parallel()

	p := &Patrol{manifest: testManifest(), cfg: &Config{Tuning: *DefaultTuning()}, web: &web.Server{}, board: dashboard.NewKeeper("", testManifest(), jobSpecs())}
	ctx := t.Context()

	useOuter(p)

	page := func() (route string) {
		p.board.View(func(n *dashboard.Board) { route = n.Page })

		return route
	}

	for _, bad := range []string{"a b", "a%zz", "tasks#x"} {
		if _, err := p.command(ctx, "page", bad); err == nil {
			t.Errorf("page %q accepted", bad)
		}
	}

	if page() != "" {
		t.Errorf("page %q after bad routes", page())
	}

	for _, route := range []string{"tasks", "task/DEMO-7", "reviews/3"} {
		if _, err := p.command(ctx, "page", route); err != nil {
			t.Fatal(err)
		}

		if page() != route {
			t.Errorf("page %q, want %q", page(), route)
		}
	}

	if got, seq, _ := p.focused(); got != "" || seq != 0 {
		t.Errorf("focus %q #%d moved", got, seq)
	}
}

func TestFocus(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	pp := &paths.Paths{Root: dir, Work: filepath.Join(dir, "_work"), Run: filepath.Join(dir, ".run"), DB: filepath.Join(dir, "patrol.db")}

	db, err := storetest.Open(t, pp)
	if err != nil {
		t.Fatal(err)
	}

	sessions := session.New(pp, db).WithRoles(rolestest.Must())
	p := &Patrol{manifest: testManifest(), cfg: &Config{Tuning: *DefaultTuning()}, sessions: sessions}
	p.Use(sessionsfeature.New(p, sessionsfeature.Config{}).Module())

	ctx := t.Context()

	for _, bad := range []string{"", "a b", "-x", "a;b"} {
		if _, err := p.command(ctx, "focus", bad); err == nil || errors.Is(err, session.ErrNotRunning) {
			t.Errorf("focus %q: %v", bad, err)
		}
	}

	for _, s := range []session.Session{
		{Name: "gone", Kind: session.KindChat, Workspace: "w", Surface: "s", State: session.StateEnded},
		{Name: "headless", Kind: session.KindRollout, State: session.StateRunning},
	} {
		if err := sessions.Put(ctx, &s); err != nil {
			t.Fatal(err)
		}
	}

	for _, n := range []string{"unknown", "gone", "headless"} {
		if _, err := p.command(ctx, "focus", n); !errors.Is(err, session.ErrNotRunning) {
			t.Errorf("focus %s: %v", n, err)
		}
	}

	p.board = &dashboard.Keeper{}

	if _, err := p.command(ctx, "focus", "patrol"); errors.Is(err, session.ErrNotRunning) {
		t.Errorf("focus patrol: %v", err)
	}
}

func TestRunFocusNotRunningIsSilent(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	pp := &paths.Paths{Root: dir, Work: filepath.Join(dir, "_work"), Run: filepath.Join(dir, ".run"), DB: filepath.Join(dir, "patrol.db")}

	db, err := storetest.Open(t, pp)
	if err != nil {
		t.Fatal(err)
	}

	p := &Patrol{manifest: testManifest(), cfg: &Config{Tuning: *DefaultTuning()}, sessions: session.New(pp, db).WithRoles(rolestest.Must()), board: dashboard.NewKeeper("", testManifest(), jobSpecs())}
	p.Use(sessionsfeature.New(p, sessionsfeature.Config{}).Module())

	ctx := t.Context()

	problems := func() (n int) {
		p.board.View(func(b *dashboard.Board) { n = len(b.Problems) })

		return n
	}

	p.run(ctx, "focus", "gone")

	if n := problems(); n != 0 {
		t.Errorf("focus on an ended session raised %d problems", n)
	}

	p.run(ctx, "focus", "a b")

	if n := problems(); n != 1 {
		t.Errorf("focus with a bad name raised %d problems, want 1", n)
	}
}

func TestSeenKeepsNewer(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	pp := &paths.Paths{Root: dir, Work: filepath.Join(dir, "_work"), Run: filepath.Join(dir, ".run"), DB: filepath.Join(dir, "patrol.db")}

	db, err := storetest.Open(t, pp)
	if err != nil {
		t.Fatal(err)
	}

	p := &Patrol{manifest: testManifest(), cfg: &Config{Tuning: *DefaultTuning()}, db: db, board: dashboard.NewKeeper("", testManifest(), jobSpecs()), sched: scheduler.New(t.Context()), watcher: mrwatch.New(pp, nil, nil, mrwatch.NewRepository(db), db)}
	useWork(p)
	p.board.Update(func(n *dashboard.Board) {
		n.Watch = []mrwatch.TaskOut{{Key: "DEMO-1", Fresh: []string{"a", "b"}, FreshAt: []int64{1, 2}, FreshID: []int64{1, 2}}}
	})

	ctx := t.Context()

	if _, err = p.command(ctx, "seen", "DEMO-1 x"); err == nil {
		t.Error("bad id accepted")
	}

	if _, err = p.command(ctx, "seen", "DEMO-1 1"); err != nil {
		t.Fatal(err)
	}

	p.board.View(func(n *dashboard.Board) {
		if w := n.Watch[0]; len(w.Fresh) != 1 || w.Fresh[0] != "b" || w.FreshID[0] != 2 || w.FreshAt[0] != 2 {
			t.Errorf("watch %+v", w)
		}
	})

	if _, err = p.command(ctx, "seen", "DEMO-1"); err != nil {
		t.Fatal(err)
	}

	p.board.View(func(n *dashboard.Board) {
		if len(n.Watch[0].Fresh) != 0 {
			t.Errorf("watch %+v", n.Watch[0])
		}
	})
}

func sidebarErrorPatrol(t *testing.T) (p *Patrol, events func() []journal.Event) {
	t.Helper()

	dir := t.TempDir()
	pp := &paths.Paths{Root: dir, Work: filepath.Join(dir, "_work"), Run: filepath.Join(dir, ".run"), DB: filepath.Join(dir, "patrol.db")}

	db, err := storetest.Open(t, pp)
	if err != nil {
		t.Fatal(err)
	}

	p = &Patrol{manifest: testManifest(), cfg: &Config{Tuning: *DefaultTuning()}, db: db, sessions: session.New(nil, db).WithRoles(rolestest.Must()), board: dashboard.NewKeeper("", testManifest(), jobSpecs())}
	p.Use(errorsfeature.New(p, errorsfeature.Config{}).Module())
	p.board.SetJournal(db)

	return p, func() []journal.Event {
		events, err := journal.List(t.Context(), db, &journal.Query{Kinds: []string{dashboard.EventError}})
		if err != nil {
			t.Fatal(err)
		}

		return events
	}
}

func TestCommandErrorJournalsOnce(t *testing.T) {
	t.Parallel()

	p, events := sidebarErrorPatrol(t)

	for range 2 {
		if _, err := p.command(t.Context(), dispatch.CmdError, "board bad json"); err != nil {
			t.Fatal(err)
		}
	}

	got := events()
	if len(got) != 1 {
		t.Fatalf("%d patrol.error events, want 1: %+v", len(got), got)
	}

	if !strings.Contains(string(got[0].Payload), `"key":"sidebar:board"`) || got[0].Text != "sidebar board: bad json" {
		t.Errorf("event %+v", got[0])
	}

	if _, err := p.command(t.Context(), dispatch.CmdError, "render another"); err != nil {
		t.Fatal(err)
	}

	if n := len(events()); n != 2 {
		t.Errorf("%d events after a second kind, want 2", n)
	}
}

var errSettlePlain = errors.New("conflict")

func TestSettleShipFormIsRefusal(t *testing.T) {
	t.Parallel()

	p, _ := sidebarErrorPatrol(t)

	p.settle(t.Context(), "ship", "674", fmt.Errorf("#674 %w", errShipForm))

	p.board.View(func(n *dashboard.Board) {
		if a := n.Actions["674"]; a.State != dashboard.ActionFailed || !a.Refused {
			t.Errorf("ship action %+v, want failed and refused", a)
		}
	})
}

func TestSettleStaleResumeIsRefusal(t *testing.T) {
	t.Parallel()

	p, events := sidebarErrorPatrol(t)
	stale := fmt.Errorf("%w: #634 is working, %w", tracker.ErrState, issueflow.ErrNotWaiting)

	p.settle(t.Context(), "item-resume", "634", stale)

	p.board.View(func(n *dashboard.Board) {
		if a := n.Actions["634"]; a.State != dashboard.ActionFailed || !a.Refused || a.Error != stale.Error() {
			t.Errorf("resume action %+v, want failed and refused with %q", a, stale)
		}

		if len(n.Problems) != 0 {
			t.Errorf("problems %+v", n.Problems)
		}
	})

	if got := events(); len(got) != 0 {
		t.Errorf("journaled %+v at settle", got)
	}
}

func TestSettleMovedHeadIsRefusal(t *testing.T) {
	t.Parallel()

	p, events := sidebarErrorPatrol(t)

	p.settle(t.Context(), "review-verdict", "2019", reviews.ErrHead)
	p.settle(t.Context(), "review-verdict", "1837", fmt.Errorf("#1837: %w", reviews.ErrHead))
	p.settle(t.Context(), "review-verdict", "5", errSettlePlain)

	p.board.View(func(n *dashboard.Board) {
		for key, text := range map[string]string{
			"2019": reviews.ErrHead.Error(),
			"1837": "#1837: " + reviews.ErrHead.Error(),
		} {
			if a := n.Actions[key]; a.State != dashboard.ActionFailed || !a.Refused || a.Error != text {
				t.Errorf("%s action %+v, want failed and refused with %q", key, a, text)
			}
		}

		if a := n.Actions["5"]; a.State != dashboard.ActionFailed || a.Refused {
			t.Errorf("plain action %+v, want failed, not refused", a)
		}
	})

	if got := events(); len(got) != 0 {
		t.Errorf("journaled %+v at settle", got)
	}
}

func TestSettleHeldTaskIsRefusal(t *testing.T) {
	t.Parallel()

	p, events := sidebarErrorPatrol(t)

	cases := []struct {
		cmd     string
		err     error
		refused bool
	}{
		{"task-item-done", fmt.Errorf("%w of DEMO-1 is running", tasks.ErrPlannerRuns), true},
		{"task-item-done", fmt.Errorf("%w of DEMO-1 is open", tasks.ErrChatOpen), true},
		{dispatch.CmdRelease, fmt.Errorf("DEMO-1 %w:\n  why", tasks.ErrKept), true},
		{dispatch.CmdPurge, fmt.Errorf("DEMO-1 %w:\n  why", tasks.ErrKept), true},
		{"task-item-done", errSettlePlain, false},
		{dispatch.CmdRelease, errSettlePlain, false},
		{dispatch.CmdPurge, errSettlePlain, false},
		{"task-item-done", fmt.Errorf("%w for DEMO-1", tasks.ErrNoCard), false},
		{dispatch.CmdRelease, fmt.Errorf("%w for DEMO-1", tasks.ErrNoCard), false},
		{dispatch.CmdPurge, fmt.Errorf("%w for DEMO-1", tasks.ErrNoCard), false},
	}

	for i, c := range cases {
		key := fmt.Sprintf("DEMO-%d", i+1)

		p.settle(t.Context(), c.cmd, key, c.err)

		p.board.View(func(n *dashboard.Board) {
			a := n.Actions[key]
			if a.State != dashboard.ActionFailed || a.Refused != c.refused || a.Error != c.err.Error() {
				t.Errorf("%s %v: action %+v, want failed, refused %v", c.cmd, c.err, a, c.refused)
			}
		})

		if _, caused := p.board.Cause("action:" + c.cmd + " " + key); caused == c.refused {
			t.Errorf("%s %v: action cause %v", c.cmd, c.err, caused)
		}
	}

	if got := events(); len(got) != 0 {
		t.Errorf("journaled %+v at settle", got)
	}
}

func TestPurgeOfGoneTaskLeavesJournal(t *testing.T) {
	t.Parallel()

	p := pauseTestPatrol(t)
	ctx := t.Context()
	key := "DEMO-9"

	p.run(ctx, dispatch.CmdPurge, key)

	want := "no card for " + key

	p.board.View(func(n *dashboard.Board) {
		if a := n.Actions[key]; a.State != dashboard.ActionFailed || !a.Refused || a.Error != want {
			t.Errorf("action %+v, want failed and refused with %q", a, want)
		}
	})

	if c, caused := p.board.Cause("action:" + dispatch.CmdPurge + " " + key); caused {
		t.Errorf("cause %+v", c)
	}

	checkUntasked(t, p, key, want)
}

// checkUntasked checks key's journal is empty and the one act.purge, with no task, holds key and outcome.
func checkUntasked(t *testing.T, p *Patrol, key, outcome string) {
	t.Helper()

	ctx := t.Context()

	got, err := journal.List(ctx, p.db, &journal.Query{Task: key})
	noErr(t, err)

	if len(got) != 0 {
		t.Errorf("task journal %+v, want nothing", got)
	}

	got, err = journal.List(ctx, p.db, &journal.Query{Kinds: []string{dashboard.EventError, "act." + dispatch.CmdPurge}})
	noErr(t, err)

	if len(got) != 1 || got[0].Kind != "act."+dispatch.CmdPurge || got[0].Task != "" {
		t.Fatalf("events %+v, want one act.purge without a task", got)
	}

	var payload map[string]string

	noErr(t, json.Unmarshal(got[0].Payload, &payload))

	if payload["target"] != key || payload["outcome"] != outcome {
		t.Errorf("payload %v", payload)
	}
}

func TestSettleRebaseTakenIsRefusal(t *testing.T) {
	t.Parallel()

	p, events := sidebarErrorPatrol(t)
	taken := fmt.Errorf("GitLab could not rebase: conflicts; %w", release.ErrRebaseTaken)

	p.settle(t.Context(), "rebase", "taken", taken)
	p.settle(t.Context(), "rebase", "untaken", errSettlePlain)
	p.settle(t.Context(), "rebase", "foreman", fmt.Errorf("GitLab could not rebase: conflicts; %w", release.ErrRebaseForeman))

	p.board.View(func(n *dashboard.Board) {
		if a := n.Actions["foreman"]; !a.Refused {
			t.Errorf("foreman action %+v, want refused", a)
		}

		if a := n.Actions["taken"]; a.State != dashboard.ActionFailed || !a.Refused || a.Error != taken.Error() {
			t.Errorf("taken action %+v, want failed and refused with %q", a, taken)
		}

		if a := n.Actions["untaken"]; a.State != dashboard.ActionFailed || a.Refused {
			t.Errorf("untaken action %+v, want failed, not refused", a)
		}
	})

	if got := events(); len(got) != 0 {
		t.Errorf("journaled %+v at settle", got)
	}
}

func TestSettleBusyIsRefusal(t *testing.T) {
	t.Parallel()

	p, events := sidebarErrorPatrol(t)

	p.settle(t.Context(), "agent-sketch", "designer", fmt.Errorf("%w: designer", area.ErrBusy))
	p.settle(t.Context(), "merge", "mr", errSettlePlain)
	p.settle(t.Context(), "agent-sketch", "", fmt.Errorf("%w: designer", area.ErrBusy))

	p.board.View(func(n *dashboard.Board) {
		if a := n.Actions["designer"]; a.State != dashboard.ActionFailed || !a.Refused || !strings.Contains(a.Error, "run open") {
			t.Errorf("busy action %+v, want failed and refused", a)
		}

		if a := n.Actions["mr"]; a.State != dashboard.ActionFailed || a.Refused {
			t.Errorf("plain action %+v, want failed, not refused", a)
		}

		if n.Problems["command:agent-sketch"] != nil {
			t.Errorf("keyless busy refusal raised a problem: %+v", n.Problems)
		}
	})

	if got := events(); len(got) != 0 {
		t.Errorf("journaled %+v at settle", got)
	}

	p.settle(t.Context(), "focus", "", errSettlePlain)

	p.board.View(func(n *dashboard.Board) {
		if n.Problems["command:focus"] == nil {
			t.Errorf("keyless plain failure raised no problem: %+v", n.Problems)
		}
	})

	if got := events(); len(got) != 1 {
		t.Errorf("%d patrol.error events after a plain failure, want 1: %+v", len(got), got)
	}
}

func TestSettleStoppingIsRefusal(t *testing.T) {
	t.Parallel()

	p, events := sidebarErrorPatrol(t)

	var buf bytes.Buffer

	p.board.SetLogger(slog.New(slog.NewTextHandler(&buf, nil)))

	p.settle(t.Context(), dispatch.CmdPage, "", ErrStopping)
	p.settle(t.Context(), "ship", "674", ErrStopping)

	p.stopping.Store(true)
	p.runExclusive(t.Context(), dispatch.CmdReload, "")

	p.board.View(func(n *dashboard.Board) {
		for _, key := range []string{"674", dispatch.CmdReload} {
			if a := n.Actions[key]; a.State != dashboard.ActionFailed || !a.Refused || a.Error != ErrStopping.Error() {
				t.Errorf("%s action %+v, want failed and refused with the reason", key, a)
			}
		}

		if len(n.Problems) != 0 {
			t.Errorf("problems %+v", n.Problems)
		}
	})

	if got := events(); len(got) != 0 {
		t.Errorf("journaled %+v", got)
	}

	if log := buf.String(); strings.Contains(log, "level=ERROR") || !strings.Contains(log, "page: "+ErrStopping.Error()) {
		t.Errorf("log %s", log)
	}
}

// An exclusive command cuts a running capture, which finishes its CPU profile, and none starts while it runs.
func TestExclusiveCutsCapture(t *testing.T) { //nolint:paralleltest // one CPU profile at a time
	p, _ := sidebarErrorPatrol(t)
	dir := t.TempDir()
	p.profiles = profile.New(dir, nil, time.Second, time.Second)
	p.cfg.ProfileCommandSpan = time.Hour
	p.cfg.ShutdownWait = testkit.Bound(10 * time.Second)

	done := make(chan error, 1)

	p.inflight.Go("capture", supervise.Drain, func() { done <- p.CaptureProfile(t.Context()) })

	testkit.Eventually(t, "the capture runs", func() bool {
		found, _ := filepath.Glob(filepath.Join(dir, "*-user"))

		return len(found) == 1
	})

	p.stopping.Store(true)
	p.runExclusive(t.Context(), dispatch.CmdReload, "")

	select {
	case err := <-done:
		if err != nil {
			t.Errorf("cut capture: %v", err)
		}
	default:
		t.Fatal("the exclusive command left the capture running")
	}

	if found, _ := filepath.Glob(filepath.Join(dir, "*-user", "cpu.pb.gz")); len(found) != 1 {
		t.Errorf("cpu profiles %v, want one", found)
	}

	resume := p.captures.hold()

	if err := p.CaptureProfile(t.Context()); !errors.Is(err, errCaptureHeld) {
		t.Errorf("capture under a hold: %v, want errCaptureHeld", err)
	}

	resume()
}

func TestCommandErrorBadKind(t *testing.T) {
	t.Parallel()

	p, events := sidebarErrorPatrol(t)

	for _, arg := range []string{"", "board", "Board x", "1board x", "bo_ard x", "sidebar:board x"} {
		if _, err := p.command(t.Context(), dispatch.CmdError, arg); err == nil {
			t.Errorf("%q accepted", arg)
		}
	}

	if got := events(); len(got) != 0 {
		t.Errorf("journaled %+v", got)
	}
}

func TestOneLine(t *testing.T) {
	t.Parallel()

	for in, want := range map[string]string{
		"K kept:\n  a\n  b\n": "K kept: a; b",
		"one line":            "one line",
		"a\n\n  \nb":          "a; b",
		"":                    "",
	} {
		if got := oneLine(in); got != want {
			t.Errorf("oneLine(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestPause(t *testing.T) {
	t.Parallel()

	p := downPatrol(t)
	url := "https://gitlab.example/x/charts/-/merge_requests/7"
	ctx := t.Context()

	feedChecks(t, p, map[string]bool{"unlocked": false})

	if _, err := p.command(ctx, "untrack", url); errors.Is(err, ErrOffline) || !stateIs(p, "unlocked") {
		t.Errorf("locked: %v down by %q", err, downBy(p, "tasks"))
	}

	feedChecks(t, p, map[string]bool{"unlocked": true})

	if _, err := p.command(ctx, "untrack", url); errors.Is(err, ErrOffline) || !stateIs(p, checks.WorkNet) {
		t.Errorf("back with work-net still down: %v down by %q", err, downBy(p, "tasks"))
	}
}

func TestOfflineRefusesStarts(t *testing.T) {
	t.Parallel()

	starts := map[string]string{"start": "bad", "start-all": "", "restart": "bad", "task-chat": "bad", cmdReviewTake: "bad"}
	others := map[string]string{"refresh": "nosuch", "stop": "bad arg"}

	for name, live := range map[string]bool{"work-net": true, "internet": false} {
		p := pauseTestPatrol(t)

		offlineErrs(t, p, starts, "")

		held := featureState{Live: live, Holder: name}
		p.feat = map[string]featureState{"tasks": held, "reviews": held}

		offlineErrs(t, p, starts, name)
		offlineErrs(t, p, others, "")
	}
}

// offlineErrs runs each command: with cause set every one must fail with ErrOffline naming it, else none may.
func offlineErrs(t *testing.T, p *Patrol, cmds map[string]string, cause string) {
	t.Helper()

	for cmd, arg := range cmds {
		_, err := p.command(t.Context(), cmd, arg)
		if got := errors.Is(err, ErrOffline) && strings.Contains(err.Error(), cause); got != (cause != "") {
			t.Errorf("cause %q, %s: %v", cause, cmd, err)
		}
	}
}

func TestLockedRefusesStart(t *testing.T) {
	t.Parallel()

	p := pauseTestPatrol(t)
	stubUnlocked(t, p, "locked")
	noErr(t, p.runChecks(t.Context(), time.Now(), true))

	if _, err := p.command(t.Context(), "start", "DEMO-1"); !errors.Is(err, ErrOffline) || !strings.Contains(err.Error(), "unlocked") {
		t.Errorf("start while locked: %v", err)
	}
}

func TestIntakePaused(t *testing.T) {
	t.Parallel()

	p := pauseTestPatrol(t)
	ctx := t.Context()

	for _, who := range []string{"steward", "foreman", "inspector"} {
		if _, err := p.runCommand(ctx, dispatch.CmdIntake, who+" on"); err != nil {
			t.Fatal(err)
		}
	}

	if got := pausedKinds(ctx, p); got != [3]bool{} {
		t.Errorf("online, intakes on: issue/part/review paused %v", got)
	}

	if _, err := p.runCommand(ctx, dispatch.CmdIntake, "inspector off"); err != nil {
		t.Fatal(err)
	}

	if got := pausedKinds(ctx, p); got != [3]bool{false, false, true} {
		t.Errorf("online, inspector off: issue/part/review paused %v", got)
	}

	if _, err := p.runCommand(ctx, dispatch.CmdIntake, "foreman off"); err != nil {
		t.Fatal(err)
	}

	if got := pausedKinds(ctx, p); got != [3]bool{false, true, true} {
		t.Errorf("online, foreman and inspector off: issue/part/review paused %v", got)
	}

	if got := p.intakeFrozen(ctx, tracker.KindPart); !got {
		t.Error("foreman off: parts are not frozen")
	}

	p.feat = featureStates(p.cfg.Features, []checks.Status{status("internet", checks.Down)}, nil, nil, nil)

	if got := pausedKinds(ctx, p); got != [3]bool{true, true, true} {
		t.Errorf("internet down: issue/part/review paused %v", got)
	}
}

// pausedKinds is intakePaused for an issue, a part and a review.
func pausedKinds(ctx context.Context, p *Patrol) [3]bool {
	return [3]bool{p.intakePaused(ctx, tracker.KindIssue), p.intakePaused(ctx, tracker.KindPart), p.intakePaused(ctx, tracker.KindReview)}
}

func pauseTestPatrol(t *testing.T) *Patrol {
	t.Helper()

	dir := t.TempDir()

	pp := &paths.Paths{Root: dir, Work: filepath.Join(dir, "_work"), Run: filepath.Join(dir, ".run"), DB: filepath.Join(dir, "patrol.db")}

	db, err := storetest.Open(t, pp)
	if err != nil {
		t.Fatal(err)
	}

	cards := card.New(&card.Config{}, pp, db)

	cfg := newTestConfig()

	ss := session.New(pp, db).WithRoles(rolestest.Must())
	p := &Patrol{manifest: testManifest(), db: db, board: dashboard.NewKeeper("", testManifest(), testSpecs()), sched: scheduler.New(t.Context()), rollouts: rollouts.NewRepository(db), cfg: cfg, paths: pp,
		kube: kubetest.Default(nil), cards: cards, tasks: tasks.New(pp, db, ss, nil, cards), previews: preview.New(pp, db, ss), boardLimit: 2 * time.Minute}
	p.release = release.New(cfg.releaseConfig(), releaseHost{p}, p.kube, pp, cards, p.tasks, nil, nil, nil, p.rollouts)
	useChecks(t, p, pauseChecks)
	useMoved(p)

	return p
}

// checkTimeout is long enough for a passing test check on a loaded machine.
const checkTimeout = "1m"

// pauseChecks are the checks of pauseTestPatrol: an unlocked check on scripts/unlocked, a work-net check that passes and a jobs check.
const pauseChecks = "{unlocked: {type: cmd, run: [scripts/unlocked], every: 1m, timeout: " + checkTimeout + "}, " +
	"work-net: {type: cmd, run: ['true'], every: 1m, timeout: " + checkTimeout + "}, failing: {type: jobs}}"

// useChecks gives p the checks of data, a checks section's rows by name.
func useChecks(t *testing.T, p *Patrol, data string) {
	t.Helper()

	c, err := config.ReadOptional(&config.YAML{Strict: true, Data: []byte("checks: " + data + "\n")}, "checks", new(checks.Config))
	if err != nil {
		t.Fatal(err)
	}

	p.SetChecks(c)
}

// stubUnlocked writes a scripts/unlocked under p's Root that prints out and exits 1 unless out is `unlocked`.
func stubUnlocked(t *testing.T, p *Patrol, out string) {
	t.Helper()

	dir := filepath.Join(p.paths.Root, "scripts")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}

	script := "#!/bin/sh\necho " + out + "\n"
	if out != "unlocked" {
		script += "exit 1\n"
	}

	if err := os.WriteFile(filepath.Join(dir, "unlocked"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
}

func itemState(t *testing.T, p *Patrol, id int64) taskitem.Item {
	t.Helper()

	items, err := p.tasks.Items(t.Context(), "DEMO-1")
	noErr(t, err)

	for i := range items {
		if items[i].ID == id {
			return items[i]
		}
	}

	t.Fatalf("no item #%d", id)

	return taskitem.Item{}
}

// The user's tick and drop close an item as by the user; they are refused while the planner runs or the chat is open, and for
// a rollout item without `confirmed`.
func TestItemTap(t *testing.T) {
	t.Parallel()

	p := pauseTestPatrol(t)
	ctx := t.Context()

	seedMerged(t, p, "DEMO-1")

	plain, err := p.tasks.AddItem(ctx, "DEMO-1", &taskitem.Item{Text: "check the logs"})
	noErr(t, err)

	dropped, err := p.tasks.AddItem(ctx, "DEMO-1", &taskitem.Item{Text: "no longer applies"})
	noErr(t, err)

	roll, err := p.tasks.AddItem(ctx, "DEMO-1", &taskitem.Item{Kind: taskitem.KindRollout, Env: "prod", Service: "pictures", Text: "logs"})
	noErr(t, err)

	tap := func(cmd string, id int64, words ...string) error {
		return p.closeItem(ctx, cmd, strings.Join(append([]string{"DEMO-1", strconv.FormatInt(id, 10)}, words...), " "))
	}

	planner := &session.Session{Name: "DEMO-1", Kind: session.KindPlanner, Task: "DEMO-1", State: session.StateRunning, StartedAt: 1}
	noErr(t, p.sessions.Put(ctx, planner))

	if err = tap("task-item-done", plain); !errors.Is(err, tasks.ErrPlannerRuns) || itemState(t, p, plain).State != taskitem.StateOpen {
		t.Fatalf("tap while planner runs: %v", err)
	}

	noErr(t, p.sessions.Ended(ctx, "DEMO-1"))

	chat := &session.Session{Name: session.TaskChatName("DEMO-1"), Kind: session.KindChat, Task: "DEMO-1", State: session.StateRunning,
		StartedAt: 1}
	noErr(t, p.sessions.Put(ctx, chat))

	if err = tap("task-item-done", plain); !errors.Is(err, tasks.ErrChatOpen) || itemState(t, p, plain).State != taskitem.StateOpen {
		t.Fatalf("tap while the chat is open: %v", err)
	}

	noErr(t, p.sessions.Ended(ctx, chat.Name))
	noErr(t, tap("task-item-done", plain))
	noErr(t, tap(dispatch.CmdItemDrop, dropped))

	if got := itemState(t, p, plain); got.State != taskitem.StateDone || got.ClosedBy != taskitem.ByUser {
		t.Errorf("ticked item %+v", got)
	}

	if got := itemState(t, p, dropped); got.State != taskitem.StateDropped || got.ClosedBy != taskitem.ByUser {
		t.Errorf("dropped item %+v", got)
	}

	if err = tap("task-item-done", roll); !errors.Is(err, errNotConfirmed) || itemState(t, p, roll).State != taskitem.StateOpen {
		t.Fatalf("a rollout item closed without confirmed: %v", err)
	}

	noErr(t, tap("task-item-done", roll, "confirmed"))

	if got := itemState(t, p, roll); got.State != taskitem.StateDone || got.ClosedBy != taskitem.ByUser {
		t.Errorf("confirmed rollout item %+v", got)
	}

	if err = tap("task-item-done", plain); !errors.Is(err, taskitem.ErrNotOpen) {
		t.Errorf("a closed item closed again: %v", err)
	}

	text, _ := os.ReadFile(p.cards.File("DEMO-1"))
	if !strings.Contains(string(text), "- [x] check the logs (#1)\n- [x] rollout: prod pictures — logs (#3)\n") {
		t.Errorf("card\n%s", text)
	}
}

// downBy is the check keeping the feature from running its jobs, "" while it is live.
func downBy(p *Patrol, feature string) string {
	if p.live(feature) {
		return ""
	}

	p.pauseMu.Lock()
	defer p.pauseMu.Unlock()

	return p.feat[feature].Holder
}

// stateIs tells that tasks is down by holder with issues live.
func stateIs(p *Patrol, holder string) bool {
	return downBy(p, "tasks") == holder && p.live("issues")
}

func TestPausedJob(t *testing.T) {
	t.Parallel()

	var ran int

	s := &scheduledJob{name: dispatch.JobMRFlows, run: func(context.Context) error {
		ran++

		return nil
	}}
	p := downPatrol(t)
	p.jobs = map[string]*scheduledJob{dispatch.JobMRFlows: s}

	job := p.job(s)
	_ = job(t.Context())

	if ran != 0 {
		t.Fatalf("paused job ran %d times", ran)
	}

	s.force.Store(true)

	_ = job(t.Context())
	_ = job(t.Context())

	if ran != 1 {
		t.Errorf("forced job ran %d times, want 1", ran)
	}

	s.run = func(context.Context) error {
		ran++

		s.force.Store(true)

		return nil
	}
	s.force.Store(true)

	_ = job(t.Context())
	_ = job(t.Context())

	if ran != 2 {
		t.Errorf("a force set during a run must not outlive it; ran %d times, want 2", ran)
	}
}

func TestStopRunsOnlyDuringStopJobs(t *testing.T) {
	t.Parallel()

	p := &Patrol{manifest: testManifest(), cfg: &Config{Tuning: *DefaultTuning(), Jobs: map[string]JobConfig{}}, board: dashboard.NewKeeper("", testManifest(), testSpecs()), sched: scheduler.New(t.Context()),
		jobs: map[string]*scheduledJob{}}
	ran := map[string]bool{}

	useOuter(p)

	for _, id := range scheduledIDs() {
		p.cfg.Jobs[id] = JobConfig{Every: time.Hour, Timeout: time.Second}
		p.jobs[id] = &scheduledJob{name: id, run: func(context.Context) error {
			ran[id] = true

			return nil
		}}
	}

	p.stopping.Store(true)

	for _, id := range scheduledIDs() {
		_ = p.job(p.jobs[id])(t.Context())
	}

	for _, id := range scheduledIDs() {
		spec, _ := specOf(id)

		if ran[id] != spec.DuringStop {
			t.Errorf("%s ran %v during a stop, want %v", id, ran[id], spec.DuringStop)
		}
	}

	for _, id := range []string{dispatch.JobSessionUpkeep, dispatch.JobWorkspacesDock, dispatch.JobAreas} {
		if !ran[id] {
			t.Errorf("%s did not run during a stop", id)
		}
	}
}

// addOuterRuns puts the runs of the jobs of the modules p uses into runs.
func addOuterRuns(p *Patrol, runs map[string]func(context.Context) error) {
	for i := range p.outer {
		for k := range p.outer[i].Jobs {
			if j := &p.outer[i].Jobs[k]; j.Run != nil {
				runs[j.ID] = j.Run
			}
		}
	}
}

func TestEveryJobHasARunAndTuning(t *testing.T) {
	t.Parallel()

	p := &Patrol{manifest: testManifest(), cfg: &Config{Tuning: *DefaultTuning()}}
	runs := map[string]func(context.Context) error{}
	tuned := DefaultJobs(testManifest(), featurelist.Declarations()...)

	useOuter(p)
	addOuterRuns(p, runs)

	for _, spec := range scheduledSpecs() {
		if runs[spec.ID] == nil {
			t.Errorf("job %s has no run function", spec.ID)
		}

		if j := tuned[spec.ID]; j.Every <= 0 || j.Timeout <= 0 {
			t.Errorf("job %s declares no every and timeout: %+v", spec.ID, j)
		}
	}

	for _, spec := range testSpecs() {
		if j := tuned[spec.ID]; !spec.Scheduled() && (j.Every != 0 || j.Timeout != 0) {
			t.Errorf("loop %s declares a pace: %+v", spec.ID, j)
		}
	}

	for id := range runs {
		if _, ok := specOf(id); !ok {
			t.Errorf("run function %s belongs to no job of the table", id)
		}
	}

	for id := range tuned {
		if _, ok := specOf(id); !ok {
			t.Errorf("the config paces %s, which is no job of the table", id)
		}
	}
}

func TestLockedKeepsIssueIntake(t *testing.T) {
	t.Parallel()

	p := pauseTestPatrol(t)
	ctx := t.Context()
	kinds := []tracker.Kind{tracker.KindIssue, tracker.KindPart, tracker.KindReview}

	for _, who := range []string{"steward", "foreman", "inspector"} {
		if _, err := p.runCommand(ctx, dispatch.CmdIntake, who+" on"); err != nil {
			t.Fatal(err)
		}
	}

	stubUnlocked(t, p, "locked")
	noErr(t, p.runChecks(ctx, time.Now(), true))

	for _, kind := range kinds {
		if got := p.intakePaused(ctx, kind); got != (kind != tracker.KindIssue) {
			t.Errorf("locked alone: %s intake paused %v", kind, got)
		}
	}

	stubUnlocked(t, p, "unlocked")
	noErr(t, p.runChecks(ctx, time.Now(), true))

	for range 3 {
		p.noteNetwork(ctx, errNoAnswer)
	}

	for _, kind := range kinds {
		if got := p.intakePaused(ctx, kind); got != (kind != tracker.KindIssue) {
			t.Errorf("network jobs unanswered: %s intake paused %v", kind, got)
		}
	}
}

func TestPublishTasksShowsLiveHQ(t *testing.T) {
	t.Parallel()

	p := pauseTestPatrol(t)
	ctx := t.Context()

	seedMerged(t, p, "DEMO-7")

	planner := session.Session{Name: "DEMO-7", Kind: session.KindPlanner, Task: "DEMO-7", State: session.StateRunning, PID: fakeClaude(t, p.paths.Root), StartedAt: 1}
	noErr(t, p.sessions.Put(ctx, &planner))

	list, err := p.publishTasks(ctx)
	noErr(t, err)

	if len(list) != 1 || !list[0].Planner {
		t.Fatalf("listed %+v, want DEMO-7 with planner", list)
	}

	p.board.View(func(n *dashboard.Board) {
		if len(n.Tasks) != 1 || !n.Tasks[0].Planner {
			t.Errorf("board tasks %+v, want DEMO-7 with planner", n.Tasks)
		}
	})
}

func TestRefreshForces(t *testing.T) {
	t.Parallel()

	p := &Patrol{manifest: testManifest(), sched: scheduler.New(t.Context()), cfg: &Config{Tuning: *DefaultTuning()}, jobs: map[string]*scheduledJob{dispatch.JobMRFlows: {name: dispatch.JobMRFlows},
		dispatch.JobJiraTasks: {name: dispatch.JobJiraTasks}}}
	useWork(p)

	if err := p.refresh(t.Context(), []string{dispatch.JobMRFlows}); err != nil {
		t.Fatal(err)
	}

	if !p.jobs[dispatch.JobMRFlows].force.Load() || p.jobs[dispatch.JobJiraTasks].force.Load() {
		t.Error("refresh must force only the named job")
	}

	all := newJobsPatrol(t)

	if err := all.refresh(t.Context(), nil); err != nil {
		t.Fatal(err)
	}

	for _, id := range scheduledIDs() {
		if spec, _ := specOf(id); all.jobs[id].force.Load() != spec.Refresh {
			t.Errorf("a bare refresh forced %s: %v, want %v", id, all.jobs[id].force.Load(), spec.Refresh)
		}
	}

	for _, id := range []string{dispatch.JobSessionUpkeep, dispatch.JobWorkspacesDock, dispatch.JobMRFlows} {
		if !all.jobs[id].force.Load() {
			t.Errorf("a bare refresh must include %s", id)
		}
	}
}

func newJobsPatrol(t *testing.T) *Patrol {
	t.Helper()

	p := &Patrol{manifest: testManifest(), sched: scheduler.New(t.Context()), cfg: &Config{Tuning: *DefaultTuning()}, jobs: map[string]*scheduledJob{}}
	for _, id := range scheduledIDs() {
		p.jobs[id] = &scheduledJob{name: id}
	}

	useOuter(p)

	return p
}

func TestRefreshUnknownName(t *testing.T) {
	t.Parallel()

	p := newJobsPatrol(t)
	if err := p.refresh(t.Context(), []string{"nothing"}); err == nil || !strings.Contains(err.Error(), `no job "nothing"`) {
		t.Errorf("an unknown name: %v", err)
	}
}

func TestRefreshRefusesLoop(t *testing.T) {
	t.Parallel()

	p := newJobsPatrol(t)
	if err := p.refresh(t.Context(), []string{"events"}); err == nil || !strings.Contains(err.Error(), `no job "events"`) {
		t.Errorf("a loop: %v", err)
	}
}

func TestRefreshHyphenAndAgentJob(t *testing.T) {
	t.Parallel()

	p, ctx := areaPatrol(t), t.Context()
	p.sched = scheduler.New(t.Context())
	p.jobs = map[string]*scheduledJob{"team-prune": {name: "team-prune"}}

	agentJobScript(t, p, "check-app", "exit 0")

	started := time.Now().Add(-10 * time.Minute).Unix()

	_, err := p.db.ExecContext(ctx, `INSERT INTO job_run (job, owner, feature, started, ended, status) VALUES ('store/check-app', 'keeper',
		'patrol', ?, ?, 'done')`, started, started+1)
	noErr(t, err)

	noErr(t, p.refresh(ctx, []string{"team-prune", "store/check-app"}))

	if !p.jobs["team-prune"].force.Load() {
		t.Error("refresh did not force the hyphenated job")
	}

	testkit.Eventually(t, "the agent script to start despite its interval", func() bool { return agentRuns(t, p, "store/check-app") == 2 })
	p.loops.Wait()

	if err := p.refresh(ctx, []string{"nope"}); err == nil || !strings.Contains(err.Error(), `no job "nope"`) {
		t.Errorf("an unknown name: %v", err)
	}
}

func TestRunAgentJobNowSkipsOpenRun(t *testing.T) {
	t.Parallel()

	p, ctx := areaPatrol(t), t.Context()
	agentJobScript(t, p, "check-app", "exit 0")

	_, err := p.db.ExecContext(ctx, `INSERT INTO job_run (job, owner, feature, started, status) VALUES ('store/check-app', 'keeper',
		'patrol', ?, 'running')`, time.Now().Unix())
	noErr(t, err)

	noErr(t, p.runAgentJobNow(ctx, "keeper", &p.cfg.Areas[0].Jobs[0]))

	if n := agentRuns(t, p, "store/check-app"); n != 1 {
		t.Errorf("%d runs, want only the open one", n)
	}
}

func TestSendRefusesSessionControl(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv(session.Env, "chat-1")

	for _, cmd := range []string{"stop", "stop force", "quit", "reload"} {
		if err := Send(cmd); err == nil || !strings.Contains(err.Error(), "does not") {
			t.Errorf("Send(%s) = %v, want refusal", cmd, err)
		}
	}
}

func movePatrol(t *testing.T) *Patrol {
	t.Helper()

	dir := t.TempDir()
	pp := &paths.Paths{Root: dir, Work: filepath.Join(dir, "_work"), Run: filepath.Join(dir, ".run"), DB: filepath.Join(dir, "patrol.db")}

	db, err := storetest.Open(t, pp)
	if err != nil {
		t.Fatal(err)
	}

	sessions := session.New(pp, db).WithRoles(rolestest.Must())

	p := &Patrol{manifest: testManifest(), cfg: &Config{Tuning: *DefaultTuning()}, db: db, sessions: sessions, previews: preview.New(pp, db, sessions), web: &web.Server{}}
	useTeam(p)
	useWork(p)

	return p
}

func TestIntakeCommand(t *testing.T) {
	t.Parallel()

	p := movePatrol(t)
	ctx := t.Context()

	for _, c := range []struct {
		arg  string
		want bool
	}{{"steward on", true}, {"steward off", false}, {"foreman on", true}} {
		if _, err := p.runCommand(ctx, dispatch.CmdIntake, c.arg); err != nil {
			t.Fatal(err)
		}

		who, _, _ := strings.Cut(c.arg, " ")
		if got := p.intake().On(ctx, who); got != c.want {
			t.Fatalf("%s: on %t", c.arg, got)
		}
	}

	for _, arg := range []string{"steward pause", "lead on", "steward"} {
		if _, err := p.runCommand(ctx, dispatch.CmdIntake, arg); err == nil {
			t.Fatalf("%q: want a refusal", arg)
		}
	}
}

func TestAreaAskCommand(t *testing.T) {
	t.Parallel()

	p, ctx := areaPatrol(t), t.Context()

	for _, bad := range []string{"x", "1", "1 maybe", "x done", "9 done"} {
		if _, err := p.command(ctx, dispatch.CmdAreaAsk, bad); err == nil {
			t.Errorf("answered %q", bad)
		}
	}

	options := []area.AskOption{{Key: "keep", Label: "Keep it"}, {Key: "drop", Label: "Drop it"}}

	for _, c := range []struct {
		arg, state, answer string
		ask                area.Ask
		bad                []string
	}{
		{" done", area.AskDone, "", area.Ask{}, nil}, {" refused", area.AskRefused, "", area.Ask{}, nil},
		{" reply -- not now", area.AskAnswered, "not now", area.Ask{}, []string{" option keep"}},
		{" option drop -- next week", area.AskAnswered, "Drop it: next week", area.Ask{Options: options, Pick: "keep"},
			[]string{" option", " option gone", " done", " done keep"}},
	} {
		c.ask.Text = "ask" + c.arg
		id, err := p.areaRuns().AddAsk(ctx, "keeper", 0, &c.ask)
		noErr(t, err)

		for _, bad := range c.bad {
			if _, err = p.command(ctx, dispatch.CmdAreaAsk, strconv.FormatInt(id, 10)+bad); err == nil {
				t.Errorf("answered %q", bad)
			}
		}

		if _, err = p.command(ctx, dispatch.CmdAreaAsk, strconv.FormatInt(id, 10)+c.arg); err != nil {
			t.Fatalf("%s: %v", c.arg, err)
		}

		stored, err := p.areaRuns().AskByID(ctx, id)
		noErr(t, err)

		if stored.State != c.state || stored.Answer != c.answer {
			t.Errorf("%s: state %q, answer %q", c.arg, stored.State, stored.Answer)
		}
	}

	if q := queuedMessages(t, p); len(q) != 4 {
		t.Errorf("queued %+v, want one outcome per answered ask", q)
	}

	if open := openAsks(t, p); len(open) != 0 {
		t.Errorf("open %+v", open)
	}
}

// wantWorkingWithUserComment checks the issue is working, not waiting, and holds the user's one comment body.
func wantWorkingWithUserComment(t *testing.T, p *Patrol, id int64, body string) {
	t.Helper()

	i, err := p.tracker.Get(t.Context(), id)
	if err != nil || i.State != tracker.StateWorking || i.Waiting.Reason != "" {
		t.Errorf("issue %s waiting %+v, %v, want working", i.State, i.Waiting, err)
	}

	cs, err := p.tracker.Comments(t.Context(), id)
	if err != nil || len(cs) != 1 || cs[0].Author != tracker.AuthorUser || cs[0].Body != body {
		t.Errorf("comments %+v, %v, want one user comment %q", cs, err, body)
	}
}

func TestAnswerAskRoutesItemAsk(t *testing.T) {
	t.Parallel()

	p, ctx := areaPatrol(t), t.Context()
	p.runner = issueflow.Build(p.paths, p.tracker, p.sessions, &issueflow.Config{})

	id, err := p.tracker.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "needs a migration"})
	noErr(t, err)

	for _, to := range []tracker.State{tracker.StateGroomed, tracker.StateWorking} {
		noErr(t, p.tracker.SetState(ctx, id, tracker.RolePatrol, to, tracker.Waiting{}))
	}

	ask, err := p.areaRuns().AddItemAsk(ctx, id, 0, &tracker.StepAsk{Text: "apply it", Bind: "before:code"})
	noErr(t, err)
	noErr(t, p.areaRuns().ArmBound(ctx, id, "before:code"))

	if _, err = p.command(ctx, dispatch.CmdAreaAsk, strconv.FormatInt(ask, 10)+" refused -- not now"); err != nil {
		t.Fatal(err)
	}

	wantWorkingWithUserComment(t, p, id, "not now")

	q, err := p.areaRuns().Messages(ctx, tracker.RoleSteward, 10, false)
	if err != nil || len(q) != 1 || !strings.Contains(q[0].Body, "#"+strconv.FormatInt(id, 10)) {
		t.Errorf("messages %+v, %v, want one message naming the issue", q, err)
	}
}

func TestAnswerAskApprovalWords(t *testing.T) {
	t.Parallel()

	p, ctx := areaPatrol(t), t.Context()
	p.runner = issueflow.Build(p.paths, p.tracker, p.sessions, &issueflow.Config{})
	// A wontfix close drops the issue's refs in the root.
	_, gerr := proc.Git(ctx, p.paths.Root, "init", "-q")
	noErr(t, gerr)

	asked := func(title string, approval bool) (id, ask int64) {
		id, err := p.tracker.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser,
			Title: title, Approvals: []tracker.Approval{{Bind: "before:code", By: tracker.ApproveUser}}})
		noErr(t, err)

		for _, to := range []tracker.State{tracker.StateGroomed, tracker.StateWorking} {
			noErr(t, p.tracker.SetState(ctx, id, tracker.RolePatrol, to, tracker.Waiting{}))
		}

		ask, err = p.areaRuns().AddItemAsk(ctx, id, 0, &tracker.StepAsk{Text: title, Bind: "before:code"})
		noErr(t, err)
		noErr(t, p.areaRuns().ArmBound(ctx, id, "before:code"))

		if approval {
			noErr(t, p.tracker.OpenApproval(ctx, id, "before:code", 1, tracker.StepPlan, ask, ""))
		}

		return id, ask
	}

	_, plain := asked("plain", false)

	settles := func(id, ask int64, word, text, want string) {
		noErr(t, p.AnswerAskWord(ctx, ask, word, text))

		i, err := p.tracker.Get(ctx, id)
		noErr(t, err)

		if a := i.Approving("before:code"); a.Open || a.Answer != want {
			t.Errorf("approval after %s: %+v", word, a)
		}
	}

	for word, text := range map[string]string{"approve": "", "rework": "split it", "wontfix": "no need"} {
		if err := p.AnswerAskWord(ctx, plain, word, text); !errors.Is(err, area.ErrAreas) {
			t.Errorf("%s on a plain ask: %v", word, err)
		}

		id, ask := asked(word, true)

		wrong := "why"
		if text != "" {
			wrong = " "
		}

		if err := p.AnswerAskWord(ctx, ask, word, wrong); !errors.Is(err, area.ErrAreas) {
			t.Errorf("%s with text %q: %v", word, wrong, err)
		}

		settles(id, ask, word, text, word)
	}

	for _, c := range []struct{ word, text, want string }{
		{area.VerdictDone, "", issueflow.Approve},
		{area.VerdictReply, "split it", issueflow.Rework},
		{area.VerdictRefused, "no need", issueflow.Wontfix},
	} {
		id, ask := asked(c.word, true)
		settles(id, ask, c.word, c.text, c.want)
	}
}

func TestRunItemCommands(t *testing.T) {
	t.Parallel()

	p, ctx := areaPatrol(t), t.Context()
	p.runner = issueflow.Build(p.paths, p.tracker, p.sessions, &issueflow.Config{Gates: gatesStub{frozen: p.intakeFrozen}})

	id, err := p.tracker.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "frozen"})
	noErr(t, err)

	if err = p.runItem(ctx, "item-start", "x"); err == nil || !strings.Contains(err.Error(), "bad argument") {
		t.Errorf("a bad id: %v", err)
	}

	for cmd, want := range map[string]tracker.Run{"item-start": tracker.RunStart, "item-stop": tracker.RunStop, "item-auto": tracker.RunAuto} {
		noErr(t, p.runItem(ctx, cmd, strconv.FormatInt(id, 10)))

		if i, gerr := p.tracker.Get(ctx, id); gerr != nil || i.Run != want {
			t.Errorf("%s: run %q (%v), want %q", cmd, i.Run, gerr, want)
		}
	}

	t.Run("a task key", runItemOfTask)
}

// A stopped review reads no author replies, so p.reviews is never asked.
func TestForwardReplySkipsStoppedReview(t *testing.T) {
	t.Parallel()

	p := areaPatrol(t)

	if err := p.forwardReply(t.Context(), &tracker.Item{ID: 1, Kind: tracker.KindReview, MR: "mr", Run: tracker.RunStop}); err != nil {
		t.Errorf("a stopped review: %v", err)
	}
}

func runItemOfTask(t *testing.T) {
	t.Parallel()

	p, ctx := stopPatrol(t), t.Context()

	putSession(t, p, &session.Session{Name: "AB-1", Kind: session.KindPlanner, Task: "AB-1"})

	noErr(t, p.runItem(ctx, "item-stop", "AB-1"))

	if run, err := p.tasks.Run(ctx, "AB-1"); err != nil || run != tracker.RunStop || stateOfSession(t, p, "AB-1") != session.StateEnded {
		t.Errorf("after item-stop: run %q (%v), planner %s, want stop and an ended planner", run, err, stateOfSession(t, p, "AB-1"))
	}

	for cmd, want := range map[string]tracker.Run{"item-start": tracker.RunStart, "item-auto": tracker.RunAuto} {
		noErr(t, p.runItem(ctx, cmd, "AB-1"))

		if run, err := p.tasks.Run(ctx, "AB-1"); err != nil || run != want {
			t.Errorf("%s: run %q (%v), want %q", cmd, run, err, want)
		}
	}
}

func TestAreaClear(t *testing.T) {
	t.Parallel()

	p, ctx := areaPatrol(t), t.Context()

	run, err := p.areaRuns().Start(ctx, "keeper", area.KindDeep, "", nil)
	if err != nil {
		t.Fatal(err)
	}

	run.Result = area.ResClean
	if err = p.areaRuns().End(ctx, &run); err != nil {
		t.Fatal(err)
	}

	if _, err = p.command(ctx, dispatch.CmdAreaClear, "keeper"); err != nil {
		t.Fatal(err)
	}

	if c, cerr := p.areaRuns().ClearedOf(ctx, "keeper"); cerr != nil || c.Run != run.ID {
		t.Errorf("cleared %+v, want run %d: %v", c, run.ID, cerr)
	}

	if _, err = p.command(ctx, dispatch.CmdAreaClear, "nobody"); !errors.Is(err, area.ErrAreas) {
		t.Errorf("cleared an unknown area: %v", err)
	}

	if c, _ := p.areaRuns().ClearedOf(ctx, "nobody"); c.Run != 0 {
		t.Errorf("an unknown area holds a cutoff: %+v", c)
	}
}

func TestAreaDeep(t *testing.T) {
	t.Parallel()

	p, ctx := agentRoot(t), t.Context()
	p.cfg.Areas = append(p.cfg.Areas, area.Area{Agent: "architect", Title: "Plans", Scope: area.ScopePatrol})
	endedDeep(t, p, "keeper")

	_, err := p.command(ctx, dispatch.CmdAreaDeep, "keeper")
	noErr(t, err)

	_, err = p.command(ctx, dispatch.CmdAreaDeep, "keeper")
	if err == nil || !strings.Contains(err.Error(), "already queued") {
		t.Errorf("a second ask: %v", err)
	}

	if page, herr := p.scripts().History(ctx, "store/deep", 0, 10); herr != nil || page.Total != 1 || page.Runs[0].Output != arearun.DeepQueued {
		t.Errorf("store/deep runs %+v %v, want one queued", page, herr)
	}

	for _, agent := range []string{"nobody", "architect"} {
		if _, err = p.command(ctx, dispatch.CmdAreaDeep, agent); !errors.Is(err, area.ErrAreas) {
			t.Errorf("asked deep of %s: %v", agent, err)
		}
	}

	var rows int

	noErr(t, p.db.QueryRowContext(ctx, `SELECT count(*) FROM delivery WHERE kind = 'deep' AND transport = 'queued'`).Scan(&rows))

	if rows != 1 {
		t.Errorf("%d queued rows, want only keeper's", rows)
	}
}

// stopPatrol is a Patrol with a runner over its tracker, the card AB-1 and its task row, and a repo grp/svc under REPOS.
func stopPatrol(t *testing.T) *Patrol {
	t.Helper()

	dir := t.TempDir()
	pp := &paths.Paths{Root: dir, Work: filepath.Join(dir, "_work"), Run: filepath.Join(dir, ".run"), Repos: filepath.Join(dir, "repos"), DB: filepath.Join(dir, "patrol.db")}

	db, err := storetest.Open(t, pp)
	if err != nil {
		t.Fatal(err)
	}

	cards := card.New(&card.Config{}, pp, db)
	sessions := session.New(pp, db).WithRoles(rolestest.Must())
	tr := tracker.New(db)

	p := &Patrol{manifest: testManifest(), db: db, board: dashboard.NewKeeper("", testManifest(), jobSpecs()), sched: scheduler.New(t.Context()), cfg: NewConfig(testManifest()), paths: pp, cards: cards,
		sessions: sessions, tracker: tr, tasks: tasks.New(pp, db, sessions, nil, cards), rollouts: rollouts.NewRepository(db)}
	p.runner = issueflow.Build(pp, tr, sessions, &issueflow.Config{Gates: gatesStub{taskRun: p.taskRun, setTaskRun: p.setTaskRun}})
	useSessions(p)
	useWork(p)
	useLoop(p, "")

	repo := filepath.Join(pp.Repos, "grp", "svc")
	for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false",
		"commit", "-q", "--allow-empty", "-m", "base"}, {"worktree", "add", "-q", "-b", "AB-1-api", ".claude/worktrees/AB-1-api"}} {
		if err = os.MkdirAll(repo, 0o755); err != nil {
			t.Fatal(err)
		}

		if out, gerr := exec.CommandContext(t.Context(), "git", append([]string{"-C", repo}, args...)...).CombinedOutput(); gerr != nil {
			t.Fatalf("git %v: %v\n%s", args, gerr, out)
		}
	}

	row := card.Row{Repo: "grp/svc", Branch: "AB-1-api"}
	if err = cards.Create(t.Context(), &card.Card{Key: "AB-1", Title: "t", Worktrees: []card.Row{row}}, ""); err != nil {
		t.Fatal(err)
	}

	return p
}

// stopPart files the part of AB-1 in work with an open step of role, and its session row.
func stopPart(t *testing.T, p *Patrol) (id int64, name string) {
	t.Helper()

	ctx := t.Context()

	part, err := p.tracker.PartOf(ctx, "AB-1", "grp/svc", "AB-1-api")
	if err != nil {
		t.Fatal(err)
	}

	id = part.ID

	if err = p.tracker.SetState(ctx, id, tracker.RolePatrol, tracker.StateWorking, tracker.Waiting{}); err != nil {
		t.Fatal(err)
	}

	st, err := p.tracker.StartStep(ctx, id, tracker.StepCode, tracker.RoleCoder, tracker.Tier{})
	if err != nil {
		t.Fatal(err)
	}

	name = tracker.StepSession(id, tracker.RoleCoder, st.ID)
	putSession(t, p, &session.Session{Name: name, Kind: session.KindStep, Task: "AB-1"})

	return id, name
}

func putSession(t *testing.T, p *Patrol, s *session.Session) {
	t.Helper()

	s.State = session.StateRunning
	if err := p.sessions.Put(t.Context(), s); err != nil {
		t.Fatal(err)
	}
}

func TestWorkspaceRouteOfTaskChat(t *testing.T) {
	t.Parallel()

	p := stopPatrol(t)

	putSession(t, p, &session.Session{Name: "chat-ab", Kind: session.KindChat, Workspace: "C"})
	putSession(t, p, &session.Session{Name: "chat-AB-1", Kind: session.KindChat, Task: "AB-1", Workspace: "R"})

	for ws, want := range map[string]string{"C": "chats", "R": "task/AB-1"} {
		if got := p.workspaceRoute(t.Context(), ws); got != want {
			t.Errorf("workspaceRoute(%q) = %q, want %q", ws, got, want)
		}
	}
}

func stateOfSession(t *testing.T, p *Patrol, name string) session.State {
	t.Helper()

	s, err := p.sessions.Get(t.Context(), name)
	if err != nil || s == nil {
		t.Fatalf("session %s: %v %v", name, s, err)
	}

	return s.State
}

func TestSessionStopOfSteps(t *testing.T) {
	t.Parallel()

	p, ctx := stopPatrol(t), t.Context()
	id, step := stopPart(t, p)

	if _, err := p.command(ctx, sessionsfeature.CmdStop, step); err != nil {
		t.Fatalf("a step session: %v", err)
	}

	i, err := p.tracker.Get(ctx, id)
	run, rerr := p.tasks.Run(ctx, i.Task)

	if err != nil || rerr != nil || run != tracker.RunStop || stateOfSession(t, p, step) != session.StateEnded {
		t.Errorf("after stopping its step session the part is %s (%v), its task's run %q (%v), session %s", i.State, err, run, rerr,
			stateOfSession(t, p, step))
	}

	orphan := tracker.StepSession(id, tracker.RoleCoder, 99)
	putSession(t, p, &session.Session{Name: orphan, Kind: session.KindStep})

	if _, err = p.command(ctx, sessionsfeature.CmdStop, orphan); err != nil || stateOfSession(t, p, orphan) != session.StateEnded {
		t.Errorf("an orphan step session: %v, %s", err, stateOfSession(t, p, orphan))
	}
}

func TestSessionStopOfOthers(t *testing.T) {
	t.Parallel()

	p, ctx := stopPatrol(t), t.Context()

	for _, name := range []string{"ask:sage:3", "area:steward:7"} {
		putSession(t, p, &session.Session{Name: name, Kind: session.KindStep})

		if _, err := p.command(ctx, sessionsfeature.CmdStop, name); err != nil || stateOfSession(t, p, name) != session.StateEnded {
			t.Errorf("%s: %v, %s", name, err, stateOfSession(t, p, name))
		}
	}

	rollout := "rollout:svc:prod:v1"
	putSession(t, p, &session.Session{Name: rollout, Kind: session.KindRollout})

	if _, err := p.command(ctx, sessionsfeature.CmdStop, rollout); err == nil || !strings.Contains(err.Error(), "rollout") || stateOfSession(t, p, rollout) != session.StateRunning {
		t.Errorf("a rollout session: %v, %s", err, stateOfSession(t, p, rollout))
	}

	if _, err := p.command(ctx, sessionsfeature.CmdStop, "gone"); err == nil {
		t.Error("a session that does not exist was accepted")
	}
}

func TestSessionStopOfAnHQ(t *testing.T) {
	t.Parallel()

	p, ctx := stopPatrol(t), t.Context()

	for _, c := range []struct{ name, workspace string }{{"a tabbed planner", "workspace:1"}, {"an on-call planner", ""}} {
		putSession(t, p, &session.Session{Name: "AB-1", Kind: session.KindPlanner, Task: "AB-1", Workspace: c.workspace})

		if _, err := p.command(ctx, sessionsfeature.CmdStop, "AB-1"); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}

		if stopped, err := p.tasks.Stopped(ctx, "AB-1"); err != nil || !stopped || stateOfSession(t, p, "AB-1") != session.StateEnded {
			t.Errorf("%s: task stopped %t (%v), session %s", c.name, stopped, err, stateOfSession(t, p, "AB-1"))
		}

		wantCallState(t, p, c.name+" stopped", "")

		if err := p.tasks.SetRun(ctx, "AB-1", tracker.RunAuto, userName); err != nil {
			t.Fatal(err)
		}

		wantCallState(t, p, c.name+" started by the user", tasks.CallReady)
	}
}

// The page's close of a task's research chat unlocks the task and journals the close; the task stays unstopped.
func TestSessionStopOfTaskChat(t *testing.T) {
	t.Parallel()

	p, ctx := stopPatrol(t), t.Context()

	putSession(t, p, &session.Session{Name: "chat-AB-1", Kind: session.KindChat, Task: "AB-1"})
	wantCallState(t, p, "chat open", tasks.CallLocked)

	if _, err := p.command(ctx, sessionsfeature.CmdStop, "chat-AB-1"); err != nil {
		t.Fatal(err)
	}

	if stateOfSession(t, p, "chat-AB-1") != session.StateEnded {
		t.Error("the chat still runs")
	}

	wantCallState(t, p, "chat closed", "")

	if stopped, err := p.tasks.Stopped(ctx, "AB-1"); err != nil || stopped {
		t.Errorf("closing the chat stopped the task: %t, %v", stopped, err)
	}

	events, err := p.tasks.Journal(ctx, "AB-1", 10)
	if err != nil || len(events) == 0 || events[len(events)-1].Text != "research chat closed from the page: closed without a result" {
		t.Errorf("journal %+v, %v", events, err)
	}
}

// stopChatNamed is the page's Close of the chat row name.
func stopChatNamed(t *testing.T, p *Patrol, name string) error {
	t.Helper()

	s, err := p.sessions.Get(t.Context(), name)
	if err != nil || s == nil {
		t.Fatalf("session %s: %v %v", name, s, err)
	}

	return p.stopChat(t.Context(), s)
}

func lastJournalText(t *testing.T, p *Patrol) string {
	t.Helper()

	events, err := p.tasks.Journal(t.Context(), "AB-1", 10)
	if err != nil || len(events) == 0 {
		t.Fatalf("journal %+v, %v", events, err)
	}

	return events[len(events)-1].Text
}

func TestStopSessionChatFallsBackToStop(t *testing.T) {
	t.Parallel()

	p := stopPatrol(t)
	waited := time.Duration(0)
	p.askClose = func(_ context.Context, _ string, wait time.Duration) (bool, error) {
		waited = wait

		return false, nil
	}

	putSession(t, p, &session.Session{Name: "chat-AB-1", Kind: session.KindChat, Task: "AB-1", ClaudeID: "cid"})

	if err := stopChatNamed(t, p, "chat-AB-1"); err != nil {
		t.Fatal(err)
	}

	if waited != DefaultTuning().ShutdownWait {
		t.Errorf("asked to wait %s, want %s", waited, DefaultTuning().ShutdownWait)
	}

	if stateOfSession(t, p, "chat-AB-1") != session.StateEnded {
		t.Error("the chat still runs")
	}

	if s, err := p.sessions.Get(t.Context(), "chat-AB-1"); err != nil || s.HandIn != session.HandInSkip {
		t.Errorf("hand_in after the page's Close: %+v, %v", s, err)
	}

	if got := lastJournalText(t, p); got != "research chat closed from the page: closed without a result" {
		t.Errorf("journal %q", got)
	}
}

func TestStopSessionChatClosedItself(t *testing.T) {
	t.Parallel()

	p, ctx := stopPatrol(t), t.Context()
	p.askClose = func(context.Context, string, time.Duration) (bool, error) { return true, nil }

	putSession(t, p, &session.Session{Name: "chat-AB-1", Kind: session.KindChat, Task: "AB-1"})

	if err := stopChatNamed(t, p, "chat-AB-1"); err != nil {
		t.Fatal(err)
	}

	if stateOfSession(t, p, "chat-AB-1") != session.StateRunning {
		t.Error("the chat was stopped")
	}

	events, err := p.tasks.Journal(ctx, "AB-1", 10)
	if err != nil {
		t.Fatal(err)
	}

	for _, e := range events {
		if strings.Contains(e.Text, "closed from the page") {
			t.Errorf("extra journal line %q", e.Text)
		}
	}
}

func wantCallState(t *testing.T, p *Patrol, what, want string) {
	t.Helper()

	if got, err := p.tasks.CallState(t.Context(), "AB-1"); err != nil || got != want {
		t.Errorf("%s: call state %q (%v), want %q", what, got, err, want)
	}
}

func TestPartCommands(t *testing.T) {
	t.Parallel()

	p, ctx := stopPatrol(t), t.Context()
	id, step := stopPart(t, p)

	for _, c := range []struct{ cmd, arg string }{{dispatch.CmdPartStop, "x"}, {dispatch.CmdPartClose, "x"}, {dispatch.CmdPartStop, "999"}} {
		if _, err := p.command(ctx, c.cmd, c.arg); err == nil {
			t.Errorf("%s %q accepted", c.cmd, c.arg)
		}
	}

	if _, err := p.command(ctx, dispatch.CmdPartStop, strconv.FormatInt(id, 10)); err != nil || stateOfSession(t, p, step) != session.StateEnded {
		t.Fatalf("part-stop: %v, session %s", err, stateOfSession(t, p, step))
	}

	if _, err := p.command(ctx, dispatch.CmdPartClose, strconv.FormatInt(id, 10)); err != nil {
		t.Fatal(err)
	}

	if i, err := p.tracker.Get(ctx, id); err != nil || i.State != tracker.StateWontfix {
		t.Errorf("after part-close: %s %v", i.State, err)
	}
}

// workingReview files a review in work and returns its id as text.
func workingReview(t *testing.T, p *Patrol) string {
	t.Helper()

	ctx := t.Context()

	id, _, err := p.tracker.UpsertReview(ctx, &tracker.MRReview{MR: "https://git.example/grp/svc/-/merge_requests/4", Repo: "grp/svc",
		Branch: "feat", Title: "feat", Author: "ann", Head: "abc"})
	if err != nil {
		t.Fatal(err)
	}

	if err = p.tracker.SetState(ctx, id, tracker.RolePatrol, tracker.StateWorking, tracker.Waiting{}); err != nil {
		t.Fatal(err)
	}

	return strconv.FormatInt(id, 10)
}

func TestStepCommandsRefuseWrongTargets(t *testing.T) {
	t.Parallel()

	p, ctx := stopPatrol(t), t.Context()
	id, _ := stopPart(t, p)
	n := strconv.FormatInt(id, 10)
	r := workingReview(t, p)

	for _, c := range []struct{ cmd, arg string }{{dispatch.CmdPartStop, ""}, {dispatch.CmdPartReset, "x -- why"}, {dispatch.CmdPartReset, r},
		{dispatch.CmdPartStop, r + " -- why"}} {
		if _, err := p.command(ctx, c.cmd, c.arg); err == nil {
			t.Errorf("%s %q accepted", c.cmd, c.arg)
		}
	}

	if err := p.stepCommand(ctx, tracker.KindReview, "review-reset", n); err == nil {
		t.Error("review-reset of a part accepted")
	}
}

func TestStepCommandsNote(t *testing.T) {
	t.Parallel()

	p, ctx := stopPatrol(t), t.Context()
	id, step := stopPart(t, p)
	n := strconv.FormatInt(id, 10)
	r := workingReview(t, p)

	if _, err := p.command(ctx, dispatch.CmdPartStop, n+" -- the step hangs"); err != nil || stateOfSession(t, p, step) != session.StateEnded {
		t.Fatalf("part-stop: %v, session %s", err, stateOfSession(t, p, step))
	}

	if err := p.stepCommand(ctx, tracker.KindReview, "review-reset", r+" -- check the tests"); err != nil {
		t.Fatal(err)
	}

	if _, err := p.command(ctx, dispatch.CmdPartReset, n); err != nil {
		t.Fatal(err)
	}

	if got := retries(t, p, id); got != 1 {
		t.Errorf("%d retries after part-reset, want 1", got)
	}
}

func TestIssueResetCommand(t *testing.T) {
	t.Parallel()

	p, ctx := stopPatrol(t), t.Context()

	issue, err := p.tracker.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "typo in docs"})
	if err != nil {
		t.Fatal(err)
	}

	n := strconv.FormatInt(issue, 10)

	if err = p.issueCommand(ctx, cmdIssueReset, "x"); err == nil {
		t.Error("issue-reset x accepted")
	}

	if err = p.issueCommand(ctx, cmdIssueReset, n+" -- regroom it"); err != nil {
		t.Fatal(err)
	}

	cs, err := p.tracker.Comments(ctx, issue)
	if err != nil {
		t.Fatal(err)
	}

	if !slices.ContainsFunc(cs, func(c tracker.Comment) bool { return c.Author == tracker.AuthorUser && c.Body == "regroom it" }) {
		t.Errorf("comments %+v, want the user's note", cs)
	}

	if err = p.issueCommand(ctx, cmdIssueRetry, n+" groom -- go on"); err != nil {
		t.Fatal(err)
	}

	if got := retries(t, p, issue); got != 2 {
		t.Errorf("%d retries after issue-reset and issue-retry, want 2", got)
	}
}

func TestRetryCommandsNote(t *testing.T) {
	t.Parallel()

	p, ctx := stopPatrol(t), t.Context()
	id, _ := stopPart(t, p)
	n := strconv.FormatInt(id, 10)

	if _, err := p.command(ctx, dispatch.CmdPartRetry, n+" ship -- the cause is fixed"); err != nil {
		t.Fatal(err)
	}

	cs, err := p.tracker.Comments(ctx, id)
	if err != nil {
		t.Fatal(err)
	}

	if !slices.ContainsFunc(cs, func(c tracker.Comment) bool { return c.Author == tracker.AuthorUser && c.Body == "the cause is fixed" }) {
		t.Errorf("comments %+v, want the user's note", cs)
	}

	for _, bad := range []string{n + " ship --", n + " -- note", n + " ship extra -- note"} {
		if _, err = p.command(ctx, dispatch.CmdPartRetry, bad); err == nil {
			t.Errorf("part-retry %q accepted", bad)
		}
	}
}

func TestPartSkipCommand(t *testing.T) {
	t.Parallel()

	p, ctx := stopPatrol(t), t.Context()
	id, _ := stopPart(t, p)
	n := strconv.FormatInt(id, 10)

	for _, bad := range []string{"", "x rollout -- why", n, n + " rollout", n + " rollout --", n + " rollout -- ", n + " -- why",
		n + " code -- why", n + " design -- why", "999 rollout -- why"} {
		if _, err := p.command(ctx, "part-skip", bad); err == nil {
			t.Errorf("part-skip %q accepted", bad)
		}
	}

	issue, ierr := p.tracker.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "typo in docs"})
	if ierr != nil {
		t.Fatal(ierr)
	}

	if _, err := p.command(ctx, "part-skip", strconv.FormatInt(issue, 10)+" rollout -- why"); err == nil {
		t.Error("part-skip of an issue accepted")
	}

	if _, err := p.command(ctx, "part-skip", n+" rollout -- the service has no prod"); err != nil {
		t.Fatal(err)
	}

	i, err := p.tracker.Get(ctx, id)
	if err != nil || i.Shape.Rollout || i.Extra.Skips[tracker.StepRollout] != "the service has no prod" {
		t.Errorf("after part-skip: shape %+v, skips %v, %v", i.Shape, i.Extra.Skips, err)
	}
}

// retries is how many times the item's feed says a step was marked for a rerun.
func retries(t *testing.T, p *Patrol, id int64) int {
	t.Helper()

	feed, err := p.tracker.Feed(t.Context(), id, 0, 100)
	if err != nil {
		t.Fatal(err)
	}

	return len(slices.DeleteFunc(feed, func(e journal.Event) bool { return e.Kind != tracker.EventRetried }))
}

func TestPartRetryCommand(t *testing.T) {
	t.Parallel()

	p, ctx := stopPatrol(t), t.Context()
	id, _ := stopPart(t, p)
	n := strconv.FormatInt(id, 10)

	for _, bad := range []string{"", "x ship", n, n + " ", n + " deploy", n + " post", n + " ship now", "999 ship"} {
		if _, err := p.command(ctx, dispatch.CmdPartRetry, bad); err == nil {
			t.Errorf("part-retry %q accepted", bad)
		}
	}

	if got := retries(t, p, id); got != 0 {
		t.Fatalf("%d retries after the refused commands, want none", got)
	}

	if _, err := p.command(ctx, dispatch.CmdPartRetry, n+" ship"); err != nil {
		t.Fatal(err)
	}

	if got := retries(t, p, id); got != 1 {
		t.Errorf("%d retries after part-retry, want 1", got)
	}
}

func TestReviewRetryCommand(t *testing.T) {
	t.Parallel()

	p, ctx := stopPatrol(t), t.Context()

	id, _, err := p.tracker.UpsertReview(ctx, &tracker.MRReview{MR: "https://git.example/grp/svc/-/merge_requests/3", Repo: "grp/svc",
		Branch: "feat", Title: "feat", Author: "ann", Head: "abc"})
	if err != nil {
		t.Fatal(err)
	}

	n := strconv.FormatInt(id, 10)

	for _, bad := range []string{"", n, n + " ship", n + " code", "x post"} {
		if _, err = p.command(ctx, cmdReviewRetry, bad); err == nil {
			t.Errorf("review-retry %q accepted", bad)
		}
	}

	partID, _ := stopPart(t, p)
	if _, err = p.command(ctx, cmdReviewRetry, strconv.FormatInt(partID, 10)+" post"); err == nil {
		t.Error("review-retry of a part accepted")
	}

	if _, err = p.command(ctx, dispatch.CmdPartRetry, n+" ship"); err == nil {
		t.Error("part-retry of a review accepted")
	}

	if err = p.tracker.SetState(ctx, id, tracker.RolePatrol, tracker.StateWorking, tracker.Waiting{}); err != nil {
		t.Fatal(err)
	}

	if _, err = p.command(ctx, cmdReviewRetry, n+" post"); err != nil {
		t.Fatal(err)
	}

	if got := retries(t, p, id); got != 1 {
		t.Errorf("%d retries after review-retry, want 1", got)
	}
}

func TestWorktreeRemoveRefusedWhileThePartWorks(t *testing.T) {
	t.Parallel()

	p, ctx := stopPatrol(t), t.Context()
	id, _ := stopPart(t, p)
	wt := filepath.Join(p.paths.Repos, "grp", "svc", ".claude", "worktrees", "AB-1-api")
	arg := "AB-1 grp/svc AB-1-api"

	if _, err := p.command(ctx, "worktree-remove", arg); err == nil || !strings.Contains(err.Error(), "stop it first") {
		t.Fatalf("remove under a working part: %v", err)
	}

	if _, err := os.Stat(wt); err != nil {
		t.Fatalf("the worktree went anyway: %v", err)
	}

	if err := p.tracker.SetState(ctx, id, tracker.RolePatrol, tracker.StateWaiting, tracker.Waiting{Reason: tracker.WaitUserAction, Ref: "x"}); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(wt, "dirty.txt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}

	if _, err := p.command(ctx, "worktree-remove", arg); err != nil {
		t.Fatal(err)
	}

	if _, err := os.Stat(wt); !os.IsNotExist(err) {
		t.Errorf("the worktree stays: %v", err)
	}

	for _, bad := range []string{"", "AB-1 grp/svc", "t-1 grp/svc AB-1-api"} {
		if _, err := p.command(ctx, "worktree-remove", bad); err == nil {
			t.Errorf("worktree-remove %q accepted", bad)
		}
	}
}

// unseenReviews files n reviews settled by a rule and not yet seen.
func unseenReviews(t *testing.T, p *Patrol, n int) []int64 {
	t.Helper()

	ids := make([]int64, 0, n)

	for k := range n {
		id, _, err := p.tracker.UpsertReview(t.Context(), &tracker.MRReview{MR: "https://h/g/svc/-/merge_requests/" + strconv.Itoa(k+1),
			Repo: "g/svc", Branch: "feat", Title: "MR", Author: "ann", Head: "a1", Pipeline: "success"})
		if err != nil {
			t.Fatal(err)
		}

		for _, to := range []tracker.State{tracker.StateWorking, tracker.StateDone} {
			if err = p.tracker.SetState(t.Context(), id, tracker.RolePatrol, to, tracker.Waiting{}); err != nil {
				t.Fatal(err)
			}
		}

		if err = p.tracker.SetExtra(t.Context(), id, tracker.RolePatrol, func(x *tracker.Extra) { x.Auto, x.Unseen = true, true }); err != nil {
			t.Fatal(err)
		}

		ids = append(ids, id)
	}

	return ids
}

func TestReviewSeenClearsListed(t *testing.T) {
	t.Parallel()

	p := pauseTestPatrol(t)
	p.tracker = tracker.New(p.db)
	ids := unseenReviews(t, p, 3)
	arg := strconv.FormatInt(ids[0], 10) + " " + strconv.FormatInt(ids[1], 10)

	if _, err := p.command(t.Context(), cmdReviewSeen, arg); err != nil {
		t.Fatal(err)
	}

	for k, want := range []bool{false, false, true} {
		if i, err := p.tracker.Get(t.Context(), ids[k]); err != nil || i.Extra.Unseen != want {
			t.Fatalf("#%d unseen %t %v, want %t", ids[k], i.Extra.Unseen, err, want)
		}
	}

	for _, bad := range []string{"", "x", "1 x"} {
		if _, err := p.command(t.Context(), cmdReviewSeen, bad); err == nil {
			t.Errorf("review-seen %q accepted", bad)
		}
	}

	if key, lock := actionKey(cmdReviewSeen, arg); key != "" || lock {
		t.Errorf("action key %q lock %t, want none and none", key, lock)
	}
}

func TestCauseSeenJournalsTheSeq(t *testing.T) {
	t.Parallel()

	p := pauseTestPatrol(t)

	if _, err := p.command(t.Context(), dispatch.CmdCauseSeen, "42"); err != nil {
		t.Fatal(err)
	}

	var payload string
	if err := p.db.QueryRowContext(t.Context(), `SELECT payload FROM event WHERE kind = ?`, dashboard.EventGarageSeen).Scan(&payload); err != nil ||
		payload != `{"seq":42}` {
		t.Errorf("payload %q, err %v", payload, err)
	}

	if key, lock := actionKey(dispatch.CmdCauseSeen, "42"); key != "" || lock {
		t.Errorf("action key %q lock %t, want none and none", key, lock)
	}
}

func causeSeenEvents(t *testing.T, p *Patrol) int {
	t.Helper()

	var n int
	if err := p.db.QueryRowContext(t.Context(), `SELECT count(*) FROM event WHERE kind = ?`, dashboard.EventGarageSeen).Scan(&n); err != nil {
		t.Fatal(err)
	}

	return n
}

func TestCauseSeenTakesSeveralSeqs(t *testing.T) {
	t.Parallel()

	p := pauseTestPatrol(t)

	if _, err := p.command(t.Context(), dispatch.CmdCauseSeen, "42 43"); err != nil {
		t.Fatal(err)
	}

	if n := causeSeenEvents(t, p); n != 2 {
		t.Errorf("%d garage.seen events, want 2", n)
	}

	for _, bad := range []string{"", "x", "0", "-1", "42 x", "43 0"} {
		if _, err := p.command(t.Context(), dispatch.CmdCauseSeen, bad); err == nil {
			t.Errorf("cause-seen %q accepted", bad)
		}
	}

	if n := causeSeenEvents(t, p); n != 2 {
		t.Errorf("%d garage.seen events after refusals, want 2", n)
	}
}

func TestReviewRowsKeepOldUnseen(t *testing.T) {
	t.Parallel()

	p := pauseTestPatrol(t)
	p.tracker = tracker.New(p.db)
	p.cfg.IssueKeep = -time.Hour
	ids := unseenReviews(t, p, 1)

	rows, err := p.reviewRows(t.Context())
	if err != nil || len(rows) != 1 || !rows[0].Unseen {
		t.Fatalf("rows %+v %v, want the old unseen review", rows, err)
	}

	if err = p.tracker.SetExtra(t.Context(), ids[0], tracker.AuthorUser, func(x *tracker.Extra) { x.Unseen = false }); err != nil {
		t.Fatal(err)
	}

	if rows, err = p.reviewRows(t.Context()); err != nil || len(rows) != 0 {
		t.Fatalf("rows %+v %v, want none once seen", rows, err)
	}
}

const rolloutMR = "https://gitlab.example/grp/svc/-/merge_requests/7"

// rolloutPart is the part of AB-1 on rolloutMR with a rollout step, left open or ended failed, and a rollout of the MR whose
// first check ended with verdict.
func rolloutPart(t *testing.T, p *Patrol, openStep bool, verdict string) (part, rollout int64) {
	t.Helper()

	ctx := t.Context()
	p.rollouts = rollouts.NewRepository(p.db)

	part, _ = stopPart(t, p)
	_, err := p.tracker.EndStep(ctx, openCodeStep(t, p, part), &tracker.End{Result: tracker.ResDone})
	noErr(t, err)
	noErr(t, p.tracker.SetMR(ctx, part, "patrol", rolloutMR))

	merged, err := p.tracker.StartStep(ctx, part, tracker.StepMerged, tracker.RolePatrol, tracker.Tier{})
	noErr(t, err)
	_, err = p.tracker.EndStep(ctx, merged.ID, &tracker.End{Result: tracker.ResMerged})
	noErr(t, err)

	st, err := p.tracker.StartStep(ctx, part, tracker.StepRollout, tracker.RolePatrol, tracker.Tier{})
	noErr(t, err)

	if !openStep {
		_, err = p.tracker.EndStep(ctx, st.ID, &tracker.End{Result: tracker.ResFailed})
		noErr(t, err)
	}

	now := time.Unix(1000, 0)
	d := &rollouts.Deploy{Repo: "grp/svc", Service: "svc", Env: "prod", Ref: "v1", SHA: "abc"}

	rollout, err = p.rollouts.Open(ctx, d, []rollouts.MR{{Key: "AB-1", URL: rolloutMR}}, now)
	noErr(t, err)
	noErr(t, p.rollouts.Wait(ctx, rollout))
	noErr(t, p.rollouts.Run(ctx, rollout, now, []rollouts.Offset{{Name: "0m"}, {Name: "30m", After: 30 * time.Minute}}))
	noErr(t, p.rollouts.Start(ctx, rollout, "0m", now))
	noErr(t, p.rollouts.Record(ctx, rollout, "0m", verdict, "text", now))

	return part, rollout
}

// openCodeStep is the id of the open step stopPart left.
func openCodeStep(t *testing.T, p *Patrol, part int64) int64 {
	t.Helper()

	open, err := p.tracker.OpenSteps(t.Context())
	noErr(t, err)

	for k := range open {
		if open[k].Item == part {
			return open[k].ID
		}
	}

	t.Fatal("no open step")

	return 0
}

// choosingPatrol is a patrol with a rollout of ref that waits for the user's pick.
func choosingPatrol(t *testing.T, ref string) (p *Patrol, id string) {
	t.Helper()

	p, ctx := stopPatrol(t), t.Context()

	n, err := p.rollouts.Open(ctx, &rollouts.Deploy{Repo: "grp/svc", Service: "svc", Env: "stage", Ref: ref, SHA: ref},
		[]rollouts.MR{{Key: "AB-1", URL: rolloutMR}}, time.Now())
	noErr(t, err)
	noErr(t, p.rollouts.Wait(ctx, n))

	return p, strconv.FormatInt(n, 10)
}

// rollout-run schedules exactly the offsets the user picked from the configured choices and refuses any other.
func TestRolloutRunCommand(t *testing.T) {
	t.Parallel()

	p, id := choosingPatrol(t, "v1")
	ctx := t.Context()

	for _, bad := range []string{id, id + " 2h", id + " 0m 0m", id + " soon", "x 0m", ""} {
		if err := p.pickRollout(ctx, bad); err == nil {
			t.Errorf("pick %q accepted", bad)
		}
	}

	noErr(t, p.pickRollout(ctx, id+" 4h 0m"))

	n, _ := strconv.ParseInt(id, 10, 64)
	o, err := p.rollouts.Get(ctx, n)
	noErr(t, err)

	if o.Status != rollouts.Running || len(o.Checks) != 2 || o.Checks[0].Name != "0m" || o.Checks[1].Name != "4h" || o.Checks[0].DueAt == 0 {
		t.Fatalf("picked rollout %+v", o)
	}

	p.board.View(func(b *dashboard.Board) {
		if len(b.Rollouts) != 1 || b.Rollouts[0].Status != rollouts.Running {
			t.Errorf("the pick left the board's rollouts %+v", b.Rollouts)
		}
	})

	if err = p.pickRollout(ctx, id+" 0m"); !errors.Is(err, rollouts.ErrState) {
		t.Errorf("second pick: %v", err)
	}

	if err = p.rolloutCommand(ctx, dispatch.CmdRolloutSkip, id); !errors.Is(err, rollouts.ErrState) {
		t.Errorf("skip of a running rollout: %v", err)
	}
}

// rollout-skip ends a waiting rollout as skipped by the user.
func TestRolloutSkipCommand(t *testing.T) {
	t.Parallel()

	p, id := choosingPatrol(t, "v2")
	ctx := t.Context()

	noErr(t, p.rolloutCommand(ctx, dispatch.CmdRolloutSkip, id))

	n, _ := strconv.ParseInt(id, 10, 64)
	if o, err := p.rollouts.Get(ctx, n); err != nil || o.Status != rollouts.Done || !o.SkippedByUser() {
		t.Fatalf("skipped rollout %+v %v", o, err)
	}
}

func TestRolloutCancelSettlesFailedPart(t *testing.T) {
	t.Parallel()

	for _, cmd := range []string{dispatch.CmdRolloutCancel, dispatch.CmdRolloutDelete} {
		p, ctx := stopPatrol(t), t.Context()
		part, rollout := rolloutPart(t, p, false, rollouts.Error)

		noErr(t, p.rolloutCommand(ctx, cmd, strconv.FormatInt(rollout, 10)))

		if st := stateOfPart(t, p, part); st != tracker.StateDone {
			t.Fatalf("%s: part %s after its failed rollout, want done", cmd, st)
		}

		noErr(t, p.tasks.SyncStages(ctx))

		if stage, err := p.tasks.Stage(ctx, "AB-1"); err != nil || stage != tasks.StageDone {
			t.Errorf("%s: stage %q (%v), want done", cmd, stage, err)
		}
	}
}

func TestRolloutCancelOfOtherRolloutKeepsFailedPart(t *testing.T) {
	t.Parallel()

	for _, cmd := range []string{dispatch.CmdRolloutCancel, dispatch.CmdRolloutDelete} {
		p, ctx := stopPatrol(t), t.Context()
		part, rollout := rolloutPart(t, p, false, rollouts.OK)

		noErr(t, p.rolloutCommand(ctx, cmd, strconv.FormatInt(rollout, 10)))

		if st := stateOfPart(t, p, part); st != tracker.StateWorking {
			t.Errorf("%s: part %s after a rollout with no failed check, want working", cmd, st)
		}
	}
}

func TestRolloutCancelKeepsPartWithOpenRollout(t *testing.T) {
	t.Parallel()

	for _, cmd := range []string{dispatch.CmdRolloutCancel, dispatch.CmdRolloutDelete} {
		p, ctx := stopPatrol(t), t.Context()
		part, rollout := rolloutPart(t, p, true, rollouts.Error)

		noErr(t, p.rolloutCommand(ctx, cmd, strconv.FormatInt(rollout, 10)))

		if st := stateOfPart(t, p, part); st != tracker.StateWorking {
			t.Errorf("%s: part %s with its rollout step open, want working", cmd, st)
		}
	}
}

func TestPartAcceptRefusesBadTargets(t *testing.T) {
	t.Parallel()

	p, ctx := stopPatrol(t), t.Context()
	issue, err := p.tracker.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "x"})
	noErr(t, err)

	for _, arg := range []string{"x", "999", strconv.FormatInt(issue, 10)} {
		if _, err = p.command(ctx, "part-accept", arg); err == nil {
			t.Errorf("part-accept %q accepted", arg)
		}
	}
}

func TestPartAccept(t *testing.T) {
	t.Parallel()

	p, ctx := stopPatrol(t), t.Context()
	part, _ := stopPart(t, p)
	id := strconv.FormatInt(part, 10)

	wantAcceptRefused := func(what string) {
		t.Helper()

		if _, err := p.command(ctx, "part-accept", id); err == nil || stateOfPart(t, p, part) == tracker.StateDone {
			t.Fatalf("%s: %v, %s", what, err, stateOfPart(t, p, part))
		}
	}

	wantAcceptRefused("a part with a step open")

	_, err := p.tracker.EndStep(ctx, openCodeStep(t, p, part), &tracker.End{Result: tracker.ResDone})
	noErr(t, err)
	wantAcceptRefused("a part whose last step is code")

	st, err := p.tracker.StartStep(ctx, part, tracker.StepRollout, tracker.RolePatrol, tracker.Tier{})
	noErr(t, err)
	_, err = p.tracker.EndStep(ctx, st.ID, &tracker.End{Result: tracker.ResFailed})
	noErr(t, err)

	if _, err = p.command(ctx, "part-accept", id); err != nil || stateOfPart(t, p, part) != tracker.StateDone {
		t.Fatalf("a failed rollout with no rollout row: %v, %s", err, stateOfPart(t, p, part))
	}

	noErr(t, p.tasks.SyncStages(ctx))

	if stage, serr := p.tasks.Stage(ctx, "AB-1"); serr != nil || stage != tasks.StageDone {
		t.Errorf("stage %q (%v), want done", stage, serr)
	}

	if _, err = p.command(ctx, "part-accept", id); err != nil {
		t.Errorf("a repeated accept: %v", err)
	}
}

func TestPartAcceptWithRolloutRow(t *testing.T) {
	t.Parallel()

	p, ctx := stopPatrol(t), t.Context()
	part, _ := rolloutPart(t, p, false, rollouts.Error)

	if _, err := p.command(ctx, "part-accept", strconv.FormatInt(part, 10)); err != nil || stateOfPart(t, p, part) != tracker.StateDone {
		t.Errorf("part-accept: %v, %s", err, stateOfPart(t, p, part))
	}
}

func stateOfPart(t *testing.T, p *Patrol, id int64) tracker.State {
	t.Helper()

	i, err := p.tracker.Get(t.Context(), id)
	noErr(t, err)

	return i.State
}

type actPayload struct {
	Arg     string `json:"arg"`
	Target  string `json:"target"`
	Outcome string `json:"outcome"`
	ID      string `json:"id"`
}

func actsOf(t *testing.T, p *Patrol) []journal.Event {
	t.Helper()

	events, err := journal.List(t.Context(), p.db, &journal.Query{KindPrefixes: []string{"act."}})
	if err != nil {
		t.Fatal(err)
	}

	return events
}

func actOutcome(t *testing.T, e *journal.Event) actPayload {
	t.Helper()

	var got actPayload
	if err := json.Unmarshal(e.Payload, &got); err != nil {
		t.Fatal(err)
	}

	return got
}

// powerCommandPatrol manages docker only, with the docker module used.
func powerCommandPatrol(t *testing.T) *Patrol {
	t.Helper()

	p := movePatrol(t)

	p.sched = scheduler.New(t.Context())
	p.standby = standby.DefaultConfig()
	p.standby.Start, p.standby.Stop = []string{"vm", "start"}, []string{"vm", "stop"}
	p.cfg = &Config{Tuning: *DefaultTuning(), Features: docker.WithPower(DefaultFeatures(testManifest()), p.standby, nil)}
	p.Use(docker.New(p, docker.Config{Standby: p.standby}).Module())

	return p
}

func TestCommandJournalsAct(t *testing.T) {
	t.Parallel()

	p := powerCommandPatrol(t)
	p.board = dashboard.NewKeeper("", testManifest(), testSpecs())
	p.paths = &paths.Paths{Root: t.TempDir()}
	ctx := t.Context()

	cases := []struct {
		cmd, arg, target, id string
		fails                bool
	}{
		{dispatch.CmdIntake, "steward on", dispatch.CmdIntake, "", false},
		{cmdPower, "on docker", cmdPower, "", false},
		{cmdRuleAdd, "comment alice -", "comment", "", false},
		{dispatch.CmdIntake, "steward pause", dispatch.CmdIntake, "", true},
		{dispatch.CmdIntake, "foreman on", dispatch.CmdIntake, "b1-7", false},
	}

	for _, c := range cases {
		if _, err := p.command(withCommandID(ctx, c.id), c.cmd, c.arg); (err != nil) != c.fails {
			t.Fatalf("%s %s: %v", c.cmd, c.arg, err)
		}
	}

	events := actsOf(t, p)
	if len(events) != len(cases) {
		t.Fatalf("%d acts, want %d: %+v", len(events), len(cases), events)
	}

	for k, c := range cases {
		e, got := &events[k], actOutcome(t, &events[k])

		if e.Kind != "act."+c.cmd || e.Actor != userName || got.Arg != c.arg || got.Target != c.target || got.ID != c.id ||
			(got.Outcome == actOK) == c.fails {
			t.Errorf("act %d: %+v %+v", k, e, got)
		}
	}
}

func TestPageCommandOutcomeJournalsID(t *testing.T) {
	t.Parallel()

	p := powerCommandPatrol(t)
	p.board = dashboard.NewKeeper("", testManifest(), testSpecs())
	p.Use(errorsfeature.New(p, errorsfeature.Config{}).Module())

	ctx := t.Context()
	if _, err := p.command(withCommandID(ctx, "b1-1"), dispatch.CmdDismiss, "../x"); err == nil {
		t.Fatal("dismiss ../x ran")
	}

	if _, err := p.command(withCommandID(ctx, "b1-2"), dispatch.CmdDismiss, "keeper"); err != nil {
		t.Fatal(err)
	}

	if _, err := p.command(ctx, dispatch.CmdDismiss, "../y"); err == nil {
		t.Fatal("dismiss ../y ran")
	}

	p.userClosed = true
	mr := "https://gitlab.example/g/x/-/merge_requests/7"
	p.background(withCommandID(ctx, "b1-3"), dispatch.CmdMerge, mr+" "+strings.Repeat("a", 40))

	events := actsOf(t, p)
	if len(events) != 2 {
		t.Fatalf("acts %+v, want the failed dismiss and the refused merge", events)
	}

	if e, got := &events[0], actOutcome(t, &events[0]); e.Kind != "act.dismiss" || got.ID != "b1-1" || got.Target != "../x" ||
		got.Outcome == actOK {
		t.Errorf("dismiss: %+v %+v", e, got)
	}

	if e, got := &events[1], actOutcome(t, &events[1]); e.Kind != "act.merge" || got.ID != "b1-3" || got.Target != mr ||
		got.Outcome != errReloadWaits.Error() {
		t.Errorf("merge: %+v %+v", e, got)
	}
}

func TestCommandJournalsRefusal(t *testing.T) {
	t.Parallel()

	p := pauseTestPatrol(t)
	ctx := t.Context()

	stubUnlocked(t, p, "locked")
	noErr(t, p.runChecks(ctx, time.Now(), true))

	_, err := p.command(ctx, "start", "DEMO-1")
	if !errors.Is(err, ErrOffline) {
		t.Fatalf("start: %v", err)
	}

	p.stopping.Store(true)

	if _, err := p.command(ctx, "refresh", "nosuch"); !errors.Is(err, ErrStopping) {
		t.Fatalf("refresh: %v", err)
	}

	events := actsOf(t, p)
	if len(events) != 2 {
		t.Fatalf("acts %+v", events)
	}

	if e := &events[0]; e.Kind != "act.start" || e.Task != "DEMO-1" || !strings.Contains(actOutcome(t, e).Outcome, ErrOffline.Error()) {
		t.Errorf("start: %+v %s", e, e.Payload)
	}

	if e := &events[1]; e.Kind != "act.refresh" || actOutcome(t, e).Outcome != ErrStopping.Error() {
		t.Errorf("refresh: %+v %s", e, e.Payload)
	}
}

func TestCommandSkipsNavigation(t *testing.T) {
	t.Parallel()

	p := powerCommandPatrol(t)
	p.board = dashboard.NewKeeper("", testManifest(), jobSpecs())

	for _, cmd := range []string{dispatch.CmdPage, dispatch.CmdShow, dispatch.CmdFocus, dispatch.CmdPanel, dispatch.CmdKit} {
		_, _ = p.command(t.Context(), cmd, "x")
	}

	if events := actsOf(t, p); len(events) != 0 {
		t.Errorf("navigation journaled %+v", events)
	}
}

func TestCloseOwn(t *testing.T) {
	t.Setenv("CMUX_SURFACE_ID", "app")

	const tabs = `{"surfaces":[{"id":"app","type":"terminal"},{"id":"b","type":"browser"},{"id":"mine","type":"terminal"}]}`

	for _, c := range []struct { //nolint:paralleltest // the test sets env
		name, workspace, reply string
		fails                  bool
		want                   []string
	}{
		{"a session beside patrol", "P", "echo '" + tabs + "'", false, []string{
			"workspace-action --workspace P --action rename --title chats", `rpc surface.close {"surface_id":"b"}`,
			"describe ", `rpc surface.close {"surface_id":"app"}`}},
		{"a session elsewhere", "w", "echo '" + tabs + "'", false, []string{"workspace close --workspace P --force"}},
		{"its tab gone", "P", `echo '{"surfaces":[{"id":"app","type":"terminal"}]}'`, false,
			[]string{"workspace close --workspace P --force"}},
		{"no list", "P", "exit 1", true, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			p := pauseTestPatrol(t)
			p.workspace, p.sessions = "P", session.New(p.paths, p.db).WithRoles(rolestest.Must())
			putSession(t, p, &session.Session{Name: "chat-1", Kind: session.KindChat, Workspace: c.workspace, Surface: "mine"})

			log := filepath.Join(t.TempDir(), "calls")
			ctx := testkit.FakeBin(t.Context(), t, "cmux",
				"#!/bin/sh\n[ \"$2\" = surface.list ] && { "+c.reply+"; exit 0; }\necho \"$*\" >> '"+log+"'\n")

			p.board.SetDescribe(func(_ context.Context, text string) error {
				f, err := os.OpenFile(log, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
				if err != nil {
					return err
				}

				_, err = f.WriteString("describe " + text + "\n")

				return errors.Join(err, f.Close())
			})

			if err := p.closeOwn(ctx); (err != nil) != c.fails {
				t.Fatalf("closeOwn = %v", err)
			}

			data, _ := os.ReadFile(log)

			var got []string
			if len(data) > 0 {
				got = strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
			}

			if !slices.Equal(got, c.want) {
				t.Errorf("calls %q, want %q", got, c.want)
			}
		})
	}
}

func TestReportCmuxQuietWhileStopping(t *testing.T) {
	t.Parallel()

	p, events := sidebarErrorPatrol(t)
	err := errors.New("TabManager not available")
	report := p.reportCmux(t.Context())

	p.stopping.Store(true)
	report("workspace.action", err)

	if got := events(); len(got) != 0 {
		t.Fatalf("stopping: %d error events, want none", len(got))
	}

	report("surface.close", err)

	if got := events(); len(got) != 1 {
		t.Fatalf("other method while stopping: %d events, want 1", len(got))
	}

	p.stopping.Store(false)
	p.quitting.Store(true)
	report("workspace.action", err)

	if got := events(); len(got) != 1 {
		t.Fatalf("quitting: %d events, want 1", len(got))
	}

	p.quitting.Store(false)

	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	p.reportCmux(cancelled)("workspace.action", err)

	if got := events(); len(got) != 1 {
		t.Fatalf("cancelled run: %d events, want 1", len(got))
	}

	report("workspace.action", err)

	if got := events(); len(got) != 2 {
		t.Fatalf("running: %d events, want 2", len(got))
	}
}
