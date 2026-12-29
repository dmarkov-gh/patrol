package issueflow

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode"

	"patrol/internal/area"
	"patrol/internal/contract"
	"patrol/internal/flow"
	"patrol/internal/store/storetest"
	"patrol/internal/tracker"
)

// approvedIssue is a filed issue with the approvals, run through its groom by ticks, whose asks a stepAskStore keeps.
func approvedIssue(t *testing.T, approvals ...string) (r *Runner, f *fakeSessions, id int64, store *stepAskStore) {
	t.Helper()

	store = &stepAskStore{}
	r, f, id = approvedIssueOn(t, func(r *Runner) { stub(r).stepAsks, stub(r).fileStepAsk = store.list, store.file },
		approvals...)

	return r, f, id, store
}

// approvedIssueOn is approvedIssue with the asks wire gives the runner.
func approvedIssueOn(t *testing.T, wire func(*Runner), approvals ...string) (r *Runner, f *fakeSessions, id int64) {
	t.Helper()

	r, f, _ = newRunner(t)
	wire(r)

	f.answers["lead"] = ans(tracker.ResGroomed, groomed("docs/a.md"))
	f.answers["coder"] = func(string) (answer, func()) {
		return answer{Result: tracker.ResDone, Subject: "Fix docs typo", Lines: []string{"docs read right"}},
			func() { put(t, filepath.Join(r.Worktree(id), "docs", "a.md"), "b\n") }
	}

	list, err := tracker.ParseApprovals(approvals)
	noErr(t, err)

	id, err = r.t.File(t.Context(), &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser,
		Title: "typo in docs", Approvals: list})
	noErr(t, err)

	stub(r).paused = func(context.Context, tracker.Kind) bool { return true }
	ticks(t, r, 3)
	stub(r).paused = nil

	return r, f, id
}

// An after:groom approval by an agent asks it once the groom is done and keeps the issue untaken until it passes.
func TestApprovalAfterGroomHoldsTheTake(t *testing.T) {
	t.Parallel()

	r, _, id, store := approvedIssue(t, "after:groom:guard")
	ticks(t, r, 2)

	if got := stateOf(t, r, id); got != tracker.StateGroomed || len(store.open) != 1 ||
		store.open[0].Agent != "guard" {
		t.Fatalf("#%d %s, asks %+v: want it groomed with guard's approval asked", id, got, store.open)
	}

	if !store.open[0].Approval {
		t.Fatalf("ask %+v, want it filed as an approval's", store.open[0])
	}

	r.CheckApproval(t.Context(), id, tracker.BindAfterGroom, "guard", area.CheckPassed, "fine")
	noErr(t, store.answer(t.Context()))
	ticks(t, r, 2)

	if got := stateOf(t, r, id); got == tracker.StateGroomed {
		t.Fatalf("#%d still groomed after the approval", id)
	}
}

// realChecks files and arms r's checks in the runner's own database, as patrol does.
func realChecks(t *testing.T, r *Runner) *area.Runs {
	t.Helper()

	db, err := storetest.Open(t, r.paths)
	noErr(t, err)

	runs := &area.Runs{DB: db, Now: time.Now}
	stub(r).fileStepAsk = func(ctx context.Context, item, run int64, a *tracker.StepAsk) (int64, error) {
		id, ferr := runs.AddItemCheck(ctx, item, run, a.Agent, a)
		if errors.Is(ferr, area.ErrDuplicateAsk) {
			return 0, nil
		}

		return id, ferr
	}
	stub(r).armBound = runs.ArmBound

	return runs
}

