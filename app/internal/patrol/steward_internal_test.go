package patrol

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"patrol/internal/area"
	"patrol/internal/arearun"
	"patrol/internal/bus"
	"patrol/internal/dashboard"
	"patrol/internal/dispatch"
	"patrol/internal/flow"
	"patrol/internal/issueflow"
	"patrol/internal/leader"
	"patrol/internal/paths"
	"patrol/internal/preview"
	"patrol/internal/proc"
	"patrol/internal/roles/rolestest"
	"patrol/internal/scheduler"
	"patrol/internal/session"
	"patrol/internal/store/storetest"
	"patrol/internal/tasks"
	"patrol/internal/tasktracker"
	"patrol/internal/tracker"
	"patrol/internal/web"
)

func TestStewardTickPublishesStale(t *testing.T) {
	t.Parallel()

	repo, run, write := buildRepo(t)
	rev := strings.TrimSpace(run("rev-parse", "HEAD"))

	dir := t.TempDir()
	pp := &paths.Paths{Root: repo, Work: filepath.Join(dir, "_work"), Run: filepath.Join(dir, ".run"), DB: filepath.Join(dir, "patrol.db")}

	db, err := storetest.Open(t, pp)
	if err != nil {
		t.Fatal(err)
	}

	sessions := session.New(pp, db).WithRoles(rolestest.Must())
	p := &Patrol{
		manifest: testManifest(),
		db:       db, sessions: sessions, previews: preview.New(pp, db, sessions), board: dashboard.NewKeeper(filepath.Join(dir, "patrol.json"), testManifest(), testSpecs()),
		runner: issueflow.Build(pp, nil, sessions, &issueflow.Config{}), cfg: itemsConfig(time.Minute), paths: pp, buildRev: rev,
	}
	p.stopping.Store(true)

	shown := func() (stale bool, ahead int) {
		p.board.View(func(n *dashboard.Board) { stale, ahead = n.Stale, len(n.Ahead) })

		return stale, ahead
	}

	if err = teamRun(t, p, dispatch.JobItemSteps)(t.Context()); err != nil {
		t.Fatal(err)
	}

	if stale, _ := shown(); stale {
		t.Fatal("current build shown stale")
	}

	write("app/b.go")

	if err = teamRun(t, p, dispatch.JobItemSteps)(t.Context()); err != nil {
		t.Fatal(err)
	}

	if stale, ahead := shown(); !stale || ahead != 1 {
		t.Fatalf("after main moved: stale %t, ahead %d", stale, ahead)
	}
}

func itemsConfig(timeout time.Duration) *Config {
	return &Config{Tuning: *DefaultTuning(), Jobs: map[string]JobConfig{dispatch.JobItemSteps: {Every: time.Minute, Timeout: timeout}}}
}

func TestSlowTickDoesNotReadAsTimedOut(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	pp := &paths.Paths{Root: dir, Work: filepath.Join(dir, "_work"), Run: filepath.Join(dir, ".run"), DB: filepath.Join(dir, "patrol.db")}

	db, err := storetest.Open(t, pp)
	if err != nil {
		t.Fatal(err)
	}

	const timeout = 10 * time.Second // the publish after the slow tick gets as long, which a loaded machine needs

	var once sync.Once

	slow := func(context.Context, tracker.Kind) bool {
		once.Do(func() { time.Sleep(timeout + 100*time.Millisecond) })

		return true
	}
	sessions := session.New(pp, db).WithRoles(rolestest.Must())
	p := &Patrol{
		manifest: testManifest(),
		db:       db, sessions: sessions, previews: preview.New(pp, db, sessions), board: dashboard.NewKeeper(filepath.Join(dir, "patrol.json"), testManifest(), testSpecs()),
		tracker: tracker.New(db), runner: issueflow.Build(pp, tracker.New(db), sessions, &issueflow.Config{Gates: gatesStub{paused: slow}}), cfg: itemsConfig(timeout),
		paths: pp, buildRev: "x", sched: scheduler.New(t.Context()),
	}
	useTeam(p)

	s := &scheduledJob{name: dispatch.JobItemSteps, run: teamRun(t, p, dispatch.JobItemSteps)}
	p.jobs = map[string]*scheduledJob{dispatch.JobItemSteps: s}
	p.board.Update(func(n *dashboard.Board) { n.Jobs[dispatch.JobItemSteps] = &dashboard.JobState{} })

	start := time.Now()

	_ = p.job(s)(t.Context())

	if took := time.Since(start); took < timeout {
		t.Errorf("the tick took %s, not past the timeout; the test proves nothing", took)
	}

	var (
		st     *preview.Status
		jobErr string
	)

	p.board.View(func(n *dashboard.Board) { st, jobErr = n.Steward, n.Jobs[dispatch.JobItemSteps].Error })

	if jobErr != "" {
		t.Errorf("a tick past the items timeout reads as %q", jobErr)
	}

	if st == nil {
		t.Error("Status was not published after the slow tick")
	}
}

