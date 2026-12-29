package patrol

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"patrol/internal/area"
	"patrol/internal/areachat"
	"patrol/internal/issueflow"
	"patrol/internal/proc"
	"patrol/internal/sandboxset"
	"patrol/internal/session"
	"patrol/internal/tracker"
)

// mockupAsk is an issue in work with its drawn mockup awaiting approval; lane makes its worktree.
func mockupAsk(t *testing.T, p *Patrol, lane bool) int64 {
	t.Helper()

	ctx := t.Context()

	id, err := p.tracker.File(ctx, &tracker.NewItem{Category: tracker.CategoryFriction, Origin: tracker.OriginUser, Title: "Hero"})
	noErr(t, err)

	g := &tracker.Groom{Cause: "c", Size: tracker.SizeS, DoneWhen: []tracker.DoneLine{{Text: "works", By: tracker.ByCode}}, Fix: []tracker.Fix{{Path: "ui/a.tsx", Change: "edit"}}}
	noErr(t, p.tracker.PutGroom(ctx, id, tracker.RoleLead, g))

	if lane {
		i, gerr := p.tracker.Get(ctx, id)
		noErr(t, gerr)
		noErr(t, p.runner.Take(ctx, &i))
	} else {
		noErr(t, p.tracker.SetState(ctx, id, tracker.RolePatrol, tracker.StateWorking, tracker.Waiting{}))
	}

	st, err := p.tracker.StartStep(ctx, id, tracker.StepMockup, tracker.RoleDesigner, tracker.Tier{})
	noErr(t, err)

	_, err = p.tracker.EndStep(ctx, st.ID, &tracker.End{Result: tracker.ResDone, Output: tracker.Output{Report: "Drawn."}})
	noErr(t, err)

	_, err = p.tracker.AskUser(ctx, &tracker.Ask{Item: id, Step: st.ID, Question: "mockup?", Options: []tracker.Option{
		{Key: "A", Label: "approve", Action: tracker.ActApprove}}})
	noErr(t, err)

	return id
}

func TestOpenIssueSketchOnLane(t *testing.T) {
	t.Parallel()

	p, lanes := sketchPatrol(t)
	id := mockupAsk(t, p, true)
	lane := issueflow.Lane(id)

	_ = p.areaChats().OpenIssueSketch(t.Context(), id, tracker.Tier{}, false) // the session has no cmux to start in

	if !slices.Equal(*lanes, []string{lane}) {
		t.Errorf("dev page started for %v, want %s", *lanes, lane)
	}

	launch, err := os.ReadFile(filepath.Join(p.paths.Run, "launch", session.AgentChatName("designer")+".zsh"))
	noErr(t, err)

	if want := fmt.Sprintf("--sketch _work/issues/lanes/%s %s --issue %d", lane, fakeSketchURL, id); !strings.Contains(string(launch), want) {
		t.Errorf("the launch lacks %q:\n%s", want, launch)
	}

	if want := filepath.Join(p.paths.Work, "issues", "lanes", lane, "ui"); !strings.Contains(string(launch), want) {
		t.Errorf("the launch lacks the write dir %q:\n%s", want, launch)
	}

	runs, err := p.areaRuns().Of(t.Context(), "designer", 1)
	if err != nil || len(runs) != 1 || runs[0].Item != id {
		t.Fatalf("designer runs %+v, %v, want one for issue %d", runs, err, id)
	}

	sketch := fmt.Sprintf("s%d", runs[0].ID)
	if _, serr := os.Stat(filepath.Join(p.paths.Work, "issues", "lanes", sketch)); serr == nil {
		t.Errorf("a %s worktree was made", sketch)
	}

	if out, gerr := proc.Git(t.Context(), p.paths.Root, "branch", "--list", "steward-"+sketch); gerr != nil || out != "" {
		t.Errorf("a sketch branch was made: %q, %v", out, gerr)
	}
}

