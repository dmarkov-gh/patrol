package patrol

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"patrol/internal/area"
	"patrol/internal/autopilot"
	"patrol/internal/bus"
	"patrol/internal/card"
	"patrol/internal/checks"
	"patrol/internal/dashboard"
	"patrol/internal/dispatch"
	"patrol/internal/features"
	"patrol/internal/jobrun"
	"patrol/internal/journal"
	"patrol/internal/kube/kubetest"
	"patrol/internal/lang"
	"patrol/internal/leader"
	"patrol/internal/mrwatch"
	"patrol/internal/paths"
	"patrol/internal/proc"
	"patrol/internal/release"
	"patrol/internal/roles/rolestest"
	"patrol/internal/rollouts"
	"patrol/internal/scheduler"
	"patrol/internal/session"
	"patrol/internal/store"
	"patrol/internal/store/storetest"
	"patrol/internal/taskitem"
	"patrol/internal/tasks"
	"patrol/internal/testkit"
	"patrol/internal/web"
)

func claimPatrol(t *testing.T, work string) *Patrol {
	t.Helper()

	return &Patrol{manifest: testManifest(), cfg: &Config{Tuning: *DefaultTuning()}, paths: &paths.Paths{Work: work, Run: filepath.Join(work, ".run")}}
}

func TestClaimTwiceRunning(t *testing.T) {
	t.Parallel()

	work := t.TempDir()

	unclaim, err := claimPatrol(t, work).claim(t.Context())
	noErr(t, err)

	defer unclaim()

	_, err = claimPatrol(t, work).claim(t.Context())
	if !errors.Is(err, ErrRunning) {
		t.Fatalf("second claim = %v, want ErrRunning", err)
	}

	data, err := os.ReadFile(filepath.Join(work, ".run", "patrol.pid"))
	noErr(t, err)

	if got := strings.TrimSpace(string(data)); got != strconv.Itoa(os.Getpid()) {
		t.Fatalf("pidfile = %q, want the first pid", got)
	}
}

// Only the claim holder migrates: a second claim leaves the database behind for store.Open to refuse.
func TestClaimStoreMigratesOnlyUnderClaim(t *testing.T) {
	t.Parallel()

	work := t.TempDir()

	loop := func() *Patrol {
		p := claimPatrol(t, work)
		p.paths.DB = filepath.Join(work, ".run", "patrol.db")

		return p
	}

	unclaim, err := loop().claim(t.Context())
	noErr(t, err)

	_, err = loop().claimStore(t.Context())
	if !errors.Is(err, ErrRunning) {
		t.Fatalf("claimStore under a held claim = %v, want ErrRunning", err)
	}

	if _, err = store.Open(loop().paths); !errors.Is(err, store.ErrNeedsMigrate) {
		t.Fatalf("Open after a refused claim = %v, want ErrNeedsMigrate", err)
	}

	unclaim()

	unclaim, err = loop().claimStore(t.Context())
	noErr(t, err)

	defer unclaim()

	db, err := store.Open(loop().paths)
	noErr(t, err)

	_ = db.Close()
}

func TestClaimAfterUnclaim(t *testing.T) {
	t.Parallel()

	work := t.TempDir()

	unclaim, err := claimPatrol(t, work).claim(t.Context())
	noErr(t, err)

	unclaim()
	unclaim()

	unclaim, err = claimPatrol(t, work).claim(t.Context())
	noErr(t, err)

	unclaim()
}

func TestDraftTextsHoldTheGuideText(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	noErr(t, os.MkdirAll(filepath.Join(root, "local"), 0o755))
	noErr(t, os.WriteFile(filepath.Join(root, "local", "style.md"), []byte("Prefer the short word.\n"), 0o600))

	p := &Patrol{manifest: testManifest(), cfg: &Config{Tuning: *DefaultTuning()}, paths: &paths.Paths{Root: root}, text: &lang.Config{Guide: "local/style.md"}}
	if got := p.draftTexts().Guide; got != "Prefer the short word.\n" {
		t.Fatalf("guide %q, want the file's text", got)
	}

	p.text.Guide = "local/missing.md"
	if got := p.draftTexts().Guide; got != "" {
		t.Fatalf("guide %q for a missing file, want none", got)
	}
}

func TestDraftTextsUserGuides(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	noErr(t, os.MkdirAll(filepath.Join(root, "local"), 0o755))

	guides := lang.UserGuide{}

	for _, name := range []string{"patrol", "work", "extra"} {
		noErr(t, os.WriteFile(filepath.Join(root, "local", name+".md"), []byte(name+" guide\n"), 0o600))
		guides[name] = "local/" + name + ".md"
	}

	dirs := map[string]session.Profile{"extra": {ConfigDir: t.TempDir()}}
	p := &Patrol{manifest: testManifest(), cfg: &Config{Tuning: *DefaultTuning()},
		paths:    &paths.Paths{Root: root},
		text:     &lang.Config{UserGuide: guides},
		sessions: session.NewWith(&paths.Paths{Root: root}, nil, rolestest.Must(), nil, &session.Profiles{Dirs: dirs}),
	}

	got := p.draftTexts().User
	for _, name := range []string{"patrol", "work", "extra"} {
		if got[name] != name+" guide\n" {
			t.Errorf("User[%s] = %q", name, got[name])
		}
	}
}

// startPatrol is a Patrol in a root whose only area lacks its agent file; execs collects what startCheck execs.
func startPatrol(t *testing.T, prev bool) (p *Patrol, execs *[][]string) {
	t.Helper()

	root := t.TempDir()

	if prev {
		noErr(t, os.MkdirAll(filepath.Join(root, "bin"), 0o755))
		noErr(t, os.WriteFile(filepath.Join(root, "bin", "patrol.prev"), []byte("#!/bin/sh\n"), 0o755))
	}

	execs = new([][]string)

	p = &Patrol{manifest: testManifest(), paths: &paths.Paths{Root: root}, board: dashboard.NewKeeper("", testManifest(), jobSpecs()), cfg: &Config{Tuning: *DefaultTuning(), Areas: area.Areas{{Agent: "guard"}}}}
	p.execFn = func(bin string, argv, env []string) error {
		*execs = append(*execs, append([]string{bin}, env...), argv)

		return nil
	}

	t.Setenv("CMUX_WORKSPACE_ID", "ws")
	t.Setenv(reloadedEnv, "1")
	t.Setenv(rolledBackEnv, "")

	return p, execs
}

var errNoWorkspace = errors.New("no workspace")

func TestRunClearsDescriptionOnExit(t *testing.T) {
	p, _ := startPatrol(t, false)
	t.Setenv("CMUX_WORKSPACE_ID", "")

	var descs []string

	p.board.SetDescribe(func(_ context.Context, d string) error {
		descs = append(descs, d)

		return errNoWorkspace
	})

	if err := p.Run(t.Context()); !errors.Is(err, ErrNotInCmux) {
		t.Fatalf("Run: %v, want %v", err, ErrNotInCmux)
	}

	if len(descs) == 0 || descs[len(descs)-1] != "" {
		t.Fatalf("descriptions sent %q, want the last one empty", descs)
	}
}

func TestStartCheckRollsBackOnAreasCheckAfterReload(t *testing.T) { //nolint:paralleltest // sets the environment
	p, execs := startPatrol(t, true)
	prev := filepath.Join(p.paths.Root, "bin", "patrol.prev")

	_, err := p.startCheck()
	if !errors.Is(err, area.ErrAreas) {
		t.Fatalf("startCheck: %v, want the areas error", err)
	}

	if len(*execs) != 2 || (*execs)[0][0] != prev || (*execs)[1][0] != prev {
		t.Fatalf("execs %q, want one of %s", *execs, prev)
	}

	if !slices.Contains((*execs)[0][1:], rolledBackEnv+"="+err.Error()) {
		t.Fatalf("env of the exec lacks the reason %q", err)
	}
}

func TestStartCheckRolledBackStartsDespiteAreasCheck(t *testing.T) {
	p, execs := startPatrol(t, true)

	t.Setenv(rolledBackEnv, "areas: guard: gone")

	reason, err := p.startCheck()
	if err != nil || reason != "areas: guard: gone" || len(*execs) != 0 {
		t.Fatalf("startCheck: %q, %v with %d execs, want the reason and none", reason, err, len(*execs))
	}

	if os.Getenv(rolledBackEnv) != "" {
		t.Fatal("rolledBackEnv stayed set")
	}

	p.noteRollback(t.Context(), reason)

	if pr := callProblem(p, failUpdate); pr == nil || !strings.Contains(pr.Text, "rolled back") || !strings.Contains(pr.Text, reason) {
		t.Fatalf("update problem %+v, want the rollback and its reason", pr)
	}
}

func TestStartCheckRolledBackReportsWhenCheckPasses(t *testing.T) {
	p, execs := startPatrol(t, true)
	p.cfg.Areas = nil

	t.Setenv(rolledBackEnv, "areas: guard: gone")

	reason, err := p.startCheck()
	if err != nil || reason != "areas: guard: gone" || len(*execs) != 0 {
		t.Fatalf("startCheck: %q, %v with %d execs, want the reason and none", reason, err, len(*execs))
	}
}

