package issueflow

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"patrol/internal/contract"
	"patrol/internal/devkube"
	"patrol/internal/engine"
	"patrol/internal/flow"
	"patrol/internal/flowtest"
	"patrol/internal/journal"
	"patrol/internal/partflow"
	"patrol/internal/paths"
	"patrol/internal/proposal"
	"patrol/internal/repotest"
	"patrol/internal/session"
	dbstore "patrol/internal/store"
	"patrol/internal/store/storetest"
	"patrol/internal/tasks"
	"patrol/internal/tracker"
)

// gitWorktrees adds a part's worktree off origin/main, as tasks.CreateWorktree does, without a fetch.
type gitWorktrees struct {
	repos string
	db    *sql.DB // takes the base SyncWorktree records
}

func (g gitWorktrees) Worktree(repo, branch string) string {
	return filepath.Join(g.repos, repo, ".claude", "worktrees", branch)
}

func (g gitWorktrees) CreateWorktree(ctx context.Context, repo, branch string) (dir, base string, behind int, err error) {
	dir = g.Worktree(repo, branch)
	if _, serr := os.Stat(dir); serr == nil {
		return dir, "", 0, nil
	}

	args := []string{"-C", filepath.Join(g.repos, repo), "worktree", "add", "-b", branch, dir, "origin/main"}
	if exec.CommandContext(ctx, "git", "-C", filepath.Join(g.repos, repo), "rev-parse", "-q", "--verify", "refs/heads/"+branch).Run() == nil {
		args = []string{"-C", filepath.Join(g.repos, repo), "worktree", "add", dir, branch}
	}

	out, err := exec.CommandContext(ctx, "git", args...).CombinedOutput()
	if err != nil {
		return "", "", 0, fmt.Errorf("%w: %s", err, out)
	}

	return dir, "origin/main", 0, nil
}

func (g gitWorktrees) SyncWorktree(ctx context.Context, repo, branch string) (base, head string, moved bool, err error) {
	return tasks.New(&paths.Paths{Repos: g.repos}, g.db, nil, nil, nil).SyncWorktree(ctx, repo, branch)
}

const partRepo = "grp/svc"

// partRepos gives r a REPOS dir holding a clone of a fresh origin, and the worker settings and brief templates.
func partRepos(t *testing.T, r *Runner) (origin string) {
	t.Helper()

	origin = filepath.Join(t.TempDir(), "origin.git")
	if err := os.CopyFS(origin, os.DirFS(flowtest.Template().Origin)); err != nil {
		t.Fatal(err)
	}

	repos := t.TempDir()
	clone := filepath.Join(repos, partRepo)

	if err := os.CopyFS(clone, os.DirFS(flowtest.Template().Clone)); err != nil {
		t.Fatal(err)
	}

	cfg := filepath.Join(clone, ".git", "config")

	text, err := os.ReadFile(cfg)
	if err != nil {
		t.Fatal(err)
	}

	text = []byte(strings.ReplaceAll(string(text), flowtest.Template().Origin, origin))

	err = os.WriteFile(cfg, text, 0o600) //nolint:gosec // the test's own temp dir
	if err != nil {
		t.Fatal(err)
	}

	db, err := storetest.Open(t, &paths.Paths{DB: filepath.Join(t.TempDir(), "patrol.db")})
	if err != nil {
		t.Fatal(err)
	}

	r.paths.Repos, stub(r).worktrees = repos, gitWorktrees{repos, db}

	put(t, filepath.Join(r.paths.Root, ".claude", "worker", "settings.json"), `{"permissions": {"allow": []}}`+"\n")

	brief, err := os.ReadFile(repotest.Path(tracker.WorkerBrief))
	if err == nil {
		err = os.WriteFile(filepath.Join(r.paths.Root, tracker.WorkerBrief), brief, 0o600) //nolint:gosec // the test root
	}

	if err != nil {
		t.Fatal(err)
	}

	return origin
}

func filePart(t *testing.T, r *Runner, name, size string) tracker.Item {
	t.Helper()

	ids, err := r.t.FileParts(t.Context(), "T-1", "planner", []tracker.PartSpec{{Name: name, Repo: partRepo, Branch: "T-1-" + name,
		Title: "Part " + name, Items: []string{"add the " + name + " file"}, DoneWhen: []string{name + " exists"}, Size: size}})
	if err != nil {
		t.Fatal(err)
	}

	i, err := r.t.Get(t.Context(), ids[0])
	if err != nil {
		t.Fatal(err)
	}

	return i
}

func TestPartStateNamesNonASCIIFiles(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	partRepos(t, r)
	ctx := t.Context()

	i := takePart(t, r)
	co := r.checkout(tracker.KindPart)
	wt := co.Dir(&i)

	const committed, untracked = "ф.txt", "ц.txt"

	put(t, filepath.Join(wt, committed), "a\n")
	git(t, wt, "add", committed)
	git(t, wt, "commit", "-q", "-m", "Add a file")
	put(t, filepath.Join(wt, untracked), "b\n")

	changed, _, err := co.State(ctx, &i)
	if err != nil || !slices.Equal(changed, []string{committed, untracked}) {
		t.Fatalf("part state %q %v", changed, err)
	}

	stub(r).reviewer = &fakeReviewer{dir: wt}
	i.Extra.Base, err = partflow.OriginBase(ctx, wt)
	noErr(t, err)

	changed, _, err = r.review.State(ctx, &i)
	if err != nil || !slices.Equal(changed, []string{committed}) {
		t.Fatalf("review state %q %v", changed, err)
	}
}

// takePart files an M part and takes it, shaped from its spec; its rollout stays until it merges.
func takePart(t *testing.T, r *Runner) tracker.Item {
	t.Helper()

	i := filePart(t, r, "api", tracker.SizeM)
	if !i.Shape.Plan || !i.Shape.Rollout || i.Shape.Ship != tracker.ShipTap {
		t.Fatalf("filed shape %+v, want a plan, a rollout and a Ship tap", i.Shape)
	}

	noErr(t, r.Take(t.Context(), &i))

	got, err := r.t.Get(t.Context(), i.ID)
	if err != nil || got.State != tracker.StateWorking || !got.Shape.Rollout {
		t.Fatalf("taken part %+v %v, want working with its rollout", got, err)
	}

	return got
}

// moveOrigin pushes a commit to origin's main and fetches it into the repo's clone.
func moveOrigin(t *testing.T, r *Runner, origin string) {
	t.Helper()

	seed := t.TempDir()
	git(t, seed, "clone", "-q", origin, ".")
	put(t, filepath.Join(seed, "main.txt"), "main moved\n")
	git(t, seed, "add", "-A")
	git(t, seed, "commit", "-q", "-m", "move")
	git(t, seed, "push", "-q", "origin", "main")
	git(t, filepath.Join(r.paths.Repos, partRepo), "fetch", "-q", "origin")
}

func TestSlotsPerKind(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)
	partRepos(t, r)

	issues := answeredGrooms(t, r, f, "a", "b")

	r.Running().Slots = map[tracker.Kind]int{tracker.KindIssue: 1, tracker.KindPart: 2}
	f.live = true
	stub(r).aliveFn = func(*session.Session) bool { return true }

	parts := []tracker.Item{filePart(t, r, "x", tracker.SizeS), filePart(t, r, "y", tracker.SizeS), filePart(t, r, "z", tracker.SizeS)}

	ticks(t, r, 5)
	checkSlots(t, r, f, issues, parts[2].ID)

	stub(r).paused = func(_ context.Context, kind tracker.Kind) bool { return kind == tracker.KindPart }
	r.Running().Slots[tracker.KindPart] = 3
	ticks(t, r, 2)

	if last, _ := r.t.Get(t.Context(), parts[2].ID); last.State != tracker.StateNew {
		t.Errorf("a paused kind took part #%d", last.ID)
	}
}