// mainCommit commits file holding text on main in the root; an empty file makes an empty commit.
func mainCommit(t *testing.T, p *Patrol, file, text string) {
	t.Helper()

	ctx := t.Context()

	author := append(proc.Unsigned(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")

	if file != "" {
		noErr(t, os.WriteFile(filepath.Join(p.paths.Root, file), []byte(text), 0o600))

		_, err := proc.Git(ctx, p.paths.Root, "add", file)
		noErr(t, err)
	}

	_, err := proc.GitEnv(ctx, p.paths.Root, author, "commit", "-q", "--allow-empty", "-m", "main moves")
	noErr(t, err)
}

func TestIssueSketchRefreshesBeforeDevPreview(t *testing.T) {
	t.Parallel()

	p, _ := sketchPatrol(t)
	id := mockupAsk(t, p, true)
	wt := issueflow.LaneDir(p.paths.Work, id)

	mainCommit(t, p, "", "")

	var onMain bool

	p.devPreview = func(ctx context.Context, _ string) (string, error) {
		_, err := proc.Git(ctx, wt, "merge-base", "--is-ancestor", "main", "HEAD")
		onMain = err == nil

		if err != nil {
			t.Logf("merge-base: %v", err)
		}

		return fakeSketchURL, nil
	}

	err := p.areaChats().OpenIssueSketch(t.Context(), id, tracker.Tier{}, false) // the session has no cmux to start in
	t.Logf("OpenIssueSketch: %v", err)

	if !onMain {
		t.Error("the dev page started with the lane behind main")
	}
}

func TestIssueSketchConflictRefused(t *testing.T) {
	t.Parallel()

	p, lanes := sketchPatrol(t)
	id := mockupAsk(t, p, true)
	wt := issueflow.LaneDir(p.paths.Work, id)

	noErr(t, os.WriteFile(filepath.Join(wt, "a.txt"), []byte("lane\n"), 0o600))
	mainCommit(t, p, "a.txt", "main\n")

	err := p.areaChats().OpenIssueSketch(t.Context(), id, tracker.Tier{}, false)
	if !errors.Is(err, issueflow.ErrConflict) {
		t.Errorf("sketch error %v, want a conflict", err)
	}

	if len(*lanes) != 0 {
		t.Errorf("dev page started for %v on a conflicted lane", *lanes)
	}

	runs, rerr := p.areaRuns().Of(t.Context(), "designer", 1)
	if rerr != nil || len(runs) != 1 || runs[0].Result != area.EndLost || !strings.Contains(runs[0].Output.Report, "a.txt") {
		t.Errorf("designer runs %+v, %v, want one lost naming a.txt", runs, rerr)
	}

	out, gerr := proc.Git(t.Context(), wt, "diff", "--name-only", "--diff-filter=U")
	if gerr != nil || out != "a.txt" {
		t.Errorf("unmerged files %q, %v, want a.txt left in the lane", out, gerr)
	}
}

func TestOpenIssueSketchRefused(t *testing.T) {
	t.Parallel()

	ctx := t.Context()

	t.Run("no mockup due", func(t *testing.T) {
		t.Parallel()

		p, lanes := sketchPatrol(t)
		id := mockupAsk(t, p, true)
		noErr(t, p.tracker.CloseAsks(ctx, id))

		if err := p.areaChats().OpenIssueSketch(ctx, id, tracker.Tier{}, false); err == nil || len(*lanes) != 0 {
			t.Errorf("a sketch with the mockup answered: %v, dev pages %v", err, *lanes)
		}
	})

	t.Run("no lane", func(t *testing.T) {
		t.Parallel()

		p, lanes := sketchPatrol(t)
		id := mockupAsk(t, p, false)

		if err := p.areaChats().OpenIssueSketch(ctx, id, tracker.Tier{}, false); err == nil || len(*lanes) != 0 {
			t.Errorf("a sketch with no lane: %v, dev pages %v", err, *lanes)
		}
	})

	t.Run("step running", func(t *testing.T) {
		t.Parallel()

		p, lanes := sketchPatrol(t)
		id := mockupAsk(t, p, true)
		noErr(t, p.tracker.CloseAsks(ctx, id))
		noErr(t, p.tracker.SetState(ctx, id, tracker.RolePatrol, tracker.StateWorking, tracker.Waiting{}))
		_, err := p.tracker.StartStep(ctx, id, tracker.StepMockup, tracker.RoleDesigner, tracker.Tier{})
		noErr(t, err)

		if err = p.areaChats().OpenIssueSketch(ctx, id, tracker.Tier{}, false); err == nil || len(*lanes) != 0 {
			t.Errorf("a sketch with a step running: %v, dev pages %v", err, *lanes)
		}
	})

	t.Run("designer busy", func(t *testing.T) {
		t.Parallel()

		p, lanes := sketchPatrol(t)
		id := mockupAsk(t, p, true)
		_, err := p.areaRuns().Start(ctx, "designer", area.KindDeep, "h", nil)
		noErr(t, err)

		if err = p.areaChats().OpenIssueSketch(ctx, id, tracker.Tier{}, false); err == nil || len(*lanes) != 0 || areaRunCount(t, p, "designer") != 1 {
			t.Errorf("a sketch beside an open run: %v, dev pages %v", err, *lanes)
		}
	})
}

// openedIssueSketch is a designer chat run on issue id's lane with a running session.
func openedIssueSketch(t *testing.T, p *Patrol, id int64) (area.Run, *session.Session) {
	t.Helper()

	ctx := t.Context()
	name := session.AgentChatName("designer")

	run, err := p.areaRuns().Start(ctx, "designer", area.KindChat, "h", nil)
	noErr(t, err)
	noErr(t, p.areaRuns().SetItem(ctx, run.ID, id))
	noErr(t, p.areaRuns().SetSession(ctx, run.ID, name))

	s := &session.Session{Name: name, Kind: session.KindChat, State: session.StateRunning, Cwd: p.paths.Root, PID: fakeClaude(t, t.TempDir())}
	noErr(t, p.sessions.Put(ctx, s))

	return run, s
}

func TestSettleIssueSketch(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		name, report string
		steps        int
	}{
		{"with a report", "Redrawn.\nTwo lines.", 2},
		{"without one", "", 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			p, _ := sketchPatrol(t)
			ctx := t.Context()
			id := mockupAsk(t, p, true)
			run, s := openedIssueSketch(t, p, id)

			hero := filepath.Join(p.paths.Work, "issues", "lanes", issueflow.Lane(id), "ui", "hero.txt")
			noErr(t, os.MkdirAll(filepath.Dir(hero), 0o755))
			noErr(t, os.WriteFile(hero, []byte("hero\n"), 0o600))

			shot := filepath.Join(p.paths.Root, sandboxset.RunDir("designer", fmt.Sprintf("chat-%d", run.ID)), "shot.png")
			noErr(t, os.MkdirAll(filepath.Dir(shot), 0o755))
			noErr(t, os.WriteFile(shot, []byte("png"), 0o600))

			if c.report != "" {
				noErr(t, p.areaRuns().SetReport(ctx, run.ID, c.report))
			}

			closeChat(t, p, s)

			_, err := p.areaRunner().SettleRuns(ctx)
			noErr(t, err)

			wantState := tracker.StateAsking
			if c.report != "" {
				wantState = tracker.StateWorking
			}

			wantIssueSketchSettled(t, p, id, c.steps, wantState)
		})
	}
}