func TestStartCheckNoRollbackWithoutReload(t *testing.T) {
	for name, tc := range map[string]struct {
		prev bool
		env  map[string]string
		want error
	}{
		"no reload":    {true, map[string]string{reloadedEnv: ""}, area.ErrAreas},
		"no previous":  {false, nil, area.ErrAreas},
		"outside cmux": {true, map[string]string{"CMUX_WORKSPACE_ID": ""}, ErrNotInCmux},
	} {
		t.Run(name, func(t *testing.T) {
			p, execs := startPatrol(t, tc.prev)

			for k, v := range tc.env {
				t.Setenv(k, v)
			}

			if _, err := p.startCheck(); !errors.Is(err, tc.want) || len(*execs) != 0 {
				t.Fatalf("startCheck: %v with %d execs, want %v and none", err, len(*execs), tc.want)
			}
		})
	}
}

func TestMRsEvery(t *testing.T) {
	t.Parallel()

	p := &Patrol{manifest: testManifest(), cfg: &Config{Tuning: *DefaultTuning(), Jobs: map[string]JobConfig{
		dispatch.JobMRFlows: {Every: 5 * time.Minute, Busy: time.Minute, Quiet: 15 * time.Minute}}}}

	tests := map[string]struct {
		out  mrwatch.Output
		want time.Duration
	}{
		"CI running": {mrwatch.Output{MRs: []mrwatch.MROut{{Draft: true, Pipeline: new("running")}}}, time.Minute},
		"events":     {mrwatch.Output{Tasks: []mrwatch.TaskOut{{Events: []string{"x"}}}, MRs: []mrwatch.MROut{{Draft: true}}}, time.Minute},
		"all drafts": {mrwatch.Output{MRs: []mrwatch.MROut{{Draft: true, Pipeline: new("success")}}}, 15 * time.Minute},
		"in review":  {mrwatch.Output{MRs: []mrwatch.MROut{{Draft: true}, {Pipeline: new("success")}}}, 5 * time.Minute},
	}

	for name, tt := range tests {
		if got := p.mrsEvery(&tt.out); got != tt.want {
			t.Errorf("%s: %s, want %s", name, got, tt.want)
		}
	}
}

func TestReviewsEvery(t *testing.T) {
	t.Parallel()

	p := &Patrol{manifest: testManifest(), cfg: &Config{Tuning: *DefaultTuning(), Jobs: map[string]JobConfig{
		dispatch.JobReviewMRs: {Every: 15 * time.Minute, Busy: 5 * time.Minute}}}}

	if got := p.reviewsEvery([]dashboard.Review{{Status: dashboard.ReviewNew}, {Status: dashboard.ReviewDone}}); got != 15*time.Minute {
		t.Errorf("none in work: %s", got)
	}

	if got := p.reviewsEvery([]dashboard.Review{{Status: dashboard.ReviewNew}, {Status: dashboard.ReviewAuthor}}); got != 5*time.Minute {
		t.Errorf("waiting for the author: %s", got)
	}
}

func TestReviewsEveryWaitsOnTheMR(t *testing.T) {
	t.Parallel()

	p := &Patrol{manifest: testManifest(), cfg: &Config{Tuning: *DefaultTuning(), Jobs: map[string]JobConfig{
		dispatch.JobReviewMRs: {Every: 15 * time.Minute, Busy: 5 * time.Minute}}}}

	for name, c := range map[string]struct {
		r    dashboard.Review
		busy bool
	}{
		"a new draft":          {dashboard.Review{Status: dashboard.ReviewNew, Draft: true, Pipeline: "success"}, true},
		"a new running pipe":   {dashboard.Review{Status: dashboard.ReviewNew, Pipeline: "running"}, true},
		"a new pending pipe":   {dashboard.Review{Status: dashboard.ReviewNew, Pipeline: "pending"}, true},
		"a new passed pipe":    {dashboard.Review{Status: dashboard.ReviewNew, Pipeline: "success"}, false},
		"a new failed pipe":    {dashboard.Review{Status: dashboard.ReviewNew, Pipeline: "failed"}, true},
		"a new one without CI": {dashboard.Review{Status: dashboard.ReviewNew}, false},
		"a done draft":         {dashboard.Review{Status: dashboard.ReviewDone, Draft: true}, false},
	} {
		want := 15 * time.Minute
		if c.busy {
			want = 5 * time.Minute
		}

		if got := p.reviewsEvery([]dashboard.Review{c.r}); got != want {
			t.Errorf("%s: %s, want %s", name, got, want)
		}
	}
}

func TestNoPipelinesSelect(t *testing.T) {
	t.Parallel()

	base := mrwatch.MR{State: "opened", Key: "T-1", FullSHA: "a", PipelineSHA: "a", Pipeline: new("running")}

	nilPipe, stale, merged, keyless := base, base, base, base
	nilPipe.Pipeline, nilPipe.PipelineSHA = nil, ""
	stale.PipelineSHA = "old"
	merged.State, merged.Pipeline = "merged", nil
	keyless.Key, keyless.Pipeline = "", nil

	for name, tt := range map[string]struct {
		mr   mrwatch.MR
		want bool
	}{
		"current pipeline": {base, false},
		"nil pipeline":     {nilPipe, true},
		"stale pipeline":   {stale, true},
		"merged":           {merged, false},
		"no key":           {keyless, false},
	} {
		if got := noPipeline(&tt.mr); got != tt.want {
			t.Errorf("%s: %v, want %v", name, got, tt.want)
		}
	}
}

// An open draft is undrafted once its pipeline passed on the head, or with no pipeline where the branch runs no CI.
func TestNeedsUndraft(t *testing.T) {
	t.Parallel()

	passed := func(m mrwatch.MR) mrwatch.MR {
		m.State, m.Draft, m.Pipeline, m.PipelineSHA, m.FullSHA = "opened", true, new("success"), "a", "a"

		return m
	}

	running, stale, ready := passed(mrwatch.MR{}), passed(mrwatch.MR{}), passed(mrwatch.MR{})
	running.Pipeline = new("running")
	stale.PipelineSHA = "old"
	ready.Draft = false

	noPipe, closed := passed(mrwatch.MR{}), passed(mrwatch.MR{})
	noPipe.Pipeline, noPipe.PipelineSHA = nil, ""
	closed.Pipeline, closed.State = nil, "closed"

	for name, tt := range map[string]struct {
		mr      mrwatch.MR
		runsCI  bool
		want    bool
		wantAsk bool
	}{
		"passed":              {mr: passed(mrwatch.MR{}), runsCI: true, want: true},
		"running":             {mr: running, runsCI: false},
		"old head":            {mr: stale, runsCI: false},
		"not draft":           {mr: ready, runsCI: false},
		"no pipeline, no CI":  {mr: noPipe, runsCI: false, want: true, wantAsk: true},
		"no pipeline, CI":     {mr: noPipe, runsCI: true, wantAsk: true},
		"closed, no pipeline": {mr: closed, runsCI: false},
	} {
		asked := false

		got := needsUndraft(&tt.mr, func() bool {
			asked = true

			return tt.runsCI
		})
		if got != tt.want || asked != tt.wantAsk {
			t.Errorf("%s: %v asked %v, want %v asked %v", name, got, asked, tt.want, tt.wantAsk)
		}
	}
}

func TestBehind(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	dir := t.TempDir()

	run := func(args ...string) string {
		out, err := proc.Git(ctx, dir, append([]string{"-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false"}, args...)...)
		if err != nil {
			t.Fatal(err)
		}

		return out
	}

	write := func(name string) {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o750); err != nil {
			t.Fatal(err)
		}

		if err := os.WriteFile(filepath.Join(dir, name), []byte(name+t.Name()), 0o600); err != nil {
			t.Fatal(err)
		}

		run("add", ".")
		run("commit", "-m", name)
	}

	run("init", "-q")
	write("app/a.go")

	rev := run("rev-parse", "HEAD")
	if behind(ctx, dir, rev) {
		t.Fatal("same rev is behind")
	}

	write("docs/x.md")

	if behind(ctx, dir, rev) {
		t.Fatal("docs-only commit is behind")
	}

	write("app/b.go")

	if !behind(ctx, dir, rev) {
		t.Fatal("app commit is not behind")
	}

	head := run("rev-parse", "HEAD")

	write("cmux/patrol.js")

	if behind(ctx, dir, head) || !behind(ctx, dir, head, reloadPaths()...) {
		t.Fatal("a sidebar commit must stale the reload, not the binary")
	}

	if behind(ctx, dir, "deadbeef") {
		t.Fatal("unknown rev is behind")
	}
}

func buildRepo(t *testing.T) (dir string, run func(args ...string) string, write func(name string)) {
	t.Helper()

	ctx := t.Context()
	dir = t.TempDir()

	run = func(args ...string) string {
		out, err := proc.Git(ctx, dir, append([]string{"-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false"}, args...)...)
		if err != nil {
			t.Fatal(err)
		}

		return out
	}

	write = func(name string) {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o750); err != nil {
			t.Fatal(err)
		}

		if err := os.WriteFile(filepath.Join(dir, name), []byte(name+t.Name()), 0o600); err != nil {
			t.Fatal(err)
		}

		run("add", ".")
		run("commit", "-m", name)
	}

	run("init", "-q")
	write("app/a.go")

	return dir, run, write
}