// checkSlots wants one issue running and one waiting, both part slots taken and the third part not taken.
func checkSlots(t *testing.T, r *Runner, f *fakeSessions, issues []int64, third int64) {
	t.Helper()

	if limit, busy, waiting := r.Slots(tracker.KindIssue); limit != 1 || busy != 1 || len(waiting) != 1 ||
		!slices.Contains(issues, waiting[0]) {
		t.Errorf("issue slots %d/%d, waiting %v; want 1/1 and one issue waiting", busy, limit, waiting)
	}

	if limit, busy, _ := r.Slots(tracker.KindPart); limit != 2 || busy != 2 {
		t.Errorf("part slots %d/%d, want 2/2", busy, limit)
	}

	if last, err := r.t.Get(t.Context(), third); err != nil || last.State != tracker.StateNew {
		t.Errorf("third part %s %v, want new while both part slots run", last.State, err)
	}

	if n := strings.Count(strings.Join(f.ran, " "), tracker.RoleCoder); n != 3 {
		t.Errorf("coders %d, want one issue's and two parts': %v", n, f.ran)
	}
}

func TestMakefileTargets(t *testing.T) {
	t.Parallel()

	wt := t.TempDir()
	put(t, filepath.Join(wt, "Makefile"), "X := 1\ne2e: ## runs e2e\n\tgo test\nlint check:\n# fmt:\nY ?= e2e\n")

	if got := flow.MakefileTargets(wt, []string{"e2e", "check", "fmt", "deploy"}); !slices.Equal(got, []string{"e2e", "check"}) {
		t.Errorf("targets %v", got)
	}

	if got := flow.MakefileTargets(t.TempDir(), []string{"e2e"}); got != nil {
		t.Errorf("no Makefile: %v", got)
	}
}

var (
	errMakeExit    = errors.New("exit 2")
	errFetchFailed = errors.New("fetch failed")
)

// checkFailedMake is the part's newest step, a failed make on tree whose log says boom.
func checkFailedMake(t *testing.T, r *Runner, id int64, tree string) tracker.Step {
	t.Helper()

	steps, err := r.t.Steps(t.Context(), id, 0)
	noErr(t, err)

	last := steps[len(steps)-1]
	log, _ := os.ReadFile(filepath.Join(r.paths.Root, last.Output.Log))

	if last.Step != tracker.StepMake || last.Result != tracker.ResFailed || last.Tree != tree || string(log) != "boom\n" {
		t.Fatalf("step %+v, log %q", last, log)
	}

	return last
}

func TestMakeStepRunsTargetsAfterReview(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	partRepos(t, r)
	ctx := t.Context()

	i := takePart(t, r)
	wt := r.checkout(tracker.KindPart).Dir(&i)
	setAfterReview(r, []string{"e2e"})

	in, err := r.Input(hostCtx(t, r), &i)
	noErr(t, err)
	noErr(t, r.MakePart(ctx, in, r.MakeAfterReview, r.StepTimeout))

	if got, _ := r.t.Get(ctx, i.ID); got.Shape.Make {
		t.Fatalf("a repo without the targets keeps the make step: %+v", got.Shape)
	}

	put(t, filepath.Join(wt, "Makefile"), "e2e:\n\tgo test\n")

	var ran []string

	r.MakeRun = func(_ context.Context, w, target string, _ int64, log io.Writer) error {
		ran = append(ran, w+" "+target)

		fmt.Fprintln(log, "boom")

		return errMakeExit
	}

	noErr(t, r.MakePart(ctx, in, r.MakeAfterReview, r.StepTimeout))
	r.flights.Wait()

	last := checkFailedMake(t, r, i.ID, in.Tree)
	if !slices.Equal(ran, []string{wt + " e2e"}) {
		t.Fatalf("ran %v", ran)
	}

	steps, err := r.t.Steps(ctx, i.ID, 0)
	noErr(t, err)

	arts, err := r.t.Artifacts(ctx, i.ID)
	if err != nil || len(arts) != 1 || arts[0].Kind != tracker.ArtLog || arts[0].Step != last.ID {
		t.Fatalf("artifacts %+v %v", arts, err)
	}

	if why := r.part.CILogs(steps); !strings.Contains(why, last.Output.Log) {
		t.Errorf("recode prompt %q names no make log", why)
	}
}

func TestResumeWaitingPart(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	partRepos(t, r)
	ctx := t.Context()

	i := filePart(t, r, "api", tracker.SizeS)

	if err := r.Resume(ctx, i.ID); !errors.Is(err, tracker.ErrState) || !errors.Is(err, ErrNotWaiting) {
		t.Fatalf("resume of a new part: %v", err)
	}

	noErr(t, r.t.SetState(ctx, i.ID, tracker.RolePatrol, tracker.StateWaiting,
		tracker.Waiting{Reason: tracker.WaitUserAction, Ref: "migrated: confirm to run"}))

	before, err := r.t.Get(ctx, i.ID)
	noErr(t, err)
	noErr(t, r.Resume(ctx, i.ID))
	r.flights.Wait()

	got, err := r.t.Get(ctx, i.ID)
	if err != nil || got.State != tracker.StateWorking || got.Attempt != before.Attempt {
		t.Fatalf("resumed %+v %v, want working in attempt %d", got, err, before.Attempt)
	}

	if _, serr := os.Stat(r.checkout(tracker.KindPart).Dir(&got)); serr != nil {
		t.Errorf("no worktree: %v", serr)
	}

	noErr(t, r.t.SetState(ctx, i.ID, tracker.RolePatrol, tracker.StateWaiting, tracker.Waiting{Reason: tracker.WaitDeferred}))
	noErr(t, r.Resume(ctx, i.ID))
	r.flights.Wait()

	got, err = r.t.Get(ctx, i.ID)
	if err != nil || got.State != tracker.StateWorking || got.Attempt != before.Attempt {
		t.Errorf("resumed a deferred part %+v %v, want working in attempt %d", got, err, before.Attempt)
	}
}

func TestOutsidePlanOnlyAtCode(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	partRepos(t, r)
	ctx := t.Context()

	i := takePart(t, r)
	wt := r.checkout(tracker.KindPart).Dir(&i)

	if got := r.outsidePlan(ctx, i.ID, tracker.KindPart); got != nil {
		t.Fatalf("no plan yet: %+v", got)
	}

	endPlan(t, r, i.ID, "api.txt")
	put(t, filepath.Join(wt, "api.txt"), "api\n")
	put(t, filepath.Join(wt, "extra.txt"), "x\n")

	got := r.outsidePlan(ctx, i.ID, tracker.KindPart)
	if len(got) != 1 || got[0].Path != "extra.txt" || got[0].Severity != contract.SeverityBlocker || !got[0].Verified {
		t.Fatalf("outside %+v", got)
	}

	end := tracker.End{Result: tracker.ResDone}
	r.PlanCheck(ctx, &tracker.Step{Item: i.ID, Step: tracker.StepReview}, tracker.KindPart, &end, []string{"extra.txt"})

	if len(end.Output.Findings) != 0 {
		t.Errorf("a review carries the code step's plan check: %+v", end.Output.Findings)
	}
}

func TestOutsidePlanWithoutTygoConfig(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	partRepos(t, r)

	i := takePart(t, r)
	wt := r.checkout(tracker.KindPart).Dir(&i)

	if _, err := os.Stat(filepath.Join(wt, "app", "tygo.yaml")); err == nil {
		t.Fatal("test repo has app/tygo.yaml")
	}

	endPlan(t, r, i.ID, "app/internal/x/x.go")
	put(t, filepath.Join(wt, "app", "internal", "x", "x.go"), "package x\n")
	put(t, filepath.Join(wt, "ui", "src", "api", "x.ts"), "export {}\n")

	if got := outsidePaths(t, r, i.ID); !slices.Equal(got, []string{"ui/src/api/x.ts"}) {
		t.Fatalf("outside %v, want the api file blocked without a tygo config", got)
	}
}