func TestHeldItemsReachTheirLeader(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	p := pauseTestPatrol(t)

	if got := p.heldByKind(ctx, map[int64]string{1: "x"}); len(got) != 0 {
		t.Fatalf("nil tracker listed %v", got)
	}

	p.tracker = tracker.New(p.db)
	p.runner = issueflow.Build(p.paths, p.tracker, nil, &issueflow.Config{})

	set := fileHeld(ctx, t, p)
	byKind := p.heldByKind(ctx, set.reasons)

	row := func(role string) dashboard.SideLeader {
		return p.sideLeader(ctx, role, &preview.Status{}, nil, nil, nil, nil, byKind)
	}

	// 4 issues and the unknown id, 3 shown.
	stewardRow := row(leader.Steward)
	if stewardRow.Held != 5 || !slices.Equal(ids(stewardRow.Stuck), set.issues[:3]) {
		t.Errorf("steward holds %d, shows %v; want 5 and %v", stewardRow.Held, ids(stewardRow.Stuck), set.issues[:3])
	}

	for _, c := range []struct {
		role string
		id   int64
	}{{leader.Foreman, set.part}, {leader.Inspector, set.review}} {
		if l := row(c.role); l.Held != 1 || !slices.Equal(ids(l.Stuck), []int64{c.id}) {
			t.Errorf("%s row %+v, want only %d", c.role, &l, c.id)
		}
	}
}

func TestHeldReasonsAreCutToOneLine(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	p := pauseTestPatrol(t)
	p.tracker = tracker.New(p.db)
	p.runner = issueflow.Build(p.paths, p.tracker, nil, &issueflow.Config{})

	l := p.sideLeader(ctx, leader.Steward, &preview.Status{}, nil, nil, nil, nil, p.heldByKind(ctx, fileHeld(ctx, t, p).reasons))

	if l.Stuck[0].Reason != "first line" {
		t.Errorf("reason %q is not cut to its first line", l.Stuck[0].Reason)
	}

	if r := []rune(l.Stuck[1].Reason); len(r) != 120 || r[119] != '…' {
		t.Errorf("long reason has %d runes, want 120 ending in an ellipsis", len(r))
	}
}

func TestStewardUsedIsRunnerBusy(t *testing.T) {
	t.Parallel()

	p := pauseTestPatrol(t)
	p.tracker = tracker.New(p.db)
	p.runner = issueflow.Build(p.paths, p.tracker, nil, &issueflow.Config{})

	l := p.sideLeader(t.Context(), leader.Steward, &preview.Status{Working: 3}, nil, nil, nil, nil, nil)

	if l.Used != l.Busy || l.Used != 0 {
		t.Errorf("Used %d, Busy %d, want both 0 with Status.Working 3", l.Used, l.Busy)
	}
}

// Each leader's Used is the count of its Holders: the runner's working issues, the active unheld tasks, the reviews at work or pick.
func TestLeaderUsedIsItsHolders(t *testing.T) {
	t.Parallel()

	p := pauseTestPatrol(t)
	p.tracker = tracker.New(p.db)
	p.runner = issueflow.Build(p.paths, p.tracker, nil, &issueflow.Config{})

	parts, done := tasks.StageParts, tasks.StageDone
	list := []tasks.Task{
		{Key: "A-1", Stage: &parts},
		{Key: "A-2", Stage: &parts, Hold: "waits"},
		{Key: "A-3", Stage: &parts, Stopped: true},
		{Key: "A-4", Stage: &done},
		{Key: "A-5"},
	}
	reviews := []dashboard.Review{
		{ID: "7", Status: dashboard.ReviewWorking},
		{ID: "8", Status: dashboard.ReviewPick},
		{ID: "9", Status: dashboard.ReviewNew},
	}

	for role, want := range map[string][]string{
		leader.Steward:   nil,
		leader.Foreman:   {"A-1"},
		leader.Inspector: {"7", "8"},
	} {
		l := p.sideLeader(t.Context(), role, &preview.Status{}, list, reviews, nil, &tasktracker.Statuses{}, nil)

		if !slices.Equal(l.Holders, want) || l.Used != len(l.Holders) {
			t.Errorf("%s: holders %v, used %d; want %v and Used their count", role, l.Holders, l.Used, want)
		}
	}
}