func TestBuildStatus(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	dir, run, write := buildRepo(t)
	rev := strings.TrimSpace(run("rev-parse", "HEAD"))

	checkDirty := func(rev string, dirty bool, want string) {
		t.Helper()

		if got := BuildStatus(ctx, dir, rev, dirty); !strings.HasSuffix(got, want) {
			t.Fatalf("status %q, want suffix %q", got, want)
		}
	}
	check := func(rev, want string) {
		t.Helper()
		checkDirty(rev, false, want)
	}

	check(rev, "· current")
	write("docs/x.md")
	check(rev, "· current")
	write("app/b.go")
	check(rev, "1 commit behind under app/, ui/ or cmux/")
	write("ui/c.ts")
	check(rev, "2 commits behind under app/, ui/ or cmux/")
	write("cmux/d.js")
	check(rev, "3 commits behind under app/, ui/ or cmux/")

	rev = strings.TrimSpace(run("rev-parse", "HEAD"))

	if err := os.WriteFile(filepath.Join(dir, "app", "new.go"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}

	check(rev, "· current")
	check("", "no VCS info, not compared")
	checkDirty(rev, true, "dirty build of "+rev[:7]+" · current")

	base := strings.TrimSpace(run("rev-parse", "HEAD~2"))

	checkDirty(base, true, "dirty build of "+base[:7]+" · 2 commits behind under app/, ui/ or cmux/")

	run("reset", "--hard", "HEAD~2")
	check(rev, "not in main's history and differs under app/, ui/ or cmux/")

	if got := BuildStatus(ctx, t.TempDir(), rev, false); got != "main unknown" {
		t.Fatalf("not a repo: %q", got)
	}
}

func TestRunningStatus(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	dir, run, write := buildRepo(t)
	old := strings.TrimSpace(run("rev-parse", "HEAD"))

	write("app/b.go")

	rev := strings.TrimSpace(run("rev-parse", "HEAD"))

	for _, c := range []struct{ name, running, want string }{
		{"same", rev[:7] + " 10-25 10:00", "same build"},
		{"dirty", rev[:7] + "+ 10-25 10:00", "same build"},
		{"dev", "dev", "no VCS info, not compared"},
		{"unknown", "deadbee 10-25 10:00", "build commit unknown here, not compared"},
		{"behind", old[:7] + " 10-25 10:00", "differs from this build · 1 commit behind under app/, ui/ or cmux/"},
	} {
		if got := RunningStatus(ctx, dir, c.running, rev); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

func TestBehindPhrase(t *testing.T) {
	t.Parallel()

	if got := behindPhrase("", errBehindTest); got != "behind under app/, ui/ or cmux/" {
		t.Fatalf("failed count: %q", got)
	}

	if got := behindPhrase("0", errBehindTest); strings.Contains(got, "0 commits") {
		t.Fatalf("failed count prints a number: %q", got)
	}

	if got := behindPhrase("3", nil); got != "3 commits behind under app/, ui/ or cmux/" {
		t.Fatalf("got %q", got)
	}
}

var errBehindTest = errors.New("git failed")

func TestStaleWarning(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	dir, run, write := buildRepo(t)
	rev := strings.TrimSpace(run("rev-parse", "HEAD"))

	if got := StaleWarning(ctx, dir, rev, false); got != "" {
		t.Fatalf("current build warns: %q", got)
	}

	if got := StaleWarning(ctx, dir, rev, true); got != "" {
		t.Fatalf("current dirty build warns: %q", got)
	}

	write("app/b.go")
	write("app/c.go")

	if got := StaleWarning(ctx, dir, rev, false); !strings.Contains(got, "is 2 commits behind under app/, ui/ or cmux/") ||
		!strings.HasSuffix(got, "this call still runs, the next reload rebuilds it") {
		t.Fatalf("warning %q", got)
	}

	if got := StaleWarning(ctx, dir, rev, true); !strings.Contains(got, "this dirty build of "+rev[:7]+" is 2 commits") {
		t.Fatalf("dirty warning %q", got)
	}

	if got := StaleWarning(ctx, dir, "", false); got != "" {
		t.Fatalf("build without VCS warns: %q", got)
	}

	if got := StaleWarning(ctx, t.TempDir(), rev, false); got != "" {
		t.Fatalf("not a repo warns: %q", got)
	}

	head := strings.TrimSpace(run("rev-parse", "HEAD"))

	run("reset", "--hard", "HEAD~2")

	got := StaleWarning(ctx, dir, head, false)

	want := "patrol: this build is not in main's history and differs under app/, ui/ or cmux/; this call still runs, the next reload rebuilds it"
	if got != want {
		t.Fatalf("rewound warning %q", got)
	}
}

func TestAheadOfRewound(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	dir := t.TempDir()

	run := func(args ...string) string {
		out, err := proc.Git(ctx, dir, append([]string{"-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false"}, args...)...)
		if err != nil {
			t.Fatal(err)
		}

		return out
	}

	commit := func(name string) {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o750); err != nil {
			t.Fatal(err)
		}

		if err := os.WriteFile(filepath.Join(dir, name), []byte(name), 0o600); err != nil {
			t.Fatal(err)
		}

		run("add", ".")
		run("commit", "-m", name)
	}

	run("init", "-q")
	commit("app/a.go")

	first := run("rev-parse", "HEAD")

	commit("app/b.go")

	built := run("rev-parse", "HEAD")

	run("reset", "-q", "--hard", first)

	if !behind(ctx, dir, built) {
		t.Fatal("rewound main is not behind")
	}

	ahead := aheadOf(ctx, dir, built)
	if want := []web.AheadCommit{{SHA: first, Subject: "app/a.go"}}; !slices.Equal(ahead, want) {
		t.Fatalf("ahead %v, want %v", ahead, want)
	}

	if _, rest := dashboard.MarkPending(nil, ahead); !slices.Equal(rest, ahead) {
		t.Fatalf("markPending %v, want %v", rest, ahead)
	}
}

func noErr(t *testing.T, err error) {
	t.Helper()

	if err != nil {
		t.Fatal(err)
	}
}

func TestStopLeavesAScriptRunningPastTheBound(t *testing.T) {
	t.Parallel()

	p := stopPatrol(t)
	p.cfg.JobHandoverWait = 300 * time.Millisecond
	p.handPoll = 10 * time.Millisecond
	id, letGo := heldScriptJob(t, p)

	noErr(t, p.sched.RunNow(id))
	testkit.Eventually(t, "the script runs detached", func() bool { return len(openScripts(t, p)) == 1 })

	start := time.Now()

	noErr(t, p.holdJobs(t.Context(), nil))
	noErr(t, p.sched.Stop(t.Context()))

	open := openScripts(t, p)
	if took := time.Since(start); took < p.cfg.JobHandoverWait || took > p.cfg.JobHandoverWait+5*time.Second || len(open) != 1 {
		t.Fatalf("stop took %s with %d open scripts", took, len(open))
	}

	if err := syscall.Kill(open[0].Pid, 0); err != nil {
		t.Fatalf("the stop killed the script: %v", err)
	}

	letGo()

	wantAdopted(t, p, nextStart(t, p), id)
}

func TestQuitDoesNotWaitForJobs(t *testing.T) {
	t.Parallel()

	p := stopPatrol(t)
	p.cfg.JobHandoverWait = time.Minute
	p.handPoll = 10 * time.Millisecond
	stuck := make(chan struct{})

	t.Cleanup(func() { close(stuck) })

	noErr(t, p.sched.Add("go", func() time.Duration { return time.Hour }, func(context.Context) error {
		<-stuck

		return nil
	}))
	noErr(t, p.sched.RunNow("go"))
	testkit.Eventually(t, "the job runs", func() bool { return len(p.sched.Busy()) == 1 })

	p.quitting.Store(true)

	start := time.Now()

	p.waitJobs(t.Context())

	if took := time.Since(start); took > time.Second {
		t.Fatalf("quit waited %s for a job", took)
	}
}

func TestAdoptedJobGetsNoParallelRun(t *testing.T) {
	t.Parallel()

	p := stopPatrol(t)
	marker := filepath.Join(t.TempDir(), "ran")
	id, j := scriptJob(t, p, "touch "+marker+"\n")

	repo := jobrun.NewRepository(p.db)
	row, err := repo.Open(t.Context(), id, "keeper", "store", time.Now())
	noErr(t, err)
	noErr(t, repo.Detach(t.Context(), row, os.Getpid(), t.TempDir(), time.Now().Add(time.Hour)))

	noErr(t, p.runDueJob(t.Context(), "keeper", j))

	var rows int

	noErr(t, p.db.QueryRowContext(t.Context(), `SELECT count(*) FROM job_run WHERE job = ?`, id).Scan(&rows))

	if _, err = os.Stat(marker); err == nil || rows != 1 {
		t.Fatalf("a second run started beside the open one: %d rows, marker %v", rows, err)
	}
}

type runRow struct {
	Owner, Feature, Status, Error string
	Ended                         sql.NullInt64
}

func runRowsOf(t *testing.T, p *Patrol, job string) []runRow {
	t.Helper()

	rows, err := p.db.QueryContext(t.Context(), `SELECT owner, feature, status, error, ended FROM job_run WHERE job = ? ORDER BY id`, job)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()

	var out []runRow

	for rows.Next() {
		var r runRow
		noErr(t, rows.Scan(&r.Owner, &r.Feature, &r.Status, &r.Error, &r.Ended))

		out = append(out, r)
	}

	noErr(t, rows.Err())

	return out
}

func countRows(t *testing.T, p *Patrol, table string) (n int) {
	t.Helper()

	noErr(t, p.db.QueryRowContext(t.Context(), `SELECT count(*) FROM `+table).Scan(&n))

	return n
}

func runScheduled(t *testing.T, p *Patrol, id string, run func(context.Context) error) {
	t.Helper()

	noErr(t, p.job(&scheduledJob{name: id, run: run})(t.Context()))
}

func TestScheduledRunWritesRow(t *testing.T) {
	t.Parallel()

	p := pauseTestPatrol(t)
	runScheduled(t, p, "task-prune", func(context.Context) error { return nil })

	rows := runRowsOf(t, p, "task-prune")
	if len(rows) != 1 || rows[0].Owner != "patrol" || rows[0].Feature != "tasks" ||
		rows[0].Status != "done" || rows[0].Error != "" || !rows[0].Ended.Valid {
		t.Errorf("rows %+v, want one closed done row", rows)
	}
}

func TestFailedRunWritesError(t *testing.T) {
	t.Parallel()

	p := pauseTestPatrol(t)
	runScheduled(t, p, "task-prune", func(context.Context) error { return errors.New("boom") })

	rows := runRowsOf(t, p, "task-prune")
	if len(rows) != 1 || rows[0].Status != "failed" || rows[0].Error != "boom" || !rows[0].Ended.Valid {
		t.Errorf("rows %+v, want one failed row with the error", rows)
	}
}

func TestHeldJobWritesNoRow(t *testing.T) {
	t.Parallel()

	p := pauseTestPatrol(t)
	_, _ = p.reg.Run(t.Context(), time.Now(), true)
	p.feat = map[string]featureState{featureGitlab: {Holder: checks.WorkNet}}

	ran := false
	run := func(context.Context) error {
		ran = true

		return nil
	}

	runScheduled(t, p, dispatch.JobMRFlows, run)

	p.stopping.Store(true)
	runScheduled(t, p, "task-prune", run)

	if ran || countRows(t, p, "job_run") != 0 {
		t.Errorf("a held job ran %v and left %d rows", ran, countRows(t, p, "job_run"))
	}
}

func TestRunWithoutDBStillRuns(t *testing.T) {
	t.Parallel()

	p := &Patrol{manifest: testManifest(), cfg: NewConfig(testManifest()), board: dashboard.NewKeeper("", testManifest(), testSpecs()), sched: scheduler.New(t.Context())}
	ran := false

	runScheduled(t, p, dispatch.JobAwake, func(context.Context) error {
		ran = true

		return nil
	})

	if !ran {
		t.Error("the job did not run without a database")
	}
}

func TestLoopWritesOneRow(t *testing.T) {
	t.Parallel()

	p := pauseTestPatrol(t)
	started := make(chan struct{})
	stop := make(chan struct{})
	done := make(chan struct{})

	go func() {
		defer close(done)

		p.runLoop(t.Context(), "events", func() error {
			close(started)
			<-stop

			return nil
		})
	}()

	<-started

	if rows := runRowsOf(t, p, "events"); len(rows) != 1 || rows[0].Status != "running" || rows[0].Ended.Valid {
		t.Fatalf("rows %+v while the loop runs, want one open row", rows)
	}

	close(stop)
	<-done

	if rows := runRowsOf(t, p, "events"); len(rows) != 1 || rows[0].Status != "done" || !rows[0].Ended.Valid {
		t.Errorf("rows %+v after the loop ended, want one done row", rows)
	}
}

func TestEndLoopsClosesEveryRow(t *testing.T) {
	t.Parallel()

	p := pauseTestPatrol(t)
	ctx, cancel := context.WithCancel(t.Context())

	var up sync.WaitGroup

	for _, id := range []string{"events", dispatch.JobWeb} {
		up.Add(1)
		p.startLoop(ctx, id, func() error {
			up.Done()
			<-ctx.Done()

			return nil
		})
	}

	up.Wait()
	p.endLoops(ctx, cancel)

	for _, id := range []string{"events", dispatch.JobWeb} {
		if rows := runRowsOf(t, p, id); len(rows) != 1 || rows[0].Status != "done" || !rows[0].Ended.Valid {
			t.Errorf("%s rows %+v after the loops ended, want one done row", id, rows)
		}
	}
}

func TestLoopPanicClosesFailed(t *testing.T) {
	t.Parallel()

	p := pauseTestPatrol(t)
	p.runLoop(t.Context(), "events", func() error { panic("loop broke") })

	rows := runRowsOf(t, p, "events")
	if len(rows) != 1 || rows[0].Status != "failed" || !strings.Contains(rows[0].Error, "loop broke") {
		t.Errorf("rows %+v, want one failed row naming the panic", rows)
	}

	var reported bool

	p.board.View(func(b *dashboard.Board) { _, reported = b.Problems["panic:"+"events"] })

	if !reported {
		t.Error("the panic is not reported as a problem")
	}
}

func TestLoopErrorIsNoPanic(t *testing.T) {
	t.Parallel()

	p := pauseTestPatrol(t)
	p.runLoop(t.Context(), dispatch.JobWeb, func() error { return errors.New("listen failed") })

	rows := runRowsOf(t, p, dispatch.JobWeb)
	if len(rows) != 1 || rows[0].Status != "failed" || rows[0].Error != "listen failed" {
		t.Errorf("rows %+v, want one failed row", rows)
	}

	p.board.View(func(b *dashboard.Board) {
		if len(b.Problems) != 0 {
			t.Errorf("a returned error was reported as a panic: %+v", b.Problems)
		}
	})
}

func TestLostOnStart(t *testing.T) {
	t.Parallel()

	p := pauseTestPatrol(t)
	ctx := t.Context()

	_, err := p.db.ExecContext(ctx, `INSERT INTO job_run (job, owner, feature, started) VALUES ('web', 'patrol', 'patrol', 1)`)
	noErr(t, err)

	p.markLost(ctx)
	p.runLoop(ctx, dispatch.JobWeb, func() error { return nil })

	rows := runRowsOf(t, p, dispatch.JobWeb)
	if len(rows) != 2 || rows[0].Status != "lost" || !rows[0].Ended.Valid || rows[1].Status != "done" {
		t.Errorf("rows %+v, want the old row lost and the new one done", rows)
	}
}

// openRunRows inserts an open run of each loop, of a Go job and of a detached script, and returns the script's job.
func openRunRows(t *testing.T, p *Patrol) string {
	t.Helper()

	jobs := append(loopIDs(), dispatch.JobMRFlows)
	for _, job := range jobs {
		_, err := p.db.ExecContext(t.Context(), `INSERT INTO job_run (job, owner, feature, started) VALUES (?, 'patrol', 'patrol', 1)`, job)
		noErr(t, err)
	}

	const script = "store/check"

	_, err := p.db.ExecContext(t.Context(), `INSERT INTO job_run (job, owner, feature, started, pid) VALUES (?, 'keeper', 'patrol', 1, 42)`, script)
	noErr(t, err)

	return script
}

func TestMarkLostOnReloadClosesLoops(t *testing.T) {
	t.Setenv(reloadedEnv, "1")

	p := pauseTestPatrol(t)
	script := openRunRows(t, p)
	before := time.Now().Unix()

	p.markLost(t.Context())

	after := time.Now().Unix()

	for _, job := range loopIDs() {
		rows := runRowsOf(t, p, job)
		if len(rows) != 1 || rows[0].Status != "done" || rows[0].Ended.Int64 < before || rows[0].Ended.Int64 > after {
			t.Errorf("%s rows %+v, want one done run ended at the start", job, rows)
		}
	}

	wantRunStatus(t, p, dispatch.JobMRFlows, "lost")
	wantRunStatus(t, p, script, "running")
}

func wantRunStatus(t *testing.T, p *Patrol, job, status string) {
	t.Helper()

	if rows := runRowsOf(t, p, job); len(rows) != 1 || rows[0].Status != status {
		t.Errorf("%s rows %+v, want %s", job, rows, status)
	}
}

func TestMarkLostAfterCrashLosesLoops(t *testing.T) {
	t.Setenv(reloadedEnv, "")

	p := pauseTestPatrol(t)
	script := openRunRows(t, p)

	p.markLost(t.Context())

	for _, job := range append(loopIDs(), dispatch.JobMRFlows) {
		wantRunStatus(t, p, job, "lost")
	}

	wantRunStatus(t, p, script, "running")
}

func TestAreasRunDuringStop(t *testing.T) {
	t.Parallel()

	p, ctx := areaPatrol(t), t.Context()
	p.sched = scheduler.New(t.Context())

	_, err := p.areaRuns().Say(ctx, "keeper", "user", "why?")
	noErr(t, err)

	p.stopping.Store(true)
	runScheduled(t, p, dispatch.JobAreas, teamRun(t, p, dispatch.JobAreas))

	if rows := runRowsOf(t, p, dispatch.JobAreas); len(rows) != 1 || rows[0].Status != "done" {
		t.Errorf("rows %+v, want the areas job to run during a stop", rows)
	}

	if n := areaRunCount(t, p, "keeper"); n != 0 {
		t.Errorf("%d area runs started during a stop", n)
	}
}

// agentJobScript writes the executable of one of the keeper's jobs.
func agentJobScript(t *testing.T, p *Patrol, name, body string) {
	t.Helper()

	dir := filepath.Join(p.paths.Root, area.Dir("store"))
	noErr(t, os.MkdirAll(dir, 0o755))
	noErr(t, os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+body+"\n"), 0o755))
}