// endPlan runs a plan step of the item's current attempt that ends with a plan naming paths.
func endPlan(t *testing.T, r *Runner, id int64, files ...string) {
	t.Helper()

	ctx := t.Context()
	p := &tracker.Plan{Cause: "a.txt:1", NoTests: "a data file"}

	for _, path := range files {
		p.Files = append(p.Files, contract.File{Path: path, Op: contract.OpNew, Change: "add it"})
	}

	st, err := r.t.StartStep(ctx, id, tracker.StepPlan, tracker.RoleArchitect, tracker.Tier{})
	noErr(t, err)

	_, err = r.t.EndStep(ctx, st.ID, &tracker.End{Result: tracker.ResPlan, Output: tracker.Output{Plan: p}})
	noErr(t, err)
}

func TestReviewScopeSpansThePlansOfTheAttempt(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	partRepos(t, r)
	ctx := t.Context()

	i := takePart(t, r)
	wt := r.checkout(tracker.KindPart).Dir(&i)

	endPlan(t, r, i.ID, "old.txt")
	put(t, filepath.Join(wt, "old.txt"), "old\n")
	endPlan(t, r, i.ID, "new.txt")
	put(t, filepath.Join(wt, "new.txt"), "new\n")
	put(t, filepath.Join(wt, "stray.txt"), "x\n")

	if got := outsidePaths(t, r, i.ID); !slices.Equal(got, []string{"stray.txt"}) {
		t.Fatalf("outside %v, want only the file no plan names", got)
	}

	db, err := dbstore.Open(r.paths)
	noErr(t, err)

	t.Cleanup(func() { _ = db.Close() })

	_, err = db.ExecContext(ctx, `UPDATE item SET attempt = attempt + 1, files = '["stray.txt"]' WHERE id = ?`, i.ID)
	noErr(t, err)

	if got := outsidePaths(t, r, i.ID); !slices.Equal(got, []string{"new.txt", "old.txt"}) {
		t.Fatalf("outside %v, want the groom's files alone, not an earlier attempt's plans", got)
	}

	endPlan(t, r, i.ID, "new.txt")

	if got := outsidePaths(t, r, i.ID); !slices.Equal(got, []string{"old.txt", "stray.txt"}) {
		t.Fatalf("outside %v, want old.txt and stray.txt", got)
	}
}

// outsidePaths are the files outsidePlan blocks, each checked to be a verified blocker.
func outsidePaths(t *testing.T, r *Runner, id int64) []string {
	t.Helper()

	found := r.outsidePlan(t.Context(), id, tracker.KindPart)
	out := make([]string, 0, len(found))

	for k := range found {
		f := &found[k]
		if f.Severity != contract.SeverityBlocker || !f.Verified {
			t.Errorf("finding %+v is no verified blocker", f)
		}

		out = append(out, f.Path)
	}

	return out
}

// endCode runs a code step of the item that answers done and returns how it ended.
func endCode(t *testing.T, r *Runner, id int64, kind tracker.Kind) tracker.End {
	t.Helper()

	st, err := r.t.StartStep(t.Context(), id, tracker.StepCode, tracker.RoleCoder, tracker.Tier{})
	noErr(t, err)
	noErr(t, os.MkdirAll(filepath.Dir(r.stepLog(&st)), 0o700))
	writeAnswer(t, r, &st, tracker.ResDone, &tracker.Output{})

	return r.endOf(t.Context(), &st, kind)
}

func TestCodeStepRecordsFilesOutsideThePlan(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	id := takeLane(t, r)

	ordinary := make([]string, 10)
	for k := range ordinary {
		ordinary[k] = fmt.Sprintf("f%d.txt", k)
	}

	blocked := []string{"CLAUDE.md", "scripts/g.sh"}
	changed := slices.Sorted(slices.Values(slices.Concat(ordinary, blocked, []string{"a.txt"})))

	endPlan(t, r, id, "a.txt")
	commitLane(t, r, id, changed...)

	end := endCode(t, r, id, tracker.KindIssue)
	if got := contract.PlanOnly(end.Output.Findings); !slices.Equal(got, blocked) ||
		!slices.Equal(end.Output.Granted, ordinary) || !slices.Equal(end.Output.Changed, changed) {
		t.Fatalf("outside %v granted %v changed %v", got, end.Output.Granted, end.Output.Changed)
	}

	if by := end.Output.GrantedBy["f0.txt"]; by != (tracker.FileGrant{By: tracker.GrantOpen}) {
		t.Errorf("an ordinary file granted by %+v", by)
	}
}

// endStep runs a step of the item that ends with end as recorded.
func endStep(t *testing.T, r *Runner, id int64, step, role string, end *tracker.End) {
	t.Helper()

	st, err := r.t.StartStep(t.Context(), id, step, role, tracker.Tier{})
	noErr(t, err)

	_, err = r.t.EndStep(t.Context(), st.ID, end)
	noErr(t, err)
}

func TestBriefedBlockerGrantsItsFiles(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	id := takeLane(t, r)

	endPlan(t, r, id, "a.txt")
	commitLane(t, r, id, "a.txt", "b.txt", "c.txt", "d.txt", "e.txt", "f.txt", "scripts/g.sh")

	blocker := func(path, fix string) contract.Finding {
		return contract.Finding{Check: "spec", Severity: contract.SeverityBlocker, Path: path, Text: "wrong", Fix: fix}
	}
	should := func(path string) contract.Finding {
		return contract.Finding{Check: "spec", Severity: contract.SeverityShould, Path: path, Text: "tidy"}
	}
	endStep(t, r, id, tracker.StepReview, tracker.RoleReviewer, &tracker.End{Result: tracker.ResFindings, Output: tracker.Output{
		Findings: []contract.Finding{blocker("b.txt", "fix it"), blocker("a.txt", "also edit `c.txt:3-9` and e.txt"), should("d.txt")},
	}})
	endStep(t, r, id, tracker.StepDesign, tracker.RoleDesigner, &tracker.End{Result: tracker.ResFindings, Output: tracker.Output{
		Findings: []contract.Finding{should("f.txt"), should("scripts/g.sh")},
	}})

	end := endCode(t, r, id, tracker.KindIssue)
	if got := contract.PlanOnly(end.Output.Findings); !slices.Equal(got, []string{"scripts/g.sh"}) ||
		!slices.Equal(end.Output.Granted, []string{"b.txt", "c.txt", "d.txt", "e.txt", "f.txt"}) {
		t.Fatalf("outside %v granted %v; want only the risky script outside", got, end.Output.Granted)
	}

	endStep(t, r, id, tracker.StepCode, tracker.RoleCoder, &end)
	endStep(t, r, id, tracker.StepReview, tracker.RoleReviewer, &tracker.End{Result: tracker.ResFindings, Output: tracker.Output{
		Findings: []contract.Finding{blocker("a.txt", "fix it")},
	}})

	if got := contract.PlanOnly(endCode(t, r, id, tracker.KindIssue).Output.Findings); !slices.Equal(got, []string{"scripts/g.sh"}) {
		t.Fatalf("outside %v after a newer review, want the script still blocked", got)
	}

	ask, err := r.t.AskUser(t.Context(), &tracker.Ask{Item: id, Question: "ship?",
		Options: []tracker.Option{{Key: "Rework", Label: "rework", Action: tracker.ActReply}}})
	noErr(t, err)
	_, err = r.t.AnswerPicked(t.Context(), ask, "Rework", "fix", []contract.Finding{should("scripts/g.sh")}, nil)
	noErr(t, err)
	noErr(t, r.t.ResumeSlot(t.Context(), id))

	if got := contract.PlanOnly(endCode(t, r, id, tracker.KindIssue).Output.Findings); len(got) != 0 {
		t.Fatalf("outside %v after a picked finding named the script", got)
	}
}

