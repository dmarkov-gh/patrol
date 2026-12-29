package patrol

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"patrol/internal/config"
	"patrol/internal/dashboard"
	"patrol/internal/issueflow"
	"patrol/internal/paths"
	"patrol/internal/proc"
	"patrol/internal/proposal"
	"patrol/internal/repocfg"
	"patrol/internal/store/storetest"
	"patrol/internal/tasks"
	"patrol/internal/tracker"
	"patrol/internal/web"
)

func proposalPatrol(t *testing.T) (p *Patrol, root string) {
	t.Helper()

	dir := t.TempDir()

	db, err := storetest.Open(t, &paths.Paths{Root: dir, DB: filepath.Join(dir, "patrol.db")})
	if err != nil {
		t.Fatal(err)
	}

	root = filepath.Join(dir, "home")
	if err = os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}

	p = &Patrol{manifest: testManifest(), cfg: &Config{Tuning: *DefaultTuning()}, web: &web.Server{}, db: db}
	p.SetProposals(proposal.New(db), func(*proposal.Proposal) proposal.Hooks { return proposal.Hooks{Check: proposal.CheckJSON} })

	return p, root
}

func TestProposalRowsCarryThePatch(t *testing.T) {
	t.Parallel()

	p, root := proposalPatrol(t)
	ctx := t.Context()

	if _, err := p.proposals.Add(ctx, &proposal.Draft{Task: "A-1", Author: "A-1", Target: proposal.Plain, Root: root,
		Path: "settings.json", Why: "allow it", Data: []byte(`{"a":1}`)}); err != nil {
		t.Fatal(err)
	}

	if rows, rerr := p.proposalRows(ctx, proposal.Filter{Task: "A-1"}); len(rows) != 1 || !strings.Contains(rows[0].Patch, `+{"a":1}`) || rows[0].State != string(proposal.Open) {
		t.Fatalf("rows %+v %v", rows, rerr)
	}

	if moves, merr := moveRows(ctx, p.db); merr != nil || len(moves) != 1 || moves[0].Kind != "proposal" {
		t.Errorf("moves %+v %v; want the proposal", moves, merr)
	}
}

// Past design the notice goes to the task's journal and nothing is said; in design it is said.
func TestTellOwnerPastDesignJournals(t *testing.T) {
	t.Parallel()

	for stage, journaled := range map[string]bool{tasks.StageParts: true, tasks.StageDone: true, tasks.StageDesign: false} {
		p, rig := callPatrol(t)

		var said []string

		p.say = func(_ context.Context, target, _, text string) (bool, error) {
			said = append(said, target+": "+text)

			return true, nil
		}

		_, err := p.db.ExecContext(t.Context(), `UPDATE task SET stage = ? WHERE key = 'K-1'`, stage)
		noErr(t, err)

		noErr(t, p.TellOwner(t.Context(), &proposal.Proposal{Task: "K-1"}, "The user applied proposal 1."))

		if got := callJournaled(t, p, "applied proposal 1"); got != journaled || (len(said) == 1) == journaled || len(rig.starts) != 0 {
			t.Errorf("stage %s: journaled %t, said %v", stage, got, said)
		}
	}
}