func TestApprovalAfterGroomCheckReachesTheAgent(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		name    string
		unarmed bool
	}{{name: "filed and armed"}, {name: "filed unarmed earlier", unarmed: true}} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			var runs *area.Runs

			r, _, id := approvedIssueOn(t, func(r *Runner) {
				runs = realChecks(t, r)
				if c.unarmed {
					stub(r).armBound = nil
				}
			}, "after:groom:guard")

			if c.unarmed {
				ticks(t, r, 1)

				if list := openChecks(t, runs, id); list[0].Due != 0 {
					t.Fatalf("check %+v, want it left unarmed", list[0])
				}

				stub(r).armBound = runs.ArmBound
			}

			ticks(t, r, 1)

			check := openChecks(t, runs, id)[0]
			if check.Due == 0 {
				t.Fatalf("check %+v has no due time", check)
			}

			run, err := runs.Start(t.Context(), "guard", area.KindMessage, "", []int64{check.ID})
			noErr(t, err)

			taken, err := runs.Taken(t.Context(), run.ID)
			noErr(t, err)

			if len(taken) != 1 || taken[0].ID != check.ID {
				t.Fatalf("guard's run took %+v, want check %d", taken, check.ID)
			}
		})
	}
}

func openChecks(t *testing.T, runs *area.Runs, id int64) []area.StoredCheck {
	t.Helper()

	list, err := runs.OpenChecksOfItem(t.Context(), id)
	noErr(t, err)

	if len(list) != 1 || list[0].Agent != "guard" {
		t.Fatalf("checks of #%d %+v, want guard's one", id, list)
	}

	return list
}

// A failed check reworks the groom with the agent's text; the user's wontfix on an approval ask closes the issue.
//

func TestApprovalReworkAndWontfix(t *testing.T) {
	t.Parallel()

	r, _, id, store := approvedIssue(t, "after:groom:guard")
	ticks(t, r, 1)
	r.CheckApproval(t.Context(), id, tracker.BindAfterGroom, "guard", area.CheckFailed, "split the docs")

	if a := approvalOf(t, r, id, tracker.BindAfterGroom); a.Open || a.Answer != Rework {
		t.Fatalf("approval %+v, want the rework stored", a)
	}

	noErr(t, store.answer(t.Context()))
	ticks(t, r, 4)

	if a := approvalOf(t, r, id, tracker.BindAfterGroom); !a.Open || a.Answer != "" {
		t.Fatalf("approval %+v, want it asked again with no answer", a)
	}

	if got := retriedOf(t, r, id); len(got) == 0 || !strings.Contains(got[len(got)-1], `"step":"groom"`) ||
		!strings.Contains(got[len(got)-1], "split the docs") {
		t.Fatalf("retried %q, want the groom rerun with the text", got)
	}

	r2, _, id2, store2 := approvedIssue(t, "before:code:user")
	ticks(t, r2, 3)

	if len(store2.open) != 1 || store2.open[0].Bind != "before:code" {
		t.Fatalf("asks %+v, want the user's approval before code", store2.open)
	}

	noErr(t, r2.AnswerItemAsk(t.Context(), id2, store2.open[0].ID, "before:code", area.VerdictRefused, "not worth it", store2.answer))

	if got := stateOf(t, r2, id2); got != tracker.StateWontfix {
		t.Fatalf("#%d %s after a wontfix, want wontfix", id2, got)
	}

	if a := approvalOf(t, r2, id2, "before:code"); a.Open || a.Answer != Wontfix {
		t.Fatalf("approval %+v, want the wontfix stored", a)
	}
}

func TestApprovalAskedAgainSaysWhatChanged(t *testing.T) {
	t.Parallel()

	r, _, id, store := approvedIssue(t, "before:code:user")
	ticks(t, r, 3)

	const note = "Asked again:"

	if len(store.open) != 1 || strings.Contains(store.open[0].Text, note) {
		t.Fatalf("asks %+v, want a first question with no repeat note", store.open)
	}

	first := store.open[0].ID
	noErr(t, r.AnswerItemAsk(t.Context(), id, first, "before:code", area.VerdictReply, "split the docs", store.answer))
	ticks(t, r, 6)

	steps, err := r.t.AllSteps(t.Context(), id)
	noErr(t, err)

	a := approvalOf(t, r, id, "before:code")
	cover := steps[slices.IndexFunc(steps, func(s tracker.Step) bool { return s.ID == a.Asked })]

	if len(store.open) != 1 || !strings.HasPrefix(store.open[0].Text, note) || cover.Output.Report == "" ||
		!strings.Contains(store.open[0].Text, cover.Output.Report) {
		t.Fatalf("asks %+v, want a repeat with the report %q of step %d", store.open, cover.Output.Report, cover.ID)
	}
}