func TestPartCodeStepRecordsFilesOutsideThePlan(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	partRepos(t, r)

	i := takePart(t, r)
	wt := r.checkout(tracker.KindPart).Dir(&i)

	endPlan(t, r, i.ID, "api.txt")
	put(t, filepath.Join(wt, "api.txt"), "api\n")
	put(t, filepath.Join(wt, "extra.txt"), "x\n")
	put(t, filepath.Join(wt, "test", "Unit", "FooTest.php"), "<?php\n")

	p, err := storeOf(t, r).Add(t.Context(), &proposal.Draft{Task: i.Task, Author: "item:1:coder:1", Target: proposal.Repo,
		Repo: i.Repo, Branch: i.Branch, Root: wt, Path: "CLAUDE.md", Why: "rules", Data: []byte("rules\n")})
	noErr(t, err)
	_, err = storeOf(t, r).Apply(t.Context(), p.ID, p.Base, proposal.Hooks{})
	noErr(t, err)

	end := endCode(t, r, i.ID, tracker.KindPart)
	if got := contract.PlanOnly(end.Output.Findings); !slices.Equal(got, []string{"extra.txt"}) {
		t.Fatalf("a part's code step: %+v", end.Output.Findings)
	}

	ask := func(files ...string) tracker.End {
		out := &tracker.Output{}

		for _, f := range files {
			put(t, filepath.Join(wt, f), f+"\n")
			out.ExtraFiles = append(out.ExtraFiles, tracker.ExtraFile{Path: f, Why: "needed"})
		}

		st, startErr := r.t.StartStep(t.Context(), i.ID, tracker.StepCode, tracker.RoleCoder, tracker.Tier{})
		noErr(t, startErr)
		noErr(t, os.MkdirAll(filepath.Dir(r.stepLog(&st)), 0o700))
		writeAnswer(t, r, &st, tracker.ResDone, out)

		got := r.endOf(t.Context(), &st, tracker.KindPart)
		_, endErr := r.t.EndStep(t.Context(), st.ID, &got)
		noErr(t, endErr)

		return got
	}

	end = ask("extra.txt", "two.txt")
	if len(end.Output.Findings) != 0 || !slices.Equal(end.Output.Granted, []string{"extra.txt", "two.txt"}) {
		t.Fatalf("two asked files: granted %v, findings %+v", end.Output.Granted, end.Output.Findings)
	}

	events, err := r.t.Feed(t.Context(), i.ID, 0, 100)
	noErr(t, err)

	if !slices.ContainsFunc(events, func(e journal.Event) bool {
		return e.Kind == tracker.EventGranted && strings.Contains(string(e.Payload), "two.txt")
	}) {
		t.Errorf("no %s event naming the files", tracker.EventGranted)
	}

	put(t, filepath.Join(wt, "silent.txt"), "x\n")
	put(t, filepath.Join(wt, ".claude", "x.md"), "x\n")

	end = r.withExtra(t, i.ID, []tracker.ExtraFile{
		{Path: "three.txt", Why: "needed"}, {Path: "four.txt", Why: "needed"}, {Path: "silent.txt", Why: " "},
		{Path: ".claude/x.md", Why: "needed"},
	}, ".claude/x.md", "extra.txt", "silent.txt", "three.txt", "four.txt")
	if got := contract.PlanOnly(end.Output.Findings); !slices.Equal(got, []string{".claude/x.md", "silent.txt", "four.txt"}) ||
		!slices.Equal(end.Output.Granted, []string{"three.txt"}) {
		t.Fatalf("outside %v granted %v; want the protected, unreasoned and fourth file outside", got, end.Output.Granted)
	}

	fixes := map[string]string{}
	for _, f := range end.Output.Findings {
		fixes[f.Path] = f.Fix
	}

	if !strings.Contains(fixes[".claude/x.md"], "`needs`") || fixes["silent.txt"] != fixes["four.txt"] ||
		strings.Contains(fixes["silent.txt"], "`needs`") {
		t.Errorf("only the asked protected file carries the refusal fix: %q", fixes)
	}

	st, err := r.t.StartStep(t.Context(), i.ID, tracker.StepReview, tracker.RoleReviewer, tracker.Tier{})
	noErr(t, err)
	_, err = r.t.EndStep(t.Context(), st.ID, &tracker.End{Result: tracker.ResFindings, Output: tracker.Output{
		Findings: []contract.Finding{{Severity: contract.SeverityNit, Path: "api.txt", Text: "stale", Fix: "update `nit.txt`"}},
	}})
	noErr(t, err)

	end = r.withExtra(t, i.ID, nil, "nit.txt")
	if !slices.Equal(end.Output.Granted, []string{"nit.txt"}) {
		t.Errorf("a file a nit's fix names: granted %v, findings %+v", end.Output.Granted, end.Output.Findings)
	}
}

// withExtra is the plan check of a done code step that changed the files and asked for extra.
func (r *Runner) withExtra(t *testing.T, id int64, extra []tracker.ExtraFile, changed ...string) tracker.End {
	t.Helper()

	end := tracker.End{Result: tracker.ResDone, Output: tracker.Output{ExtraFiles: extra}}
	r.PlanCheck(t.Context(), &tracker.Step{Item: id, Step: tracker.StepCode}, tracker.KindPart, &end, changed)

	return end
}

// reviewPart ends a review round of the part with a finding and is that step.
func reviewPart(t *testing.T, r *Runner, i *tracker.Item) tracker.Step {
	t.Helper()

	st, err := r.t.StartStep(t.Context(), i.ID, tracker.StepReview, tracker.RoleReviewer, tracker.Tier{})
	noErr(t, err)
	noErr(t, r.prepare(t.Context(), &st, i))

	out := &tracker.Output{Report: "one finding",
		Findings: []contract.Finding{{Check: "correctness", Severity: contract.SeverityShould, Path: "api.txt", Line: 1, Text: "wrong", Confidence: 90}}}

	for _, check := range contract.Checks(contract.ModePart) {
		if check != "correctness" {
			out.OK = append(out.OK, contract.OK{Check: check, Read: "the diff"})
		}
	}

	writeAnswer(t, r, &st, contract.VerdictNeedWork, out)
	noErr(t, r.finish(t.Context(), &st))

	got := newestStepOf(t, r, i.ID)
	if got.Result != tracker.ResFindings {
		t.Fatalf("review step %+v, want findings", got)
	}

	return got
}

// partDelta is the two trees the part's Delta review block diffs.
func partDelta(t *testing.T, prompt string) (since, now string) {
	t.Helper()

	_, rest, ok := strings.Cut(prompt, "Delta review: the change since the earlier review round is `git diff ")
	cmd, _, _ := strings.Cut(rest, "`")
	since, now, two := strings.Cut(cmd, " ")

	if !ok || !two || strings.Contains(prompt, "git -C") || !strings.Contains(prompt, "(`git status` lists new files)") {
		t.Fatalf("the prompt names no two-tree diff without -C:\n%s", prompt)
	}

	return since, now
}

func TestPartReviewDeltaSinceTheEarlierRound(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	partRepos(t, r)
	ctx := t.Context()

	i := takePart(t, r)
	wt := r.checkout(tracker.KindPart).Dir(&i)

	put(t, filepath.Join(wt, "api.txt"), "api\n")
	git(t, wt, "add", "api.txt")
	git(t, wt, "commit", "-q", "-m", "Add api")
	put(t, filepath.Join(wt, "api.txt"), "api, uncommitted\n")
	put(t, filepath.Join(wt, "kept.txt"), "untracked\n")

	index := git(t, wt, "rev-parse", "--path-format=absolute", "--git-path", "index")
	before, err := os.ReadFile(index)
	noErr(t, err)

	head := git(t, wt, "rev-parse", "HEAD")
	st := reviewPart(t, r, &i)

	after, err := os.ReadFile(index)
	noErr(t, err)

	if !slices.Equal(before, after) || git(t, wt, "rev-parse", "HEAD") != head {
		t.Fatal("the snapshot changed the worktree's index or HEAD")
	}

	base, err := partflow.OriginBase(ctx, wt)
	noErr(t, err)

	if st.Base != base {
		t.Fatalf("step base %q, want %q", st.Base, base)
	}

	put(t, filepath.Join(wt, "later.txt"), "later\n")
	put(t, filepath.Join(wt, "api.txt"), "api, fixed\n")

	d := &flow.Decision{Delta: &flow.Delta{Step: st.ID, Round: 1, Base: st.Base}}
	if r.SnapshotDue(ctx, &i, d, r.Parts().Base, r.prepAway) {
		t.Fatal("an unmoved base carries a snapshot")
	}

	prompt, _ := r.DeltaPrompt(ctx, d, &i, r.Parts().Base)

	since, now := partDelta(t, prompt)
	if got := git(t, wt, "diff", "--name-status", since, now); got != "M\tapi.txt\nA\tlater.txt" {
		t.Fatalf("delta %q, want the later changes only", got)
	}
}