// A steward issue's config.yml proposal is checked by the lane's build before the land and written with it.
func TestConfigGoesWithTheLand(t *testing.T) {
	t.Parallel()

	p, root := proposalPatrol(t)
	ctx := t.Context()
	cfg := filepath.Join(root, proposal.ConfigFile)
	p.paths = &paths.Paths{Root: root, Work: filepath.Join(t.TempDir(), "_work")}

	writeConfig(t, cfg, "app: {}\n")

	pr, err := p.proposals.Add(ctx, &proposal.Draft{Author: "coder", Issue: 7, Target: proposal.Plain, Root: root,
		Path: proposal.ConfigFile, Why: "rename", Data: []byte("app: {x: 1}\n")})
	noErr(t, err)

	// refused stores that the worktree's build refuses config.yml as it is now, so the file goes with the land.
	refused := func() {
		_, now, cerr := proposal.Current(root, proposal.ConfigFile)
		noErr(t, cerr)
		noErr(t, p.proposals.SetCheck(ctx, pr.ID, "tree", now, false))
	}

	var checked, running []string

	p.buildCheck = func(_ context.Context, dir string, data []byte) error {
		checked = append(checked, dir+" "+string(data))

		return nil
	}
	p.runningCheck = func(_ context.Context, data []byte) error {
		running = append(running, string(data))

		return nil
	}
	p.buildFn = func(context.Context, string) error {
		t.Error("the land built patrol")

		return nil
	}

	refused()

	if err := p.landCheck(ctx, 7, "/lane"); err != nil || len(checked) != 1 || checked[0] != "/lane/app app: {x: 1}\n" {
		t.Fatalf("check %v %q", err, checked)
	}

	writeConfig(t, cfg, "app: {y: 2}\n")
	refused()

	if err := p.landCheck(ctx, 7, "/lane"); !errors.Is(err, errFileMoved) {
		t.Fatalf("a config.yml edited since: %v", err)
	}

	writeConfig(t, cfg, "app: {x: 1}\n")
	refused()

	if err := p.landCheck(ctx, 7, "/lane"); err != nil {
		t.Fatalf("a config.yml holding the proposed bytes: %v", err)
	}

	writeConfig(t, cfg, "app: {}\n")

	if err := p.proposals.Landed(ctx, 7, "abc"); err != nil {
		t.Fatal(err)
	}

	p.filesLanded(ctx, 7)

	if got, _ := os.ReadFile(cfg); string(got) != "app: {x: 1}\n" || !slices.Equal(running, []string{"app: {x: 1}\n"}) {
		t.Fatalf("config.yml %q, running build checked %q", got, running)
	}

	if _, err := os.Lstat(filepath.Join(root, "bin", "patrol")); !os.IsNotExist(err) {
		t.Errorf("the land put a bin/patrol: %v", err)
	}
}

// A landed config.yml the running bin/patrol refuses stays open with a note naming the reload, config.yml as it was.
func TestConfigRefusedByRunningBuildStaysOpen(t *testing.T) {
	t.Parallel()

	p, root := proposalPatrol(t)
	ctx := t.Context()
	cfg := filepath.Join(root, proposal.ConfigFile)
	p.paths = &paths.Paths{Root: root, Work: filepath.Join(t.TempDir(), "_work")}
	p.board = dashboard.NewKeeper("", testManifest(), jobSpecs())
	p.buildCheck = func(context.Context, string, []byte) error { return nil }
	p.runningCheck = func(context.Context, []byte) error { return fmt.Errorf("%w: unknown key x", config.ErrRefused) }
	bin := filepath.Join(root, "bin", "patrol")

	putFile(t, bin, "old\n")
	writeConfig(t, cfg, "app: {}\n")

	_, err := p.proposals.Add(ctx, &proposal.Draft{Author: "coder", Issue: 7, Target: proposal.Plain, Root: root,
		Path: proposal.ConfigFile, Why: "rename", Data: []byte("app: {x: 1}\n")})
	noErr(t, err)
	noErr(t, p.proposals.Landed(ctx, 7, "abc"))

	p.filesLanded(ctx, 7)

	list, err := p.issueFiles(ctx, 7, proposal.Open)
	noErr(t, err)

	if len(list) != 1 || !strings.Contains(list[0].Note, errAfterReload.Error()) || !strings.Contains(list[0].Note, "unknown key x") {
		t.Fatalf("open %+v; want the proposal open with a note naming the reload", list)
	}

	var failed bool

	p.board.View(func(b *dashboard.Board) { failed = b.Problems["files-land"] != nil })

	got, _ := os.ReadFile(cfg)
	old, _ := os.ReadFile(bin)

	if failed || string(got) != "app: {}\n" || string(old) != "old\n" {
		t.Errorf("problem %t, config.yml %q, bin/patrol %q", failed, got, old)
	}

	p.reportRefusedConfig(ctx)
	p.board.View(func(b *dashboard.Board) { failed = b.Problems["files-land"] != nil })

	if !failed {
		t.Error("a build that still refuses at start raised no problem")
	}
}