func agentRuns(t *testing.T, p *Patrol, job string) int {
	t.Helper()

	var n int

	noErr(t, p.db.QueryRowContext(t.Context(), `SELECT count(*) FROM job_run WHERE job = ?`, job).Scan(&n))

	return n
}

func TestAgentJobsSkipStop(t *testing.T) {
	t.Parallel()

	p, ctx := areaPatrol(t), t.Context()
	agentJobScript(t, p, "check-app", "exit 0")

	job := &p.cfg.Areas[0].Jobs[0]

	p.stopping.Store(true)
	noErr(t, p.runAgentJob(ctx, "keeper", job))

	if n := agentRuns(t, p, "store/check-app"); n != 0 {
		t.Fatalf("%d runs while stopping", n)
	}

	p.stopping.Store(false)
	noErr(t, p.runAgentJob(ctx, "keeper", job))

	if n := agentRuns(t, p, "store/check-app"); n != 1 {
		t.Errorf("%d runs, want the one live pass", n)
	}
}

func TestAgentJobWaitsUntilDue(t *testing.T) {
	t.Parallel()

	p, ctx := areaPatrol(t), t.Context()
	agentJobScript(t, p, "check-app", "exit 0")

	job := &p.cfg.Areas[0].Jobs[0]
	started := time.Now().Add(-10 * time.Minute).Unix()

	_, err := p.db.ExecContext(ctx, `INSERT INTO job_run (job, owner, feature, started, ended, status) VALUES ('store/check-app', 'keeper',
		'patrol', ?, ?, 'done')`, started, started+1)
	noErr(t, err)

	noErr(t, p.runAgentJob(ctx, "keeper", job))

	if n := agentRuns(t, p, "store/check-app"); n != 1 {
		t.Fatalf("%d runs, want the one before the restart: its interval has not passed", n)
	}

	job.Every = time.Minute
	noErr(t, p.runAgentJob(ctx, "keeper", job))

	if n := agentRuns(t, p, "store/check-app"); n != 2 {
		t.Errorf("%d runs, want a run once the interval passed", n)
	}
}