func TestPartReviewDeltaAcrossARebase(t *testing.T) {
	t.Parallel()

	for _, conflict := range []bool{false, true} {
		r, _, _ := newRunner(t)
		origin := partRepos(t, r)
		ctx := t.Context()

		i := takePart(t, r)
		wt := r.part.Dir(&i)

		put(t, filepath.Join(wt, "api.txt"), "api\n")
		git(t, wt, "add", "api.txt")
		git(t, wt, "commit", "-q", "-m", "Add api")

		if conflict {
			put(t, filepath.Join(wt, "main.txt"), "mine\n")
		}

		st := reviewPart(t, r, &i)

		noErr(t, os.RemoveAll(filepath.Join(wt, "main.txt")))
		moveOrigin(t, r, origin)

		_, err := r.part.Sync(ctx, &i)
		noErr(t, err)
		put(t, filepath.Join(wt, "later.txt"), "later\n")

		d := &flow.Decision{Delta: &flow.Delta{Step: st.ID, Round: 1, Base: st.Base}}
		if !r.SnapshotDue(ctx, &i, d, r.Parts().Base, r.prepAway) {
			t.Fatal("a moved base carries no snapshot")
		}

		r.flights.Wait()

		if r.SnapshotDue(ctx, &i, d, r.Parts().Base, r.prepAway) {
			t.Fatal("a carried snapshot is carried again")
		}

		got, _ := r.DeltaPrompt(ctx, d, &i, r.Parts().Base)
		if conflict {
			wantPrompt(t, got, "could not be carried", "Review the whole change", engine.PartReviewedRef+"`, no diff base")

			continue
		}

		since, now := partDelta(t, got)
		if files := git(t, wt, "diff", "--name-only", since, now); files != "later.txt" {
			t.Fatalf("delta files %q, want only later.txt", files)
		}
	}
}

// freezeWhen freezes every leader and pauses every intake, as patrol does for an intake that is off, while *on.
func freezeWhen(r *Runner, on *bool) {
	stub(r).frozenFn = func(context.Context, tracker.Kind) bool { return *on }
	stub(r).paused = stub(r).frozenFn
}

// untilRan ticks until a step of role launched.
func untilRan(t *testing.T, r *Runner, f *fakeSessions, role string) {
	t.Helper()

	for range 8 {
		if slices.Contains(f.ran, role) {
			return
		}

		ticks(t, r, 1)
	}

	t.Fatalf("no %s step ran: %v", role, f.ran)
}

// frozenIssue is an issue whose code step launched, with its leader frozen from then on.
func frozenIssue(t *testing.T) (r *Runner, f *fakeSessions, id int64, on *bool) {
	t.Helper()

	r, f, _ = newRunner(t)
	f.answers["lead"] = ans(tracker.ResGroomed, groomed("docs/a.md"))
	f.answers["coder"] = func(string) (answer, func()) {
		return answer{Result: tracker.ResDone, Subject: "Fix docs typo", Lines: []string{"docs read right"}},
			func() { put(t, filepath.Join(r.Worktree(id), "docs", "a.md"), "b\n") }
	}

	var err error

	id, err = r.t.File(t.Context(), &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "typo in docs"})
	noErr(t, err)

	on = new(bool)
	freezeWhen(r, on)
	untilRan(t, r, f, "coder")

	*on = true

	return r, f, id, on
}

// frozenPart is a part whose code step launched, with its leader frozen from then on.
func frozenPart(t *testing.T) (r *Runner, f *fakeSessions, id int64, on *bool) {
	t.Helper()

	r, f, _ = newRunner(t)
	partRepos(t, r)

	f.answers[tracker.RoleCoder] = ans(tracker.ResDone, &tracker.Output{Subject: "Add api", Report: "done"})
	f.answers[tracker.RoleReviewer] = ans(tracker.ResClean, &tracker.Output{Report: "clean"})
	r.Running().Slots = map[tracker.Kind]int{tracker.KindPart: 2}

	i := filePart(t, r, "x", tracker.SizeS)
	on = new(bool)
	freezeWhen(r, on)
	noErr(t, r.Take(t.Context(), &i))
	untilRan(t, r, f, tracker.RoleCoder)

	*on = true

	return r, f, i.ID, on
}

// frozenReview is a review whose review step launched, with its leader frozen from then on.
func frozenReview(t *testing.T) (r *Runner, f *fakeSessions, id int64, on *bool) {
	t.Helper()

	r, f, fr := reviewRunner(t, tracker.LevelComment)
	one := contract.Finding{Check: "tests", Severity: contract.SeverityShould, Text: "no test for the retry", Confidence: 90}
	f.answers[tracker.RoleReviewer] = func(string) (answer, func()) { return mrReview(one), nil }

	id = fileReview(t, r, 1, fr.head)
	on = new(bool)
	freezeWhen(r, on)
	untilRan(t, r, f, tracker.RoleReviewer)

	*on = true

	return r, f, id, on
}

// frozenKinds names the three kinds' frozen setups.
var frozenKinds = map[string]func(*testing.T) (*Runner, *fakeSessions, int64, *bool){
	"issue": frozenIssue, "part": frozenPart, "review": frozenReview,
}

func TestFrozenIssueStartsNoStep(t *testing.T) {
	t.Parallel()

	r, f, id, on := frozenIssue(t)
	ran, n := slices.Clone(f.ran), len(allSteps(t, r, id))

	ticks(t, r, 4)

	if s := lastStep(t, r, id, tracker.StepCode); s.Result != tracker.ResDone {
		t.Errorf("the running code step ended %q, want done", s.Result)
	}

	if got := len(allSteps(t, r, id)); got != n || !slices.Equal(f.ran, ran) {
		t.Fatalf("steps %d, ran %v after the freeze; want %d, %v", got, f.ran, n, ran)
	}

	if r.Frozen()[id] != tracker.StepChecks || stateOf(t, r, id) != tracker.StateWorking {
		t.Errorf("frozen %v, state %s: want the checks step waiting on a working issue", r.Frozen(), stateOf(t, r, id))
	}

	if _, busy, _ := r.Slots(tracker.KindIssue); busy != 1 {
		t.Errorf("issue slots busy %d, want 1: a frozen issue between steps keeps its slot", busy)
	}

	*on = false

	ticks(t, r, 4)

	if got := flow.Count(allSteps(t, r, id), tracker.StepChecks, tracker.ResPassed); got != 1 || strings.Count(strings.Join(f.ran, " "), "coder") != 1 {
		t.Errorf("after the unfreeze: %d passed checks, ran %v; want the checks once and no coder rerun", got, f.ran)
	}
}

func TestFrozenSlotWaiterNotResumed(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)
	issues := answeredGrooms(t, r, f, "a", "b")

	r.Running().Slots[tracker.KindIssue] = 1
	f.live = true
	stub(r).aliveFn = func(*session.Session) bool { return true }

	ticks(t, r, 5)

	_, _, waiting := r.Slots(tracker.KindIssue)
	if len(waiting) != 1 {
		t.Fatalf("waiting %v, want one issue waiting for the slot", waiting)
	}

	id := waiting[0]
	on := true

	freezeWhen(r, &on)

	r.Running().Slots[tracker.KindIssue] = 2

	ticks(t, r, 3)

	if stateOf(t, r, id) != tracker.StateWaiting {
		t.Fatalf("#%d is %s while frozen with a free slot, want waiting", id, stateOf(t, r, id))
	}

	noErr(t, r.SetRun(t.Context(), id, tracker.RunStart))
	ticks(t, r, 2)

	if stateOf(t, r, id) != tracker.StateWorking || !slices.Contains(issues, id) {
		t.Errorf("#%d is %s after Start, want working", id, stateOf(t, r, id))
	}
}