// A config.yml whose check a stop cuts after the land stays open, without a failure or an install.
func TestStoppedConfigCheckKeepsProposalOpen(t *testing.T) {
	t.Parallel()

	p, root := proposalPatrol(t)
	ctx := t.Context()
	cfg := filepath.Join(root, proposal.ConfigFile)
	p.paths = &paths.Paths{Root: root, Work: filepath.Join(t.TempDir(), "_work")}
	p.board = dashboard.NewKeeper("", testManifest(), jobSpecs())
	p.SetProposals(p.proposals, func(pr *proposal.Proposal) proposal.Hooks {
		return proposal.Hooks{Check: func(ctx context.Context, _ *proposal.Proposal, data []byte) error {
			return p.checkFile(ctx, pr, "/lane", data)
		}}
	})

	checks := 0
	p.buildCheck = func(context.Context, string, []byte) error {
		checks++

		return fmt.Errorf("build /lane/app: %w: signal: interrupt", proc.ErrStopped)
	}
	p.runningCheck = func(context.Context, []byte) error { return nil }

	writeConfig(t, cfg, "app: {}\n")

	_, err := p.proposals.Add(ctx, &proposal.Draft{Author: "coder", Issue: 7, Target: proposal.Plain, Root: root,
		Path: proposal.ConfigFile, Why: "rename", Data: []byte("app: {x: 1}\n")})
	noErr(t, err)
	noErr(t, p.proposals.Landed(ctx, 7, "abc"))

	p.filesLanded(ctx, 7)

	list, err := p.issueFiles(ctx, 7, proposal.Open)
	noErr(t, err)

	if checks != 1 || len(list) != 1 || list[0].Note != "" {
		t.Fatalf("%d checks, open %+v; want the proposal open without a note", checks, list)
	}

	var failed bool

	p.board.View(func(b *dashboard.Board) { failed = b.Problems["files-land"] != nil })

	if got, _ := os.ReadFile(cfg); failed || string(got) != "app: {}\n" {
		t.Errorf("problem %t, config.yml %q", failed, got)
	}
}

func TestLandNames(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	p := &Patrol{manifest: testManifest(), cfg: &Config{Tuning: *DefaultTuning()}, paths: &paths.Paths{Root: root}}
	ctx := t.Context()

	if err := p.landNames(ctx, "commit", "abc"); err == nil || errors.As(err, new(*issueflow.NamesError)) {
		t.Fatalf("a missing script: %v", err)
	}

	script := filepath.Join(root, "scripts", "jobs", "security", "local-names")
	if err := os.MkdirAll(filepath.Dir(script), 0o755); err != nil {
		t.Fatal(err)
	}

	stub := `#!/bin/sh
if [ "$1" = text ]; then arg=$(cat); else arg=$2; fi
case $arg in
clean) exit 0 ;;
hit) echo "$1 holds a name"; exit 1 ;;
mute) echo secret >&2; exit 1 ;;
*) echo "$arg"; exit 2 ;;
esac
`
	if err := os.WriteFile(script, []byte(stub), 0o755); err != nil {
		t.Fatal(err)
	}

	for _, mode := range []string{"commit", "text"} {
		if err := p.landNames(ctx, mode, "clean"); err != nil {
			t.Fatalf("%s clean: %v", mode, err)
		}

		ne, ok := errors.AsType[*issueflow.NamesError](p.landNames(ctx, mode, "hit"))
		if !ok || ne.Lines != mode+" holds a name" {
			t.Fatalf("%s hit: %+v", mode, ne)
		}

		wantNamesFailure(t, p, mode, "mute")
		wantNamesFailure(t, p, mode, "secret")
	}
}

// wantNamesFailure says arg fails the check with a plain error that holds neither stderr nor the checked text.
func wantNamesFailure(t *testing.T, p *Patrol, mode, arg string) {
	t.Helper()

	err := p.landNames(t.Context(), mode, arg)
	if err == nil || errors.As(err, new(*issueflow.NamesError)) || strings.Contains(err.Error(), "secret") {
		t.Fatalf("%s %s: %v", mode, arg, err)
	}
}