func TestSyncJobFaults(t *testing.T) {
	t.Parallel()

	p, ctx := areaPatrol(t), t.Context()
	job := &p.cfg.Areas[0].Jobs[0]

	faults := func() []dashboard.JobFault {
		var out []dashboard.JobFault

		p.board.View(func(b *dashboard.Board) { out = slices.Clone(b.JobFaults) })

		return out
	}

	for i, tc := range []struct {
		body   string
		faults int
	}{{"echo boom >&2; exit 1", 1}, {"echo boom >&2; exit 2", 1}, {"echo found; exit 1", 0}, {"exit 1", 1}, {"exit 0", 0}} {
		agentJobScript(t, p, job.Name, tc.body)
		noErr(t, p.runAgentJobNow(ctx, "keeper", job))

		got := faults()
		if len(got) != tc.faults || (tc.faults == 1 && (got[0].Job != "store/"+job.Name || got[0].Why == "")) {
			t.Fatalf("run %d (%s): faults %+v, want %d", i, tc.body, got, tc.faults)
		}
	}
}

func logJobRuns(t *testing.T, p *Patrol) {
	t.Helper()

	rows, err := p.db.QueryContext(context.WithoutCancel(t.Context()),
		`SELECT job, status, exit, coalesce(error, ''), started, coalesce(ended, 0) FROM job_run ORDER BY id`)
	noErr(t, err)

	defer func() { _ = rows.Close() }()

	for rows.Next() {
		var (
			job, status, msg     string
			exit, started, ended int64
		)

		noErr(t, rows.Scan(&job, &status, &exit, &msg, &started, &ended))
		t.Logf("job_run %s: status %s, exit %d, error %q, started %d, ended %d", job, status, exit, msg, started, ended)
	}

	noErr(t, rows.Err())
}

func TestSlowAgentJobHoldsNoOther(t *testing.T) {
	t.Parallel()

	p := areaPatrol(t)
	p.sched = scheduler.New(t.Context())
	agentJobScript(t, p, "disk", `while [ -e "$0" ]; do sleep 0.1; done`)
	agentJobScript(t, p, "check-app", "exit 0")

	// The detached script outlives Stop and would write into TempDir during its removal.
	t.Cleanup(func() {
		defer func() {
			ctx, cancel := context.WithTimeout(context.WithoutCancel(t.Context()), 10*time.Second)
			defer cancel()

			if err := p.sched.Stop(ctx); err != nil {
				t.Error(err)
			}
		}()

		noErr(t, os.Remove(filepath.Join(p.paths.Root, area.Dir("store"), "disk")))
		testkit.Eventually(t, "the slow job to end", func() bool {
			var n int

			noErr(t, p.db.QueryRowContext(context.WithoutCancel(t.Context()),
				`SELECT count(*) FROM job_run WHERE job = 'store/disk' AND status = 'running'`).Scan(&n))

			return n == 0
		})
	})
	// Registered last to read the rows before the scheduler stops.
	t.Cleanup(func() {
		if t.Failed() {
			logJobRuns(t, p)
		}
	})

	noErr(t, p.scheduleAgentJobs())
	noErr(t, p.sched.RunNow("store/disk"))

	testkit.Eventually(t, "the slow job to start", func() bool { return agentRuns(t, p, "store/disk") == 1 })
	noErr(t, p.sched.RunNow("store/check-app"))
	testkit.Eventually(t, "the other job to finish", func() bool {
		var (
			status, msg string
			exit        int
		)

		err := p.db.QueryRowContext(t.Context(),
			`SELECT status, exit, coalesce(error, '') FROM job_run WHERE job = 'store/check-app'`).Scan(&status, &exit, &msg)
		if errors.Is(err, sql.ErrNoRows) {
			return false
		}

		noErr(t, err)

		if status != "running" && status != "done" {
			t.Fatalf("the other job ended %s: exit %d, error %q", status, exit, msg)
		}

		return status == "done"
	})

	var running int

	noErr(t, p.db.QueryRowContext(t.Context(), `SELECT count(*) FROM job_run WHERE job = 'store/disk' AND status = 'running'`).Scan(&running))

	if running != 1 {
		t.Errorf("the slow job is not running while the other finished: %d", running)
	}
}

func TestAgentJobFailureKeepsBanner(t *testing.T) {
	t.Parallel()

	p := areaPatrol(t)

	_, err := p.db.ExecContext(t.Context(), `DROP TABLE job_run`)
	noErr(t, err)

	if err = p.runAgentJob(t.Context(), "keeper", &p.cfg.Areas[0].Jobs[0]); err == nil {
		t.Fatal("a failed write is no error")
	}

	var banner bool

	p.board.View(func(b *dashboard.Board) { _, banner = b.Problems["job:store/check-app"] })

	if !banner {
		t.Error("the job banner is gone")
	}
}

func TestJobSubscriptionsAreSeededWhateverTheSubscriptionsSwitch(t *testing.T) {
	t.Parallel()

	p, ctx := areaPatrol(t), t.Context()
	p.cfg.Areas[0].NoSubscriptions = true

	for range 2 {
		noErr(t, p.seedJobSubscriptions(ctx))
	}

	list, err := p.areaRuns().Bus().SubscriptionsOf(ctx, "keeper")
	if err != nil || len(list) != 1 || !list[0].Fixed {
		t.Fatalf("subscriptions %+v %v", list, err)
	}

	out := area.Output{Unsubscribe: []int64{list[0].ID}}
	if o := p.carryOut(ctx, &area.Run{Area: "keeper", Kind: area.KindDeep, Output: out}); len(o.Errors) != 1 {
		t.Errorf("an area with subscriptions off closed its job subscription: %+v", o)
	}

	if list, err = p.areaRuns().Bus().SubscriptionsOf(ctx, "keeper"); err != nil || len(list) != 1 {
		t.Errorf("subscriptions after the refused close %+v %v", list, err)
	}
}

// releasesProbe registers a releases job that reports each run on the returned channel.
func releasesProbe(t *testing.T, p *Patrol) chan struct{} {
	t.Helper()

	ran := make(chan struct{}, 8)

	noErr(t, p.sched.Add(dispatch.JobReleaseRows, func() time.Duration { return time.Hour }, func(context.Context) error {
		ran <- struct{}{}

		return nil
	}))

	return ran
}

// seedMerged creates a merged task with a closed Jira issue and a card without open items.
func seedMerged(t *testing.T, p *Patrol, key string) {
	t.Helper()

	ctx := t.Context()

	p.sessions = session.New(p.paths, p.db).WithRoles(rolestest.Must())
	p.tasks = tasks.New(p.paths, p.db, p.sessions, nil, p.cards)

	noErr(t, p.cards.Create(ctx, &card.Card{Key: key, Title: "t", Status: "Done"}, "## Next\n"))

	_, err := p.db.ExecContext(ctx, `UPDATE task SET stage = ? WHERE key = ?`, tasks.StageRelease, key)
	noErr(t, err)

	_, err = p.db.ExecContext(ctx, `INSERT INTO jira_issue (key, status, summary, open) VALUES (?, 'Done', 's', 0)`, key)
	noErr(t, err)
}

// purgeDone reads the cache, not the board, which can still show the old status.
func TestPurgeDoneUsesCache(t *testing.T) {
	t.Parallel()

	p := pauseTestPatrol(t)
	ctx := t.Context()

	seedMerged(t, p, "DEMO-1")

	_, err := proc.Git(ctx, p.paths.Work, "init", "-q")
	noErr(t, err)

	_, err = p.db.ExecContext(ctx, `UPDATE jira_issue SET status = 'Finished' WHERE key = 'DEMO-1'`)
	noErr(t, err)

	old := "In Progress"

	p.board.Update(func(n *dashboard.Board) {
		n.Statuses.Done = []string{"Finished"}
		n.Tasks = []tasks.Task{{Key: "DEMO-1", Card: true, Status: &old}}
	})

	p.purgeDone(ctx)

	if _, err := p.cards.Read(ctx, "DEMO-1"); err == nil {
		t.Error("card still exists after purge")
	}

	p.board.View(func(n *dashboard.Board) {
		if len(n.Tasks) != 0 {
			t.Errorf("board still lists %d tasks", len(n.Tasks))
		}
	})
}