func TestPartRowsAskedStep(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	p := pauseTestPatrol(t)
	p.tracker = tracker.New(p.db)

	for _, c := range []struct {
		task, action, step, class string
	}{
		{"T-1", tracker.ActShip, tracker.StepShip, dashboard.ClassYou},
		{"T-2", tracker.ActPost, tracker.StepTeamReview, dashboard.ClassYou},
		{"T-3", "", tracker.StepReview, dashboard.ClassWork},
	} {
		id, err := p.tracker.File(ctx, &tracker.NewItem{Kind: tracker.KindPart, Origin: tracker.OriginUser, Title: "t",
			Task: c.task, Name: "a", Repo: "r", Branch: c.task})
		noErrT(t, err)
		noErrT(t, p.tracker.SetState(ctx, id, tracker.RolePatrol, tracker.StateWorking, tracker.Waiting{}))

		_, err = p.tracker.StartStep(ctx, id, tracker.StepReview, tracker.RoleReviewer, tracker.Tier{Model: "sonnet"})
		noErrT(t, err)

		if c.action != "" {
			_, err = p.tracker.AskUser(ctx, &tracker.Ask{Item: id, Question: "go?",
				Options: []tracker.Option{{Key: "A", Label: "go", Action: c.action}}})
			noErrT(t, err)
		}

		part, err := p.tracker.Get(ctx, id)
		noErrT(t, err)

		got, err := p.partRows(ctx, []tracker.Item{part})
		noErrT(t, err)

		if rows := got[c.task]; len(rows) != 1 || rows[0].Step != c.step || rows[0].Class != c.class {
			t.Errorf("%s rows %+v, want step %s, class %s", c.task, rows, c.step, c.class)
		}
	}
}

// leaderRows gives the board a row per leader, as the first items pass leaves them.
func leaderRows(p *Patrol) {
	p.board.Update(func(n *dashboard.Board) {
		n.Steward = &preview.Status{}

		for _, role := range leader.Leaders() {
			n.Leaders = append(n.Leaders, dashboard.SideLeader{Role: role})
		}
	})
}

func leaderRow(p *Patrol, role string) (l dashboard.SideLeader) {
	p.board.View(func(n *dashboard.Board) {
		for k := range n.Leaders {
			if n.Leaders[k].Role == role {
				l = n.Leaders[k]
			}
		}
	})

	return l
}

func TestLeaderLoadFollowsMessagesAndRuns(t *testing.T) {
	t.Parallel()

	ctx, p := t.Context(), areaPatrol(t)
	runs := p.areaRuns()

	if p.publishLeaderLoad(ctx) {
		t.Fatal("a change reported before any leader row exists")
	}

	leaderRows(p)

	step := func(what string, changed bool, queued int, running bool) {
		t.Helper()

		if got := p.publishLeaderLoad(ctx); got != changed {
			t.Fatalf("%s: change reported %t, want %t", what, got, changed)
		}

		if l := leaderRow(p, leader.Foreman); l.Queued != queued || l.Running != running {
			t.Fatalf("%s: foreman row %+v, want %d queued, running %t", what, &l, queued, running)
		}
	}

	step("empty", false, 0, false)

	id, err := runs.Say(ctx, leader.Foreman, "user", "why?")
	if err != nil {
		t.Fatal(err)
	}

	step("message", true, 1, false)
	step("unchanged", false, 1, false)

	run, err := runs.Start(ctx, leader.Foreman, area.KindMessage, "h", []int64{id})
	if err != nil {
		t.Fatal(err)
	}

	step("run opened", true, 0, true)

	run.Result = area.ResClean
	if err = runs.End(ctx, &run); err != nil {
		t.Fatal(err)
	}

	step("run ended", true, 0, false)

	for _, role := range []string{leader.Steward, leader.Inspector} {
		wantIdle(t, p, role)
	}
}