func TestFilesLandedHoldsMainLockAgainstAnotherLand(t *testing.T) {
	t.Parallel()

	p, root := proposalPatrol(t)
	ctx := t.Context()
	work := filepath.Join(t.TempDir(), "_work")
	p.paths = &paths.Paths{Root: root, Work: work}
	tree := t.TempDir()
	fileA, fileB := filepath.Join(tree, "a"), filepath.Join(tree, "b")

	writeConfig(t, filepath.Join(root, proposal.ConfigFile), "app: {}\n")

	if _, err := p.proposals.Add(ctx, &proposal.Draft{Author: "coder", Issue: 7, Target: proposal.Plain, Root: root,
		Path: proposal.ConfigFile, Why: "rename", Data: []byte("app: {x: 1}\n")}); err != nil {
		t.Fatal(err)
	}

	if err := p.proposals.Landed(ctx, 7, "abc"); err != nil {
		t.Fatal(err)
	}

	var (
		mu   sync.Mutex
		torn []string
		got  atomic.Bool
	)

	cfg := filepath.Join(root, proposal.ConfigFile)

	pair := func(where string) {
		a, _ := os.ReadFile(fileA)
		b, _ := os.ReadFile(fileB)

		if !bytes.Equal(a, b) {
			mu.Lock()

			torn = append(torn, where+": "+string(a)+"/"+string(b))
			mu.Unlock()
		}
	}

	started := make(chan struct{})

	p.SetProposals(p.proposals, func(*proposal.Proposal) proposal.Hooks {
		return proposal.Hooks{Check: func(context.Context, *proposal.Proposal, []byte) error {
			close(started)

			for range 20 {
				pair("check")
				time.Sleep(10 * time.Millisecond)
			}

			return nil
		}}
	})
	p.runningCheck = func(context.Context, []byte) error {
		pair("running check")

		return nil
	}

	writeConfig(t, fileA, "0")
	writeConfig(t, fileB, "0")

	other := make(chan struct{})

	go func() {
		defer close(other)

		<-started

		unlock, err := issueflow.LockMain(work)
		if err != nil {
			t.Error(err)

			return
		}
		defer unlock()

		got.Store(true)

		if data, _ := os.ReadFile(cfg); string(data) != "app: {x: 1}\n" {
			t.Errorf("another land moved main before config.yml was written: %q", data)
		}

		writeConfig(t, fileA, "1")
		time.Sleep(20 * time.Millisecond)
		writeConfig(t, fileB, "1")
	}()

	p.filesLanded(ctx, 7)
	<-other

	if !got.Load() {
		t.Fatal("the other land never ran")
	}

	if len(torn) > 0 {
		t.Fatalf("saw a half-written tree: %v", torn)
	}
}

func TestFilesLandedWithoutConfigTakesNoMainLock(t *testing.T) {
	t.Parallel()

	p, root := proposalPatrol(t)
	ctx := t.Context()
	work := filepath.Join(t.TempDir(), "_work")
	p.paths = &paths.Paths{Root: root, Work: work}

	if _, err := p.proposals.Add(ctx, &proposal.Draft{Author: "coder", Issue: 8, Target: proposal.Plain, Root: root,
		Path: "a.txt", Why: "note", Data: []byte("x")}); err != nil {
		t.Fatal(err)
	}

	other := filepath.Join(t.TempDir(), "elsewhere")
	noErr(t, os.MkdirAll(other, 0o755))
	writeConfig(t, filepath.Join(other, proposal.ConfigFile), "a: 1\n")

	_, err := p.proposals.Add(ctx, &proposal.Draft{Author: "coder", Issue: 8, Target: proposal.Plain, Root: other,
		Path: proposal.ConfigFile, Why: "another program's", Data: []byte("a: 2\n")})
	noErr(t, err)

	noErr(t, p.proposals.Landed(ctx, 8, "abc"))

	unlock, err := issueflow.LockMain(work)
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()

	done := make(chan struct{})

	go func() {
		defer close(done)

		p.filesLanded(ctx, 8)
	}()

	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("filesLanded waited for the main lock")
	}

	if got, _ := os.ReadFile(filepath.Join(root, "a.txt")); string(got) != "x" {
		t.Fatalf("a.txt %q", got)
	}

	if got, _ := os.ReadFile(filepath.Join(other, proposal.ConfigFile)); string(got) != "a: 2\n" {
		t.Errorf("a config.yml outside patrol's root %q, want it written by the land", got)
	}
}