func TestJiraRefreshDoesNotPurge(t *testing.T) {
	t.Parallel()

	p := pauseTestPatrol(t)
	ctx := t.Context()

	seedMerged(t, p, "DEMO-1")

	_, err := proc.Git(ctx, p.paths.Work, "init", "-q")
	noErr(t, err)

	_, err = p.db.ExecContext(ctx, `UPDATE jira_issue SET status = 'Finished' WHERE key = 'DEMO-1'`)
	noErr(t, err)

	old := "In Progress"

	p.board.Update(func(n *dashboard.Board) {
		n.Statuses.Done = []string{"Finished"}
		n.Tasks = []tasks.Task{{Key: "DEMO-1", Card: true, Status: &old}}
	})

	p.pilot = autopilot.New(p.paths, p.db, p.cards, p.tasks, nil, nil, nil)

	noErr(t, p.refreshJiraTasks(ctx))

	if _, err := p.cards.Read(ctx, "DEMO-1"); err != nil {
		t.Errorf("card gone after the jira refresh: %v", err)
	}
}

func TestRefusedReleaseRunsReleases(t *testing.T) {
	t.Parallel()

	p := pauseTestPatrol(t)
	ran := releasesProbe(t, p)

	seedMerged(t, p, "DEMO-1")
	_, err := p.tasks.AddItem(t.Context(), "DEMO-1", &taskitem.Item{Text: "ship it"})
	noErr(t, err)

	if err = p.endTask(t.Context(), dispatch.CmdRelease, "DEMO-1"); !errors.Is(err, tasks.ErrKept) {
		t.Fatalf("release error %v, want kept", err)
	}

	select {
	case <-ran:
	case <-time.After(5 * time.Second):
		t.Fatal("a refused release did not run the releases job")
	}
}

func TestCardChangeRunsReleases(t *testing.T) {
	t.Parallel()

	p := pauseTestPatrol(t)
	ctx := t.Context()
	ran := releasesProbe(t, p)

	seedMerged(t, p, "DEMO-1")

	check := func() {
		t.Helper()

		list, err := p.tasks.List(ctx)
		noErr(t, err)

		p.refreshHolds(ctx, list)
	}

	file := filepath.Join(p.paths.Work, "tasks", "DEMO-1", "task.md")

	// The first run only records.
	check()
	check()

	later := time.Now().Add(time.Minute)

	noErr(t, os.WriteFile(file, []byte("## Next\n\n- [ ] ship it\n"), 0o600))
	noErr(t, os.Chtimes(file, later, later))
	check()

	select {
	case <-ran:
	case <-time.After(5 * time.Second):
		t.Fatal("a card edit did not run the releases job")
	}

	check()

	_, err := p.rollouts.Open(ctx, &rollouts.Deploy{Repo: "r", Service: "svc", Env: "prod", Ref: "v1", SHA: "abc"},
		[]rollouts.MR{{Key: "DEMO-1", URL: "u1"}}, time.Now())
	noErr(t, err)
	check()

	select {
	case <-ran:
	case <-time.After(5 * time.Second):
		t.Fatal("a started rollout did not run the releases job")
	}

	check()

	// Stop waits for the runs, so the count is final.
	noErr(t, p.sched.Stop(ctx))

	if len(ran) != 0 {
		t.Errorf("%d extra releases runs on unchanged tasks", len(ran))
	}
}

// nudgeRig is a Patrol over a fake cmux whose inbox is the file inbox and whose calls land in the file calls.
type nudgeRig struct {
	p     *Patrol
	ctx   context.Context //nolint:containedctx // a test rig: the context that names the fake cmux
	dir   string
	inbox string
	calls string
	db    *sql.DB
}

func newNudgeRig(t *testing.T, queued ...string) *nudgeRig {
	t.Helper()

	dir := t.TempDir()
	r := &nudgeRig{dir: dir, inbox: filepath.Join(dir, "inbox.json"), calls: filepath.Join(dir, "calls.log")}
	script := "#!/bin/sh\n[ \"$1 $2\" = \"agent inbox\" ] && cat '" + r.inbox + "'\necho \"$@\" >> '" + r.calls + "'\nexit 0\n"

	r.ctx = testkit.FakeBin(t.Context(), t, "cmux", script)

	t.Setenv("HOME", dir)
	r.queue(t, queued...)

	pp := &paths.Paths{Root: dir, Work: filepath.Join(dir, "_work"), Run: filepath.Join(dir, ".run"), DB: filepath.Join(dir, "patrol.db")}

	db, err := storetest.Open(t, pp)
	noErr(t, err)

	sessions := session.New(pp, db).WithRoles(rolestest.Must())
	r.db = db
	cfg := &Config{Tuning: *DefaultTuning()}
	cfg.QueuedGrace = time.Minute
	r.p = &Patrol{manifest: testManifest(), cfg: cfg, sessions: sessions, tasks: tasks.New(pp, db, sessions, nil, nil), board: dashboard.NewKeeper("", testManifest(), jobSpecs())}

	return r
}

// handOver logs a message patrol handed to KEY and back-dates it by age.
func (r *nudgeRig) handOver(t *testing.T, age time.Duration) {
	t.Helper()

	r.p.sessions.Sent(t.Context(), "KEY", patrolName, "pipeline passed")

	_, err := r.db.ExecContext(t.Context(), `UPDATE delivery SET delivered_at = ?`, time.Now().Add(-age).Unix())
	noErr(t, err)
}

// queue sets the inbox to one queued message per id, all for workspace ws and tab sf.
func (r *nudgeRig) queue(t *testing.T, ids ...string) {
	t.Helper()

	msgs := make([]string, 0, len(ids))
	for _, id := range ids {
		msgs = append(msgs, `{"id":"`+id+`","recipient_workspace_id":"ws","recipient_surface_id":"sf"}`)
	}

	noErr(t, os.WriteFile(r.inbox, []byte(`{"messages":[`+strings.Join(msgs, ",")+`]}`), 0o600))
}

// typed counts the nudges the fake cmux was sent.
func (r *nudgeRig) typed(t *testing.T) int {
	t.Helper()

	data, err := os.ReadFile(r.calls)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}

	return strings.Count(string(data), "send --workspace ws --surface sf "+nudgeText)
}

func (r *nudgeRig) put(t *testing.T, s *session.Session) {
	t.Helper()

	s.Name, s.Kind, s.Task, s.Workspace, s.Surface, s.State = "KEY", session.KindPlanner, "KEY", "ws", "sf", session.StateRunning
	noErr(t, r.p.sessions.Put(t.Context(), s))
}

// idleFor returns the millisecond stamp of d ago.
func idleFor(d time.Duration) int64 { return time.Now().Add(-d).UnixMilli() }

// due makes every open message past its timeout.
func (r *nudgeRig) due(t *testing.T) {
	t.Helper()

	_, err := r.db.ExecContext(t.Context(), `UPDATE delivery SET timeout_at = 1 WHERE transport IN ('queued', 'delivered')`)
	noErr(t, err)
}

// A message an idle session has not read is typed once per timeout, up to the attempt limit; then it is left to the bus job.
func TestRedeliverSessionAttempts(t *testing.T) { //nolint:paralleltest // HOME is process-wide
	r := newNudgeRig(t)
	ctx := r.ctx

	r.put(t, &session.Session{BusyAt: idleFor(2 * time.Hour), IdleAt: idleFor(time.Hour)})
	r.handOver(t, time.Second)
	noErr(t, r.p.redeliver(ctx))

	if m := lastMessage(t, r.db); r.typed(t) != 0 || m.attempts != 0 {
		t.Fatalf("a message younger than the timeout: typed %d, %d attempts", r.typed(t), m.attempts)
	}

	r.handOver(t, 10*time.Minute)

	for want := 1; want <= r.p.cfg.DeliveryAttempts; want++ {
		noErr(t, r.p.redeliver(ctx))
		noErr(t, r.p.redeliver(ctx))

		r.wantAttempt(t, want)
		r.due(t)
	}

	noErr(t, r.p.redeliver(ctx))

	if r.typed(t) != r.p.cfg.DeliveryAttempts || callProblems(r.p) != 0 {
		t.Errorf("after exhaustion: typed %d, %d problems", r.typed(t), callProblems(r.p))
	}
}

// wantAttempt checks that want nudges went out, the newest message counts them and its next one is a timeout away.
func (r *nudgeRig) wantAttempt(t *testing.T, want int) {
	t.Helper()

	m := lastMessage(t, r.db)
	limit := time.Now().Add(r.p.cfg.QueuedGrace).Unix()

	if r.typed(t) != want || m.attempts != want || m.timeoutAt < limit-5 || m.timeoutAt > limit+5 {
		t.Fatalf("attempt %d of message %d: typed %d, %d attempts, timeout_at %d, want about %d", want, m.id, r.typed(t), m.attempts, m.timeoutAt, limit)
	}

	if callProblems(r.p) != 0 {
		t.Fatalf("an alert after attempt %d", want)
	}
}

// A busy session spends no attempt and gets no alert, however old the message and however many attempts it had.
func TestRedeliverBusySpendsNothing(t *testing.T) { //nolint:paralleltest // HOME is process-wide
	r := newNudgeRig(t)
	ctx := r.ctx

	r.put(t, &session.Session{BusyAt: idleFor(time.Minute), IdleAt: idleFor(time.Hour)})
	r.handOver(t, 10*time.Minute)

	for _, attempts := range []int{0, r.p.cfg.DeliveryAttempts} {
		_, err := r.db.ExecContext(ctx, `UPDATE delivery SET attempts = ?, timeout_at = 1`, attempts)
		noErr(t, err)
		noErr(t, r.p.redeliver(ctx))

		if m := lastMessage(t, r.db); r.typed(t) != 0 || m.attempts != attempts || callProblems(r.p) != 0 {
			t.Errorf("attempts %d: typed %d, now %d attempts, %d problems", attempts, r.typed(t), m.attempts, callProblems(r.p))
		}
	}
}