// A frozen steward still triages a new issue, but its groom waits for the unfreeze.
func TestFrozenNewIssueTriagedNotGroomed(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)
	f.answers["lead"] = ans(tracker.ResGroomed, groomed("docs/a.md"))

	id, err := r.t.File(t.Context(), &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "typo in docs"})
	noErr(t, err)

	on := true

	freezeWhen(r, &on)
	ticks(t, r, 3)

	if !slices.Equal(f.ran, []string{tracker.RoleSteward}) || r.Frozen()[id] == "" {
		t.Fatalf("a new issue under a frozen steward ran %v, frozen %v; want its triage and its groom held", f.ran, r.Frozen())
	}

	on = false

	ticks(t, r, 2)

	if !slices.Contains(f.ran, tracker.RoleLead) || r.Frozen()[id] != "" {
		t.Errorf("after the unfreeze ran %v, frozen %v; want the groom", f.ran, r.Frozen())
	}
}

func TestFrozenPartStartsNoStep(t *testing.T) {
	t.Parallel()

	r, f, id, on := frozenPart(t)
	ran, n := slices.Clone(f.ran), len(allSteps(t, r, id))

	other := filePart(t, r, "y", tracker.SizeS)

	ticks(t, r, 4)

	if got := len(allSteps(t, r, id)); got != n || !slices.Equal(f.ran, ran) {
		t.Fatalf("steps %d, ran %v after the freeze; want %d, %v", got, f.ran, n, ran)
	}

	if got, _ := r.t.Get(t.Context(), other.ID); got.State != tracker.StateNew {
		t.Errorf("a frozen foreman took part #%d: %s", other.ID, got.State)
	}

	if r.Frozen()[id] == "" {
		t.Errorf("frozen %v, want the part's next step waiting", r.Frozen())
	}

	*on = false

	ticks(t, r, 1)

	if !checksRan(t, r, id) {
		t.Errorf("after the unfreeze ran %v, want the checks step", f.ran)
	}
}

func TestFrozenReviewStartsNoStep(t *testing.T) {
	t.Parallel()

	r, f, id, on := frozenReview(t)
	ran, n := slices.Clone(f.ran), len(allSteps(t, r, id))

	ticks(t, r, 4)

	if got := len(allSteps(t, r, id)); got != n || !slices.Equal(f.ran, ran) {
		t.Fatalf("steps %d, ran %v after the freeze; want %d, %v", got, f.ran, n, ran)
	}

	if r.Frozen()[id] == "" {
		t.Errorf("frozen %v, want the review's next step waiting", r.Frozen())
	}

	*on = false

	ticks(t, r, 4)

	if got := len(allSteps(t, r, id)); got <= n {
		t.Errorf("steps %d after the unfreeze, want more than %d", got, n)
	}
}

// setRun sets the run that governs the item: a part's task's, else its own.
func setRun(t *testing.T, r *Runner, id int64, run tracker.Run) {
	t.Helper()

	i, err := r.t.Get(t.Context(), id)
	noErr(t, err)

	if i.Kind != tracker.KindPart {
		noErr(t, r.SetRun(t.Context(), id, run))

		return
	}

	noErr(t, stub(r).setTaskRun(t.Context(), i.Task, run))
}

func TestHeldMoveFollowsRun(t *testing.T) {
	t.Parallel()

	for name, setup := range frozenKinds {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			r, _, id, _ := setup(t)
			n := len(allSteps(t, r, id))

			ticks(t, r, 2)

			if r.Frozen()[id] == "" {
				t.Fatalf("frozen %v, want the auto item's next step waiting under the off intake", r.Frozen())
			}

			setRun(t, r, id, tracker.RunStart)
			ticks(t, r, 6)

			if got := len(allSteps(t, r, id)); got <= n || r.Frozen()[id] != "" {
				t.Fatalf("steps %d, frozen %v after Start, want the item led on past %d with no step held", got, r.Frozen(), n)
			}
		})
	}

	t.Run("run stop holds with the intake on", holdsWithStop)
	t.Run("a slot waiter stays while stopped", slotWaiterStaysWhileStopped)
}

func holdsWithStop(t *testing.T) {
	t.Parallel()

	for name, setup := range frozenKinds {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			r, _, id, on := setup(t)

			setRun(t, r, id, tracker.RunStop)

			*on = false

			ticks(t, r, 2)

			held := len(allSteps(t, r, id))

			ticks(t, r, 4)

			if got := len(allSteps(t, r, id)); got != held || r.Frozen()[id] == "" {
				t.Errorf("steps %d (was %d), frozen %v with the intake on, want the stopped item waiting", got, held, r.Frozen())
			}
		})
	}
}

func slotWaiterStaysWhileStopped(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)
	issues := answeredGrooms(t, r, f, "a", "b")

	r.Running().Slots[tracker.KindIssue] = 1
	f.live = true
	stub(r).aliveFn = func(*session.Session) bool { return true }

	ticks(t, r, 5)

	_, _, waiting := r.Slots(tracker.KindIssue)
	if len(waiting) != 1 {
		t.Fatalf("waiting %v, want one issue waiting for the slot", waiting)
	}

	id := waiting[0]

	noErr(t, r.SetRun(t.Context(), id, tracker.RunStop))

	r.Running().Slots[tracker.KindIssue] = 2

	ticks(t, r, 3)

	if stateOf(t, r, id) != tracker.StateWaiting || !slices.Contains(issues, id) {
		t.Errorf("#%d is %s with the free slot and run stop, want waiting", id, stateOf(t, r, id))
	}
}

func TestSetRunRefusesPart(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	partRepos(t, r)

	i := filePart(t, r, "x", tracker.SizeS)

	if err := r.SetRun(t.Context(), i.ID, tracker.RunStop); !errors.Is(err, tracker.ErrState) {
		t.Errorf("Start of a part: %v, want ErrState", err)
	}
}

func TestIntakeToggleKeepsManualRun(t *testing.T) {
	t.Parallel()

	r, _, id, on := frozenIssue(t)

	noErr(t, r.SetRun(t.Context(), id, tracker.RunStart))

	*on = false
	*on = true

	i, err := r.t.Get(t.Context(), id)
	noErr(t, err)

	if i.Run != tracker.RunStart || r.holds(t.Context(), &i) {
		t.Errorf("run %q, held %v after the intake went off and on, want the user's start kept", i.Run, r.holds(t.Context(), &i))
	}

	noErr(t, r.SetRun(t.Context(), id, tracker.RunStop))

	*on = false

	i, err = r.t.Get(t.Context(), id)
	noErr(t, err)

	if i.Run != tracker.RunStop || !r.holds(t.Context(), &i) {
		t.Errorf("run %q, held %v with the intake on, want the user's stop kept", i.Run, r.holds(t.Context(), &i))
	}
}

const devkubeMakefile = "DEVKUBE_NAMESPACE := core\nDEVKUBE_SERVICE := api\ndevkube-up:\n\ttrue\ndevkube-deploy:\n\ttrue\ndevkube-down:\n\ttrue\n"

// devkubeRunner is a runner with devkube leases on its own database, a kind cluster that has no namespace, and a down that
// is recorded.
func devkubeRunner(t *testing.T) (r *Runner, f *fakeSessions, downs *[]string) {
	t.Helper()

	r, f, _ = newRunner(t)
	partRepos(t, r)

	db, err := storetest.Open(t, r.paths)
	noErr(t, err)

	downs = new([]string)

	withPart(r, func(d *partflow.Deps) { d.Leases = devkube.NewLeases(db, nil) })
	stub(r).kubeContext = func() (string, error) { return "kind-dev", nil }
	stub(r).namespace = func(context.Context, string, string) (devkube.NamespaceState, error) {
		return devkube.NamespaceState{}, nil
	}
	stub(r).leaseStale = func(context.Context) (func(devkube.Lease) string, map[string]string, error) {
		return func(devkube.Lease) string { return "" }, map[string]string{"T-1": "parts"}, nil
	}
	r.part.DevDown = func(_ context.Context, wt, _ string, _ []string, log io.Writer) error {
		*downs = append(*downs, wt)

		_, werr := fmt.Fprintln(log, "down")

		return werr
	}

	_, err = db.ExecContext(t.Context(), `INSERT INTO task (key, stage) VALUES ('T-1', 'parts')`)
	noErr(t, err)

	return r, f, downs
}