func TestApprovalTextInUsersLanguage(t *testing.T) {
	t.Parallel()

	i := &tracker.Item{ID: 7, Title: "typo"}
	cover := &tracker.Step{Step: tracker.StepPlan}

	for _, c := range []struct {
		by, language string
		russian      bool
	}{
		{by: tracker.ApproveUser, language: " Russian ", russian: true},
		{by: tracker.ApproveUser, language: ""},
		{by: tracker.ApproveUser, language: "english"},
		{by: "guard", language: "russian"},
	} {
		got := approvalText(i, &tracker.Approval{Bind: "before:code", By: c.by}, cover, c.language)
		if russian := strings.ContainsFunc(got, func(r rune) bool { return unicode.Is(unicode.Cyrillic, r) }); russian != c.russian {
			t.Errorf("%s, language %q: %q, want Russian %t", c.by, c.language, got, c.russian)
		}
	}
}

func approvalOf(t *testing.T, r *Runner, id int64, bind string) tracker.Approval {
	t.Helper()

	i, err := r.t.Get(t.Context(), id)
	noErr(t, err)

	a := i.Approving(bind)
	if a == nil {
		t.Fatalf("#%d has no approval %s", id, bind)
	}

	return *a
}

func TestAnswerItemAskBareApproveReplyRefused(t *testing.T) {
	t.Parallel()

	r, _, id, store := approvedIssue(t, "before:code:user")
	ticks(t, r, 3)

	for _, text := range []string{"approve", " Approve. "} {
		err := r.AnswerItemAsk(t.Context(), id, store.open[0].ID, "before:code", area.VerdictReply, text,
			func(context.Context) error {
				t.Errorf("%q answered the ask", text)

				return nil
			})
		if !errors.Is(err, area.ErrAreas) {
			t.Errorf("%q: %v, want a refusal", text, err)
		}
	}

	if a := approvalOf(t, r, id, "before:code"); !a.Open || a.Answer != "" {
		t.Fatalf("approval %+v, want it open", a)
	}
}

func TestAnswerItemAskOtherAskKeepsApproval(t *testing.T) {
	t.Parallel()

	r, _, id, store := approvedIssue(t, "before:code:user")
	ticks(t, r, 3)

	other := store.open[0].ID + 1
	noErr(t, r.AnswerItemAsk(t.Context(), id, other, "before:code", area.VerdictDone, "", func(context.Context) error { return nil }))

	if a := approvalOf(t, r, id, "before:code"); !a.Open || a.Answer != "" {
		t.Fatalf("approval %+v after another ask's answer, want it open", a)
	}
}

func TestApprovalRefusedAsDuplicateIsNotOpened(t *testing.T) {
	t.Parallel()

	r, f, id, store := approvedIssue(t, "before:code:guard")
	stub(r).fileStepAsk = func(context.Context, int64, int64, *tracker.StepAsk) (int64, error) { return 0, nil }
	ticks(t, r, 3)

	if got := approvalOf(t, r, id, "before:code"); got.Open || len(store.open) != 0 || slices.Contains(f.ran, "coder") {
		t.Fatalf("approval %+v, ran %v: want none open and no code", got, f.ran)
	}

	stub(r).fileStepAsk = func(context.Context, int64, int64, *tracker.StepAsk) (int64, error) { return 7, nil }
	ticks(t, r, 2)

	if got := approvalOf(t, r, id, "before:code"); !got.Open || got.Ask != 7 {
		t.Fatalf("approval %+v, want it open on ask 7", got)
	}
}