// wantNudgeAfterGrace checks that no nudge goes out while the message is young and exactly one once it is old.
func wantNudgeAfterGrace(t *testing.T, r *nudgeRig) {
	t.Helper()

	ctx := r.ctx

	r.handOver(t, time.Second)

	for range 2 {
		noErr(t, r.p.redeliver(ctx))
	}

	if n := r.typed(t); n != 0 {
		t.Fatalf("typed %d times for a message younger than the grace, want 0", n)
	}

	r.handOver(t, 10*time.Minute)

	for range 2 {
		noErr(t, r.p.redeliver(ctx))

		if n := r.typed(t); n != 1 {
			t.Fatalf("typed %d times for an old message, want 1", n)
		}
	}
}

// A busy_at that a cmux record stamped before the message does not hide the message.
func TestRedeliverInferredBusy(t *testing.T) { //nolint:paralleltest // HOME is process-wide
	r := newNudgeRig(t)
	ctx := r.ctx

	r.put(t, &session.Session{BusyAt: idleFor(2 * time.Hour), IdleAt: idleFor(time.Hour)})

	at := idleFor(30 * time.Minute)
	moved, err := r.p.sessions.TurnSeen(ctx, "KEY", at)
	noErr(t, err)

	if !moved {
		t.Fatal("TurnSeen did not move busy_at")
	}

	r.p.markInferred("KEY", at)

	wantNudgeAfterGrace(t, r)
}

// A cmux record stamped after the hand-over, even in its second, does not hide the message either.
func TestRedeliverInferredBusyAfterDelivery(t *testing.T) { //nolint:paralleltest // HOME is process-wide
	r := newNudgeRig(t)

	r.put(t, &session.Session{BusyAt: idleFor(2 * time.Hour), IdleAt: idleFor(time.Hour)})

	at := idleFor(0)
	moved, err := r.p.sessions.TurnSeen(t.Context(), "KEY", at)
	noErr(t, err)

	if !moved {
		t.Fatal("TurnSeen did not move busy_at")
	}

	r.p.markInferred("KEY", at)

	wantNudgeAfterGrace(t, r)
}

// A busy_at the UserPromptSubmit hook set after the message means the session acted on it.
func TestRedeliverHookBusy(t *testing.T) { //nolint:paralleltest // HOME is process-wide
	r := newNudgeRig(t)
	ctx := r.ctx

	r.put(t, &session.Session{BusyAt: idleFor(2 * time.Hour), IdleAt: idleFor(time.Hour)})
	r.handOver(t, 10*time.Minute)

	r.p.markInferred("KEY", idleFor(30*time.Minute))
	noErr(t, r.p.sessions.Set(ctx, "KEY", map[string]any{"busy_at": idleFor(time.Minute)}))
	noErr(t, r.p.redeliver(ctx))

	if n := r.typed(t); n != 0 {
		t.Errorf("typed %d times into a session a hook saw busy, want 0", n)
	}

	if _, ok := r.p.inferred["KEY"]; ok {
		t.Error("an inferred stamp survived the hook's busy_at")
	}
}

// A session that ended with messages handed to it gets them back in its queue, attempts unchanged.
func TestRedeliverReopensGoneSession(t *testing.T) { //nolint:paralleltest // HOME is process-wide
	r := newNudgeRig(t)
	ctx := r.ctx

	r.put(t, &session.Session{BusyAt: idleFor(2 * time.Hour), IdleAt: idleFor(time.Hour)})
	r.handOver(t, 10*time.Minute)
	noErr(t, r.p.sessions.Ended(ctx, "KEY"))
	noErr(t, r.p.redeliver(ctx))

	if m := lastMessage(t, r.db); m.transport != "queued" || m.attempts != 0 || r.typed(t) != 0 {
		t.Errorf("row %s with %d attempts, typed %d; want it queued, untouched and no nudge", m.transport, m.attempts, r.typed(t))
	}
}

// A gone session's delivered message under the attempt limit goes back to the queue; one at the limit stays delivered.
func TestReopenSkipsSpentDelivery(t *testing.T) { //nolint:paralleltest // HOME is process-wide
	r := newNudgeRig(t)
	ctx := r.ctx

	for attempts, transport := range map[int]string{r.p.cfg.DeliveryAttempts - 1: "queued", r.p.cfg.DeliveryAttempts: "delivered"} {
		r.put(t, &session.Session{BusyAt: idleFor(2 * time.Hour), IdleAt: idleFor(time.Hour)})
		r.handOver(t, 10*time.Minute)

		_, err := r.db.ExecContext(ctx, `UPDATE delivery SET attempts = ?`, attempts)
		noErr(t, err)
		noErr(t, r.p.sessions.Ended(ctx, "KEY"))
		noErr(t, r.p.redeliver(ctx))

		if m := lastMessage(t, r.db); m.transport != transport || callProblems(r.p) != 0 {
			t.Errorf("%d attempts: row %s, %d problems; want %s and none", attempts, m.transport, callProblems(r.p), transport)
		}

		_, err = r.db.ExecContext(ctx, `DELETE FROM delivery`)
		noErr(t, err)
		noErr(t, r.p.redeliver(ctx))
	}
}

// An exhausted message gets no nudge and raises no problem; the bus job fails it, and nothing touches it after.
func TestRedeliverLeavesExhaustedToBus(t *testing.T) { //nolint:paralleltest // HOME is process-wide
	r := newNudgeRig(t)
	ctx := r.ctx

	r.put(t, &session.Session{BusyAt: idleFor(2 * time.Hour), IdleAt: idleFor(time.Hour)})
	r.handOver(t, 10*time.Minute)

	_, err := r.db.ExecContext(ctx, `UPDATE delivery SET attempts = ?, timeout_at = 1`, r.p.cfg.DeliveryAttempts)
	noErr(t, err)
	noErr(t, r.p.redeliver(ctx))

	if m := lastMessage(t, r.db); r.typed(t) != 0 || callProblems(r.p) != 0 || m.transport != "delivered" {
		t.Fatalf("typed %d times, %d problems, row %s; want no nudge, no problem and the row open", r.typed(t), callProblems(r.p), m.transport)
	}

	counts, err := bus.Sweep(ctx, r.db, r.p, bus.SweepLimits{Attempts: r.p.cfg.DeliveryAttempts}, time.Now().Unix())
	noErr(t, err)
	noErr(t, r.p.redeliver(ctx))

	if m := lastMessage(t, r.db); counts[bus.ReasonAttempts] != 1 || m.transport != "failed" || r.typed(t) != 0 {
		t.Errorf("sweep %v, row %s, typed %d; want the row failed and no nudge", counts, m.transport, r.typed(t))
	}
}

// interrupt gives the rig's session a transcript whose last turn an Esc ended.
func (r *nudgeRig) interrupt(t *testing.T) {
	t.Helper()

	s := session.Session{Cwd: "/tmp/a.b/KEY", ClaudeID: "id1"}
	r.put(t, &s)

	ended := time.Now().Add(-5 * time.Minute).UTC().Format(time.RFC3339Nano)
	lines := []string{
		`{"type":"assistant","timestamp":"x","message":{"content":[{"type":"tool_use"}]}}`,
		`{"type":"user","message":{"content":[{"type":"text","text":"[Request interrupted by user for tool use]"}]}}`,
		`{"type":"system","subtype":"turn_duration","timestamp":"` + ended + `"}`,
	}
	path := s.TranscriptPath(filepath.Join(r.dir, ".claude", "projects"))

	noErr(t, os.MkdirAll(filepath.Dir(path), 0o755))
	noErr(t, os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600))
}

// rows counts the session messages of KEY.
func (r *nudgeRig) rows(t *testing.T) (n int) {
	t.Helper()

	noErr(t, r.db.QueryRowContext(t.Context(), `SELECT count(*) FROM delivery WHERE channel = 'session'`).Scan(&n))

	return n
}

// A message cmux lists queued makes its rows due at once after an Esc turn.
func TestRedeliverInterruptedListed(t *testing.T) { //nolint:paralleltest // HOME is process-wide
	r := newNudgeRig(t, "m1")
	r.interrupt(t)
	r.handOver(t, 0)
	noErr(t, r.p.redeliver(r.ctx))

	if m := lastMessage(t, r.db); r.typed(t) != 1 || m.transport != "delivered" || m.attempts != 1 {
		t.Errorf("typed %d times, row %s with %d attempts; want one nudge for the listed message", r.typed(t), m.transport, m.attempts)
	}
}

// An Esc turn leaves the rows it read delivered until marked, so they are nudged.
func TestRedeliverInterruptedKeepsReadRowDelivered(t *testing.T) { //nolint:paralleltest // HOME is process-wide
	r := newNudgeRig(t, "m1")
	r.interrupt(t)
	r.handOver(t, 0)
	noErr(t, r.p.sessions.Read(t.Context(), "KEY"))
	noErr(t, r.p.redeliver(r.ctx))

	if m := lastMessage(t, r.db); r.typed(t) != 1 || m.transport != "delivered" || m.attempts != 1 {
		t.Errorf("typed %d times, row %s with %d attempts; want the row delivered and nudged once", r.typed(t), m.transport, m.attempts)
	}
}