func TestSettleSketchIdeaUnchanged(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		name, result string
		filed        int
	}{
		{"without a result", "", 0},
		{"with a result", "Hero page\n\nDone when:\n- x\n\nDrawn.\nTwo lines.", 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			p, _ := sketchPatrol(t)
			ctx := t.Context()
			id := mockupAsk(t, p, true)

			name := session.AgentChatName("designer")
			run, err := p.areaRuns().Start(ctx, "designer", area.KindChat, "h", nil)
			noErr(t, err)
			noErr(t, p.areaRuns().SetSession(ctx, run.ID, name))

			s := &session.Session{Name: name, Kind: session.KindChat, State: session.StateRunning, Cwd: p.paths.Root, PID: fakeClaude(t, t.TempDir())}
			noErr(t, p.sessions.Put(ctx, s))

			wt := sketchWithShot(t, p, run.ID)

			if c.result != "" {
				noErr(t, p.areaRuns().SetReport(ctx, run.ID, c.result))
			}

			closeChat(t, p, s)

			_, err = p.areaRunner().SettleRuns(ctx)
			noErr(t, err)

			runs, err := p.areaRuns().Of(ctx, "designer", 1)
			if err != nil || len(runs) != 1 || runs[0].Ended == 0 || len(runs[0].Outcome.Errors) != 0 || len(runs[0].Outcome.Issues) != c.filed {
				t.Fatalf("the settled run %+v, %v, want %d filed issues", runs, err, c.filed)
			}

			wantSketchGone(t, p, run.ID, wt)
			wantLaneKept(t, p, id)
		})
	}
}