// laneIssue is a patrol whose issue 5 has a lane on a repo that tracks CLAUDE.md.
func laneIssue(t *testing.T) (p *Patrol, root string) {
	t.Helper()

	repo, run, write := buildRepo(t)
	run("branch", "-M", "main")
	write("CLAUDE.md")

	pp := &paths.Paths{Root: repo, Work: filepath.Join(repo, "_work"), DB: filepath.Join(t.TempDir(), "patrol.db")}

	db, err := storetest.Open(t, pp)
	if err != nil {
		t.Fatal(err)
	}

	rn := issueflow.Build(pp, nil, nil, &issueflow.Config{})
	run("worktree", "add", "-B", issueflow.Branch(5), rn.Worktree(5), "main")

	p = &Patrol{manifest: testManifest(), cfg: &Config{Tuning: *DefaultTuning()}, runner: rn, paths: pp}
	p.SetProposals(proposal.New(db), func(*proposal.Proposal) proposal.Hooks { return proposal.Hooks{} })

	return p, repo
}

func TestIssueDiffMarksTheLaneProposal(t *testing.T) {
	t.Parallel()

	p, repo := laneIssue(t)
	ctx := t.Context()

	if _, err := p.proposals.Add(ctx, &proposal.Draft{Issue: 5, Author: "item:5:coder:1", Target: proposal.Lane, Root: repo,
		Path: "CLAUDE.md", Why: "say it once", Data: []byte("new\n")}); err != nil {
		t.Fatal(err)
	}

	writeConfig(t, filepath.Join(p.runner.Worktree(5), "CLAUDE.md"), "new\n")

	diff, err := desk{p: p}.IssueDiff(ctx, 5)
	if err != nil {
		t.Fatal(err)
	}

	if len(diff.Proposed) != 1 {
		t.Fatalf("proposed %+v", diff.Proposed)
	}

	got := diff.Proposed[0]
	got.At = 0

	if !strings.Contains(got.Patch, "+new") || got.Current == "" {
		t.Errorf("row carries no patch or current: %+v", got)
	}

	got.Patch, got.Current = "", ""

	want := web.Proposal{ID: got.ID, Owner: "issue:5", Author: "item:5:coder:1", Target: "lane", Path: "CLAUDE.md",
		File: "CLAUDE.md", Why: "say it once", State: "waiting"}
	if got != want {
		t.Errorf("row %+v", got)
	}

	if n := strings.Count(diff.Patch, "diff --git a/CLAUDE.md b/CLAUDE.md"); n != 1 || !strings.Contains(diff.Patch, "+new") {
		t.Errorf("patch has the file %d times:\n%s", n, diff.Patch)
	}
}

func TestIssueDiffCountsTheLaneAgainstMainsTip(t *testing.T) {
	t.Parallel()

	p, repo := laneIssue(t)
	ctx := t.Context()

	writeConfig(t, filepath.Join(repo, "CLAUDE.md"), "main moved\n")
	writeConfig(t, filepath.Join(repo, "README.md"), "only main\n")

	for _, args := range [][]string{{"add", "CLAUDE.md", "README.md"}, {"commit", "-qm", "move"}} {
		if _, err := proc.Git(ctx, repo, append([]string{"-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false"},
			args...)...); err != nil {
			t.Fatal(err)
		}
	}

	writeConfig(t, filepath.Join(p.runner.Worktree(5), "CLAUDE.md"), "lane\n")

	diff, err := desk{p: p}.IssueDiff(ctx, 5)
	if err != nil {
		t.Fatal(err)
	}

	if !strings.Contains(diff.Patch, "-main moved") || strings.Contains(diff.Patch, "README.md") {
		t.Errorf("lane patch against main's tip:\n%s", diff.Patch)
	}
}