// devkubePart files, takes and gives makefile to the api part, whose spec asks for devkube checks.
func devkubePart(t *testing.T, r *Runner, makefile string) tracker.Item {
	t.Helper()

	const name = "api"

	ids, err := r.t.FileParts(t.Context(), "T-1", "planner", []tracker.PartSpec{{Name: name, Repo: partRepo, Branch: "T-1-" + name,
		Title: "Part " + name, Items: []string{"add " + name}, DoneWhen: []string{name + " exists"}, Size: tracker.SizeS,
		Test: []string{"POST /apps answers 201", "applications has no row without secret_id"}}})
	noErr(t, err)

	i, err := r.t.Get(t.Context(), ids[0])
	noErr(t, err)
	noErr(t, r.Take(t.Context(), &i))

	i, err = r.t.Get(t.Context(), ids[0])
	noErr(t, err)

	wt := r.checkout(tracker.KindPart).Dir(&i)
	if makefile != "" {
		put(t, filepath.Join(wt, "Makefile"), makefile)
		git(t, wt, "add", "Makefile")
		git(t, wt, "commit", "-q", "-m", "Add the Makefile")
	}

	return i
}

func newestStepOf(t *testing.T, r *Runner, id int64) tracker.Step {
	t.Helper()

	steps, err := r.t.Steps(t.Context(), id, 0)
	noErr(t, err)

	if len(steps) == 0 {
		t.Fatalf("#%d has no step", id)
	}

	return steps[len(steps)-1]
}

// writeAnswer is the log of a test step that answered result with out.
func writeAnswer(t *testing.T, r *Runner, st *tracker.Step, result string, out *tracker.Output) {
	t.Helper()

	raw, err := json.Marshal(answer{Result: result, Output: *out})
	noErr(t, err)

	line, err := json.Marshal(map[string]any{"type": "result", "result": "", "structured_output": json.RawMessage(raw)})
	noErr(t, err)
	noErr(t, os.WriteFile(r.stepLog(st), append(line, '\n'), 0o600))
}

// startDevkube claims the lease and starts the part's step by hand, to be edited and ended by the test.
func startDevkube(t *testing.T, r *Runner, i *tracker.Item) tracker.Step {
	t.Helper()

	r.part.ClaimWaits(t.Context(), i)
	r.flights.Wait()

	held, err := r.part.ClaimDevkube(t.Context(), i)
	if err != nil || held {
		t.Fatalf("claim: held %v, %v", held, err)
	}

	st, err := r.t.StartStep(t.Context(), i.ID, tracker.StepTest, tracker.RoleTester, tracker.Tier{})
	noErr(t, err)
	noErr(t, r.prepare(t.Context(), &st, i))

	return st
}

func wantPrompt(t *testing.T, prompt string, parts ...string) {
	t.Helper()

	for _, want := range parts {
		if !strings.Contains(prompt, want) {
			t.Errorf("prompt lacks %q:\n%s", want, prompt)
		}
	}
}

func TestDevkubeStepRunsAndCleansUp(t *testing.T) {
	t.Parallel()

	r, f, downs := devkubeRunner(t)
	ctx := t.Context()
	part := devkubePart(t, r, devkubeMakefile)
	wt := r.checkout(tracker.KindPart).Dir(&part)

	passed := ans(tracker.ResPassed, &tracker.Output{Report: "the migration ran on devkube data, not stage's",
		Checks: []tracker.TestCheck{{Check: "POST /apps answers 201", Sent: "POST /apps", Got: "201", Verdict: "passed"}}})
	f.answers[tracker.RoleTester] = func(name string) (answer, func()) {
		a, _ := passed(name)

		return a, func() {
			put(t, filepath.Join(wt, "a.txt"), "edited by the step\n")
			put(t, filepath.Join(wt, "seed.sql"), "insert\n")
		}
	}

	in, err := r.Input(hostCtx(t, r), &part)
	noErr(t, err)

	fin := r.Final(ctx, in, &flow.Decision{Kind: flow.Launch, Step: tracker.StepTest, Role: tracker.RoleTester}, true)
	// The first launch reads the devkube outside the tick, the second starts the step.
	for range 2 {
		if kind, lerr := r.LaunchMove(ctx, in, &fin, true); lerr != nil || kind != flow.Launch {
			t.Fatalf("launchMove = %q, %v", kind, lerr)
		}

		r.flights.Wait()
	}

	wantPrompt(t, f.prompts[tracker.RoleTester][0], "1. POST /apps answers 201", "2. applications has no row", "devkube data, not stage's",
		"namespace core", "'INSERT|UPDATE|DELETE …' --write", "never by editing seeds")

	r.settle(ctx, false)
	r.part.SettleDevkube(ctx)
	r.flights.Wait()

	st := newestStepOf(t, r, part.ID)
	if st.Step != tracker.StepTest || st.Result != tracker.ResPassed || len(st.Output.Checks) != 1 {
		t.Fatalf("step %+v, want a passed test step with its check", st)
	}

	if want := []string{"a.txt", "seed.sql"}; !slices.Equal(st.Output.Reverted, want) {
		t.Errorf("reverted %v, want %v", st.Output.Reverted, want)
	}

	if status := git(t, wt, "status", "--porcelain"); status != "" {
		t.Errorf("the worktree after the step:\n%s", status)
	}

	if !slices.Equal(*downs, []string{wt}) {
		t.Errorf("down ran %v, want once on %s", *downs, wt)
	}

	if h, _ := stub(r).part.Leases.Holder(ctx, "kind-dev", "core"); h != nil {
		t.Errorf("lease left behind: %+v", h)
	}
}

func TestDevkubeCommitFailsTheStep(t *testing.T) {
	t.Parallel()

	r, _, downs := devkubeRunner(t)
	ctx := t.Context()
	part := devkubePart(t, r, devkubeMakefile)
	wt := r.checkout(tracker.KindPart).Dir(&part)
	head := git(t, wt, "rev-parse", "HEAD")

	st := startDevkube(t, r, &part)

	put(t, filepath.Join(wt, "b.txt"), "b\n")
	git(t, wt, "add", "b.txt")
	git(t, wt, "commit", "-q", "-m", "A commit by the step")
	writeAnswer(t, r, &st, tracker.ResPassed, &tracker.Output{Report: "all good"})

	noErr(t, r.finish(ctx, &st))

	got := newestStepOf(t, r, part.ID)
	if got.Result != tracker.ResFailed || !strings.Contains(got.Output.Report, "HEAD") {
		t.Fatalf("step %s %q, want failed for the commit", got.Result, got.Output.Report)
	}

	if now := git(t, wt, "rev-parse", "HEAD"); now != head {
		t.Errorf("HEAD %s, want it reset to %s", now, head)
	}

	r.part.SettleDevkube(ctx)
	r.flights.Wait()

	if len(*downs) != 1 {
		t.Errorf("down ran %v", *downs)
	}
}

func TestDevkubeStoppedStepIsPutBackAndDowned(t *testing.T) {
	t.Parallel()

	r, _, downs := devkubeRunner(t)
	ctx := t.Context()
	part := devkubePart(t, r, devkubeMakefile)
	wt := r.checkout(tracker.KindPart).Dir(&part)

	st := startDevkube(t, r, &part)
	put(t, filepath.Join(wt, "a.txt"), "left by a stopped step\n")

	_, err := r.t.EndStep(ctx, st.ID, &tracker.End{Result: tracker.ResStopped, Output: tracker.Output{Report: "timed out"}})
	noErr(t, err)

	r.part.DevDown = func(_ context.Context, w, _ string, _ []string, _ io.Writer) error {
		*downs = append(*downs, w)

		return errMakeExit
	}

	r.part.SettleDevkube(ctx)
	r.flights.Wait()

	if status := git(t, wt, "status", "--porcelain"); status != "" {
		t.Errorf("worktree after a stopped step:\n%s", status)
	}

	if len(*downs) != 1 {
		t.Errorf("down ran %v", *downs)
	}

	if h, _ := stub(r).part.Leases.Holder(ctx, "kind-dev", "core"); h != nil {
		t.Errorf("a failed down kept the lease: %+v", h)
	}

	cards, err := r.t.Cards(ctx, tracker.KindPart, 0)
	noErr(t, err)

	var probs []string

	for k := range cards {
		for _, e := range cards[k].Events {
			if cards[k].ID == part.ID && e.Kind == tracker.EventProblem {
				probs = append(probs, e.Text)
			}
		}
	}

	if len(probs) == 0 || !strings.Contains(probs[len(probs)-1], "taking down the devkube core failed") {
		t.Errorf("problems %q, want the failed down", probs)
	}
}