// A before:checks approval lets the review run and is asked before the checks that follow its clean verdict.
func TestApprovalBeforeChecksAsksAfterReview(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)
	store := &stepAskStore{}
	stub(r).stepAsks, stub(r).fileStepAsk = store.list, store.file
	f.answers["lead"] = ans(tracker.ResGroomed, groomed("a.go"))
	clean := cleanReview(contract.ModeIssue)
	f.answers["reviewer"] = ans(contract.VerdictApprove, &clean)

	list, err := tracker.ParseApprovals([]string{"before:checks:guard"})
	noErr(t, err)

	id, err := r.t.File(t.Context(), &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser,
		Title: "typo in code", Approvals: list})
	noErr(t, err)

	f.answers["coder"] = func(string) (answer, func()) {
		return answer{Result: tracker.ResDone, Subject: "Fix typo", Lines: []string{"reads right"}},
			func() { put(t, filepath.Join(r.Worktree(id), "a.go"), "package a\n") }
	}

	ticks(t, r, 8)

	if got := strings.Join(f.ran, " "); got != "steward lead coder reviewer" {
		t.Fatalf("ran %q, want the review before any ask", got)
	}

	steps, err := r.t.AllSteps(t.Context(), id)
	noErr(t, err)

	code := steps[slices.IndexFunc(steps, func(s tracker.Step) bool { return s.Step == tracker.StepCode })]

	i, err := r.t.Get(t.Context(), id)
	noErr(t, err)

	if a := i.Approving("before:checks"); a == nil || !a.Open || a.Asked != code.ID || len(store.open) != 1 {
		t.Fatalf("approval %+v, asks %+v: want it open on code step %d", a, store.open, code.ID)
	}

	if steps := stepNames(t, r, id); slices.Contains(steps, tracker.StepChecks) {
		t.Fatalf("steps %v: checks ran with the approval open", steps)
	}

	r.CheckApproval(t.Context(), id, "before:checks", "guard", area.CheckPassed, "fine")
	noErr(t, store.answer(t.Context()))
	ticks(t, r, 4)

	if steps := stepNames(t, r, id); !slices.Contains(steps, tracker.StepChecks) {
		t.Fatalf("steps %v after the approval, want the checks", steps)
	}
}

// A before:code approval by an agent holds the code step on its check until it passes.
func TestApprovalBeforeCodeByAgent(t *testing.T) {
	t.Parallel()

	r, f, id, store := approvedIssue(t, "before:code:guard")
	ticks(t, r, 3)

	if len(store.open) != 1 || store.open[0].Agent != "guard" || strings.Contains(strings.Join(launchedFor(f, id), " "), "coder") {
		t.Fatalf("asks %+v, launched %v: want guard's check and no code", store.open, launchedFor(f, id))
	}

	heldForGuard(t, r, id)

	if !r.CheckApproval(t.Context(), id, "before:code", "guard", area.CheckPassed, "fine") {
		t.Fatal("the check settled no approval")
	}

	if a := approvalOf(t, r, id, "before:code"); a.Open || a.Answer != Approve {
		t.Fatalf("approval %+v, want approve stored", a)
	}

	noErr(t, store.answer(t.Context()))
	ticks(t, r, 2)

	if got := launchedFor(f, id); !strings.Contains(strings.Join(got, " "), "coder") {
		t.Fatalf("launched %v after the approval, want the coder", got)
	}
}