// wantLaneKept expects issue id's lane and its branch to stand.
func wantLaneKept(t *testing.T, p *Patrol, id int64) {
	t.Helper()

	if _, err := os.Stat(filepath.Join(p.paths.Work, "issues", "lanes", issueflow.Lane(id), ".git")); err != nil {
		t.Errorf("the lane went: %v", err)
	}

	if out, err := proc.Git(t.Context(), p.paths.Root, "branch", "--list", issueflow.Branch(id)); err != nil || out == "" {
		t.Errorf("the lane's branch went: %q, %v", out, err)
	}
}

// wantIssueSketchSettled expects the designer's run ended without errors, the issue in state with steps steps, and its lane and branch kept.
func wantIssueSketchSettled(t *testing.T, p *Patrol, id int64, steps int, state tracker.State) {
	t.Helper()

	ctx := t.Context()

	runs, err := p.areaRuns().Of(ctx, "designer", 1)
	if err != nil || len(runs) != 1 || runs[0].Ended == 0 || len(runs[0].Outcome.Errors) != 0 {
		t.Fatalf("the settled run %+v, %v", runs, err)
	}

	got, err := p.tracker.Steps(ctx, id, 0)
	noErr(t, err)

	i, err := p.tracker.Get(ctx, id)
	noErr(t, err)

	if len(got) != steps || i.State != state {
		t.Errorf("%d steps, issue %s, want %d and %s", len(got), i.State, steps, state)
	}

	wantLaneKept(t, p, id)
}

func TestSketchingIsTheDesignersChatOnTheIssue(t *testing.T) {
	t.Parallel()

	p, _ := sketchPatrol(t)
	id := mockupAsk(t, p, true)

	if p.areaChats().Sketching(t.Context(), id) {
		t.Fatal("sketching with no chat open")
	}

	openedIssueSketch(t, p, id)

	if !p.areaChats().Sketching(t.Context(), id) || p.areaChats().Sketching(t.Context(), id+1) {
		t.Errorf("sketching issue %d: %v, issue %d: %v, want true and false", id, p.areaChats().Sketching(t.Context(), id), id+1, p.areaChats().Sketching(t.Context(), id+1))
	}
}

func TestSketchViewStates(t *testing.T) {
	t.Parallel()

	i := &tracker.ItemView{}
	i.ID, i.Kind, i.State, i.NextStep = 5, tracker.KindIssue, tracker.StateWorking, tracker.StepMockup
	open := map[int64]bool{}

	for _, c := range []struct {
		name string
		open map[int64]bool
		busy bool
		want string
	}{
		{"due", open, false, areachat.SketchDue},
		{"busy", open, true, areachat.SketchBusy},
		{"open", map[int64]bool{5: true}, true, areachat.SketchOpen},
	} {
		if got := areachat.SketchView(i, c.open, c.busy); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}

	i.NextStep = tracker.StepCode
	if got := areachat.SketchView(i, open, false); got != "" {
		t.Errorf("code next: %q, want none", got)
	}
}