func TestDevkubeRestartLosesTheCutStep(t *testing.T) {
	t.Parallel()

	r, _, downs := devkubeRunner(t)
	ctx := t.Context()
	part := devkubePart(t, r, devkubeMakefile)

	st := startDevkube(t, r, &part)
	r.settle(ctx, true)

	got := newestStepOf(t, r, part.ID)
	if got.ID != st.ID || got.Result != tracker.ResLost {
		t.Fatalf("a cut test step after a restart: %+v, want it lost, not rerun in place", got)
	}

	r.part.SettleDevkube(ctx)
	r.flights.Wait()

	if len(*downs) != 1 {
		t.Errorf("down ran %v", *downs)
	}
}

// slowWorktrees is a Worktrees whose creation waits until release closes; started says it began.
type slowWorktrees struct {
	partflow.Worktrees

	started chan string
	release chan struct{}
	err     error
}

func (w *slowWorktrees) CreateWorktree(ctx context.Context, repo, branch string) (dir, base string, behind int, err error) {
	w.started <- branch

	select {
	case <-w.release:
	case <-ctx.Done():
		return "", "", 0, ctx.Err()
	}

	if w.err != nil {
		return "", "", 0, w.err
	}

	return w.Worktrees.CreateWorktree(ctx, repo, branch)
}

func slowTake(t *testing.T) (r *Runner, w *slowWorktrees, id int64) {
	t.Helper()

	r, _, _ = newRunner(t)
	partRepos(t, r)

	w = &slowWorktrees{Worktrees: stub(r).worktrees, started: make(chan string, 4), release: make(chan struct{})}
	stub(r).worktrees = w

	id = filePart(t, r, "api", tracker.SizeM).ID

	return r, w, id
}

func TestTakeCreatesCheckoutOutsideTheLock(t *testing.T) {
	t.Parallel()

	r, w, id := slowTake(t)
	ctx := t.Context()

	r.Tick(hostCtx(t, r))

	if branch := <-w.started; branch != "T-1-api" {
		t.Fatalf("created %q", branch)
	}

	locked := make(chan struct{})

	go func() {
		r.NoPipeline(ctx, "https://example.invalid/mr/1", true, time.Hour)
		r.Tick(hostCtx(t, r))
		close(locked)
	}()

	select {
	case <-locked:
	case <-time.After(10 * time.Second):
		t.Fatal("NoPipeline and the next Tick wait for the checkout")
	}

	if len(w.started) != 0 {
		t.Errorf("the item was taken a second time: %d creations", len(w.started))
	}

	if err := r.Drop(ctx, id); !errors.Is(err, ErrFlight) {
		t.Errorf("a drop while the checkout is created: %v, want a refusal", err)
	}

	if err := r.ClosePart(ctx, id); !errors.Is(err, ErrFlight) {
		t.Errorf("a close while the checkout is created: %v, want a refusal", err)
	}

	if got := stateOf(t, r, id); got == tracker.StateWorking {
		t.Fatalf("working before the checkout exists")
	}

	close(w.release)
	r.flights.Wait()

	if got := stateOf(t, r, id); got != tracker.StateWorking {
		t.Errorf("part is %s once the checkout exists, want working", got)
	}
}

func TestSecondTakeDuringCheckoutIsRefused(t *testing.T) {
	t.Parallel()

	r, w, id := slowTake(t)
	ctx := t.Context()

	r.Tick(hostCtx(t, r))
	<-w.started

	item, err := r.t.Get(ctx, id)
	if err != nil {
		t.Fatal(err)
	}

	r.mu.Lock()

	failed := false

	r.takeOrAway(ctx, &item, func(context.Context, error) { failed = true })
	err = r.TakeUser(ctx, &item)

	r.mu.Unlock()

	if failed || len(w.started) != 0 {
		t.Errorf("a second take started: failed %v, %d creations", failed, len(w.started))
	}

	if !errors.Is(err, ErrFlight) {
		t.Errorf("the user's take during the checkout: %v, want ErrFlight", err)
	}

	close(w.release)
	r.flights.Wait()

	if got := stateOf(t, r, id); got != tracker.StateWorking {
		t.Errorf("part is %s, want working", got)
	}
}

func TestClosedDuringCheckoutLeavesNoCheckout(t *testing.T) {
	t.Parallel()

	r, w, id := slowTake(t)
	ctx := t.Context()

	r.Tick(hostCtx(t, r))
	<-w.started

	if err := r.t.SetState(ctx, id, tracker.RolePatrol, tracker.StateWontfix, tracker.Waiting{}); err != nil {
		t.Fatal(err)
	}

	close(w.release)
	r.flights.Wait()

	item, err := r.t.Get(ctx, id)
	if err != nil {
		t.Fatal(err)
	}

	if item.State != tracker.StateWontfix {
		t.Errorf("part is %s, want wontfix", item.State)
	}

	if _, serr := os.Stat(r.checkout(tracker.KindPart).Dir(&item)); !os.IsNotExist(serr) {
		t.Errorf("the checkout of a closed part stays: %v", serr)
	}
}

func TestTakeCountsAgainstItsKindsSlots(t *testing.T) {
	t.Parallel()

	r, w, first := slowTake(t)
	second := filePart(t, r, "ui", tracker.SizeM).ID

	r.Running().Slots = map[tracker.Kind]int{tracker.KindPart: 1}

	r.Tick(hostCtx(t, r))
	<-w.started
	r.Tick(hostCtx(t, r))

	if len(w.started) != 0 || stateOf(t, r, second) == tracker.StateWorking {
		t.Errorf("a second part was taken while the only slot's checkout is created: %v", w.started)
	}

	close(w.release)
	r.flights.Wait()

	if got := stateOf(t, r, first); got != tracker.StateWorking {
		t.Errorf("first part %s, want working", got)
	}
}

func TestFailedCheckoutFreesTheSlot(t *testing.T) {
	t.Parallel()

	r, w, id := slowTake(t)
	w.err = errFetchFailed

	close(w.release)
	ticks(t, r, 1)

	if got := stateOf(t, r, id); got == tracker.StateWorking {
		t.Errorf("part is %s after a failed checkout", got)
	}

	if n := r.TakingOf(tracker.KindPart); n != 0 {
		t.Errorf("%d checkouts still being created", n)
	}

	if _, ok := r.inflight[id]; ok {
		t.Error("the failed take stays in flight")
	}
}

func TestSlowTickLogsPhases(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)

	var lines []string

	stub(r).warnSink = func(key string, _ int64, _, format string, args ...any) {
		lines = append(lines, key+" "+fmt.Sprintf(format, args...))
	}
	r.SlowTick = time.Nanosecond

	ticks(t, r, 1)

	if len(lines) != 1 || !strings.HasPrefix(lines[0], "runner-slow-tick slow tick: ") {
		t.Fatalf("lines %q, want one slow tick", lines)
	}

	for _, phase := range []string{"start ", "advance ", "notes ", "intake ", "take ", "warm ", "idle "} {
		if !strings.Contains(lines[0], phase) {
			t.Errorf("the line lacks the phase %q: %s", phase, lines[0])
		}
	}

	r.SlowTick = time.Hour
	lines = nil

	ticks(t, r, 1)

	if len(lines) != 0 {
		t.Errorf("a quick tick logged %q", lines)
	}
}