// A message cmux does not list waits for its timeout like any other.
func TestRedeliverInterruptedUnlisted(t *testing.T) { //nolint:paralleltest // HOME is process-wide
	r := newNudgeRig(t)
	r.interrupt(t)
	r.handOver(t, 0)
	noErr(t, r.p.redeliver(r.ctx))

	if r.typed(t) != 0 {
		t.Errorf("typed %d times for a message younger than the timeout, want 0", r.typed(t))
	}
}

// A stop with no delivered message gets one patrol message and one nudge.
func TestRedeliverWindWithoutMessage(t *testing.T) { //nolint:paralleltest // HOME is process-wide
	r := newNudgeRig(t)
	r.interrupt(t)
	noErr(t, r.p.sessions.Set(t.Context(), "KEY", map[string]any{"wind": session.WindHeld}))

	for range 2 {
		noErr(t, r.p.redeliver(r.ctx))
	}

	if m := lastMessage(t, r.db); r.typed(t) != 1 || r.rows(t) != 1 || m.attempts != 1 {
		t.Errorf("typed %d times, %d rows, %d attempts; want one row and one nudge", r.typed(t), r.rows(t), m.attempts)
	}
}

// A service deploys only when prod runs it; stage alone does not count.
func TestDeploysMeansProd(t *testing.T) {
	t.Parallel()

	p := &Patrol{manifest: testManifest(), cfg: &Config{Tuning: *DefaultTuning()}, board: dashboard.NewKeeper("", testManifest(), jobSpecs()), kube: kubetest.Default(nil)}

	if _, known := p.deploys(t.Context(), "group/svc"); known {
		t.Fatal("known before the envs were read")
	}

	p.board.Update(func(n *dashboard.Board) {
		n.Running = map[string]map[string][]release.Runs{"svc": {"stage": {{Version: "1"}}}}
	})

	if deploys, known := p.deploys(t.Context(), "group/svc"); deploys || !known {
		t.Fatalf("stage only: deploys %v, known %v", deploys, known)
	}

	p.board.Update(func(n *dashboard.Board) { n.Running["svc"]["prod"] = []release.Runs{{Version: "1"}} })

	if deploys, _ := p.deploys(t.Context(), "group/svc"); !deploys {
		t.Fatal("prod runs it, not deploys")
	}
}

func TestPaintStepsOwnBudget(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		var later []error

		next := func(ctx context.Context) error {
			later = append(later, ctx.Err())

			return nil
		}
		parent, cancel := context.WithCancel(t.Context())
		cancel()

		err := paintSteps(parent, 100*time.Millisecond,
			paintStep{"slow", func(ctx context.Context) error {
				<-ctx.Done()

				return nil
			}},
			paintStep{"second", next},
			paintStep{"third", next},
		)

		if len(later) != 2 || errors.Join(later...) != nil {
			t.Fatalf("later steps ran on %v", later)
		}

		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("err = %v", err)
		}

		for _, want := range []string{"slow: context deadline exceeded", "slow 100ms", "second 0ms", "third 0ms"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("error lacks %q: %v", want, err)
			}
		}
	})
}

func TestLostConversationNoted(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	pp := &paths.Paths{Root: dir, Work: filepath.Join(dir, "_work"), Run: filepath.Join(dir, ".run"), DB: filepath.Join(dir, "patrol.db")}

	db, err := storetest.Open(t, pp)
	if err != nil {
		t.Fatal(err)
	}

	logPath := filepath.Join(dir, "patrol.log")
	board := dashboard.NewKeeper("", testManifest(), jobSpecs())
	board.SetLog(logPath)

	p := &Patrol{manifest: testManifest(), cfg: &Config{Tuning: *DefaultTuning()}, board: board, tasks: tasks.New(pp, db, session.New(pp, db).WithRoles(rolestest.Must()), nil, card.New(&card.Config{}, pp, db))}
	path := "/cfg/projects/x/old-id.jsonl"

	p.LostConversation(t.Context(), &session.Session{Name: "K-1", Task: "K-1"}, "old-id", path)
	p.LostConversation(t.Context(), &session.Session{Name: "chat-1"}, "chat-id", path)

	events, err := journal.List(t.Context(), db, &journal.Query{Kinds: []string{kindSession}})
	if err != nil {
		t.Fatal(err)
	}

	if len(events) != 1 || events[0].Task != "K-1" {
		t.Fatalf("journal %+v", events)
	}

	data, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}

	for _, want := range []string{"K-1", "old-id", path} {
		if !strings.Contains(events[0].Text, want) {
			t.Errorf("journal lacks %q: %q", want, events[0].Text)
		}

		if !strings.Contains(string(data), want) {
			t.Errorf("patrol log lacks %q: %q", want, data)
		}
	}

	if !strings.Contains(string(data), "chat-1") {
		t.Errorf("patrol log lacks the task-less session: %q", data)
	}
}

func TestAgentJobsSkipSwitchedOffFeature(t *testing.T) {
	t.Parallel()

	p, ctx := areaPatrol(t), t.Context()
	agentJobScript(t, p, "check-app", "exit 0")

	job := &p.cfg.Areas[0].Jobs[0]
	owner := testManifest().OwnerOfScript("keeper", "store/check-app")

	p.feat = map[string]featureState{owner: {OffBy: owner}}

	noErr(t, p.runAgentJob(ctx, "keeper", job))
	noErr(t, p.runAgentJobNow(ctx, "keeper", job))

	if n := agentRuns(t, p, "store/check-app"); n != 0 {
		t.Fatalf("%d runs of a switched-off feature's script", n)
	}

	p.feat = nil
	noErr(t, p.runAgentJob(ctx, "keeper", job))

	if n := agentRuns(t, p, "store/check-app"); n != 1 {
		t.Errorf("%d runs after turning it on, want 1", n)
	}
}

func TestSwitchHidesSidebarRows(t *testing.T) {
	t.Parallel()

	p, ctx := areaPatrol(t), t.Context()
	p.cfg.Features = testManifest().Builtin()
	useOuter(p)

	row := func(name string) (out web.FeatureRow) {
		p.board.View(func(n *dashboard.Board) {
			if i := slices.IndexFunc(n.Features, func(r web.FeatureRow) bool { return r.Name == name }); i >= 0 {
				out = n.Features[i]
			}
		})

		return out
	}

	for _, name := range []string{"issues", "tasks", "reviews"} {
		noErr(t, p.Switch(ctx, "hide "+name))

		if r := row(name); r.Sidebar != web.SidebarHidden || r.OffBy != "" || !features.SidebarHidden(ctx, p.db)[name] {
			t.Errorf("after hide: %s row %q off by %q, stored %v", name, r.Sidebar, r.OffBy, features.SidebarHidden(ctx, p.db))
		}

		noErr(t, p.Switch(ctx, "show "+name))

		if r := row(name); r.Sidebar != web.SidebarShown || len(features.SidebarHidden(ctx, p.db)) != 0 {
			t.Errorf("after show: %s row %q, stored %v", name, r.Sidebar, features.SidebarHidden(ctx, p.db))
		}
	}

	p.board.Update(func(n *dashboard.Board) {
		for i := range n.Features {
			n.Features[i].Live = true
		}

		n.Leaders = []dashboard.SideLeader{{Role: leader.Steward, On: true}, {Role: leader.Foreman, On: true}, {Role: leader.Inspector, On: true}}
		n.Reviews = []dashboard.Review{{ID: "41", URL: "https://h/g/svc/-/merge_requests/7", Title: "A review", Status: dashboard.ReviewNew}}
	})

	rows := func() (out []string) {
		for _, r := range p.sidebarRows(ctx) {
			words := []string{r.Feature, r.Key}

			for _, a := range r.Menu {
				words = append(words, a.Command)
			}

			out = append(out, strings.TrimSpace(strings.Join(words, " ")))
		}

		slices.Sort(out)

		return out
	}

	want := []string{"issues l:steward intake steward off", "reviews l:inspector intake inspector off", "reviews r:41", "tasks l:foreman intake foreman off"}
	if got := rows(); !slices.Equal(got, want) {
		t.Errorf("rows %q, want %q", got, want)
	}

	noErr(t, p.Switch(ctx, "off reviews"))

	if got := rows(); slices.Contains(got, want[1]) || !slices.Contains(got, want[0]) {
		t.Errorf("rows %q with reviews off, want no intake item on its leader's row alone", got)
	}

	if err := p.Switch(ctx, "hide pins"); err == nil {
		t.Error("a feature with nothing in the sidebar was hidden")
	}

	if r := row("pins"); r.Sidebar != "" {
		t.Errorf("pins row has sidebar %q", r.Sidebar)
	}
}

func TestSwitchOffRefusesCoreAndHoldsDependants(t *testing.T) {
	t.Parallel()

	p, ctx := areaPatrol(t), t.Context()
	p.cfg.Features = map[string]Feature{"core": {Class: features.ClassCore}, "x": {}, "y": {Needs: []string{"x"}}}

	if err := p.Switch(ctx, "off core"); err == nil {
		t.Error("a core feature turned off")
	}

	noErr(t, p.Switch(ctx, "off x"))

	var n int

	noErr(t, p.db.QueryRowContext(ctx, `SELECT count(*) FROM feature_off WHERE feature = 'x'`).Scan(&n))

	if n != 1 || !p.switched("x") || !p.switched("y") || p.switched("core") {
		t.Errorf("rows %d, x %v, y %v, core %v, want x and y off, core on", n, p.switched("x"), p.switched("y"), p.switched("core"))
	}

	noErr(t, p.Switch(ctx, "on x"))

	if p.switched("x") || p.switched("y") {
		t.Error("x or y stays off after turning x on")
	}
}