func TestLeaderLoadCountsPastTheBanterWindow(t *testing.T) {
	t.Parallel()

	ctx, p := t.Context(), areaPatrol(t)
	leaderRows(p)

	queued := web.DefaultLimits().Window + 2

	for i := range queued {
		if _, err := p.areaRuns().Say(ctx, leader.Foreman, "user", fmt.Sprintf("q%d", i)); err != nil {
			t.Fatal(err)
		}
	}

	p.publishLeaderLoad(ctx)

	if l := leaderRow(p, leader.Foreman); l.Queued != queued {
		t.Errorf("foreman row %+v, want %d queued past the window of %d", &l, queued, web.DefaultLimits().Window)
	}
}

func TestAreaLoadSkipsNotices(t *testing.T) {
	t.Parallel()

	ctx, p := t.Context(), areaPatrol(t)
	p.tell(ctx, leader.Foreman, "#3: svc/api does not deploy to prod, "+flow.NoticeNoRollout, bus.Topic{})

	if queued, _ := p.areaLoad(ctx, leader.Foreman); queued != 0 {
		t.Errorf("a waiting notice counts as %d queued", queued)
	}

	_, err := p.areaRuns().Say(ctx, leader.Foreman, "user", "why?")
	noErr(t, err)

	if queued, _ := p.areaLoad(ctx, leader.Foreman); queued != 1 {
		t.Errorf("queued %d, want the message alone", queued)
	}
}

func wantIdle(t *testing.T, p *Patrol, role string) {
	t.Helper()

	if l := leaderRow(p, role); l.Queued != 0 || l.Running {
		t.Errorf("%s row %+v changed with the foreman's load", role, &l)
	}
}

func TestLeaderLoadKeepsThePublishedSlice(t *testing.T) {
	t.Parallel()

	ctx, p := t.Context(), areaPatrol(t)
	leaderRows(p)

	var before []dashboard.SideLeader

	p.board.View(func(n *dashboard.Board) { before = n.Leaders })

	if _, err := p.areaRuns().Say(ctx, leader.Foreman, "user", "why?"); err != nil {
		t.Fatal(err)
	}

	if !p.publishLeaderLoad(ctx) {
		t.Fatal("no change reported for a queued message")
	}

	for k := range before {
		if before[k].Queued != 0 || before[k].Running {
			t.Errorf("row %+v of the earlier slice changed", &before[k])
		}
	}

	if l := leaderRow(p, leader.Foreman); l.Queued != 1 {
		t.Errorf("foreman row %+v, want 1 queued", &l)
	}
}

func TestTickSettlesLeaderLoad(t *testing.T) {
	t.Parallel()

	ctx, p := t.Context(), areaPatrol(t)
	leaderRows(p)

	run, err := p.areaRuns().Start(ctx, leader.Foreman, area.KindCall, "h", nil)
	if err == nil {
		err = p.areaRuns().SetSession(ctx, run.ID, arearun.SessionName(&run))
	}

	if err != nil {
		t.Fatal(err)
	}

	if !p.publishLeaderLoad(ctx) || !leaderRow(p, leader.Foreman).Running {
		t.Fatal("an open run is not shown")
	}

	if err = p.areaRunner().Tick(ctx, false); err != nil {
		t.Fatal(err)
	}

	if l := leaderRow(p, leader.Foreman); l.Running {
		t.Errorf("foreman row %+v still running after the tick settled its run", &l)
	}
}

func ids(list []dashboard.SideStuck) []int64 {
	out := make([]int64, 0, len(list))
	for _, s := range list {
		out = append(out, s.ID)
	}

	return out
}

type heldSet struct {
	reasons      map[int64]string
	issues       []int64
	part, review int64
}

// fileHeld files four issues, a part and a review and holds them, an unknown id and a multi-line reason among them.
func fileHeld(ctx context.Context, t *testing.T, p *Patrol) heldSet {
	t.Helper()

	file := func(n *tracker.NewItem) int64 {
		t.Helper()

		n.Origin, n.Title = tracker.OriginUser, "t"

		id, err := p.tracker.File(ctx, n)
		if err != nil {
			t.Fatal(err)
		}

		return id
	}

	set := heldSet{issues: make([]int64, 0, 4)}
	for range 4 {
		set.issues = append(set.issues, file(&tracker.NewItem{Category: tracker.CategoryBug}))
	}

	set.part = file(&tracker.NewItem{Kind: tracker.KindPart, Task: "T-1", Name: "a", Repo: "r", Branch: "b"})
	set.review = file(&tracker.NewItem{Kind: tracker.KindReview, Repo: "r"})
	set.reasons = map[int64]string{set.part: "part reason", set.review: "review reason", set.review + 100: "gone",
		set.issues[0]: "first line\nsecond line"}

	for _, id := range set.issues[1:] {
		set.reasons[id] = strings.Repeat("é", 300)
	}

	return set
}

