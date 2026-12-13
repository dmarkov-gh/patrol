package issueflow

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"

	"patrol/internal/flow"
	"patrol/internal/tracker"
)

func TestSketchDue(t *testing.T) {
	t.Parallel()

	issue := func(state tracker.State) *tracker.Item {
		return &tracker.Item{Kind: tracker.KindIssue, State: state}
	}
	mockup := []tracker.Step{{ID: 4, Step: tracker.StepMockup, Ended: 9}}
	open := []tracker.Ask{{Step: 4}}
	answered := []tracker.Ask{{Step: 4, Answered: 8, AnswerKey: "A"}}

	for _, c := range []struct {
		name  string
		i     *tracker.Item
		steps []tracker.Step
		asks  []tracker.Ask
		next  string
		want  bool
	}{
		{"working, mockup waits for a slot", issue(tracker.StateWorking), nil, nil, tracker.StepMockup, true},
		{"asking, the last mockup's ask is open", issue(tracker.StateAsking), mockup, open, "", true},
		{"the mockup's ask is answered", issue(tracker.StateAsking), mockup, answered, "", false},
		{"code next", issue(tracker.StateWorking), mockup, answered, tracker.StepCode, false},
		{"plan next", issue(tracker.StateWorking), nil, nil, tracker.StepPlan, false},
		{"groomed", issue(tracker.StateGroomed), nil, nil, tracker.StepMockup, false},
		{"a part", &tracker.Item{Kind: tracker.KindPart, State: tracker.StateWorking}, nil, nil, tracker.StepMockup, false},
		{"an ask of an older mockup", issue(tracker.StateAsking),
			[]tracker.Step{{ID: 2, Step: tracker.StepMockup, Ended: 5}, {ID: 6, Step: tracker.StepMockup, Ended: 9}}, []tracker.Ask{{Step: 2}}, "", false},
	} {
		if got := SketchDue(c.i, c.steps, c.asks, c.next); got != c.want {
			t.Errorf("%s: SketchDue = %v, want %v", c.name, got, c.want)
		}
	}
}

// askingSketch is an adopted sketch taken to work and advanced to the user's approval of its mockup.
func askingSketch(t *testing.T) (r *Runner, root string, id int64) {
	t.Helper()

	r, root, id = adoptedSketch(t)
	ctx := t.Context()

	i, err := r.t.Get(ctx, id)
	noErr(t, err)
	noErr(t, r.t.SetState(ctx, id, tracker.RolePatrol, tracker.StateGroomed, tracker.Waiting{}))
	noErr(t, r.Take(ctx, &i))

	i, err = r.t.Get(ctx, id)
	noErr(t, err)

	if kind, aerr := advanceRead(t, r, &i, true); aerr != nil || kind != flow.AskUser {
		t.Fatalf("advance after Take: %q, %v, want the mockup's ask", kind, aerr)
	}

	i, err = r.t.Get(ctx, id)
	noErr(t, err)

	if i.State != tracker.StateAsking {
		t.Fatalf("issue is %s, want asking", i.State)
	}

	return r, root, id
}

func TestRecordSketchAnswersNewStep(t *testing.T) {
	t.Parallel()

	r, root, id := askingSketch(t)
	ctx := t.Context()

	steps, err := r.t.Steps(ctx, id, 0)
	noErr(t, err)

	old := steps[len(steps)-1].ID

	if err = r.CheckSketch(ctx, id); err != nil {
		t.Fatalf("a sketch on an asking issue: %v", err)
	}

	put(t, filepath.Join(r.Worktree(id), "ui", "redrawn.txt"), "redrawn\n")
	put(t, filepath.Join(r.Worktree(id), "app", "x.go"), "package x\n")

	runDir := filepath.Join(root, "_work", "team", "designer", "runs", "chat-13")
	put(t, filepath.Join(runDir, "again.png"), "png2")

	noErr(t, r.RecordSketch(ctx, id, runDir, "Redrawn.\nTwo lines."))

	i, last := wantSketchStep(t, r, id, old)

	if got := git(t, root, "rev-list", "--count", "main.."+Branch(id)); got != "2" {
		t.Errorf("%s commits over main, want the adopted one and the new sketch's", got)
	}

	if got := git(t, r.Worktree(id), "show", "--format=%G? %s", "--name-only", "HEAD"); got != "N Sketch of #"+strconv.FormatInt(id, 10)+"\n\nui/redrawn.txt" {
		t.Errorf("sketch commit %q, want unsigned with ui/redrawn.txt only", got)
	}

	if _, err = os.Stat(r.sketchPendingDir(id)); err == nil {
		t.Error("the pending dir stayed")
	}

	in, err := r.Input(hostCtx(t, r), &i)
	noErr(t, err)

	if d := flow.Next(in); d.Kind != flow.AskUser || d.Ask.Kind != flow.AskMockup || d.Ask.Step != last.ID {
		t.Errorf("flow decides %+v, want the mockup's ask on step %d", d, last.ID)
	}
}