// A before:land approval by guard holds the land and the user's land ask, and stands for the tree it was asked on alone.
func TestApprovalBeforeLand(t *testing.T) {
	t.Parallel()

	for name, c := range map[string]struct {
		file          string
		before, after bool // the lane changes before or after guard's answer
		asked         bool // the user is asked once guard passed it
	}{
		"an auto land":                  {file: phoneLandFile},
		"a tap land":                    {file: judgedFile, asked: true},
		"the tree moves before the yes": {file: phoneLandFile, before: true},
		"the tree moves after the yes":  {file: phoneLandFile, after: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			r, f, root := newRunner(t)
			store := &stepAskStore{}
			stub(r).stepAsks, stub(r).fileStepAsk = store.list, store.file
			clean := cleanReview(contract.ModeIssue)
			f.answers[tracker.RoleReviewer] = ans(contract.VerdictApprove, &clean)

			list, err := tracker.ParseApprovals([]string{"before:land:guard"})
			noErr(t, err)

			id := passedLane(t, r, &phoneRounds{}, c.file, "one\n")
			noErr(t, r.t.AddApprovals(t.Context(), id, list))

			head := git(t, root, "rev-parse", "main")

			wantLandHeld := func() {
				t.Helper()

				a := approvalOf(t, r, id, tracker.BindBeforeLand)
				if len(store.open) != 1 || store.open[0].Agent != "guard" || !a.Open || a.Tree != treeOf(t, r, id) ||
					len(asksOf(t, r, id)) != 0 || git(t, root, "rev-parse", "main") != head {
					t.Fatalf("approval %+v, checks %+v, asks %+v; want guard's check alone and nothing landed", a, store.open, asksOf(t, r, id))
				}
			}
			edit := func(when bool) {
				if when {
					put(t, filepath.Join(r.Worktree(id), c.file), "two\n")
				}
			}
			pass := func() {
				t.Helper()

				if !r.CheckApproval(t.Context(), id, tracker.BindBeforeLand, "guard", area.CheckPassed, "fine") {
					t.Fatal("the check settled no approval")
				}

				noErr(t, store.answer(t.Context()))
			}

			ticks(t, r, 3)
			wantLandHeld()
			edit(c.before)
			pass()
			edit(c.after)
			ticks(t, r, 6)

			if c.before || c.after {
				wantLandHeld()
				pass()
				ticks(t, r, 3)
			}

			asks := asksOf(t, r, id)

			switch landed := git(t, root, "rev-parse", "main") != head; {
			case c.asked && (landed || len(asks) != 1 || !tracker.LandAsk(asks[0].Options)):
				t.Errorf("landed %t, asks %+v; want the user's land ask", landed, asks)
			case !c.asked && (!landed || len(asks) != 0):
				t.Errorf("landed %t, asks %+v; want it landed with no ask", landed, asks)
			}
		})
	}
}

// The check of a before:land approval reaches guard: it is filed in the area's store and armed.
func TestApprovalBeforeLandArmsTheCheck(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	runs := realChecks(t, r)
	id := passedLane(t, r, &phoneRounds{}, phoneLandFile, "one\n")
	noErr(t, r.t.AddApprovals(t.Context(), id, []tracker.Approval{{Bind: tracker.BindBeforeLand, By: "guard"}}))
	ticks(t, r, 3)

	if check := openChecks(t, runs, id)[0]; check.Due == 0 || check.Bind != tracker.BindBeforeLand {
		t.Errorf("check %+v, want guard's before:land one due", check)
	}
}

func heldForGuard(t *testing.T, r *Runner, id int64) {
	t.Helper()

	i, err := r.t.Get(t.Context(), id)
	noErr(t, err)

	in := &flow.Input{Item: i, Groom: &tracker.Step{ID: 1, Step: tracker.StepGroom}}

	fin := flow.DecideMove(in, &flow.Decision{Kind: flow.Launch, Step: tracker.StepCode})
	if hold := fin.Move; hold.Kind != flow.Hold || hold.Bind != "before:code" || fin.Reason != "waits for guard's approval before code" ||
		fin.Effects.Arm != "before:code" || fin.Effects.Approval != nil {
		t.Fatalf("final %+v, want the wait for guard's open check", fin)
	}
}