func TestIssueDiffListsAFileOutsideGit(t *testing.T) {
	t.Parallel()

	p, _ := laneIssue(t)
	ctx := t.Context()
	home := t.TempDir()

	writeConfig(t, filepath.Join(home, proposal.ConfigFile), "app: {}\n")

	pr, err := p.proposals.Add(ctx, &proposal.Draft{Issue: 5, Author: "coder", Target: proposal.Plain, Root: home,
		Path: proposal.ConfigFile, Why: "rename", Data: []byte("app: {x: 1}\n")})
	if err != nil {
		t.Fatal(err)
	}

	diff, err := desk{p: p}.IssueDiff(ctx, 5)
	if err != nil {
		t.Fatal(err)
	}

	label := proposal.Label(pr.Display())
	if len(diff.Proposed) != 1 || diff.Proposed[0].Target != "file" || diff.Proposed[0].File != label || diff.Proposed[0].Patch != "" {
		t.Fatalf("proposed %+v", diff.Proposed)
	}

	for _, want := range []string{"diff --git a/" + label + " b/" + label, "-app: {}", "+app: {x: 1}"} {
		if !strings.Contains(diff.Patch, want) {
			t.Errorf("patch lacks %q:\n%s", want, diff.Patch)
		}
	}
}

var errRefused = errors.New("no way")

func TestIssueDiffCarriesWhyTheLandDidNotWriteAFile(t *testing.T) {
	t.Parallel()

	p, _ := laneIssue(t)
	ctx := t.Context()
	home := t.TempDir()
	refuse := proposal.Hooks{Check: func(context.Context, *proposal.Proposal, []byte) error { return errRefused }}

	p.SetProposals(p.proposals, func(*proposal.Proposal) proposal.Hooks { return refuse })
	writeConfig(t, filepath.Join(home, "a.txt"), "old\n")

	if _, err := p.proposals.Add(ctx, &proposal.Draft{Issue: 5, Author: "coder", Target: proposal.Plain, Root: home,
		Path: "a.txt", Why: "rename", Data: []byte("new\n")}); err != nil {
		t.Fatal(err)
	}

	if err := p.proposals.Landed(ctx, 5, "abc"); err != nil {
		t.Fatal(err)
	}

	p.filesLanded(ctx, 5)

	diff, err := desk{p: p}.IssueDiff(ctx, 5)
	if err != nil {
		t.Fatal(err)
	}

	if len(diff.Proposed) != 1 || diff.Proposed[0].State != "open" || !strings.Contains(diff.Proposed[0].Failed, "no way") ||
		diff.Proposed[0].Error != "" {
		t.Fatalf("proposed %+v", diff.Proposed)
	}
}

func TestEntriesLeftByTheLandAreWrittenAtStart(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	p := pauseTestPatrol(t)
	p.paths.Local = filepath.Join(p.paths.Root, "local")
	p.paths.Work = t.TempDir()
	p.SetProposals(proposal.New(p.db), func(*proposal.Proposal) proposal.Hooks {
		return proposal.Hooks{Check: func(context.Context, *proposal.Proposal, []byte) error { return errRefused }}
	})

	if err := os.MkdirAll(p.paths.Local, 0o750); err != nil {
		t.Fatal(err)
	}

	lands := runnerLands{p}
	if lands.CheckLocal(repocfg.EntriesFile, []byte("a/b:\n  no_such_key: 1\n")) == nil {
		t.Fatal("an unknown key was accepted")
	}

	file := filepath.Join(p.paths.Local, repocfg.EntriesFile)
	writeConfig(t, file, "old\n")

	add := func(issue int64, direct bool) int64 {
		t.Helper()

		pr, err := p.proposals.Add(ctx, &proposal.Draft{Issue: issue, Author: "coder", Target: proposal.Local, Root: p.paths.Local,
			Path: repocfg.EntriesFile, Why: "key", Data: []byte("new\n"), Direct: direct})
		if err != nil {
			t.Fatal(err)
		}

		return pr.ID
	}

	want := func(id int64, state proposal.State, text string) {
		t.Helper()

		pr, err := p.proposals.Get(ctx, id)
		if err != nil {
			t.Fatal(err)
		}

		if got, _ := os.ReadFile(file); pr.State != state || string(got) != text {
			t.Fatalf("proposal %s, file %q", pr.State, got)
		}
	}

	direct := add(0, true)

	p.writePendingEntries(ctx)
	want(direct, proposal.Open, "old\n")

	left := add(5, false)

	if err := p.proposals.Landed(ctx, 5, "abc"); err != nil {
		t.Fatal(err)
	}

	p.writePendingEntries(ctx)
	want(left, proposal.Open, "old\n")

	p.SetProposals(p.proposals, func(*proposal.Proposal) proposal.Hooks { return proposal.Hooks{} })
	p.writePendingEntries(ctx)
	want(left, proposal.Applied, "new\n")
}