func TestIssueDiffShowsTheLocalChange(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	repo, run, _ := buildRepo(t)
	run("branch", "-M", "main")

	dir := t.TempDir()
	pp := &paths.Paths{Root: repo, Work: filepath.Join(repo, "_work"), Local: filepath.Join(dir, "local"), DB: filepath.Join(dir, "patrol.db")}
	rn := issueflow.Build(pp, nil, nil, &issueflow.Config{})

	if err := os.MkdirAll(filepath.Join(pp.Local, "claude"), 0o750); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(pp.Local, "claude", "a.md"), []byte("old\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	ident := []string{"-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false"}

	for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"add", "-A"}, append(ident, "commit", "-q", "-m", "seed")} {
		if _, err := proc.Git(ctx, pp.Local, args...); err != nil {
			t.Fatal(err)
		}
	}

	run("worktree", "add", "-B", issueflow.Branch(5), rn.Worktree(5), "main")

	proposed := filepath.Join(rn.ItemDir(5), "local", "claude")
	if err := os.MkdirAll(proposed, 0o750); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(proposed, "a.md"), []byte("new\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	diff, err := desk{p: &Patrol{manifest: testManifest(), cfg: &Config{Tuning: *DefaultTuning()}, runner: rn, paths: pp}}.IssueDiff(ctx, 5)
	if err != nil {
		t.Fatal(err)
	}

	for _, want := range []string{"diff --git a/local/claude/a.md b/local/claude/a.md", "-old", "+new"} {
		if !strings.Contains(diff.Patch, want) {
			t.Errorf("issue diff lacks %q:\n%s", want, diff.Patch)
		}
	}
}

func TestLandedDiffOfALocalOnlyLandShowsTheLocalCommit(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	p := pauseTestPatrol(t)
	p.tracker = tracker.New(p.db)
	p.paths.Local = filepath.Join(p.paths.Root, "local")
	p.runner = issueflow.Build(p.paths, p.tracker, nil, &issueflow.Config{})

	sha := seedLocalRepo(ctx, t, p.paths.Local)

	id := landLocalOnly(ctx, t, p, sha)

	diff, err := landedDiff(ctx, p, id, &web.Diff{})
	if err != nil {
		t.Fatal(err)
	}

	for _, want := range []string{"+++ b/local/a.md", "-old", "+new"} {
		if !strings.Contains(diff.Patch, want) {
			t.Errorf("landed diff lacks %q:\n%s", want, diff.Patch)
		}
	}
}

// seedLocalRepo makes dir a repo holding a.md in two commits and returns the last one's short id.
func seedLocalRepo(ctx context.Context, t *testing.T, dir string) string {
	t.Helper()

	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}

	ident := []string{"-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false"}

	if _, err := proc.Git(ctx, dir, "init", "-q", "-b", "main"); err != nil {
		t.Fatal(err)
	}

	for _, text := range []string{"old\n", "new\n"} {
		if err := os.WriteFile(filepath.Join(dir, "a.md"), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}

		for _, args := range [][]string{{"add", "-A"}, append(slices.Clone(ident), "commit", "-q", "-m", "c")} {
			if _, err := proc.Git(ctx, dir, args...); err != nil {
				t.Fatal(err)
			}
		}
	}

	sha, err := proc.Git(ctx, dir, "rev-parse", "--short", "HEAD")
	if err != nil {
		t.Fatal(err)
	}

	return sha
}

// landLocalOnly files an issue that landed only the local/ commit sha.
func landLocalOnly(ctx context.Context, t *testing.T, p *Patrol, sha string) int64 {
	t.Helper()

	id, err := p.tracker.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "rule"})
	if err != nil {
		t.Fatal(err)
	}

	for _, st := range []tracker.State{tracker.StateGroomed, tracker.StateWorking} {
		if err = p.tracker.SetState(ctx, id, tracker.RoleLead, st, tracker.Waiting{}); err != nil {
			t.Fatal(err)
		}
	}

	if err = p.tracker.SetLanded(ctx, id, issueflow.LocalSHAPrefix+sha); err != nil {
		t.Fatal(err)
	}

	if err = os.MkdirAll(p.runner.ItemDir(id), 0o750); err != nil {
		t.Fatal(err)
	}

	if err = os.WriteFile(filepath.Join(p.runner.ItemDir(id), "local-landed"), []byte(sha+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	return id
}