// wantSketchStep expects the old mockup's ask closed, the issue back in work and a second done designer mockup step
// holding the report and the run dir's shot; it returns the issue and that step.
func wantSketchStep(t *testing.T, r *Runner, id, old int64) (tracker.Item, tracker.Step) {
	t.Helper()

	ctx := t.Context()

	wantAskClosed(t, r, id, old)

	i, err := r.t.Get(ctx, id)
	noErr(t, err)

	if i.State != tracker.StateWorking {
		t.Errorf("issue is %s, want working", i.State)
	}

	steps, err := r.t.Steps(ctx, id, 0)
	noErr(t, err)

	last := steps[len(steps)-1]
	if len(steps) != 2 || last.ID == old || last.Step != tracker.StepMockup || last.Role != tracker.RoleDesigner ||
		last.Result != tracker.ResDone || last.Output.Report != "Redrawn.\nTwo lines." {
		t.Fatalf("steps %+v, want a second done designer mockup with the report", steps)
	}

	wantShot(t, r, id, last.ID, "again.png")

	return i, last
}

// wantAskClosed expects the issue's one ask, that of step, closed unanswered.
func wantAskClosed(t *testing.T, r *Runner, id, step int64) {
	t.Helper()

	asks, err := r.t.Asks(t.Context(), id)
	noErr(t, err)

	if len(asks) != 1 || asks[0].Step != step || asks[0].Answered == 0 || asks[0].AnswerKey != tracker.AnswerClosed {
		t.Errorf("asks %+v, want the old mockup's ask closed", asks)
	}
}

// wantShot expects name to be the one mockup artifact of step.
func wantShot(t *testing.T, r *Runner, id, step int64, name string) {
	t.Helper()

	arts, err := r.t.Artifacts(t.Context(), id)
	noErr(t, err)

	var shots []string

	for _, a := range arts {
		if a.Step == step && a.Kind == tracker.ArtMockup {
			shots = append(shots, filepath.Base(a.Path))
		}
	}

	if len(shots) != 1 || shots[0] != name {
		t.Errorf("shots of step %d: %v, want %s", step, shots, name)
	}
}

func TestKeepSketchFilesOnlyImages(t *testing.T) {
	t.Parallel()

	r, root, id := adoptedSketch(t)
	runDir := filepath.Join(root, "_work", "team", "designer", "runs", "chat-14")
	put(t, filepath.Join(runDir, "view.png"), "png")
	put(t, filepath.Join(runDir, "notes.md"), "draft")

	noErr(t, r.keepSketchFiles(id, runDir, "Report."))

	entries, err := os.ReadDir(r.sketchPendingDir(id))
	noErr(t, err)

	got := make([]string, 0, len(entries))
	for _, e := range entries {
		got = append(got, e.Name())
	}

	if !slices.Contains(got, "view.png") || !slices.Contains(got, sketchReport) || slices.Contains(got, "notes.md") {
		t.Errorf("pending files %v, want view.png and %s but not notes.md", got, sketchReport)
	}
}

func TestCheckSketchRefuses(t *testing.T) {
	t.Parallel()

	r, _, id := askingSketch(t)
	ctx := t.Context()

	noErr(t, r.t.CloseAsks(ctx, id))

	if err := r.CheckSketch(ctx, id); err == nil {
		t.Error("a sketch on an issue whose mockup is answered was allowed")
	}
}

func TestRefreshSketchMovesLaneOntoMain(t *testing.T) {
	t.Parallel()

	r, _, root := newRunner(t)
	id := takeLane(t, r)
	wt := r.Worktree(id)

	put(t, filepath.Join(wt, "ui", "hero.txt"), "hero\n")
	put(t, filepath.Join(root, "docs", "main.md"), "main\n")
	git(t, root, "add", "-A")
	git(t, root, "commit", "-q", "-m", "main moves")

	noErr(t, r.RefreshSketch(t.Context(), id))

	git(t, wt, "merge-base", "--is-ancestor", "main", "HEAD")

	if got, err := os.ReadFile(filepath.Join(wt, "ui", "hero.txt")); err != nil || string(got) != "hero\n" {
		t.Errorf("the lane's edit is %q, %v, want it kept", got, err)
	}

	if _, err := os.Stat(filepath.Join(wt, "docs", "main.md")); err != nil {
		t.Errorf("main's commit is not in the lane: %v", err)
	}
}

func TestRefreshSketchConflict(t *testing.T) {
	t.Parallel()

	r, _, root := newRunner(t)
	id := conflictLane(t, r, root)

	checkConflict(t, r, root, id, r.RefreshSketch(t.Context(), id))
}

func TestAdvanceHoldsSketchingIssue(t *testing.T) {
	t.Parallel()

	r, _, id := adoptedSketch(t)
	ctx := t.Context()

	i, err := r.t.Get(ctx, id)
	noErr(t, err)
	noErr(t, r.t.SetState(ctx, id, tracker.RolePatrol, tracker.StateGroomed, tracker.Waiting{}))
	noErr(t, r.Take(ctx, &i))

	i, err = r.t.Get(ctx, id)
	noErr(t, err)

	stub(r).sketching = func(_ context.Context, n int64) bool { return n == id }

	if kind, aerr := r.advance(hostCtx(t, r), &i, true); aerr != nil || kind != "" {
		t.Fatalf("advance while sketching: %q, %v, want no move", kind, aerr)
	}

	if asks, aerr := r.t.Asks(ctx, id); aerr != nil || len(asks) != 0 {
		t.Fatalf("asks %+v, %v while sketching, want none", asks, aerr)
	}

	stub(r).sketching = func(context.Context, int64) bool { return false }

	if kind, aerr := advanceRead(t, r, &i, true); aerr != nil || kind != flow.AskUser {
		t.Fatalf("advance after the chat: %q, %v, want the mockup's ask", kind, aerr)
	}
}