func TestLandedDiffKeepsTheAppliedPlainFile(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	p := pauseTestPatrol(t)
	p.tracker = tracker.New(p.db)
	p.paths.Local = filepath.Join(p.paths.Root, "local")
	p.runner = issueflow.Build(p.paths, p.tracker, nil, &issueflow.Config{})
	p.SetProposals(proposal.New(p.db), func(*proposal.Proposal) proposal.Hooks { return proposal.Hooks{} })
	p.buildCheck = func(context.Context, string, []byte) error { return nil }
	p.runningCheck = func(context.Context, []byte) error { return nil }

	id := landLocalOnly(ctx, t, p, seedLocalRepo(ctx, t, p.paths.Local))
	cfg := filepath.Join(p.paths.Root, proposal.ConfigFile)

	writeConfig(t, cfg, "app: {}\n")

	if _, err := p.proposals.Add(ctx, &proposal.Draft{Issue: id, Author: "coder", Target: proposal.Plain, Root: p.paths.Root,
		Path: proposal.ConfigFile, Why: "rename", Data: []byte("app: {x: 1}\n")}); err != nil {
		t.Fatal(err)
	}

	if err := p.proposals.Landed(ctx, id, "abc"); err != nil {
		t.Fatal(err)
	}

	p.filesLanded(ctx, id)
	writeConfig(t, cfg, "app: {z: 9}\n")

	diff, err := landedDiff(ctx, p, id, &web.Diff{})
	if err != nil {
		t.Fatal(err)
	}

	if len(diff.Proposed) != 1 || diff.Proposed[0].State != "applied" || diff.Proposed[0].Patch != "" {
		t.Fatalf("proposed %+v", diff.Proposed)
	}

	for _, want := range []string{"-app: {}", "+app: {x: 1}"} {
		if !strings.Contains(diff.Patch, want) {
			t.Errorf("landed patch lacks %q:\n%s", want, diff.Patch)
		}
	}

	if strings.Contains(diff.Patch, "z: 9") {
		t.Errorf("landed patch follows the live file:\n%s", diff.Patch)
	}
}

// A land record retried after a crash runs both callbacks again.
func TestLandedCallbacksRunTwice(t *testing.T) {
	t.Parallel()

	p, root := proposalPatrol(t)
	ctx := t.Context()
	p.paths = &paths.Paths{Root: root, Work: filepath.Join(t.TempDir(), "_work")}
	cfg, plain := filepath.Join(root, proposal.ConfigFile), filepath.Join(root, "a.txt")

	writeConfig(t, cfg, "app: {}\n")

	for path, data := range map[string]string{proposal.ConfigFile: "app: {x: 1}\n", "a.txt": "x"} {
		_, err := p.proposals.Add(ctx, &proposal.Draft{Author: "coder", Issue: 7, Target: proposal.Plain, Root: root,
			Path: path, Why: "note", Data: []byte(data)})
		noErr(t, err)
	}

	checked := 0
	p.runningCheck = func(context.Context, []byte) error {
		checked++

		return nil
	}

	land := func() (states []string) {
		noErr(t, p.proposals.Landed(ctx, 7, "abc"))
		p.issueLanded(ctx, 7)

		list, err := p.proposals.List(ctx, proposal.Filter{Issue: 7})
		noErr(t, err)

		for _, pr := range list {
			states = append(states, fmt.Sprintf("%d %s %q", pr.ID, pr.State, pr.Note))
		}

		for _, f := range []string{cfg, plain} {
			data, rerr := os.ReadFile(f)
			noErr(t, rerr)

			states = append(states, string(data))
		}

		return states
	}

	first := land()
	if checked != 1 || !slices.Contains(first, "app: {x: 1}\n") || !slices.Contains(first, "x") {
		t.Fatalf("first land: running checks %d, %q", checked, first)
	}

	if second := land(); checked != 1 || !slices.Equal(first, second) {
		t.Fatalf("second land: running checks %d, %q; want %q", checked, second, first)
	}
}

func writeConfig(t *testing.T, path, text string) {
	t.Helper()

	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}
