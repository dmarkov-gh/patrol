package partflow

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"patrol/internal/bus"
	"patrol/internal/contract"
	"patrol/internal/engine"
	"patrol/internal/flow"
	"patrol/internal/flowtest"
	forgepkg "patrol/internal/forge"
	"patrol/internal/proc"
	"patrol/internal/store/storetest"
	"patrol/internal/tasks"
	"patrol/internal/tracker"
)

const testMR = "https://gitlab.example/grp/svc/-/merge_requests/7"

// fakeForge records its calls; a Push, a Reply to cut or a Resolve of cutResolve waits on entered and hold, the
// latter two then failing; Ready, Describe and a Resolve of failResolve fail as their fields say.
type fakeForge struct {
	mu           sync.Mutex // guards calls: flights call the forge at once
	calls        []string
	hold         chan struct{}
	entered      chan struct{}
	readyHold    chan struct{} // the next Ready says so on entered and waits for it
	readyErrs    int
	describeErrs int
	describeHold chan struct{} // a Describe says so on entered and waits for it
	replyErrs    int
	pushErrs     int
	cut          string
	landed       string // a Squash fails as landed at this sha
	pushed       string // a Squash fails as already pushed to the open MR at this sha
	foreign      bool
	noCI         bool
	cutResolve   string
	failResolve  string
	discussions  []forgepkg.Discussion
	readErr      error // CurrentUser and Discussions fail with it
	pushResolves bool  // a Push resolves every discussion
	onPush       func()
	readHold     chan struct{} // a Discussions says so on readEntered and waits for it
	readEntered  chan struct{}
	kept         string // KeptTitle answers it
	keptErr      error
}

func (f *fakeForge) KeptTitle(context.Context, string, string, string) (string, error) {
	return f.kept, f.keptErr
}

func (f *fakeForge) OnGitLab(context.Context, string) bool { return !f.foreign }

func (f *fakeForge) CurrentUser(context.Context) (string, error) { return "patrol", f.readErr }

func (f *fakeForge) Discussions(context.Context, string) ([]forgepkg.Discussion, error) {
	if f.readHold != nil {
		f.readEntered <- struct{}{}

		<-f.readHold
	}

	return f.discussions, f.readErr
}

func (f *fakeForge) RunsCI(context.Context, string, string) bool { return !f.noCI }

func (f *fakeForge) RetryFailedJobs(_ context.Context, mr string) error {
	f.record("retry " + mr)

	return nil
}

func (f *fakeForge) Squash(_ context.Context, _, _, _, subject string) (string, error) {
	f.record("squash " + subject)

	if f.landed != "" {
		return "", &tasks.LandedError{Repo: partRepo, Branch: "T-1-api", SHA: f.landed}
	}

	if f.pushed != "" {
		return "", &tasks.PushedError{Repo: partRepo, Branch: "T-1-api", SHA: f.pushed, MR: testMR}
	}

	return "abc123", nil
}

func (f *fakeForge) Push(context.Context, string, string, string, string) error {
	if f.hold != nil && f.cut == "" && f.cutResolve == "" {
		f.entered <- struct{}{}

		<-f.hold
	}

	f.record("push")

	if f.onPush != nil {
		f.onPush()
	}

	if f.pushErrs > 0 {
		f.pushErrs--

		return errPush
	}

	if f.pushResolves {
		for _, d := range f.discussions {
			for k := range d.Notes {
				d.Notes[k].Resolved = true
			}
		}
	}

	return nil
}

var (
	errPush  = errors.New("push answer lost")
	errReply = errors.New("reply refused")
	errReady = errors.New("ready refused")
)

func (f *fakeForge) Ready(_ context.Context, _ string, reviewers []string) error {
	f.record("ready " + strings.Join(reviewers, ","))

	if hold := f.readyHold; hold != nil {
		f.readyHold = nil
		f.entered <- struct{}{}

		<-hold
	}

	if f.readyErrs > 0 {
		f.readyErrs--

		return errReady
	}

	return nil
}

var errDescribe = errors.New("describe refused")

func (f *fakeForge) Retitle(_ context.Context, _, _, branch string) error {
	f.record("retitle " + branch)

	return nil
}

func (f *fakeForge) Describe(_ context.Context, _, text string) error {
	f.record("describe " + text)

	if f.describeHold != nil {
		f.entered <- struct{}{}

		<-f.describeHold
	}

	if f.describeErrs > 0 {
		f.describeErrs--

		return errDescribe
	}

	return nil
}

var errCut = errors.New("patrol stopped")

func (f *fakeForge) Reply(_ context.Context, _, discussion, body string) error {
	if discussion == f.cut {
		f.cut = ""
		f.entered <- struct{}{}

		<-f.hold

		return errCut
	}

	if f.replyErrs > 0 {
		f.replyErrs--

		return errReply
	}

	f.record("reply " + discussion + " " + body)

	return nil
}

var errResolve = errors.New("resolve refused")

func (f *fakeForge) Resolve(_ context.Context, _, discussion string) error {
	switch discussion {
	case f.cutResolve:
		f.cutResolve = ""
		f.entered <- struct{}{}

		<-f.hold

		return errCut
	case f.failResolve:
		f.failResolve = ""

		return errResolve
	}

	f.record("resolve " + discussion)

	return nil
}

func (f *fakeForge) record(call string) {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.calls = append(f.calls, call)
}

func cleanPartReview() func(string) (answer, func()) { return partReview() }

// partReview approves with the findings; each finding's check is not listed as read.
func partReview(findings ...contract.Finding) func(string) (answer, func()) {
	checks := contract.Checks(contract.ModePart)

	ok := make([]contract.OK, 0, len(checks))

	for _, c := range checks {
		if !slices.ContainsFunc(findings, func(f contract.Finding) bool { return f.Check == c }) {
			ok = append(ok, contract.OK{Check: c, Read: "read"})
		}
	}

	return ans(contract.VerdictApprove, &tracker.Output{OK: ok, Findings: findings, Report: "clean"})
}

// shipAsk runs an S part with a team review as spec says, through its steps to the Ship ask.
func shipAsk(t *testing.T, teamReview, deploys bool) (r *rig, f *flowtest.Sessions, ff *fakeForge, id int64, tells *[]string) {
	t.Helper()

	return shipAskWith(t, teamReview, deploys, &reviewerSetup{reviewer: "bob"})
}

// reviewerSetup is the names the user picks from, a reviewer already chosen, and whether the task ships alone.
type reviewerSetup struct {
	names    []string
	reviewer string
	auto     bool
	review   func(string) (answer, func()) // the part review's answer; clean when nil
}

func shipAskWith(t *testing.T, teamReview, deploys bool, rv *reviewerSetup) (r *rig, f *flowtest.Sessions, ff *fakeForge, id int64,
	tells *[]string,
) {
	t.Helper()

	r, f = newRig(t)
	partRepos(t, r)

	ff = &fakeForge{}
	r.st.forge = ff
	r.st.deploys = func(context.Context, string) (bool, bool) { return deploys, true }
	r.st.reviewers = func() []string { return rv.names }
	tells = told(r)

	ids, err := r.T.FileParts(t.Context(), "T-1", "planner", []tracker.PartSpec{{Name: "api", Repo: partRepo, Branch: "T-1-api",
		Title: "Part api", Items: []string{"add the api file"}, DoneWhen: []string{"api exists"}, Size: tracker.SizeS,
		TeamReview: &teamReview}})
	noErr(t, err)

	id = ids[0]

	if rv.reviewer != "" {
		noErr(t, r.T.SetExtra(t.Context(), id, tracker.RolePatrol, func(x *tracker.Extra) { x.Reviewer = rv.reviewer }))
	}

	if rv.auto {
		it, gerr := r.T.Get(t.Context(), id)
		noErr(t, gerr)

		it.Shape.Ship = tracker.ShipAuto
		noErr(t, r.T.SetShape(t.Context(), id, &it.Shape))
	}

	wt := gitWorktrees{repos: r.Paths.Repos}.Worktree(partRepo, "T-1-api")
	round := 0

	f.Answers[tracker.RoleCoder] = func(string) (answer, func()) {
		round++

		done := tracker.Output{Subject: "Add api", Report: "done"}

		return answer{Result: tracker.ResDone, Output: done}, func() {
			put(t, filepath.Join(wt, fmt.Sprintf("api%d.txt", round)), "api\n")
			flowtest.Git(t, wt, "add", "-A")
			flowtest.Git(t, wt, "commit", "-q", "-m", "Add api")
		}
	}
	f.Answers[tracker.RoleReviewer] = cleanPartReview()

	if rv.review != nil {
		f.Answers[tracker.RoleReviewer] = rv.review
	}

	f.Answers[tracker.RoleEditor] = ans(tracker.ResDone, &tracker.Output{Subject: "Add the api file", Report: "drafted",
		Description: "- adds the api file"})

	for range 8 {
		r.Ticks(t, 1)

		if shipAskOpen(t, r, id) {
			break
		}
	}

	return r, f, ff, id, tells
}

func shipAskOpen(t *testing.T, r *rig, id int64) bool {
	t.Helper()

	asks, err := r.T.Asks(t.Context(), id)
	noErr(t, err)

	return slices.ContainsFunc(asks, func(a tracker.Ask) bool {
		return a.Answered == 0 && slices.ContainsFunc(a.Options, func(o tracker.Option) bool { return o.Action == tracker.ActShip })
	})
}

func openAsk(t *testing.T, r *rig, id int64, action string) tracker.Ask {
	t.Helper()

	asks, err := r.T.Asks(t.Context(), id)
	noErr(t, err)

	for k := range asks {
		if asks[k].Answered == 0 && slices.ContainsFunc(asks[k].Options, func(o tracker.Option) bool { return o.Action == action }) {
			return asks[k]
		}
	}

	t.Fatalf("no open %s ask on #%d: %+v", action, id, asks)

	return tracker.Ask{}
}

func tap(t *testing.T, r *rig, id int64, action, text string) {
	t.Helper()

	a := openAsk(t, r, id, action)
	key := a.Options[slices.IndexFunc(a.Options, func(o tracker.Option) bool { return o.Action == action })].Key

	_, err := r.T.Answer(t.Context(), a.ID, key, text)
	noErr(t, err)
	r.Ticks(t, 1)
}

// openStep is the step of the part that waits now; "" for none.
func openStep(t *testing.T, r *rig, id int64) string {
	t.Helper()

	steps, err := r.T.Steps(t.Context(), id, 0)
	noErr(t, err)

	if s := OpenAwait(steps); s != nil {
		return s.Step
	}

	return ""
}

func lastStep(t *testing.T, r *rig, id int64, step string) tracker.Step {
	t.Helper()

	steps, err := r.T.Steps(t.Context(), id, 0)
	noErr(t, err)

	if s := flow.LastEnded(steps, step); s != nil {
		return *s
	}

	t.Fatalf("#%d has no ended %s step", id, step)

	return tracker.Step{}
}

// shipped taps Ship on the part's ask and links its MR, as the forge and autopilot do.
func shipped(t *testing.T, r *rig, id int64) {
	t.Helper()

	tap(t, r, id, tracker.ActShip, "")
	noErr(t, r.T.SetMR(t.Context(), id, "patrol", testMR))
}

func TestShipRecordsMRText(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		edit tracker.MRText
		sent tracker.MRText
	}{
		"edited": {tracker.MRText{Subject: "My title", Description: "- mine"},
			tracker.MRText{Subject: "My title", Description: "- mine"}},
		"unedited": {sent: tracker.MRText{Subject: "Add the api file", Description: "- adds the api file"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			r, _, ff, id, _ := shipAsk(t, false, false)
			draft := lastStep(t, r, id, tracker.StepDraft).ID

			if tc.edit != (tracker.MRText{}) {
				noErr(t, r.T.EditMRText(t.Context(), id, draft, draft, tc.edit))
			}

			// A part with an MR ships onto it again.
			noErr(t, r.T.SetMR(t.Context(), id, "patrol", testMR))
			shipped(t, r, id)
			r.Ticks(t, 2)

			if got, want := slices.Contains(ff.calls, "retitle T-1-api"), tc.edit.Subject != ""; got != want {
				t.Errorf("retitled %v, want %v: %q", got, want, ff.calls)
			}

			for _, call := range []string{"squash " + tc.sent.Subject, "describe " + tc.sent.Description + "\n\nCloses T-1"} {
				if !slices.Contains(ff.calls, call) {
					t.Errorf("forge calls %q lack %q", ff.calls, call)
				}
			}

			var (
				got        [6]string
				sent, rows int
			)

			db, err := storetest.OpenRead(t, r.Paths)
			noErr(t, err)

			noErr(t, db.QueryRowContext(t.Context(), `SELECT agent_subject, agent_description, subject, description, task, repo,
				sent, (SELECT count(*) FROM mr_text) FROM mr_text WHERE step = ? AND item = ?`, draft, id).
				Scan(&got[0], &got[1], &got[2], &got[3], &got[4], &got[5], &sent, &rows))

			want := [6]string{"Add the api file", "- adds the api file", tc.sent.Subject, tc.sent.Description, "T-1", partRepo}
			if got != want || sent != 1 || rows != 1 {
				t.Errorf("mr_text %q sent %d rows %d, want %q sent once", got, sent, rows, want)
			}
		})
	}
}

func TestShipQuestionDraftNotice(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name     string
		reviewer string
		pick     []string
		has      string
		lacks    string
	}{
		{"no reviewer", "", nil, flow.Template("Reviewer:") + " none", ""},
		{"a picked reviewer", "bob", nil, flow.Template("Reviewer:") + " bob", "stay a draft"},
		{"the user picks", "", []string{"ann", "bob"}, "you pick them at Ship, or none", "stay a draft"},
		{"no reviewer chosen", tracker.NoReviewer, []string{"ann", "bob"}, "opens with no reviewer", "stay a draft"},
	} {
		in := &flow.Input{
			Item: tracker.Item{Repo: "svc", Branch: "feat", Extra: tracker.Extra{Reviewer: tc.reviewer}},
			Pick: tc.pick,
			Steps: []tracker.Step{{
				Step: tracker.StepDraft, Result: tracker.ResDone,
				Output: tracker.Output{Subject: "Add api", Description: "- x"},
			}},
		}

		got := ShipQuestion(in, &flow.Decision{})

		if tc.lacks == "" {
			mustContain(t, tc.name, got, tc.has, "will stay a draft")
		} else {
			mustContain(t, tc.name, got, tc.has)

			if strings.Contains(got, tc.lacks) {
				t.Errorf("%s has %q:\n%s", tc.name, tc.lacks, got)
			}
		}
	}
}

func TestShipQuestionKeptTitle(t *testing.T) {
	t.Parallel()

	r, _ := newRig(t)
	ff := &fakeForge{}
	r.st.forge = ff

	in := &flow.Input{
		Item: tracker.Item{Repo: "svc", Branch: "feat", MR: testMR},
		Steps: []tracker.Step{{
			Step: tracker.StepDraft, Result: tracker.ResDone, Output: tracker.Output{Subject: "Add api"},
		}},
	}

	for _, tc := range []struct {
		name, kept string
		err        error
		named      bool
	}{
		{"a foreign title", "Hand-set title", nil, true},
		{"patrol's or unknown", "", nil, false},
		{"the drafted subject", "Add api", nil, false},
		{"unreadable", "Hand-set title", errReply, false},
	} {
		ff.kept, ff.keptErr = tc.kept, tc.err

		got, _, ok := r.f.Question(t.Context(), in, &flow.Decision{Ask: &flow.AskSpec{Kind: flow.AskShip}})
		if want := ShipQuestion(in, &flow.Decision{}); !ok || (got != want) != tc.named ||
			tc.named && !strings.HasSuffix(got, " "+tc.kept) {
			t.Errorf("%s:\n%s", tc.name, got)
		}
	}
}

func TestShipQuestionNamesFailure(t *testing.T) {
	t.Parallel()

	in := &flow.Input{
		Item: tracker.Item{Repo: "svc", Branch: "feat"},
		Steps: []tracker.Step{
			{ID: 1, Step: tracker.StepDraft, Result: tracker.ResDone},
			{ID: 2, Step: tracker.StepShip, Result: tracker.ResFailed, Output: tracker.Output{Report: "push refused"}},
		},
	}

	got := ShipQuestion(in, &flow.Decision{Ask: &flow.AskSpec{Kind: flow.AskShip, Step: 2}})
	if !strings.HasPrefix(got, flow.Template("The last ship failed:")+" push refused\n\n"+flow.Lead("Ship svc feat?")) {
		t.Errorf("failed ship question:\n%s", got)
	}

	got = ShipQuestion(in, &flow.Decision{Ask: &flow.AskSpec{Kind: flow.AskShip, Step: 1}})
	if strings.Contains(got, "failed") {
		t.Errorf("question for a non-failed step:\n%s", got)
	}
}

func TestDraftPromptHoldsTheGuideText(t *testing.T) {
	t.Parallel()

	r, f, _, id, _ := shipAsk(t, false, false)

	if plain := f.Prompts[tracker.RoleEditor][0]; strings.Contains(plain, "<guide>") || strings.Contains(plain, "writing guide") {
		t.Fatalf("draft prompt without a guide names one:\n%s", plain)
	}

	i, err := r.T.Get(t.Context(), id)
	noErr(t, err)

	guided(r)

	got, err := r.f.DraftPrompt(t.Context(), &i, r.f.Dir(&i))
	noErr(t, err)
	mustContain(t, "draft prompt", got, "<guide>\n"+guideText+"\n</guide>")

	if strings.Contains(got, "Read the writing guide") {
		t.Fatalf("draft prompt still sends the editor to a file:\n%s", got)
	}
}

func TestShipAskThenPush(t *testing.T) {
	t.Parallel()

	r, f, ff, id, _ := shipAsk(t, false, false)

	if len(ff.calls) != 0 {
		t.Fatalf("pushed before the tap: %v", ff.calls)
	}

	if n := len(f.Prompts[tracker.RoleEditor]); n != 1 {
		t.Fatalf("drafts %d, want one: %v", n, f.Ran)
	}

	mustContain(t, "draft prompt", f.Prompts[tracker.RoleEditor][0], "Add api", "description, in English")

	if strings.Contains(f.Prompts[tracker.RoleEditor][0], "reviewer") {
		t.Errorf("the draft prompt asks for reviewers:\n%s", f.Prompts[tracker.RoleEditor][0])
	}

	a := openAsk(t, r, id, tracker.ActShip)
	mustContain(t, "ship ask", a.Question, "Add the api file", flow.Template("Reviewer:")+" bob", "- adds the api file")

	tap(t, r, id, tracker.ActShip, "")

	if want := []string{"squash Add the api file", "push"}; !slices.Equal(ff.calls, want) {
		t.Errorf("forge calls %v, want %v", ff.calls, want)
	}

	if s := lastStep(t, r, id, tracker.StepShip); s.Result != tracker.ResPushed || s.Role != tracker.RolePatrol {
		t.Errorf("ship step %+v, want pushed by patrol", s)
	}

	if step := openStep(t, r, id); step != tracker.StepCI {
		t.Errorf("open step %q, want ci", step)
	}
}

func TestShipQuestionLeavesFindingsToAsk(t *testing.T) {
	t.Parallel()

	should := contract.Finding{Check: "tests", Severity: contract.SeverityShould, Path: "api.go", Line: 3, Text: "no test for the retry",
		Confidence: 90}

	in := &flow.Input{Item: tracker.Item{Repo: "svc", Branch: "feat"}}
	if got := ShipQuestion(in, &flow.Decision{Notes: []contract.Finding{should}}); strings.Contains(got, should.Text) {
		t.Errorf("question holds the note:\n%s", got)
	}

	r, _, _, id, _ := shipAskWith(t, false, false, &reviewerSetup{reviewer: "bob", review: partReview(should)}) //nolint:dogsled // only the runner and the part matter

	a := openAsk(t, r, id, tracker.ActShip)
	if len(a.Findings) != 1 || a.Findings[0].Text != should.Text || a.Findings[0].Path != "api.go" {
		t.Errorf("ask findings %+v, want the review's should", a.Findings)
	}

	if strings.Contains(a.Question, should.Text) {
		t.Errorf("question holds the note:\n%s", a.Question)
	}
}

func TestShipForeignOrigin(t *testing.T) {
	t.Parallel()

	r, _, ff, id, _ := shipAsk(t, true, true)
	ff.foreign = true

	tap(t, r, id, tracker.ActShip, "")
	r.Ticks(t, 2)

	if want := []string{"squash Add the api file", "push"}; !slices.Equal(ff.calls, want) {
		t.Errorf("forge calls %v, want %v", ff.calls, want)
	}

	s := lastStep(t, r, id, tracker.StepShip)
	if s.Result != tracker.ResPushed || !s.Output.Foreign || !strings.HasPrefix(s.Output.Report, TextForeign) {
		t.Errorf("ship step %+v, want pushed, foreign, reported", s)
	}

	if step := openStep(t, r, id); step != "" {
		t.Errorf("open step %q, want none", step)
	}

	a := openAsk(t, r, id, tracker.ActDone)
	mustContain(t, "done ask", a.Question, engine.TextForeignDone)

	tap(t, r, id, tracker.ActDone, "")

	it, err := r.T.Get(t.Context(), id)
	noErr(t, err)

	if it.State != tracker.StateDone {
		t.Errorf("state %q, want done", it.State)
	}

	r, _, ff, id, _ = shipAsk(t, false, false)

	tap(t, r, id, tracker.ActShip, "")

	if s := lastStep(t, r, id, tracker.StepShip); s.Output.Foreign {
		t.Errorf("GitLab ship step %+v, want not foreign", s)
	}

	if slices.Contains(ff.calls, "ready bob") {
		t.Errorf("GitLab ship forge calls %v", ff.calls)
	}
}

func TestMRPromptListsPreviousGaps(t *testing.T) {
	t.Parallel()

	gap := "a lock set before the deploy stays"
	steps := []tracker.Step{{Step: tracker.StepDraft, Result: tracker.ResDone,
		Output: tracker.Output{Subject: "Lock payouts", Gaps: []string{gap}}}}

	mustContain(t, "MR prompt", MRPrompt(t.Context(), steps, t.TempDir(), &flow.Texts{}), gap)
}

func TestDraftPromptsUseTeamLanguage(t *testing.T) {
	t.Parallel()

	tx := &flow.Texts{Team: "German"}
	wt := t.TempDir()

	mustContain(t, "MR prompt", MRPrompt(t.Context(), nil, wt, tx), "description, in German")

	var b strings.Builder

	th := &tracker.Threads{Threads: []tracker.Thread{{ID: "d1", Note: "nit"}}}
	RepliesPrompt(t.Context(), &b, nil, th, nil, wt, tx)

	mustContain(t, "replies prompt", b.String(), "else German")
}

// readyCalls are the forge's calls that took the MR out of draft.
func readyCalls(ff *fakeForge) []string {
	return slices.DeleteFunc(slices.Clone(ff.calls), func(c string) bool { return !strings.HasPrefix(c, "ready ") })
}

// A draft and its redrafts leave the reviewer to the user.
func TestDraftSetsNoReviewer(t *testing.T) {
	t.Parallel()

	r, _, _, id, _ := shipAskWith(t, false, false, &reviewerSetup{names: []string{"ann", "bob"}}) //nolint:dogsled // only the runner and the part matter
	ctx := t.Context()

	it, err := r.T.Get(ctx, id)
	if err != nil || it.Extra.Reviewer != "" {
		t.Fatalf("reviewer %q after the draft, want none: %v", it.Extra.Reviewer, err)
	}

	d := lastStep(t, r, id, tracker.StepDraft)
	for range 5 {
		noErr(t, r.f.ApplyDraft(ctx, &d, &tracker.End{Result: tracker.ResDone, Output: tracker.Output{Subject: "Add api"}}))
	}

	if it, err = r.T.Get(ctx, id); err != nil || it.Extra.Reviewer != "" {
		t.Errorf("reviewer %q after redrafts, want none: %v", it.Extra.Reviewer, err)
	}
}

// The user picks one name of the list at the Ship tap, and the MR takes that one alone.
func TestShipPicksFromReviewers(t *testing.T) {
	t.Parallel()

	r, _, ff, id, _ := shipAskWith(t, false, false, &reviewerSetup{names: []string{"ann", "bob"}})
	ctx := t.Context()

	a := openAsk(t, r, id, tracker.ActShip)
	mustContain(t, "ship ask", a.Question, "you pick them at Ship")

	i := slices.IndexFunc(a.Options, func(o tracker.Option) bool { return o.Action == tracker.ActShip })
	if !slices.Equal(a.Options[i].Pick, []string{"ann", "bob"}) {
		t.Fatalf("ship option %+v, want the list as its pick", a.Options[i])
	}

	for _, text := range []string{"", "eve"} {
		if _, err := r.T.Answer(ctx, a.ID, a.Options[i].Key, text); !errors.Is(err, tracker.ErrInvalid) {
			t.Fatalf("answer %q: %v, want refused", text, err)
		}
	}

	if openAsk(t, r, id, tracker.ActShip).ID != a.ID || len(ff.calls) != 0 {
		t.Fatalf("the refused answers moved the part: %v", ff.calls)
	}

	tap(t, r, id, tracker.ActShip, "bob")
	noErr(t, r.T.SetMR(ctx, id, "patrol", testMR))
	r.MREvent(r.HostCtx(t), testMR, EventCIPassed, "")

	if got := readyCalls(ff); !slices.Equal(got, []string{"ready bob"}) {
		t.Errorf("ready calls %v, want exactly bob", got)
	}
}

// Several names picked at the Ship tap go to one Ready call together.
func TestShipSeveralReviewers(t *testing.T) {
	t.Parallel()

	r, _, ff, id, _ := shipAskWith(t, false, false, &reviewerSetup{names: []string{"ann", "bob"}})
	ctx := t.Context()

	tap(t, r, id, tracker.ActShip, "ann,bob")
	noErr(t, r.T.SetMR(ctx, id, "patrol", testMR))
	r.MREvent(r.HostCtx(t), testMR, EventCIPassed, "")

	if got := readyCalls(ff); !slices.Equal(got, []string{"ready ann,bob"}) {
		t.Errorf("ready calls %v, want one with ann and bob", got)
	}

	it, err := r.T.Get(ctx, id)
	if err != nil || !slices.Equal(it.Extra.Reviewers(), []string{"ann", "bob"}) {
		t.Errorf("reviewers %v: %v", it.Extra.Reviewers(), err)
	}
}

// Choosing no reviewer at the Ship tap has the CI pass take the MR out of draft with no reviewer.
func TestShipNoReviewer(t *testing.T) {
	t.Parallel()

	r, _, ff, id, _ := shipAskWith(t, false, false, &reviewerSetup{names: []string{"ann", "bob"}})
	ctx := t.Context()

	tap(t, r, id, tracker.ActShip, tracker.NoReviewer)
	noErr(t, r.T.SetMR(ctx, id, "patrol", testMR))
	r.MREvent(r.HostCtx(t), testMR, EventCIPassed, "")

	if got := readyCalls(ff); !slices.Equal(got, []string{"ready "}) {
		t.Errorf("ready calls %q, want one with no reviewer", got)
	}

	it, err := r.T.Get(ctx, id)
	if err != nil || !it.Extra.Ready || it.Extra.Reviewer != tracker.NoReviewer {
		t.Errorf("ready %v, reviewer %q: %v", it.Extra.Ready, it.Extra.Reviewer, err)
	}
}

// ship auto stops at the pick and ships on the user's answer.
func TestShipAutoReviewerList(t *testing.T) {
	t.Parallel()

	r, _, ff, id, _ := shipAskWith(t, false, false, &reviewerSetup{names: []string{"ann", "bob"}, auto: true})

	a := openAsk(t, r, id, tracker.ActShip)
	mustContain(t, "ship ask", a.Question, "you pick them at Ship")

	if len(ff.calls) != 0 {
		t.Fatalf("shipped before the pick: %v", ff.calls)
	}

	tap(t, r, id, tracker.ActShip, "ann")

	if want := []string{"squash Add the api file", "push"}; !slices.Equal(ff.calls, want) {
		t.Errorf("forge calls %v, want %v after the pick", ff.calls, want)
	}

	r, _, ff, id, _ = shipAskWith(t, false, false, &reviewerSetup{names: []string{"ann", "bob"}, auto: true})

	if len(ff.calls) != 0 {
		t.Fatalf("shipped before the choice: %v", ff.calls)
	}

	tap(t, r, id, tracker.ActShip, tracker.NoReviewer)

	if want := []string{"squash Add the api file", "push"}; !slices.Equal(ff.calls, want) {
		t.Errorf("forge calls %v, want %v after no reviewer", ff.calls, want)
	}
}

// With both lists empty the MR stays a draft and the ask says so.
func TestNoReviewerStaysDraft(t *testing.T) {
	t.Parallel()

	r, _, ff, id, _ := shipAskWith(t, false, false, &reviewerSetup{})

	a := openAsk(t, r, id, tracker.ActShip)
	mustContain(t, "ship ask", a.Question, flow.Template("Reviewer:")+" none", "will stay a draft")

	shipped(t, r, id)
	r.MREvent(r.HostCtx(t), testMR, EventCIPassed, "")

	if got := readyCalls(ff); len(got) != 0 {
		t.Errorf("ready calls %v, want none", got)
	}
}

// The draft and reviewers the user set on the MR stand over the CI pass.
func TestUserChangeStandsOnCIPass(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name     string
		change   func(context.Context, *rig) error
		ready    []string
		reviewer string
	}{
		{"marked draft", func(ctx context.Context, r *rig) error { return r.UserDraft(ctx, testMR, true) }, nil, "bob"},
		{"marked ready", func(ctx context.Context, r *rig) error { return r.UserDraft(ctx, testMR, false) },
			[]string{"ready bob"}, "bob"},
		{"reviewers cleared", func(ctx context.Context, r *rig) error { return r.UserReviewers(ctx, testMR, nil) },
			nil, tracker.NoReviewer},
		{"reviewers changed", func(ctx context.Context, r *rig) error {
			return r.UserReviewers(ctx, testMR, []string{"ann", "cat"})
		}, []string{"ready ann,cat"}, "ann,cat"},
		{"kept draft", func(context.Context, *rig) error { return nil }, nil, "bob"},
		{"kept draft marked ready", func(ctx context.Context, r *rig) error { return r.UserDraft(ctx, testMR, false) },
			[]string{"ready bob"}, "bob"},
	} {
		r, _, ff, id, _ := shipAsk(t, false, false)
		shipped(t, r, id)

		kept := strings.HasPrefix(tc.name, "kept draft")

		noErr(t, r.T.SetExtra(t.Context(), id, tracker.RolePatrol, func(x *tracker.Extra) { x.KeepDraft = kept }))
		noErr(t, tc.change(t.Context(), r))
		r.MREvent(r.HostCtx(t), testMR, EventCIPassed, "")

		it, err := r.T.Get(t.Context(), id)
		noErr(t, err)

		if got := readyCalls(ff); !slices.Equal(got, tc.ready) || it.Extra.Reviewer != tc.reviewer {
			t.Errorf("%s: ready calls %q, reviewer %q, want %q and %q", tc.name, got, it.Extra.Reviewer, tc.ready, tc.reviewer)
		}

		if want := tc.name == "kept draft"; it.Extra.KeepDraft != want {
			t.Errorf("%s: keep draft %t, want %t", tc.name, it.Extra.KeepDraft, want)
		}
	}
}

func TestCIEventEndsStep(t *testing.T) {
	t.Parallel()

	r, f, ff, id, _ := shipAsk(t, false, false)
	shipped(t, r, id)

	if r.MREvent(r.HostCtx(t), testMR+"0", EventCIFailed, "") {
		t.Error("an MR no part has was taken")
	}

	if !r.MREvent(r.HostCtx(t), testMR, EventCIFailed, "_work/tasks/T-1/ci-9.log") {
		t.Fatal("the part's CI failure was not taken")
	}

	if s := lastStep(t, r, id, tracker.StepCI); s.Result != tracker.ResFailed {
		t.Fatalf("ci step %+v, want failed", s)
	}

	coders := len(f.Prompts[tracker.RoleCoder])

	r.Ticks(t, 6)

	if len(f.Prompts[tracker.RoleCoder]) != coders+1 {
		t.Fatalf("no recode after the failed CI: %v", f.Ran)
	}

	mustContain(t, "recode prompt", f.Prompts[tracker.RoleCoder][coders], filepath.Join(r.Paths.Root, "_work", "tasks", "T-1", "ci-9.log"))

	if n := strings.Count(strings.Join(ff.calls, " "), "push"); n != 2 || openStep(t, r, id) != tracker.StepCI {
		t.Fatalf("pushes %d, open %q; want a reship without an ask and CI waited for: %v", n, openStep(t, r, id), ff.calls)
	}

	r.MREvent(r.HostCtx(t), testMR, EventCIPassed, "")

	if !slices.Contains(ff.calls, "ready bob") || !slices.Contains(ff.calls, describedDraft+"Closes T-1") {
		t.Errorf("forge calls %v, want ready with bob and the drafted description", ff.calls)
	}

	if step := openStep(t, r, id); step != tracker.StepMerged {
		t.Errorf("open step %q, want merged (no team review)", step)
	}
}

func TestCIAccessRefusalRetriesJobs(t *testing.T) {
	t.Parallel()

	r, f, ff, id, _ := shipAsk(t, false, false)
	shipped(t, r, id)

	const (
		log     = "_work/tasks/T-1/ci-9.log"
		refusal = "Authentication by CI/CD job token not allowed from grp/svc to project #12."
		refused = "https://gitlab.example/grp/lib.git/"
	)

	noErr(t, os.MkdirAll(filepath.Dir(filepath.Join(r.Paths.Root, log)), 0o700))
	noErr(t, os.WriteFile(filepath.Join(r.Paths.Root, log), []byte("2026-01-02T03:04:05.000001Z 01O remote: "+refusal+"\n"+
		"2026-01-02T03:04:05.000002Z 01O fatal: unable to access '"+refused+"': The requested URL returned error: 403\n"), 0o600))

	coders := len(f.Prompts[tracker.RoleCoder])

	r.MREvent(r.HostCtx(t), testMR, EventCIFailed, "_work/tasks/T-1/gone.log "+log)

	if got := lastStep(t, r, id, tracker.StepCI).Output.Access; got != refusal+"\n"+refused {
		t.Fatalf("access %q", got)
	}

	r.Ticks(t, 3)

	mustContain(t, "ci ask", openAsk(t, r, id, tracker.ActContinue).Question, refusal, "https://gitlab.example/grp/lib (#12)", "grp/svc")

	// A failure seen again while the ask is open must not end the wait that follows the retry.
	r.MREvent(r.HostCtx(t), testMR, EventCIFailed, log)
	tap(t, r, id, tracker.ActContinue, "")
	r.Ticks(t, 3)

	retries := 0

	for _, c := range ff.calls {
		if c == "retry "+testMR {
			retries++
		}
	}

	if retries != 1 || openStep(t, r, id) != tracker.StepCI || len(f.Prompts[tracker.RoleCoder]) != coders {
		t.Fatalf("retries %d, open %q, coders %d of %d: %v", retries, openStep(t, r, id), len(f.Prompts[tracker.RoleCoder]), coders, ff.calls)
	}
}

func TestThreadsPostReplies(t *testing.T) {
	t.Parallel()

	r, f, ff, id, tells := shipAsk(t, true, false)
	shipped(t, r, id)

	ctx := t.Context()
	r.MREvent(r.HostCtx(t), testMR, EventThreads, "- discussion d1 by carl: why X?\n- discussion d3 by carl: closed on push, still unanswered")
	r.MREvent(r.HostCtx(t), testMR, EventCIPassed, "")

	if s := lastStep(t, r, id, tracker.StepTeamReview); s.Result != tracker.ResThreads {
		t.Fatalf("team review %+v, want ended by the threads that came first", s)
	}

	r.Ticks(t, 1)

	if !slices.ContainsFunc(*tells, func(s string) bool { return strings.Contains(s, "the team review left threads") }) {
		t.Fatalf("foreman not told of the threads: %v", *tells)
	}

	// d3 is in the report only: GitLab closed it on a push, so no live discussion lists it.
	noErr(t, r.T.PutDoc(ctx, id, tracker.RoleForeman, &tracker.Threads{Threads: []tracker.Thread{
		{ID: "d1", Author: "carl", Text: "why X?", Note: "explain why X"},
		{ID: "d2", Author: "carl", Text: "welche Name?", Question: true, Note: "which name?"},
		{ID: "d3", Author: "carl", Text: "closed on push, still unanswered", Note: "answer it"}}}))

	replies := []tracker.Reply{{Thread: "d1", Body: "X keeps the order."}, {Thread: "d2", Body: "Call it Bar?"},
		{Thread: "d3", Body: "Done on push."}}
	f.Answers[tracker.RoleEditor] = ans(tracker.ResDone, &tracker.Output{Report: "replies", Replies: replies})

	r.Ticks(t, 3)

	mustContain(t, "replies prompt", f.Prompts[tracker.RoleEditor][1], "d1 (reply): explain why X", "d2 (question): which name?",
		"why X?")

	proposal := tracker.Reply{Thread: "d2", Body: "Call it Bar?", Open: true, Skip: true}
	if got := lastStep(t, r, id, tracker.StepDraft).Output.Replies; !slices.Contains(got, proposal) {
		t.Errorf("draft replies %+v, want the question's kept as a skipped proposal", got)
	}

	lacking := &tracker.Output{Replies: []tracker.Reply{replies[0], replies[2]}}
	if err := CheckReplies(&tracker.Threads{Threads: []tracker.Thread{{ID: "d1"}, {ID: "d2", Question: true}, {ID: "d3"}}},
		nil, lacking); err == nil {
		t.Error("a draft with no proposal for the question passed")
	}

	a := openAsk(t, r, id, tracker.ActPost)
	mustContain(t, "threads ask", a.Question, "carl [reply]: why X?", "carl [question]: welche Name?")

	if strings.Contains(a.Question, "X keeps the order.") {
		t.Errorf("threads ask %q holds a reply body; the form shows them", a.Question)
	}

	tap(t, r, id, tracker.ActPost, "Call it Foo")

	want := []string{"reply d1 X keeps the order.", "resolve d1", "reply d3 Done on push.", "resolve d3"}
	if !slices.Equal(replyCalls(ff), want) {
		t.Errorf("forge calls %v, want d1 and the push-closed d3 replied and resolved, d2 untouched", ff.calls)
	}

	if !slices.ContainsFunc(*tells, func(s string) bool { return strings.Contains(s, "d2") && strings.Contains(s, "Call it Foo") }) {
		t.Errorf("the question's answer did not reach the foreman: %v", *tells)
	}

	if s := lastStep(t, r, id, tracker.StepPost); s.Result != tracker.ResPosted || openStep(t, r, id) != tracker.StepTeamReview {
		t.Errorf("post %+v, open %q; want posted and the team review waited for again", s, openStep(t, r, id))
	}

	// Later ticks replay neither the old draft nor the ask.
	posted := lastStep(t, r, id, tracker.StepPost)

	r.Ticks(t, 3)

	if got := lastStep(t, r, id, tracker.StepPost); got.ID != posted.ID {
		t.Errorf("post step %d after more ticks, want only %d", got.ID, posted.ID)
	}

	if !slices.Equal(replyCalls(ff), want) {
		t.Errorf("forge calls %v after more ticks, want the replies sent once: %v", replyCalls(ff), want)
	}

	// A Post over a draft older than a code round sends none of its replies.
	codeRound(t, r, id, tracker.ResDone)

	st, err := r.T.StartStep(ctx, id, tracker.StepPost, tracker.RoleForeman, tracker.Tier{})
	noErr(t, err)

	it, err := r.T.Get(ctx, id)
	noErr(t, err)

	in, err := r.Input(r.HostCtx(t), &it)
	noErr(t, err)

	r.f.Post(ctx, in, st.ID)

	if !slices.Equal(replyCalls(ff), want) {
		t.Errorf("forge calls %v after a Post over a stale draft, want no reply sent again: %v", replyCalls(ff), want)
	}
}

// A blank Post answer over a question thread asks once more; the question resolved on the MR ends the ask, one still
// open on it holds, and no second Post runs.
func TestThreadsQuestionResolvedOnMR(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		name     string
		resolved bool
		open     string
	}{
		{"resolved", true, tracker.StepTeamReview},
		{"open", false, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			r, _, ff, id := questionsAsked(t)

			tap(t, r, id, tracker.ActPost, "")
			r.Ticks(t, 2)

			posted := lastStep(t, r, id, tracker.StepPost)
			ff.discussions = []forgepkg.Discussion{{ID: "d1", Notes: []forgepkg.Note{{Author: forgepkg.User{Username: "carl"},
				Body: "why X?", Resolvable: true, Resolved: c.resolved}}}}

			r.mu().Lock()
			r.f.threads[id].at = time.Time{}.Add(time.Second) // stale
			r.mu().Unlock()

			tap(t, r, id, tracker.ActPost, "")
			r.Ticks(t, 2)

			if got := lastStep(t, r, id, tracker.StepPost); got.ID != posted.ID {
				t.Errorf("post step %d after the second blank answer, want only %d", got.ID, posted.ID)
			}

			if got := openStep(t, r, id); got != c.open {
				t.Errorf("open step %q, want %q", got, c.open)
			}
		})
	}
}

func TestThreadsReadOffTick(t *testing.T) {
	t.Parallel()

	r, _, ff, id := questionsAsked(t)

	tap(t, r, id, tracker.ActPost, "")
	r.Ticks(t, 2)

	ff.readHold, ff.readEntered = make(chan struct{}), make(chan struct{}, 2)

	input := func() *flow.Input {
		t.Helper()

		r.mu().Lock()
		defer r.mu().Unlock()

		it, err := r.T.Get(t.Context(), id)
		noErr(t, err)
		in, err := r.Input(r.HostCtx(t), &it)
		noErr(t, err)

		return in
	}

	r.mu().Lock()
	delete(r.f.threads, id)
	r.mu().Unlock()

	for range 2 {
		if in := input(); !in.ThreadsUnread || flow.Next(in).Kind != flow.Hold {
			t.Errorf("unread %v, decision %+v; want a hold on unread threads", in.ThreadsUnread, flow.Next(in))
		}
	}

	<-ff.readEntered
	close(ff.readHold)
	r.E.Flights().Wait()

	if in := input(); in.ThreadsUnread {
		t.Error("threads unread after the flight ended")
	}

	if n := len(ff.readEntered); n != 0 {
		t.Errorf("%d more reads, want one flight", n)
	}
}

// threadsSorted runs a shipped part to the tick that starts the reply draft over d1, settled on the MR, and d2.
func threadsSorted(t *testing.T) (r *rig, f *flowtest.Sessions, ff *fakeForge, id int64) {
	t.Helper()

	r, f, ff, id, _ = shipAsk(t, true, false)
	shipped(t, r, id)

	r.MREvent(r.HostCtx(t), testMR, EventCIPassed, "")
	r.MREvent(r.HostCtx(t), testMR, EventThreads, "- discussion d1 by carl: X?\n- discussion d2 by carl: Y?")
	r.Ticks(t, 1)
	noErr(t, r.T.PutDoc(t.Context(), id, tracker.RoleForeman, &tracker.Threads{Threads: []tracker.Thread{
		{ID: "d1", Note: "explain X"}, {ID: "d2", Note: "explain Y"}}}))

	ff.discussions = []forgepkg.Discussion{{ID: "d1", Notes: []forgepkg.Note{{Author: forgepkg.User{Username: "carl"},
		Body: "X?", Resolvable: true, Resolved: true}}}}
	f.Answers[tracker.RoleEditor] = ans(tracker.ResDone, &tracker.Output{Report: "replies",
		Replies: []tracker.Reply{{Thread: "d2", Body: "Y."}}})

	return r, f, ff, id
}

func newestStep(t *testing.T, r *rig, id int64) tracker.Step {
	t.Helper()

	steps, err := r.T.Steps(t.Context(), id, 0)
	noErr(t, err)

	return steps[len(steps)-1]
}

func TestDraftWaitsForThreadsOutsideTick(t *testing.T) {
	t.Parallel()

	r, f, ff, id := threadsSorted(t)
	before := len(f.Prompts[tracker.RoleEditor])
	ff.readHold, ff.readEntered = make(chan struct{}), make(chan struct{}, 8)

	r.Tick(r.HostCtx(t))
	<-ff.readEntered
	r.Tick(r.HostCtx(t))

	if s := newestStep(t, r, id); s.Step == tracker.StepDraft || len(f.Prompts[tracker.RoleEditor]) != before {
		t.Fatalf("a draft started while the threads are read: %+v", s)
	}

	ff.readErr = errResolve
	close(ff.readHold)
	r.E.Flights().Wait()

	ff.readHold = nil

	r.Ticks(t, 1)

	if p := r.E.FlaggedProblem(id); !strings.Contains(p, errResolve.Error()) || len(f.Prompts[tracker.RoleEditor]) != before {
		t.Fatalf("problem %q after a failed read, want it recorded and no draft", p)
	}

	ff.readErr = nil

	r.mu().Lock()
	r.f.threads[id].at = time.Time{}.Add(time.Second) // stale
	r.mu().Unlock()

	r.Ticks(t, 2)

	prompts := f.Prompts[tracker.RoleEditor]
	if len(prompts) != before+1 {
		t.Fatalf("%d drafts after a successful read, want one", len(prompts)-before)
	}

	if got := prompts[before]; strings.Contains(got, "- d1 (") || !strings.Contains(got, "- d2 (reply)") {
		t.Errorf("replies prompt, want d2 alone:\n%s", got)
	}
}

func TestDraftEndReadsThreadsOutsideTick(t *testing.T) {
	t.Parallel()

	r, _, ff, id := threadsSorted(t)
	ff.readHold, ff.readEntered = make(chan struct{}), make(chan struct{}, 8)

	// Lets the start's read alone through, so the end's read blocks.
	r.Tick(r.HostCtx(t))
	<-ff.readEntered

	ff.readHold <- struct{}{}

	r.E.Flights().Wait()

	r.E.EndWait = 10 * time.Millisecond

	r.Tick(r.HostCtx(t)) // starts the draft
	r.Tick(r.HostCtx(t)) // reads its end
	<-ff.readEntered

	draft := newestStep(t, r, id)
	if draft.Step != tracker.StepDraft || draft.Ended != 0 {
		t.Fatalf("step %+v while the threads are read, want the open draft", draft)
	}

	close(ff.readHold)
	r.E.Flights().Wait()

	ff.readHold = nil
	r.E.EndWait = time.Hour
	r.Ticks(t, 1)

	got := lastStep(t, r, id, tracker.StepDraft)
	want := []tracker.Reply{{Thread: "d2", Body: "Y."}, {Thread: "d1", Skip: true}}

	if got.ID != draft.ID || got.Result != tracker.ResDone || !slices.Equal(got.Output.Replies, want) {
		t.Errorf("draft %+v, want done with replies %+v", got, want)
	}
}

// A failed read is returned until a retry of the stale entry succeeds.
func TestThreadsReadError(t *testing.T) {
	t.Parallel()

	r, _, ff, id := questionsAsked(t)

	tap(t, r, id, tracker.ActPost, "")
	r.Ticks(t, 2)

	input := func() (*flow.Input, error) {
		t.Helper()

		r.mu().Lock()
		defer r.mu().Unlock()

		it, err := r.T.Get(t.Context(), id)
		noErr(t, err)

		return r.Input(r.HostCtx(t), &it)
	}

	r.mu().Lock()
	delete(r.f.threads, id)
	r.mu().Unlock()

	ff.readErr = errResolve
	_, err := input()
	noErr(t, err)
	r.E.Flights().Wait()

	if _, err = input(); !errors.Is(err, errResolve) {
		t.Fatalf("input after a failed read: %v, want the forge's error", err)
	}

	d := openDiscussion("d1")
	d.Notes[0].Resolved = true
	ff.readErr, ff.discussions = nil, []forgepkg.Discussion{d}

	r.mu().Lock()
	r.f.threads[id].at = time.Time{}.Add(time.Second) // stale
	r.mu().Unlock()

	_, err = input() // starts the retry
	if !errors.Is(err, errResolve) {
		t.Errorf("input during the retry: %v, want the last error", err)
	}

	r.E.Flights().Wait()

	in, err := input()
	noErr(t, err)

	if in.ThreadsUnread || !slices.Equal(in.ResolvedThreads, []string{"d1"}) {
		t.Errorf("unread %v, resolved %v; want d1 resolved", in.ThreadsUnread, in.ResolvedThreads)
	}
}

func openDiscussion(id string) forgepkg.Discussion {
	return forgepkg.Discussion{ID: id, Notes: []forgepkg.Note{{Author: forgepkg.User{Username: "carl"},
		Body: "why " + id + "?", Resolvable: true}}}
}

func TestShipCarriesThreadsOfReplacedTeamReview(t *testing.T) {
	t.Parallel()

	r, f, ff, id, tells := shipAsk(t, true, false)
	shipped(t, r, id)

	ctx := t.Context()
	r.MREvent(r.HostCtx(t), testMR, EventCIPassed, "")
	codeRound(t, r, id, tracker.ResDone)

	ff.discussions, ff.pushResolves = []forgepkg.Discussion{openDiscussion("d1")}, true
	ff.readErr = errResolve
	before := len(ff.calls)

	ship := func() tracker.Step {
		t.Helper()

		r.mu().Lock()
		it, err := r.T.Get(ctx, id)
		noErr(t, err)
		in, err := r.Input(r.HostCtx(t), &it)
		noErr(t, err)
		noErr(t, r.f.Ship(ctx, in))
		r.mu().Unlock()
		r.E.Flights().Wait()

		return lastStep(t, r, id, tracker.StepShip)
	}

	i, err := r.T.Get(ctx, id)
	noErr(t, err)

	prompt, err := r.f.DraftPrompt(ctx, &i, r.f.Dir(&i))
	noErr(t, err)
	mustContain(t, "MR texts prompt", prompt, "Write the MR texts", "leave replies empty")

	if s := ship(); s.Result != tracker.ResFailed || !strings.Contains(s.Output.Report, errResolve.Error()) {
		t.Fatalf("ship %+v, want failed with the read error", s)
	}

	if len(ff.calls) != before {
		t.Fatalf("forge calls %v, want no squash or push after a failed read", ff.calls[before:])
	}

	ff.readErr = nil

	if s := ship(); s.Result != tracker.ResPushed {
		t.Fatalf("ship %+v, want pushed", s)
	}

	// A failed CI and its fix: the second ship no longer sees d1, which the first push resolved.
	r.MREvent(r.HostCtx(t), testMR, EventCIFailed, "")
	pushed := len(shipSteps(t, r, id))
	r.Ticks(t, 6)

	if got := shipSteps(t, r, id); len(got) != pushed+1 || got[pushed].Result != tracker.ResPushed {
		t.Fatalf("ship steps %+v, want a reship after the CI fix; ran %v", got, f.Ran)
	}

	later := ThreadLine("d2", "carl", "", 0, "why d2?")
	r.MREvent(r.HostCtx(t), testMR, EventThreads, later)
	r.MREvent(r.HostCtx(t), testMR, EventCIPassed, "")

	want := ThreadLine("d1", "carl", "", 0, "carl: why d1?") + "\n" + later
	if s := lastStep(t, r, id, tracker.StepTeamReview); s.Result != tracker.ResThreads || s.Output.Report != want {
		t.Fatalf("team review %+v, want ended by %q; ran %v", s, want, f.Ran)
	}

	r.Ticks(t, 1)

	if !slices.ContainsFunc(*tells, func(s string) bool { return strings.Contains(s, "the team review left threads") }) {
		t.Fatalf("foreman not told of the threads: %v", *tells)
	}
}

func TestShipKeepsThreadsKeptBeforeThePush(t *testing.T) {
	t.Parallel()

	for _, during := range []bool{false, true} {
		t.Run(fmt.Sprintf("during-push=%v", during), func(t *testing.T) {
			t.Parallel()

			r, f, ff, id, _ := shipAsk(t, true, false)
			shipped(t, r, id)

			line := ThreadLine("d1", "carl", "", 0, "why d1?")
			send := func() { r.MREvent(r.HostCtx(t), testMR, EventThreads, line) }

			if during {
				ff.onPush = send
			} else {
				send()
			}

			r.MREvent(r.HostCtx(t), testMR, EventCIFailed, "")

			pushed := len(shipSteps(t, r, id))
			r.Ticks(t, 6)

			if got := shipSteps(t, r, id); len(got) != pushed+1 || got[pushed].Result != tracker.ResPushed {
				t.Fatalf("ship steps %+v, want a reship after the CI fix; ran %v", got, f.Ran)
			}

			r.MREvent(r.HostCtx(t), testMR, EventCIPassed, "")

			if s := lastStep(t, r, id, tracker.StepTeamReview); s.Result != tracker.ResThreads || s.Output.Report != line {
				t.Fatalf("team review %+v, want ended by %q; ran %v", s, line, f.Ran)
			}
		})
	}
}

func TestPostCarriesOnlyUnsortedThreads(t *testing.T) {
	t.Parallel()

	r, _, ff, id, _ := shipAsk(t, true, false)
	shipped(t, r, id)

	ctx := t.Context()
	r.MREvent(r.HostCtx(t), testMR, EventCIPassed, "")
	codeRound(t, r, id, tracker.ResDone)

	ff.discussions, ff.pushResolves = []forgepkg.Discussion{openDiscussion("d1"), openDiscussion("d2")}, true

	i, err := r.T.Get(ctx, id)
	noErr(t, err)

	in, err := r.Input(r.HostCtx(t), &i)
	noErr(t, err)

	in.Threads = &tracker.Threads{Threads: []tracker.Thread{{ID: "d1", Fix: true, Note: "fix it"}}}

	st, err := r.T.StartStep(ctx, id, tracker.StepPost, tracker.RolePatrol, tracker.Tier{})
	noErr(t, err)

	if end := r.f.Post(ctx, in, st.ID); end.Result != tracker.ResPosted {
		t.Fatalf("post %+v, want posted", end)
	}

	kept, ok, err := r.T.TakeEarly(ctx, id, tracker.StepTeamReview)
	noErr(t, err)

	if want := ThreadLine("d2", "carl", "", 0, "carl: why d2?"); !ok || kept.Output.Report != want {
		t.Fatalf("kept %v %+v, want only %q", ok, kept, want)
	}

	read, newer := ThreadLine("d1", "carl", "", 0, "carl: why d1?"), ThreadLine("d2", "carl", "", 0, "carl: why d2? --- carl: and here?")
	sorted := &tracker.Threads{Threads: []tracker.Thread{{ID: "d1", Text: "carl: why d1?"}, {ID: "d2", Text: "carl: why d2?"}}}

	if got := unsortedLines(read+"\n"+newer, sorted); got != newer {
		t.Errorf("unsorted %q, want only the thread with a newer reply %q", got, newer)
	}
}

func TestPostWithoutPushCarriesOnlyUnsortedThreads(t *testing.T) {
	t.Parallel()

	d1, d2 := ThreadLine("d1", "carl", "", 0, "carl: why d1?"), ThreadLine("d2", "carl", "", 0, "carl: why d2?")
	newer := ThreadLine("d2", "carl", "", 0, "carl: why d2? --- carl: and here?")

	for name, tc := range map[string]struct{ event, next string }{
		"newer reply": {event: d1 + "\n" + newer, next: newer},
		"same texts":  {event: d1 + "\n" + d2},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			r, f, ff, id, _ := shipAsk(t, true, false)
			shipped(t, r, id)

			r.MREvent(r.HostCtx(t), testMR, EventCIPassed, "")
			r.MREvent(r.HostCtx(t), testMR, EventThreads, d1+"\n"+d2)
			r.Ticks(t, 1)

			sorted := &tracker.Threads{Threads: []tracker.Thread{{ID: "d1", Note: "explain"}, {ID: "d2", Note: "explain"}}}
			PlaceThreads(sorted, d1+"\n"+d2)
			noErr(t, r.T.PutDoc(t.Context(), id, tracker.RoleForeman, sorted))

			f.Answers[tracker.RoleEditor] = ans(tracker.ResDone, &tracker.Output{Report: "replies",
				Replies: []tracker.Reply{{Thread: "d1", Body: "X."}, {Thread: "d2", Body: "Y."}}})

			r.Ticks(t, 3)

			round, calls := lastStep(t, r, id, tracker.StepTeamReview), len(ff.calls)
			r.MREvent(r.HostCtx(t), testMR, EventThreads, tc.event)
			tap(t, r, id, tracker.ActPost, "")
			r.Ticks(t, 2)

			pushed := slices.ContainsFunc(ff.calls[calls:], func(c string) bool { return strings.HasPrefix(c, "squash ") })
			if s := lastStep(t, r, id, tracker.StepPost); s.Result != tracker.ResPosted || pushed {
				t.Fatalf("post %+v, pushed %v; want posted without a push", s, pushed)
			}

			next := lastStep(t, r, id, tracker.StepTeamReview)
			if tc.next == "" {
				if next.ID != round.ID || openStep(t, r, id) != tracker.StepTeamReview {
					t.Errorf("team review ended again with %q, want it waited for", next.Output.Report)
				}

				return
			}

			if next.ID == round.ID || next.Output.Report != tc.next {
				t.Errorf("next team review %+v, want a new one with only %q", next, tc.next)
			}
		})
	}
}

func TestThreadsAfterApprovalReopenTeamReview(t *testing.T) {
	t.Parallel()

	r, _, _, id, tells := shipAsk(t, true, true)
	shipped(t, r, id)

	r.MREvent(r.HostCtx(t), testMR, EventCIPassed, "")
	r.MREvent(r.HostCtx(t), testMR, EventApproved, "ann approved")

	if step := openStep(t, r, id); step != tracker.StepMerged {
		t.Fatalf("open step %q after the approval, want merged", step)
	}

	line := ThreadLine("d1", "carl", "", 0, "why X?")
	if !r.MREvent(r.HostCtx(t), testMR, EventThreads, line) {
		t.Fatal("the threads were not taken")
	}

	r.Ticks(t, 2)

	if s := lastStep(t, r, id, tracker.StepMerged); s.Result != tracker.ResStopped {
		t.Errorf("merged step %+v, want stopped", s)
	}

	if s := lastStep(t, r, id, tracker.StepTeamReview); s.Result != tracker.ResThreads || s.Output.Report != line {
		t.Errorf("team review %+v, want a new one ended by the threads", s)
	}

	if toldCount(tells, "the team review left threads") == 0 {
		t.Errorf("foreman not told of the threads: %v", *tells)
	}

	if slices.ContainsFunc(allSteps(t, r, id), func(s tracker.Step) bool { return s.Step == tracker.StepRollout }) ||
		stateOf(t, r, id) != tracker.StateWorking {
		t.Errorf("part %s moved past its merge wait", stateOf(t, r, id))
	}
}

func TestThreadsWithTeamReviewOffTellForeman(t *testing.T) {
	t.Parallel()

	r, _, _, id, tells := shipAsk(t, false, false)
	shipped(t, r, id)

	r.MREvent(r.HostCtx(t), testMR, EventCIPassed, "")

	line := ThreadLine("d1", "carl", "", 0, "why X?")
	if !r.MREvent(r.HostCtx(t), testMR, EventThreads, line) {
		t.Fatal("the threads were not taken")
	}

	if step := openStep(t, r, id); step != tracker.StepMerged {
		t.Errorf("open step %q, want the merge still waited for", step)
	}

	kept, err := r.T.KeptEvents(t.Context())
	noErr(t, err)

	if len(kept) != 1 || kept[0].End.Output.Report != line {
		t.Errorf("kept %+v, want the threads", kept)
	}

	if toldCount(tells, testMR) != 1 {
		t.Errorf("told %v, want the foreman told of the threads once", *tells)
	}

	noErr(t, r.T.SetState(t.Context(), id, tracker.RolePatrol, tracker.StateDone, tracker.Waiting{}))

	if r.MREvent(r.HostCtx(t), testMR, EventThreads, line) {
		t.Error("threads on the MR of a settled part were taken, want them left to the task")
	}
}

// The #1209 route: a post answered d1 only, then GitLab or the user closed d2 with no reply of the agent.
func TestShipRefusesUnansweredThreads(t *testing.T) {
	t.Parallel()

	r, f, ff, id, _ := shipAsk(t, true, false)
	shipped(t, r, id)

	ctx := t.Context()
	r.MREvent(r.HostCtx(t), testMR, EventCIPassed, "")
	r.MREvent(r.HostCtx(t), testMR, EventThreads, "- discussion d1 by carl: why X?\n- discussion d2 by carl: why Y?")
	r.Ticks(t, 1)
	noErr(t, r.T.PutDoc(ctx, id, tracker.RoleForeman, &tracker.Threads{Threads: []tracker.Thread{
		{ID: "d1", Note: "explain X"}, {ID: "d2", Question: true, Note: "which?"}}}))

	f.Answers[tracker.RoleEditor] = ans(tracker.ResDone, &tracker.Output{Report: "replies",
		Replies: []tracker.Reply{{Thread: "d1", Body: "X."}, {Thread: "d2", Body: "Because."}}})

	r.Ticks(t, 3)
	tap(t, r, id, tracker.ActPost, "v2")

	// The next round names d3, which GitLab closed on a push; no post answers it.
	r.MREvent(r.HostCtx(t), testMR, EventThreads, "- discussion d3 by carl: still open?")

	// The new round's doc holds d3 only; the draft replies to d3 but no post runs.
	noErr(t, r.T.PutDoc(ctx, id, tracker.RoleForeman, &tracker.Threads{Threads: []tracker.Thread{{ID: "d3", Note: "answer"}}}))

	dr, err := r.T.StartStep(ctx, id, tracker.StepDraft, tracker.RolePatrol, tracker.Tier{})
	noErr(t, err)

	_, err = r.T.EndStep(ctx, dr.ID, &tracker.End{Result: tracker.ResDone, Output: tracker.Output{Subject: "Reply",
		Replies: []tracker.Reply{{Thread: "d3", Body: "Closed on push."}}}})
	noErr(t, err)

	note := func(user string) forgepkg.Note { return forgepkg.Note{Author: forgepkg.User{Username: user}} }
	closed := note("carl")
	closed.Resolved = true

	ff.discussions = []forgepkg.Discussion{
		{ID: "d1", Notes: []forgepkg.Note{note("carl")}},
		{ID: "d2", Notes: []forgepkg.Note{note("carl")}},
		{ID: "d3", Notes: []forgepkg.Note{closed}},
	}

	ship := func() tracker.Step {
		t.Helper()

		r.mu().Lock()
		it, err := r.T.Get(ctx, id)
		noErr(t, err)
		in, err := r.Input(r.HostCtx(t), &it)
		noErr(t, err)
		noErr(t, r.f.Ship(ctx, in))
		r.mu().Unlock()
		r.E.Flights().Wait()

		return lastStep(t, r, id, tracker.StepShip)
	}

	before := len(ff.calls)

	if s := ship(); s.Result != tracker.ResFailed || !strings.Contains(s.Output.Report, "d3") ||
		strings.Contains(s.Output.Report, "d1") || strings.Contains(s.Output.Report, "d2") {
		t.Fatalf("ship %+v, want failed naming d3 only", s)
	}

	if len(ff.calls) != before {
		t.Fatalf("forge calls %v, want no squash or push of a refused ship", ff.calls[before:])
	}

	ff.discussions[2].Notes = append(ff.discussions[2].Notes, note("patrol"))

	if s := ship(); s.Result != tracker.ResPushed {
		t.Fatalf("ship %+v, want pushed once the forge user answered d3", s)
	}
}

func TestThreadAnswered(t *testing.T) {
	t.Parallel()

	steps := []tracker.Step{
		{ID: 1, Step: tracker.StepTeamReview},
		{ID: 2, Step: tracker.StepDraft, Output: tracker.Output{Replies: []tracker.Reply{{Thread: "skipped", Skip: true}}}},
		{ID: 3, Step: tracker.StepPost, Result: tracker.ResPosted, Output: tracker.Output{Replies: []tracker.Reply{{Thread: "replied"}}}},
	}

	for _, tc := range []struct {
		id       string
		question bool
		want     bool
	}{
		{"replied", false, true},
		{"skipped", false, true},
		{"asked", true, true},
		{"silent", false, false},
	} {
		if got := ThreadAnswered(steps, NamedThread{ID: tc.id, Round: 1}, tc.question); got != tc.want {
			t.Errorf("thread %s: answered %v, want %v", tc.id, got, tc.want)
		}
	}

	if ThreadAnswered(steps[:2], NamedThread{ID: "skipped", Round: 1}, false) {
		t.Error("a skip refusal counted before any post posted")
	}

	drafted := []tracker.Step{{ID: 2, Step: tracker.StepDraft,
		Output: tracker.Output{Replies: []tracker.Reply{{Thread: "drafted", Body: "x"}}}}}
	if ThreadAnswered(drafted, NamedThread{ID: "drafted", Round: 1}, false) {
		t.Error("a drafted reply counted without a post")
	}
}

func TestSkippedTeamReviewThreadsReplied(t *testing.T) {
	t.Parallel()

	r, f, ff, id, tells := shipAsk(t, false, false)
	shipped(t, r, id)

	ctx := t.Context()
	line := ThreadLine("d1", "carl", "api.txt", 3, "why X?")

	noErr(t, r.T.RetryTeamReview(ctx, id, tracker.RoleForeman, "", line, 0))
	r.Ticks(t, 1)

	if s := lastStep(t, r, id, tracker.StepTeamReview); s.Result != tracker.ResThreads || s.Output.Report != line {
		t.Fatalf("team review %+v, want ended by the kept threads", s)
	}

	r.Ticks(t, 1)

	if !slices.ContainsFunc(*tells, func(s string) bool { return strings.Contains(s, "the team review left threads") }) {
		t.Fatalf("foreman not told of the threads: %v", *tells)
	}

	th := &tracker.Threads{Threads: []tracker.Thread{{ID: "d1", Note: "explain why X"}}}
	PlaceThreads(th, line)

	if got := th.Threads[0]; got.Path != "api.txt" || got.Line != 3 || got.Author != "carl" {
		t.Errorf("thread %+v, want path, line and author from the kept report", got)
	}

	noErr(t, r.T.PutDoc(ctx, id, tracker.RoleForeman, th))

	f.Answers[tracker.RoleEditor] = ans(tracker.ResDone, &tracker.Output{Report: "replies",
		Replies: []tracker.Reply{{Thread: "d1", Body: "X keeps the order."}}})

	r.Ticks(t, 3)

	openAsk(t, r, id, tracker.ActPost)
	tap(t, r, id, tracker.ActPost, "")

	if want := []string{"reply d1 X keeps the order.", "resolve d1"}; !slices.Equal(replyCalls(ff), want) {
		t.Errorf("forge calls %v, want d1 replied and resolved", ff.calls)
	}
}

// questionsAsked runs a shipped part to the threads ask of a team review whose threads are all questions.
func questionsAsked(t *testing.T) (r *rig, f *flowtest.Sessions, ff *fakeForge, id int64) {
	t.Helper()

	r, f, ff, id, _ = shipAsk(t, true, false)
	shipped(t, r, id)

	ctx := t.Context()
	r.MREvent(r.HostCtx(t), testMR, EventThreads, "- discussion d1 by carl: why X?")
	r.MREvent(r.HostCtx(t), testMR, EventCIPassed, "")
	r.Ticks(t, 1)
	noErr(t, r.T.PutDoc(ctx, id, tracker.RoleForeman, &tracker.Threads{Threads: []tracker.Thread{
		{ID: "d1", Question: true, Note: "which name?"}}}))

	f.Answers[tracker.RoleEditor] = ans(tracker.ResDone, &tracker.Output{Report: "replies",
		Replies: []tracker.Reply{{Thread: "d1", Body: "Call it Bar?"}}})

	r.Ticks(t, 3)

	return r, f, ff, id
}

func TestThreadsQuestionsReworkPushesBeforePost(t *testing.T) {
	t.Parallel()

	reworked := func(t *testing.T) (r *rig, ff *fakeForge, id int64) {
		t.Helper()

		r, f, ff, id := questionsAsked(t)

		tap(t, r, id, tracker.ActReply, "Rework the name")
		r.Ticks(t, 2)

		if step := openStep(t, r, id); step == tracker.StepCode {
			t.Fatalf("open step %q after the rework, want the foreman's sort first", step)
		}

		time.Sleep(1100 * time.Millisecond)

		noErr(t, r.T.PutDoc(t.Context(), id, tracker.RoleForeman, &tracker.Threads{Threads: []tracker.Thread{
			{ID: "d1", Fix: true, Note: "rename it"}}}))

		f.Answers[tracker.RoleEditor] = ans(tracker.ResDone, &tracker.Output{Report: "replies", Subject: "Rename it",
			Description: "Renames it.", Replies: []tracker.Reply{{Thread: "d1", Body: "Renamed."}}})

		r.Ticks(t, 8)

		return r, ff, id
	}

	t.Run("nothing past the pushed tip", func(t *testing.T) {
		t.Parallel()

		r, ff, id := reworked(t)
		ff.pushed = "abc123"
		before := len(ff.calls)

		tap(t, r, id, tracker.ActPost, "Call it Foo")

		if got := ff.calls[before:]; slices.Contains(got, "push") {
			t.Errorf("forge calls %v, want no push", got)
		}

		if s := lastStep(t, r, id, tracker.StepPost); s.Result != tracker.ResPosted || openStep(t, r, id) != tracker.StepTeamReview {
			t.Errorf("post %+v, open %q; want posted and the team review waited for again", s, openStep(t, r, id))
		}
	})

	t.Run("after a code round", func(t *testing.T) {
		t.Parallel()

		r, ff, id := reworked(t)
		before := len(ff.calls)

		tap(t, r, id, tracker.ActPost, "Call it Foo")

		if got, want := ff.calls[before:][:2], []string{"squash Add the api file", "push"}; !slices.Equal(got, want) {
			t.Errorf("forge calls %v, want the squash and push of the code round before the replies", got)
		}

		if s := lastStep(t, r, id, tracker.StepPost); s.Result != tracker.ResPosted || openStep(t, r, id) != tracker.StepTeamReview {
			t.Errorf("post %+v, open %q; want posted and the team review waited for again", s, openStep(t, r, id))
		}
	})

	t.Run("without a code round", func(t *testing.T) {
		t.Parallel()

		r, _, ff, id := questionsAsked(t)
		before := len(ff.calls)

		tap(t, r, id, tracker.ActPost, "Call it Foo")

		if got := ff.calls[before:]; slices.Contains(got, "push") {
			t.Errorf("forge calls %v, want no push without a code step after the last one", got)
		}
	})
}

// The answer to a question thread is told to the leader from the post step.
func TestPostAnswerNamesThePostStep(t *testing.T) {
	t.Parallel()

	r, _, _, id := questionsAsked(t)

	var about []bus.Topic

	r.St.OnTell = func(_ context.Context, _, text string, topic bus.Topic) {
		if strings.Contains(text, "Call it Foo") {
			about = append(about, topic)
		}
	}

	tap(t, r, id, tracker.ActPost, "Call it Foo")

	post := lastStep(t, r, id, tracker.StepPost)
	if len(about) != 1 || about[0].Item != id || about[0].Step != post.ID {
		t.Errorf("topics %+v, want one about #%d from post step %d", about, id, post.ID)
	}
}

func TestPostCutByARestartRepliesOnce(t *testing.T) {
	t.Parallel()

	r, f, ff, id, _ := shipAsk(t, true, false)
	shipped(t, r, id)

	ctx := t.Context()
	r.MREvent(r.HostCtx(t), testMR, EventCIPassed, "")
	r.MREvent(r.HostCtx(t), testMR, EventThreads, "- discussion d1 by carl: why X?\n- discussion d2 by carl: why Y?")
	r.Ticks(t, 1)
	noErr(t, r.T.PutDoc(ctx, id, tracker.RoleForeman, &tracker.Threads{Threads: []tracker.Thread{
		{ID: "d1", Note: "explain X"}, {ID: "d2", Note: "explain Y"}}}))

	f.Answers[tracker.RoleEditor] = ans(tracker.ResDone, &tracker.Output{Report: "replies",
		Replies: []tracker.Reply{{Thread: "d1", Body: "X."}, {Thread: "d2", Body: "Y."}}})

	r.Ticks(t, 3)

	ff.cutResolve, ff.hold, ff.entered = "d2", make(chan struct{}), make(chan struct{}, 1)
	a := openAsk(t, r, id, tracker.ActPost)
	_, err := r.T.Answer(ctx, a.ID, a.Options[slices.IndexFunc(a.Options, func(o tracker.Option) bool {
		return o.Action == tracker.ActPost
	})].Key, "")
	noErr(t, err)

	r.Tick(r.HostCtx(t))
	<-ff.entered
	r.E.EndCut(ctx)
	close(ff.hold)
	r.E.Flights().Wait()

	noErr(t, r.T.MarkRetried(ctx, id, tracker.AuthorUser, tracker.StepPost))
	r.Ticks(t, 2)

	if want := []string{"reply d1 X.", "resolve d1", "reply d2 Y.", "resolve d2"}; !slices.Equal(replyCalls(ff), want) {
		t.Fatalf("forge calls %v, want each reply and resolve once", ff.calls)
	}
}

// replyCalls is the forge's reply and resolve calls in order.
func replyCalls(ff *fakeForge) []string {
	return slices.DeleteFunc(slices.Clone(ff.calls), func(c string) bool {
		return !strings.HasPrefix(c, "reply ") && !strings.HasPrefix(c, "resolve ")
	})
}

// threadsDrafted runs a shipped part to the Post ask over threads d1, d2 and d3, all drafted replies.
func threadsDrafted(t *testing.T) (r *rig, ff *fakeForge, id int64) {
	t.Helper()

	r, f, ff, id, _ := shipAsk(t, true, false)
	shipped(t, r, id)

	ctx := t.Context()
	r.MREvent(r.HostCtx(t), testMR, EventCIPassed, "")
	r.MREvent(r.HostCtx(t), testMR, EventThreads, "- discussion d1 by carl: X?\n- discussion d2 by carl: Y?\n- discussion d3 by carl: Z?")
	r.Ticks(t, 1)
	noErr(t, r.T.PutDoc(ctx, id, tracker.RoleForeman, &tracker.Threads{Threads: []tracker.Thread{
		{ID: "d1", Note: "explain X"}, {ID: "d2", Note: "explain Y"}, {ID: "d3", Note: "explain Z"}}}))

	f.Answers[tracker.RoleEditor] = ans(tracker.ResDone, &tracker.Output{Report: "replies",
		Replies: []tracker.Reply{{Thread: "d1", Body: "X."}, {Thread: "d2", Body: "Y."}, {Thread: "d3", Body: "Z."}}})

	r.Ticks(t, 3)
	openAsk(t, r, id, tracker.ActPost)

	return r, ff, id
}

func TestPostEditedRepliesResolveAndSkip(t *testing.T) {
	t.Parallel()

	r, ff, id := threadsDrafted(t)

	noErr(t, r.T.EditReplies(t.Context(), id, []tracker.Reply{{Thread: "d1", Body: "X, edited."},
		{Thread: "d2", Body: "Y.", Open: true}, {Thread: "d3", Body: "Z.", Skip: true}}))
	tap(t, r, id, tracker.ActPost, "")

	if want := []string{"reply d1 X, edited.", "resolve d1", "reply d2 Y."}; !slices.Equal(replyCalls(ff), want) {
		t.Fatalf("forge calls %v, want %v", ff.calls, want)
	}

	s := lastStep(t, r, id, tracker.StepPost)
	if want := []tracker.Reply{{Thread: "d1", Body: "X, edited.", Resolved: true}, {Thread: "d2", Body: "Y.", Open: true}}; s.Result !=
		tracker.ResPosted || !slices.Equal(s.Output.Replies, want) {
		t.Errorf("post %+v, want posted with replies %+v", s, want)
	}

	// A question's proposal turned on in the follow-up ask of a blank Post goes alone.
	r, _, ff, id = questionsAsked(t)

	tap(t, r, id, tracker.ActPost, "")
	r.Ticks(t, 2)

	if calls := replyCalls(ff); len(calls) != 0 {
		t.Fatalf("forge calls %v, want the untouched proposal unposted", calls)
	}

	noErr(t, r.T.EditReplies(t.Context(), id, []tracker.Reply{{Thread: "d1", Body: "Foo.", Open: true}}))
	tap(t, r, id, tracker.ActPost, "")
	r.Ticks(t, 2)

	if want := []string{"reply d1 Foo."}; !slices.Equal(replyCalls(ff), want) {
		t.Errorf("forge calls %v, want %v", ff.calls, want)
	}

	if s := lastStep(t, r, id, tracker.StepPost); strings.Contains(s.Output.Report, "threads wait") {
		t.Errorf("report %q counts the replied question as waiting", s.Output.Report)
	}

	if step := openStep(t, r, id); step != tracker.StepTeamReview {
		t.Errorf("open step %q, want the team review waited for", step)
	}

	asks, err := r.T.Asks(t.Context(), id)
	noErr(t, err)

	if slices.ContainsFunc(asks, func(a tracker.Ask) bool { return a.Answered == 0 }) {
		t.Errorf("asks %+v, want none open", asks)
	}
}

func TestPostResolveFailsThenRerunsOnce(t *testing.T) {
	t.Parallel()

	r, ff, id := threadsDrafted(t)

	ff.failResolve = "d1"

	tap(t, r, id, tracker.ActPost, "")

	if s := lastStep(t, r, id, tracker.StepPost); s.Result != tracker.ResFailed || !strings.Contains(s.Output.Report, "resolve d1") {
		t.Fatalf("post %+v, want failed naming resolve d1", s)
	}

	noErr(t, r.T.MarkRetried(t.Context(), id, tracker.AuthorUser, tracker.StepPost))
	r.Ticks(t, 2)

	want := []string{"reply d1 X.", "resolve d1", "reply d2 Y.", "resolve d2", "reply d3 Z.", "resolve d3"}
	if !slices.Equal(replyCalls(ff), want) {
		t.Fatalf("forge calls %v, want %v", ff.calls, want)
	}

	if s := lastStep(t, r, id, tracker.StepPost); s.Result != tracker.ResPosted {
		t.Errorf("rerun %+v, want posted", s)
	}
}

// A rollout the user skipped ends the part's rollout step as skipped, and the part goes done.
func TestRolloutSkippedEndsPart(t *testing.T) {
	t.Parallel()

	r, f, ff, id, _ := shipAsk(t, false, true)
	shipped(t, r, id)

	ctx := t.Context()
	r.MREvent(r.HostCtx(t), testMR, EventCIPassed, "")
	r.MREvent(r.HostCtx(t), testMR, EventMerged, "merged")

	if step := openStep(t, r, id); step != tracker.StepRollout {
		t.Fatalf("open step %q, want rollout after the merge", step)
	}

	if r.RolloutSkipped(ctx, "https://gitlab.example/no/-/merge_requests/1", "skipped by the user") {
		t.Fatal("a skip of an unknown MR was taken")
	}

	if !r.RolloutSkipped(ctx, testMR, "skipped by the user") {
		t.Fatal("the skip was not taken")
	}

	if st := stateOf(t, r, id); st != tracker.StateDone {
		t.Errorf("part %s after its rollout was skipped, want done: %v %v", st, f.Ran, ff.calls)
	}

	steps, err := r.T.Steps(ctx, id, 0)
	noErr(t, err)

	last := steps[len(steps)-1]
	if last.Step != tracker.StepRollout || last.Result != tracker.ResSkipped || last.Output.Report != "skipped by the user" {
		t.Errorf("last step %+v, want the rollout skipped with the reason", last)
	}
}

func TestRolloutWaits(t *testing.T) {
	t.Parallel()

	r, f, ff, id, _ := shipAsk(t, false, true)
	ctx := t.Context()

	shipped(t, r, id)
	noErr(t, r.T.SetMerged(ctx, id, tracker.AuthorUser, "abc123"))
	r.MREvent(r.HostCtx(t), testMR, EventCIPassed, "")

	waits, err := r.RolloutWaits(ctx)
	if err != nil || len(waits) != 0 {
		t.Fatalf("waits %+v, %v while the merge is awaited, want none", waits, err)
	}

	r.MREvent(r.HostCtx(t), testMR, EventMerged, "merged")

	i, err := r.T.Get(ctx, id)
	noErr(t, err)

	want := RolloutWait{Task: i.Task, MR: testMR, Repo: i.Repo, SHA: "abc123"}
	if waits, err = r.RolloutWaits(ctx); err != nil || !slices.Equal(waits, []RolloutWait{want}) {
		t.Fatalf("waits %+v, %v, want %+v", waits, err, want)
	}

	if !r.RolloutEvent(ctx, waits[0].MR, true, "prod checks ok") {
		t.Fatal("the rollout was not taken")
	}

	if st := stateOf(t, r, id); st != tracker.StateDone {
		t.Errorf("part %s after its rollout passed, want done: %v %v", st, f.Ran, ff.calls)
	}

	if waits, err = r.RolloutWaits(ctx); err != nil || len(waits) != 0 {
		t.Errorf("waits %+v, %v after the part is done, want none", waits, err)
	}
}

func shipAskPart(t *testing.T, teamReview, deploys bool) (r *rig, id int64) {
	t.Helper()

	r, _, _, id, _ = shipAsk(t, teamReview, deploys) //nolint:dogsled // only the runner and the part matter

	return r, id
}

func skipOK(t *testing.T, r *rig, id int64, step string) {
	t.Helper()

	noErr(t, r.SkipStep(t.Context(), id, step, "  not needed  "))

	i, err := r.T.Get(t.Context(), id)
	noErr(t, err)

	if i.Extra.Skips[step] != "not needed" {
		t.Errorf("skips %v, want %s: not needed", i.Extra.Skips, step)
	}

	notes, err := r.T.Comments(t.Context(), id)
	noErr(t, err)

	if !slices.ContainsFunc(notes, func(c tracker.Comment) bool {
		return strings.Contains(c.Body, "skipped the "+flow.StepWords(step)+" step: not needed")
	}) {
		t.Errorf("notes %+v, want the skip of %s", notes, step)
	}
}

func wantSkipped(t *testing.T, r *rig, id int64, step string) {
	t.Helper()

	if s := lastStep(t, r, id, step); s.Result != tracker.ResSkipped || s.Output.Report != "Skipped by the user: not needed" {
		t.Errorf("%s step %+v, want skipped with the reason", step, s)
	}
}

func wantRefused(t *testing.T, r *rig, id int64, step string, want error) {
	t.Helper()

	if err := r.SkipStep(t.Context(), id, step, "why"); !errors.Is(err, want) {
		t.Errorf("skip %s of #%d: %v, want %v", step, id, err, want)
	}
}

func TestSkipStepOpenWait(t *testing.T) {
	t.Parallel()

	r, id := shipAskPart(t, false, true)
	shipped(t, r, id)
	r.MREvent(r.HostCtx(t), testMR, EventCIPassed, "")
	r.MREvent(r.HostCtx(t), testMR, EventMerged, "merged")

	if step := openStep(t, r, id); step != tracker.StepRollout {
		t.Fatalf("open step %q, want rollout", step)
	}

	skipOK(t, r, id, tracker.StepRollout)
	wantSkipped(t, r, id, tracker.StepRollout)

	if st := stateOf(t, r, id); st != tracker.StateDone {
		t.Errorf("part %s after the rollout skip, want done", st)
	}

	if !r.RolloutEvent(t.Context(), testMR, false, "late") || stateOf(t, r, id) != tracker.StateDone {
		t.Error("a late rollout event changed the settled part")
	}
}

// A push whose head holds no CI config gets no pipeline, so the ci step ends skipped, readies the MR and moves on.
func TestShipNoCIConfigSkipsCI(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name       string
		teamReview bool
		want       string
	}{
		{"team review", true, tracker.StepTeamReview},
		{"no team review", false, tracker.StepMerged},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			r, _, ff, id, _ := shipAsk(t, tc.teamReview, false)
			ff.noCI = true

			noErr(t, r.T.SetMR(t.Context(), id, "patrol", testMR))
			tap(t, r, id, tracker.ActShip, "")
			r.Ticks(t, 2)

			if s := lastStep(t, r, id, tracker.StepCI); s.Result != tracker.ResSkipped || s.Output.Report != "the repo has no CI config" {
				t.Errorf("ci step %+v, want skipped with the missing config", s)
			}

			if !slices.Contains(ff.calls, "ready bob") {
				t.Errorf("forge calls %v, want the MR taken out of draft", ff.calls)
			}

			if step := openStep(t, r, id); step != tc.want {
				t.Errorf("open step %q, want %s", step, tc.want)
			}
		})
	}
}

// An MR linked after ci ended skipped is readied by a later move, which reports what keeps it a draft once.
func TestReadyAfterLateMRLink(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name       string
		readyErrs  int
		noReviewer bool
		calls      int
		ready      bool
		problem    string
	}{
		{name: "readied", calls: 1, ready: true},
		{name: "forge fails", readyErrs: 2, calls: 3, ready: true, problem: errReady.Error()},
		{name: "no reviewer", noReviewer: true, problem: "no reviewer picked"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			setup := &reviewerSetup{reviewer: "bob"}
			if tc.noReviewer {
				setup = &reviewerSetup{}
			}

			r, _, ff, id, tells := shipAskWith(t, false, false, setup)
			ff.noCI, ff.readyErrs = true, tc.readyErrs

			tap(t, r, id, tracker.ActShip, "")
			r.Ticks(t, 2)

			if s := lastStep(t, r, id, tracker.StepCI); s.Result != tracker.ResSkipped || forgeCalls(ff, "ready ") != 0 {
				t.Fatalf("ci step %+v, forge %v; want ci skipped before any MR", s, ff.calls)
			}

			noErr(t, r.T.SetMR(t.Context(), id, "patrol", testMR))
			r.Ticks(t, 5)

			i, err := r.T.Get(t.Context(), id)
			noErr(t, err)

			if got := forgeCalls(ff, "ready "); got != tc.calls || i.Extra.Ready != tc.ready {
				t.Errorf("ready %v after %d calls, want %v after %d: %v", i.Extra.Ready, got, tc.ready, tc.calls, ff.calls)
			}

			if tc.problem == "" {
				return
			}

			has := func(s string) bool { return strings.Contains(s, tc.problem) }
			count := func(list []string) int {
				return len(slices.DeleteFunc(slices.Clone(list), func(s string) bool { return !has(s) }))
			}

			if p := feedProblems(t, r, id); count(p) != 1 || count(*tells) != 1 {
				t.Errorf("problems %q, tells %q; want %q once on each", p, *tells, tc.problem)
			}
		})
	}
}

func TestNoPipelineOptionalSkipsCI(t *testing.T) {
	t.Parallel()

	r, _, ff, id, _ := shipAsk(t, true, false)
	shipped(t, r, id)

	if !r.NoPipeline(t.Context(), testMR, true, 0) {
		t.Fatal("the ci step past its grace was not ended")
	}

	if s := lastStep(t, r, id, tracker.StepCI); s.Result != tracker.ResSkipped || s.Output.Report != NoPipelineReport {
		t.Errorf("ci step %+v, want skipped with %q", s, NoPipelineReport)
	}

	if !slices.Contains(ff.calls, "ready bob") {
		t.Errorf("forge calls %v, want the MR taken out of draft", ff.calls)
	}

	if step := openStep(t, r, id); step != tracker.StepTeamReview {
		t.Errorf("open step %q, want team-review", step)
	}
}

func TestNoPipelineWithinGraceKeepsCI(t *testing.T) {
	t.Parallel()

	r, _, ff, id, _ := shipAsk(t, true, false)
	shipped(t, r, id)

	if r.NoPipeline(t.Context(), testMR, true, time.Hour) {
		t.Error("a ci step within its grace was ended")
	}

	if step := openStep(t, r, id); step != tracker.StepCI {
		t.Errorf("open step %q, want ci", step)
	}

	if slices.Contains(ff.calls, "ready bob") {
		t.Errorf("forge calls %v, want no ready", ff.calls)
	}
}

func TestNoPipelineRequiredFailsCI(t *testing.T) {
	t.Parallel()

	r, f, _, id, _ := shipAsk(t, false, false)
	shipped(t, r, id)

	if !r.NoPipeline(t.Context(), testMR, false, 0) {
		t.Fatal("the ci step past its grace was not ended")
	}

	if s := lastStep(t, r, id, tracker.StepCI); s.Result != tracker.ResFailed || s.Output.Report != NoPipelineReport || s.Output.Log != "" {
		t.Fatalf("ci step %+v, want failed with %q and no log", s, NoPipelineReport)
	}

	coders := len(f.Prompts[tracker.RoleCoder])

	r.Ticks(t, 6)

	if len(f.Prompts[tracker.RoleCoder]) != coders+1 {
		t.Fatalf("no recode after the failed ci: %v", f.Ran)
	}

	prompt := f.Prompts[tracker.RoleCoder][coders]

	mustContain(t, "recode prompt", prompt, "The MR got no pipeline within the CI grace")

	if strings.Contains(prompt, "patrol saved no log") {
		t.Errorf("recode prompt holds the no-log line:\n%s", prompt)
	}
}

func TestNoPipelineNoCIStep(t *testing.T) {
	t.Parallel()

	r, id := shipAskPart(t, true, false)
	shipped(t, r, id)

	if r.NoPipeline(t.Context(), testMR+"0", false, 0) {
		t.Error("an MR no part has was taken")
	}

	r.MREvent(r.HostCtx(t), testMR, EventCIPassed, "")

	if step := openStep(t, r, id); step != tracker.StepTeamReview {
		t.Fatalf("open step %q, want team-review", step)
	}

	if r.NoPipeline(t.Context(), testMR, false, 0) {
		t.Error("a part waiting on team review was taken")
	}

	r.MREvent(r.HostCtx(t), testMR, EventMerged, "")

	if r.NoPipeline(t.Context(), testMR, false, 0) {
		t.Error("a merged part was taken")
	}
}

func TestSkipStepTeamReviewAndCI(t *testing.T) {
	t.Parallel()

	r, _, ff, id, _ := shipAsk(t, true, false)
	shipped(t, r, id)

	if step := openStep(t, r, id); step != tracker.StepCI {
		t.Fatalf("open step %q, want ci", step)
	}

	skipOK(t, r, id, tracker.StepCI)
	wantSkipped(t, r, id, tracker.StepCI)

	if !slices.Contains(ff.calls, "ready bob") {
		t.Errorf("forge calls %v, want the MR taken out of draft", ff.calls)
	}

	if step := openStep(t, r, id); step != tracker.StepTeamReview {
		t.Fatalf("open step %q, want team review after the ci skip", step)
	}

	if !r.MREvent(r.HostCtx(t), testMR, EventCIPassed, "") || openStep(t, r, id) != tracker.StepTeamReview {
		t.Error("a late CI pass moved the part")
	}

	skipOK(t, r, id, tracker.StepTeamReview)
	wantSkipped(t, r, id, tracker.StepTeamReview)

	if step := openStep(t, r, id); step != tracker.StepMerged {
		t.Errorf("open step %q, want merged after the team review skip", step)
	}

	if !r.MREvent(r.HostCtx(t), testMR, EventApproved, "") || openStep(t, r, id) != tracker.StepMerged {
		t.Error("an approval after the skip moved the part")
	}
}

func TestSkipStepEndedRun(t *testing.T) {
	t.Parallel()

	r, id := failedRollout(t)

	skipOK(t, r, id, tracker.StepRollout)
	wantSkipped(t, r, id, tracker.StepRollout)

	if st := stateOf(t, r, id); st != tracker.StateDone {
		t.Errorf("part %s after skipping a failed rollout, want done", st)
	}
}

func TestSkipStepOpenAgent(t *testing.T) {
	t.Parallel()

	r, f := newRig(t)
	partRepos(t, r)

	i := takePart(t, r)
	i.Shape.Review = tracker.ReviewSonnet
	noErr(t, r.T.SetShape(t.Context(), i.ID, &i.Shape))

	st := openStepOf(t, r, i.ID, tracker.StepReview, tracker.RoleReviewer)

	skipOK(t, r, i.ID, tracker.StepReview)
	wantSkipped(t, r, i.ID, tracker.StepReview)

	if !slices.Contains(f.Stops, engine.SessionName(&st)) {
		t.Errorf("stopped sessions %v, want %s", f.Stops, engine.SessionName(&st))
	}

	got, err := r.T.Get(t.Context(), i.ID)
	noErr(t, err)

	if got.Shape.Review != tracker.ReviewNone {
		t.Errorf("review %q after the skip, want none", got.Shape.Review)
	}
}

func TestSkipStepStopFails(t *testing.T) {
	t.Parallel()

	r, f := newRig(t)
	partRepos(t, r)

	i := takePart(t, r)
	i.Shape.Review = tracker.ReviewSonnet
	noErr(t, r.T.SetShape(t.Context(), i.ID, &i.Shape))
	openStepOf(t, r, i.ID, tracker.StepReview, tracker.RoleReviewer)

	f.StopErr = errors.New("did not exit")

	wantRefused(t, r, i.ID, tracker.StepReview, f.StopErr)

	got, err := r.T.Get(t.Context(), i.ID)
	noErr(t, err)

	if len(got.Extra.Skips) != 0 || got.Shape.Review != tracker.ReviewSonnet {
		t.Errorf("a failed stop recorded %v with review %q", got.Extra.Skips, got.Shape.Review)
	}

	f.StopErr = nil

	skipOK(t, r, i.ID, tracker.StepReview)
}

func TestSkipStepClosesAsk(t *testing.T) {
	t.Parallel()

	r, f := newRig(t)
	partRepos(t, r)

	ctx := t.Context()
	i := takePart(t, r)
	i.Shape.Review = tracker.ReviewSonnet
	i.Shape.Make = false
	noErr(t, r.T.SetShape(ctx, i.ID, &i.Shape))

	in, err := r.Input(r.HostCtx(t), &i)
	noErr(t, err)

	endPartStep(t, r, i.ID, tracker.StepCode, tracker.RoleCoder, tracker.ResDone, "", &tracker.Output{Subject: "Add api"})
	endPartStep(t, r, i.ID, tracker.StepChecks, tracker.RolePatrol, tracker.ResPassed, in.Tree, &tracker.Output{})
	review := endPartStep(t, r, i.ID, tracker.StepReview, tracker.RoleReviewer, tracker.ResFindings, in.Tree, &blocked)

	opts := []tracker.Option{{Key: "ship", Label: "Ship it", Action: tracker.ActLand}, {Key: "rework", Label: "Recode", Action: tracker.ActReply}}
	_, err = r.T.AskUser(ctx, &tracker.Ask{Item: i.ID, Step: review.ID, Question: "Blocked?", Options: opts})
	noErr(t, err)

	if got := stateOf(t, r, i.ID); got != tracker.StateAsking {
		t.Fatalf("part %s with an open ask, want asking", got)
	}

	skipOK(t, r, i.ID, tracker.StepReview)
	wantSkipped(t, r, i.ID, tracker.StepReview)

	asks, err := r.T.Asks(ctx, i.ID)
	noErr(t, err)

	if len(asks) != 1 || asks[0].Answered == 0 {
		t.Errorf("asks %+v, want the review's ask closed", asks)
	}

	if skipped := lastStep(t, r, i.ID, tracker.StepReview); skipped.ID == review.ID {
		t.Errorf("review rows end at %+v, want a new skipped row after the blocked one", skipped)
	}

	f.Answers[tracker.RoleEditor] = ans(tracker.ResDone, &tracker.Output{Subject: "Add api", Description: "- adds api"})

	r.Ticks(t, 1)

	steps, err := r.T.Steps(ctx, i.ID, 0)
	noErr(t, err)

	after := steps[slices.IndexFunc(steps, func(s tracker.Step) bool { return s.Step == tracker.StepReview && s.Result == tracker.ResSkipped })+1:]
	if len(after) == 0 || after[0].Step != tracker.StepDraft || slices.ContainsFunc(after, func(s tracker.Step) bool { return s.Step == tracker.StepCode }) {
		t.Errorf("steps after the skip %+v, want draft and no code", after)
	}
}

// endPartStep records a finished step of the part.
func endPartStep(t *testing.T, r *rig, id int64, step, role, result, tree string, out *tracker.Output) tracker.Step {
	t.Helper()

	st, err := r.T.StartStep(t.Context(), id, step, role, tracker.Tier{})
	noErr(t, err)

	_, err = r.T.EndStep(t.Context(), st.ID, &tracker.End{Result: result, Output: *out, Tree: tree})
	noErr(t, err)

	return st
}

func TestSkipStepLateEvents(t *testing.T) {
	t.Parallel()

	r, f, ff, id, _ := shipAsk(t, true, false)
	shipped(t, r, id)

	ff.readyErrs = 1

	skipOK(t, r, id, tracker.StepCI)

	readies := func() int {
		return len(slices.DeleteFunc(slices.Clone(ff.calls), func(c string) bool { return !strings.HasPrefix(c, "ready ") }))
	}

	if readies() == 0 {
		t.Fatalf("forge calls %v, want a ready attempt on the ci skip", ff.calls)
	}

	before := readies()

	if !r.MREvent(r.HostCtx(t), testMR, EventCIPassed, "") {
		t.Fatal("the late CI pass was not taken")
	}

	if readies() <= before {
		t.Errorf("forge calls %v, want a late pass to take the MR out of draft", ff.calls)
	}

	kept, err := r.T.KeptEvents(t.Context())
	noErr(t, err)

	if !slices.ContainsFunc(kept, func(e tracker.Early) bool { return e.Item == id && e.Step == tracker.StepCI }) {
		t.Errorf("kept events %+v, want the late CI event kept for the next ship", kept)
	}

	if step := openStep(t, r, id); step != tracker.StepTeamReview {
		t.Fatalf("open step %q, want team review unmoved", step)
	}

	ctx := t.Context()
	r.MREvent(r.HostCtx(t), testMR, EventThreads, "- discussion d1 by carl: why X?")
	r.Ticks(t, 1)
	noErr(t, r.T.PutDoc(ctx, id, tracker.RoleForeman, &tracker.Threads{Threads: []tracker.Thread{
		{ID: "d1", Question: true, Note: "which name?"}}}))

	f.Answers[tracker.RoleEditor] = ans(tracker.ResDone, &tracker.Output{Report: "replies",
		Replies: []tracker.Reply{{Thread: "d1", Body: "Call it Bar?"}}})

	r.Ticks(t, 3)
	tap(t, r, id, tracker.ActPost, "Call it Foo")

	if step := openStep(t, r, id); step != tracker.StepTeamReview {
		t.Errorf("open step %q after the post, want the team review waited for again", step)
	}
}

func TestSkipStepAhead(t *testing.T) {
	t.Parallel()

	r, id := shipAskPart(t, true, true)

	before := len(allSteps(t, r, id))
	state := stateOf(t, r, id)

	skipOK(t, r, id, tracker.StepTeamReview)
	skipOK(t, r, id, tracker.StepRollout)

	got, err := r.T.Get(t.Context(), id)
	noErr(t, err)

	if got.Shape.TeamReview || got.Shape.Rollout || len(allSteps(t, r, id)) != before || got.State != state {
		t.Errorf("shape %+v, steps %d, state %s; want both flags off, no new row and state %s", got.Shape,
			len(allSteps(t, r, id)), got.State, state)
	}
}

func TestSkipStepAheadOnAnUnshapedPart(t *testing.T) {
	t.Parallel()

	r := newPart(t)
	partRepos(t, r)

	i := filePart(t, r, "api", tracker.SizeM)
	noErr(t, r.T.SetShape(t.Context(), i.ID, &tracker.Shape{}))

	skipOK(t, r, i.ID, tracker.StepRollout)

	got, err := r.T.Get(t.Context(), i.ID)
	noErr(t, err)

	if got.Shape.Rollout || !got.Shape.Plan {
		t.Errorf("shape %+v, want the derived shape without its rollout", got.Shape)
	}
}

func TestSkipStepRefusals(t *testing.T) {
	t.Parallel()

	r, id := shipAskPart(t, true, true)

	for _, step := range []string{tracker.StepPlan, tracker.StepCode, tracker.StepChecks, tracker.StepDraft, tracker.StepShip,
		tracker.StepMerged, tracker.StepDesign, tracker.StepMockup} {
		wantRefused(t, r, id, step, tracker.ErrState)
	}

	wantRefused(t, r, id, tracker.StepReview, tracker.ErrState)
	wantRefused(t, r, id, tracker.StepMake, tracker.ErrState)
	wantRefused(t, r, id, tracker.StepCI, tracker.ErrState)

	if err := r.SkipStep(t.Context(), id, tracker.StepRollout, "  "); !errors.Is(err, tracker.ErrState) {
		t.Errorf("a blank reason: %v", err)
	}

	skipOK(t, r, id, tracker.StepRollout)
	wantRefused(t, r, id, tracker.StepRollout, tracker.ErrState)

	issue, err := r.T.File(t.Context(), &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "typo in docs"})
	noErr(t, err)
	wantRefused(t, r, issue, tracker.StepReview, tracker.ErrState)
}

func TestSkipStepRefusesAMakeFlightAndASettledPart(t *testing.T) {
	t.Parallel()

	r := newPart(t)
	partRepos(t, r)

	ctx := t.Context()
	i := takePart(t, r)
	i.Shape.Make = true
	noErr(t, r.T.SetShape(ctx, i.ID, &i.Shape))

	st := openStepOf(t, r, i.ID, tracker.StepMake, tracker.RolePatrol)
	wantRefused(t, r, i.ID, tracker.StepMake, flow.ErrFlight)

	_, err := r.T.EndStep(ctx, st.ID, &tracker.End{Result: tracker.ResFailed})
	noErr(t, err)
	skipOK(t, r, i.ID, tracker.StepMake)

	noErr(t, r.E.CloseItem(ctx, &i, tracker.StateWontfix, ""))
	wantRefused(t, r, i.ID, tracker.StepRollout, tracker.ErrState)
}

// failedRollout merges a part and fails its rollout, which leaves the part open with no step running.
func failedRollout(t *testing.T) (r *rig, id int64) {
	t.Helper()

	r, f, ff, id, _ := shipAsk(t, false, true)
	shipped(t, r, id)

	ctx := t.Context()
	r.MREvent(r.HostCtx(t), testMR, EventCIPassed, "")
	r.MREvent(r.HostCtx(t), testMR, EventMerged, "merged")

	if !r.RolloutEvent(ctx, testMR, false, "prod checks error") {
		t.Fatal("the failed rollout was not taken")
	}

	steps, err := r.T.Steps(ctx, id, 0)
	noErr(t, err)

	if last := flow.LastEnded(steps, ""); last == nil || last.Step != tracker.StepRollout || last.Result != tracker.ResFailed ||
		OpenAwait(steps) != nil || stateOf(t, r, id) == tracker.StateDone {
		t.Fatalf("steps %+v, state %s; want a failed rollout last, no step open and the part not done: %v %v", steps,
			stateOf(t, r, id), f.Ran, ff.calls)
	}

	return r, id
}

func TestRolloutPassAfterFailureClosesPart(t *testing.T) {
	t.Parallel()

	r, id := failedRollout(t)
	ctx := t.Context()

	if !r.RolloutEvent(ctx, testMR, true, "prod checks ok") {
		t.Fatal("the passed recheck was not taken")
	}

	if st := stateOf(t, r, id); st != tracker.StateDone {
		t.Errorf("part %s after the recheck passed, want done", st)
	}

	if kept, err := r.T.KeptEvents(ctx); err != nil || len(kept) != 0 {
		t.Errorf("kept %+v %v after the recheck, want none", kept, err)
	}
}

func TestRolloutAbandonedClosesFailedRollout(t *testing.T) {
	t.Parallel()

	r, id := failedRollout(t)
	ctx := t.Context()

	noErr(t, r.T.KeepEarly(ctx, id, tracker.StepRollout, &tracker.End{Result: tracker.ResPassed}))

	if kept, err := r.T.KeptEvents(ctx); err != nil || len(kept) != 1 {
		t.Fatalf("kept %+v %v before the settle, want the early pass", kept, err)
	}

	noErr(t, r.RolloutAbandoned(ctx, testMR, "the rollout was cancelled"))

	if st := stateOf(t, r, id); st != tracker.StateDone {
		t.Errorf("part %s after its failed rollout was dropped, want done", st)
	}

	if kept, err := r.T.KeptEvents(ctx); err != nil || len(kept) != 0 {
		t.Errorf("kept %+v %v after the settle, want none", kept, err)
	}
}

func TestAcceptRolloutClosesFailedRollout(t *testing.T) {
	t.Parallel()

	r, id := failedRollout(t)
	ctx := t.Context()

	noErr(t, r.T.KeepEarly(ctx, id, tracker.StepRollout, &tracker.End{Result: tracker.ResPassed}))
	noErr(t, r.AcceptRollout(ctx, id))

	if st := stateOf(t, r, id); st != tracker.StateDone {
		t.Errorf("part %s after its failed rollout was accepted, want done", st)
	}

	if kept, err := r.T.KeptEvents(ctx); err != nil || len(kept) != 0 {
		t.Errorf("kept %+v %v after the accept, want none", kept, err)
	}
}

// wantAcceptRefused wants AcceptRollout to fail with ErrState and leave the item in state want.
func wantAcceptRefused(t *testing.T, r *rig, id int64, what string, want tracker.State) {
	t.Helper()

	if err := r.AcceptRollout(t.Context(), id); !errors.Is(err, tracker.ErrState) {
		t.Errorf("%s: %v, want ErrState", what, err)
	}

	if st := stateOf(t, r, id); st != want {
		t.Errorf("%s: state %s after the refusal, want %s", what, st, want)
	}
}

func TestAcceptRolloutRefusesOthers(t *testing.T) {
	t.Parallel()

	t.Run("open and passed rollout", func(t *testing.T) {
		t.Parallel()

		ctx := t.Context()

		r, _, ff, id, _ := shipAsk(t, false, true)
		shipped(t, r, id)
		r.MREvent(r.HostCtx(t), testMR, EventCIPassed, "")
		r.MREvent(r.HostCtx(t), testMR, EventMerged, "merged")

		if len(ff.calls) == 0 {
			t.Fatal("the forge was never called")
		}

		wantAcceptRefused(t, r, id, "open rollout step", tracker.StateWorking)

		r.RolloutEvent(ctx, testMR, true, "prod checks ok")
		wantAcceptRefused(t, r, id, "passed rollout", tracker.StateDone)
	})

	t.Run("no rollout step", func(t *testing.T) {
		t.Parallel()

		held, hid, _, _ := heldMerge(t)
		wantAcceptRefused(t, held, hid, "no rollout step", tracker.StateWorking)
	})

	t.Run("failed ci last", func(t *testing.T) {
		t.Parallel()

		ctx := t.Context()

		ci, f, _, cid, _ := shipAsk(t, false, true)
		shipped(t, ci, cid)

		if !ci.MREvent(ci.HostCtx(t), testMR, EventCIFailed, "_work/tasks/T-1/ci-9.log") {
			t.Fatal("the part's CI failure was not taken")
		}

		steps, err := ci.T.Steps(ctx, cid, 0)
		noErr(t, err)

		if last := flow.LastEnded(steps, ""); last == nil || last.Step != tracker.StepCI || last.Result != tracker.ResFailed ||
			OpenAwait(steps) != nil {
			t.Fatalf("steps %+v, want a failed ci last and no step open: %v", steps, f.Ran)
		}

		wantAcceptRefused(t, ci, cid, "failed ci last", stateOf(t, ci, cid))
	})

	t.Run("settled part and non-part", func(t *testing.T) {
		t.Parallel()

		ctx := t.Context()

		failed, fid := failedRollout(t)
		noErr(t, failed.AcceptRollout(ctx, fid))

		before, err := failed.T.Comments(ctx, fid)
		noErr(t, err)
		noErr(t, failed.AcceptRollout(ctx, fid))

		if after, cerr := failed.T.Comments(ctx, fid); cerr != nil || len(after) != len(before) {
			t.Errorf("repeat accept: %d comments (%v), want %d", len(after), cerr, len(before))
		}

		other, oid := failedRollout(t)
		noErr(t, other.T.SetState(ctx, oid, tracker.RolePatrol, tracker.StateDone, tracker.Waiting{}))
		wantAcceptRefused(t, other, oid, "done without accept", tracker.StateDone)

		issue, err := failed.T.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "x"})
		noErr(t, err)

		if err = failed.AcceptRollout(ctx, issue); !errors.Is(err, tracker.ErrState) {
			t.Errorf("non-part: %v, want ErrState", err)
		}
	})
}

func TestRolloutAbandonedLeavesOtherParts(t *testing.T) {
	t.Parallel()

	t.Run("running and passed rollout", func(t *testing.T) {
		t.Parallel()

		ctx := t.Context()

		r, _, ff, id, _ := shipAsk(t, false, true)
		shipped(t, r, id)
		r.MREvent(r.HostCtx(t), testMR, EventCIPassed, "")
		r.MREvent(r.HostCtx(t), testMR, EventMerged, "merged")

		noErr(t, r.RolloutAbandoned(ctx, testMR, "dropped"))

		if st, step := stateOf(t, r, id), openStep(t, r, id); st == tracker.StateDone || step != tracker.StepRollout {
			t.Errorf("part %s, open step %q with its rollout running, want it untouched: %v", st, step, ff.calls)
		}

		r.RolloutEvent(ctx, testMR, true, "prod checks ok")
		noErr(t, r.RolloutAbandoned(ctx, testMR, "dropped"))

		if st := stateOf(t, r, id); st != tracker.StateDone {
			t.Errorf("part %s after a passed rollout, want done", st)
		}
	})

	t.Run("no rollout step", func(t *testing.T) {
		t.Parallel()

		ctx := t.Context()

		held, hid, _, _ := heldMerge(t)

		noErr(t, held.RolloutAbandoned(ctx, testMR, "dropped"))

		if st := stateOf(t, held, hid); st != tracker.StateWorking {
			t.Errorf("part %s with no rollout step, want working", st)
		}

		noErr(t, held.RolloutAbandoned(ctx, "https://gitlab.example/grp/svc/-/merge_requests/99", "dropped"))
	})
}

// heldMerge merges a part while patrol has not read the envs and checks it is held; setting known says prod runs it.
func heldMerge(t *testing.T) (r *rig, id int64, tells *[]string, known *bool) {
	t.Helper()

	r, _, _, id, tells = shipAsk(t, false, false)
	shipped(t, r, id)

	known = new(bool)
	r.st.deploys = func(context.Context, string) (bool, bool) { return *known, *known }

	r.MREvent(r.HostCtx(t), testMR, EventCIPassed, "")
	r.MREvent(r.HostCtx(t), testMR, EventMerged, "merged")
	r.Ticks(t, 2)

	if step, st := openStep(t, r, id), stateOf(t, r, id); step != "" || st != tracker.StateWorking {
		t.Fatalf("open step %q, state %s before the envs are known; want the part held", step, st)
	}

	return r, id, tells, known
}

func TestRolloutSkippedPastTheEnvWait(t *testing.T) {
	t.Parallel()

	r, id, tells, _ := heldMerge(t)
	r.with(func(d *Deps) { d.EnvWait = time.Nanosecond })

	r.Ticks(t, 1)

	if st := stateOf(t, r, id); st != tracker.StateDone ||
		!slices.ContainsFunc(*tells, func(s string) bool {
			return strings.Contains(s, "could not read") && strings.HasSuffix(s, flow.NoticeNoRollout)
		}) {
		t.Errorf("part %s, tells %v past the wait; want done and the skip named", st, *tells)
	}
}

// mergedWithoutWorktree merges a shipped part whose worktree is gone and checks its Input reads without the tree.
func mergedWithoutWorktree(t *testing.T, deploys bool) (r *rig, id int64) {
	t.Helper()

	r, f, ff, id, _ := shipAsk(t, false, deploys)
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("sessions %v, forge %v", f.Ran, ff.calls)
		}
	})

	shipped(t, r, id)

	ctx := t.Context()
	r.MREvent(r.HostCtx(t), testMR, EventCIPassed, "")
	noErr(t, os.RemoveAll(gitWorktrees{repos: r.Paths.Repos}.Worktree(partRepo, "T-1-api")))
	r.MREvent(r.HostCtx(t), testMR, EventMerged, "merged")
	r.Ticks(t, 2)

	i, err := r.T.Get(ctx, id)
	noErr(t, err)

	if _, err := r.Input(r.HostCtx(t), &i); err != nil {
		t.Fatalf("input of a merged part without its worktree: %v", err)
	}

	return r, id
}

func TestRolloutAfterMergeWithWorktreeRemoved(t *testing.T) {
	t.Parallel()

	r, id := mergedWithoutWorktree(t, true)

	if step := openStep(t, r, id); step != tracker.StepRollout {
		t.Errorf("open step %q after the merge, want rollout", step)
	}
}

func TestMergedWorktreeRemovedNoRolloutEndsDone(t *testing.T) {
	t.Parallel()

	r, id := mergedWithoutWorktree(t, false)

	if st := stateOf(t, r, id); st != tracker.StateDone {
		t.Errorf("part %s after the merge with no rollout, want done", st)
	}
}

func TestRolloutHeldAcrossRestart(t *testing.T) {
	t.Parallel()

	r, id, tells, known := heldMerge(t)
	r.with(func(d *Deps) { d.EnvWait = time.Nanosecond })
	r.E.Started = time.Now().Add(time.Minute)

	r.Ticks(t, 1)

	if step, st := openStep(t, r, id), stateOf(t, r, id); step != "" || st != tracker.StateWorking ||
		slices.ContainsFunc(*tells, func(s string) bool { return strings.Contains(s, "could not read") }) {
		t.Fatalf("open step %q, state %s, tells %v after the restart; want the part held", step, st, *tells)
	}

	*known = true

	r.Ticks(t, 1)

	if step := openStep(t, r, id); step != tracker.StepRollout {
		t.Errorf("open step %q once the envs say prod, want rollout", step)
	}
}

// answerShip answers the part's Ship ask without a tick.
func answerShip(t *testing.T, r *rig, id int64) {
	t.Helper()

	a := openAsk(t, r, id, tracker.ActShip)
	key := a.Options[slices.IndexFunc(a.Options, func(o tracker.Option) bool { return o.Action == tracker.ActShip })].Key

	_, err := r.T.Answer(t.Context(), a.ID, key, "")
	noErr(t, err)
}

func shipSteps(t *testing.T, r *rig, id int64) []tracker.Step {
	t.Helper()

	steps, err := r.T.Steps(t.Context(), id, 0)
	noErr(t, err)

	return slices.DeleteFunc(steps, func(s tracker.Step) bool { return s.Step != tracker.StepShip })
}

// landedShip taps Ship on a part whose forge says the branch head already sits on the default branch.
func landedShip(t *testing.T, deploys bool) (r *rig, id int64, ff *fakeForge, tells *[]string) {
	t.Helper()

	r, _, ff, id, tells = shipAsk(t, false, deploys)
	ff.landed = "abc123"

	if deploys {
		noErr(t, r.T.SetMR(t.Context(), id, "patrol", testMR))
	}

	tap(t, r, id, tracker.ActShip, "")
	r.E.Flights().Wait()
	r.Ticks(t, 2)

	return r, id, ff, tells
}

// wantLandedMerge checks the landed ship left the sha stored, the ship step pushed and one merged step merged.
func wantLandedMerge(t *testing.T, r *rig, id int64, ff *fakeForge, tells *[]string) {
	t.Helper()

	if ff.calls[len(ff.calls)-1] != "squash Add the api file" || slices.Contains(ff.calls, "push") {
		t.Errorf("forge calls %v, want a squash and no push", ff.calls)
	}

	i, err := r.T.Get(t.Context(), id)
	noErr(t, err)

	if i.SHA != ff.landed {
		t.Errorf("stored sha %q, want %q", i.SHA, ff.landed)
	}

	if s := lastStep(t, r, id, tracker.StepShip); s.Result != tracker.ResPushed || !strings.Contains(s.Output.Report, ff.landed) {
		t.Errorf("ship %+v, want pushed and naming %s", s, ff.landed)
	}

	if n := flow.Count(allSteps(t, r, id), tracker.StepMerged, tracker.ResMerged); n != 1 {
		t.Errorf("%d merged steps with result merged, want 1", n)
	}

	if slices.ContainsFunc(*tells, func(s string) bool { return strings.Contains(s, "ship") || strings.Contains(s, "squash") }) {
		t.Errorf("leader told %v of a failed ship", *tells)
	}
}

func TestShipLandedSettlesMerged(t *testing.T) {
	t.Parallel()

	r, id, ff, tells := landedShip(t, false)

	wantLandedMerge(t, r, id, ff, tells)

	if st := stateOf(t, r, id); st != tracker.StateDone {
		t.Errorf("part %s after a landed ship with no rollout, want done", st)
	}
}

func TestShipPushedOpensCI(t *testing.T) {
	t.Parallel()

	r, _, ff, id, tells := shipAsk(t, false, false)
	ff.pushed = "abc123"

	tap(t, r, id, tracker.ActShip, "")
	r.E.Flights().Wait()
	r.Ticks(t, 2)

	if slices.Contains(ff.calls, "push") {
		t.Errorf("forge calls %v, want no push", ff.calls)
	}

	if s := lastStep(t, r, id, tracker.StepShip); s.Result != tracker.ResPushed || !strings.Contains(s.Output.Report, "abc123") {
		t.Errorf("ship %+v, want pushed and naming abc123", s)
	}

	if step := openStep(t, r, id); step != tracker.StepCI {
		t.Errorf("open step %q after an already pushed ship, want ci", step)
	}

	if slices.ContainsFunc(*tells, func(s string) bool { return strings.Contains(s, "ship") || strings.Contains(s, "squash") }) {
		t.Errorf("leader told %v of a failed ship", *tells)
	}
}

func TestShipLandedRollsOut(t *testing.T) {
	t.Parallel()

	r, id, ff, tells := landedShip(t, true)

	wantLandedMerge(t, r, id, ff, tells)

	if step := openStep(t, r, id); step != tracker.StepRollout {
		t.Errorf("open step %q after a landed ship, want rollout", step)
	}
}

func TestPostLandedFails(t *testing.T) {
	t.Parallel()

	r, _, ff, id, _ := shipAsk(t, true, false)
	shipped(t, r, id)

	ff.landed = "abc123"
	ctx := t.Context()

	i, err := r.T.Get(ctx, id)
	noErr(t, err)

	in, err := r.Input(r.HostCtx(t), &i)
	noErr(t, err)

	in.Threads = &tracker.Threads{Threads: []tracker.Thread{{ID: "d1", Fix: true, Note: "fix it"}}}

	if end := r.f.Post(ctx, in, 0); end.Result != tracker.ResFailed || !strings.Contains(end.Output.Report, "abc123") {
		t.Errorf("post %+v, want failed naming the landed sha", end)
	}
}

func TestShipRunsOutsideTheTick(t *testing.T) {
	t.Parallel()

	r, _, ff, id, _ := shipAsk(t, false, false)
	ctx := t.Context()

	ff.hold, ff.entered = make(chan struct{}), make(chan struct{}, 1)

	answerShip(t, r, id)

	ticked := make(chan struct{})

	go func() {
		r.Tick(r.HostCtx(t))
		close(ticked)
	}()

	select {
	case <-ff.entered:
	case <-time.After(time.Minute):
		t.Fatal("the tick shipped nothing")
	}

	<-ticked

	r.Tick(r.HostCtx(t))

	r.mu().Lock()
	i, err := r.T.Get(ctx, id)
	noErr(t, err)
	in, err := r.Input(r.HostCtx(t), &i)
	noErr(t, err)

	again := r.f.Ship(ctx, in)
	r.mu().Unlock()

	if !errors.Is(again, engine.ErrInFlight) {
		t.Errorf("a second ship while one is in flight: %v, want refused", again)
	}

	if s := shipSteps(t, r, id); len(s) != 1 || s[0].Ended != 0 {
		t.Fatalf("ship steps %+v, want one open while the push waits", s)
	}

	close(ff.hold)
	r.E.Flights().Wait()

	if s := lastStep(t, r, id, tracker.StepShip); s.Result != tracker.ResPushed || openStep(t, r, id) != tracker.StepCI {
		t.Fatalf("ship %+v, open %q; want pushed and CI waited for", s, openStep(t, r, id))
	}
}

func TestEarlyEventSurvivesARestart(t *testing.T) {
	t.Parallel()

	r, id := shipAskPart(t, true, false)
	shipped(t, r, id)

	r.MREvent(r.HostCtx(t), testMR, EventThreads, "- discussion d1 by carl: why X?")
	r.MREvent(r.HostCtx(t), testMR, EventApproved, "ann approved")

	again := r.restart()
	again.E.Recover(again.HostCtx(t))

	if !again.MREvent(again.HostCtx(t), testMR, EventCIPassed, "") {
		t.Fatal("the CI pass was not taken")
	}

	if s := lastStep(t, again, id, tracker.StepTeamReview); s.Result != tracker.ResThreads {
		t.Fatalf("team review %+v, want ended by the threads kept before the restart", s)
	}
}

func TestPushDropsEarlyEvents(t *testing.T) {
	t.Parallel()

	r, _, ff, id, _ := shipAsk(t, false, false)
	ctx := t.Context()

	noErr(t, r.T.SetMR(ctx, id, "patrol", testMR))

	if !r.MREvent(r.HostCtx(t), testMR, EventCIFailed, "_work/tasks/T-1/ci-old.log") {
		t.Fatal("the early CI failure was not taken")
	}

	tap(t, r, id, tracker.ActShip, "")

	if step := openStep(t, r, id); step != tracker.StepCI || !slices.Contains(ff.calls, "push") {
		t.Fatalf("open step %q, forge %v; want pushed and CI waited for, not ended by the failure before the push", step, ff.calls)
	}

	if kept, err := r.T.KeptEvents(ctx); err != nil || len(kept) != 0 {
		t.Fatalf("kept %+v %v after the push, want none", kept, err)
	}
}

func TestPostRetryKeepsEarlyEvents(t *testing.T) {
	t.Parallel()

	later := ThreadLine("d2", "carl", "", 0, "why d2?")

	for _, tc := range []struct {
		name         string
		fix          bool
		event, text  string
		review, want string
	}{
		{"fix-threads", true, EventThreads, later, tracker.ResThreads, later},
		{"unpushed-threads", false, EventThreads, later, tracker.ResThreads, later},
		{"fix-approval", true, EventApproved, "ann approved", tracker.ResApproved, "ann approved"},
		{"unpushed-approval", false, EventApproved, "ann approved", tracker.ResApproved, "ann approved"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			r, _, ff, id, _ := shipAsk(t, true, false)
			shipped(t, r, id)

			ctx := t.Context()
			r.MREvent(r.HostCtx(t), testMR, EventCIPassed, "")
			r.MREvent(r.HostCtx(t), testMR, EventThreads, ThreadLine("d1", "carl", "", 0, "why d1?"))

			start := func(step string) tracker.Step {
				t.Helper()

				st, err := r.T.StartStep(ctx, id, step, tracker.RolePatrol, tracker.Tier{})
				noErr(t, err)

				return st
			}
			end := func(st tracker.Step, e *tracker.End) {
				t.Helper()

				_, err := r.T.EndStep(ctx, st.ID, e)
				noErr(t, err)
			}

			if !tc.fix {
				end(start(tracker.StepCode), &tracker.End{Result: tracker.ResDone})
			}

			end(start(tracker.StepDraft), &tracker.End{Result: tracker.ResDone,
				Output: tracker.Output{Replies: []tracker.Reply{{Thread: "d1", Body: "X."}}}})

			post := func() tracker.End {
				t.Helper()

				i, err := r.T.Get(ctx, id)
				noErr(t, err)
				in, err := r.Input(r.HostCtx(t), &i)
				noErr(t, err)

				in.Threads = &tracker.Threads{Threads: []tracker.Thread{{ID: "d1", Fix: tc.fix, Note: "answer it"}}}

				st := start(tracker.StepPost)
				e := r.f.Post(ctx, in, st.ID)
				end(st, &e)

				return e
			}

			ff.replyErrs = 1
			before := len(ff.calls)

			if e := post(); e.Result == tracker.ResPosted || !slices.Contains(ff.calls[before:], "push") {
				t.Fatalf("post %+v, forge %v; want pushed and failed on the reply", e, ff.calls[before:])
			}

			r.MREvent(r.HostCtx(t), testMR, tc.event, tc.text)
			r.MREvent(r.HostCtx(t), testMR, EventCIPassed, "")

			ff.pushed = "abc123"

			if e := post(); e.Result != tracker.ResPosted {
				t.Fatalf("retry %+v, want posted", e)
			}

			i, err := r.T.Get(ctx, id)
			noErr(t, err)
			noErr(t, r.f.Await(ctx, &i, tracker.StepTeamReview))

			if s := lastStep(t, r, id, tracker.StepTeamReview); s.Result != tc.review || s.Output.Report != tc.want {
				t.Errorf("team review %+v, want %s %q", s, tc.review, tc.want)
			}

			noErr(t, r.f.Await(ctx, &i, tracker.StepCI))

			ci := slices.DeleteFunc(allSteps(t, r, id), func(s tracker.Step) bool { return s.Step != tracker.StepCI })
			if s := ci[len(ci)-1]; s.Result != tracker.ResPassed {
				t.Errorf("ci %+v, want ended by the pass kept before the retry", s)
			}
		})
	}
}

func TestLandedPushErrorDropsOldVerdicts(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name, event string
		want        []string
	}{
		{"approval", EventApproved, nil},
		{"threads", EventThreads, []string{tracker.StepTeamReview + " " + tracker.ResThreads}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			r, _, ff, id, _ := shipAsk(t, false, false)
			ctx := t.Context()

			noErr(t, r.T.SetMR(ctx, id, "patrol", testMR))
			r.MREvent(r.HostCtx(t), testMR, EventCIFailed, "_work/tasks/T-1/ci-old.log")
			r.MREvent(r.HostCtx(t), testMR, tc.event, "- discussion d1 by carl: why X?")

			i, err := r.T.Get(ctx, id)
			noErr(t, err)

			ff.pushErrs = 1

			if end, _, _ := r.f.Push(ctx, &i, "Add api"); end.Result != tracker.ResFailed {
				t.Fatalf("push %+v, want failed", end)
			}

			ff.pushed = "abc123"

			if end, _, _ := r.f.Push(ctx, &i, "Add api"); end.Result != tracker.ResPushed {
				t.Fatalf("retry %+v, want pushed", end)
			}

			kept, err := r.T.KeptEvents(ctx)
			noErr(t, err)

			got := make([]string, 0, len(kept))
			for k := range kept {
				got = append(got, kept[k].Step+" "+kept[k].End.Result)
			}

			if !slices.Equal(got, tc.want) {
				t.Errorf("kept %v, want %v", got, tc.want)
			}
		})
	}
}

func TestEventKeptOnACancelledContext(t *testing.T) {
	t.Parallel()

	r, _, ff, id, _ := shipAsk(t, false, false)
	shipped(t, r, id)

	ctx := t.Context()
	i, err := r.T.Get(ctx, id)
	noErr(t, err)

	cut, cancel := context.WithCancel(ctx)
	cancel()

	r.f.SettleEvent(cut, &i, tracker.StepCI, &tracker.End{Result: tracker.ResPassed})

	if kept, kerr := r.T.KeptEvents(ctx); kerr != nil || len(kept) != 1 || openStep(t, r, id) != tracker.StepCI {
		t.Fatalf("kept %+v %v, open %q; want the pass kept and CI still waited for", kept, kerr, openStep(t, r, id))
	}

	r.Ticks(t, 1)

	if s := lastStep(t, r, id, tracker.StepCI); s.Result != tracker.ResPassed || openStep(t, r, id) != tracker.StepMerged ||
		!slices.Contains(ff.calls, "ready bob") {
		t.Fatalf("ci %+v, open %q, forge %v; want the tick to end CI with the kept pass", s, openStep(t, r, id), ff.calls)
	}
}

func TestReadyRetriedOnTheNextCIPass(t *testing.T) {
	t.Parallel()

	r, _, ff, id, tells := shipAsk(t, false, false)

	ff.readyErrs = 1

	shipped(t, r, id)

	r.MREvent(r.HostCtx(t), testMR, EventCIPassed, "")

	if !slices.ContainsFunc(feedProblems(t, r, id), func(p string) bool { return strings.Contains(p, errReady.Error()) }) ||
		!slices.ContainsFunc(*tells, func(s string) bool { return strings.Contains(s, errReady.Error()) }) {
		t.Fatalf("problems %q, tells %q; want the failed ready on both", feedProblems(t, r, id), *tells)
	}

	r.MREvent(r.HostCtx(t), testMR, EventCIPassed, "")
	r.MREvent(r.HostCtx(t), testMR, EventCIPassed, "")
	r.Ticks(t, 2)

	if forgeCalls(ff, "ready bob") != 2 || forgeCalls(ff, "describe ") != 1 {
		t.Fatalf("forge calls %v, want ready retried once after its failure and one describe", ff.calls)
	}
}

// A no_review repo's MR leaves draft with no reviewer; another repo's stays a draft.
func TestReadyNoReviewRepo(t *testing.T) {
	t.Parallel()

	for _, noReview := range []bool{true, false} {
		r, _, ff, id, _ := shipAskWith(t, false, false, &reviewerSetup{})
		r.st.noReview = func(string) bool { return noReview }

		shipped(t, r, id)
		r.MREvent(r.HostCtx(t), testMR, EventCIPassed, "")

		i, err := r.T.Get(t.Context(), id)
		noErr(t, err)

		if got := forgeCalls(ff, "ready "); i.Extra.Ready != noReview || (got == 1) != noReview {
			t.Errorf("no_review %v: ready %v, ready calls %d", noReview, i.Extra.Ready, got)
		}
	}
}

// forgeCalls counts the forge calls that start with prefix.
func forgeCalls(ff *fakeForge, prefix string) int {
	return len(slices.DeleteFunc(slices.Clone(ff.calls), func(c string) bool { return !strings.HasPrefix(c, prefix) }))
}

// addSibling files a second part of T-1 that waits for the first, so it stays open and unmerged.
func addSibling(t *testing.T, r *rig) int64 {
	t.Helper()

	ids, err := r.T.FileParts(t.Context(), "T-1", "planner", []tracker.PartSpec{{Name: "ui", Repo: partRepo, Branch: "T-1-ui",
		Title: "Part ui", Items: []string{"add the ui file"}, DoneWhen: []string{"ui exists"}, Size: tracker.SizeS,
		After: []string{"api"}}})
	noErr(t, err)

	return ids[0]
}

const describedDraft = "describe - adds the api file\n\n"

// The draft description lands once the MR is linked, after a failed CI and with no CI pass.
func TestDescribeAfterFailedCI(t *testing.T) {
	t.Parallel()

	r, _, ff, id, _ := shipAsk(t, false, false)
	shipped(t, r, id)

	r.MREvent(r.HostCtx(t), testMR, EventCIFailed, "")
	r.Ticks(t, 1)

	if got := slices.DeleteFunc(slices.Clone(ff.calls), func(c string) bool { return !strings.HasPrefix(c, "describe ") }); !slices.Equal(
		got, []string{describedDraft + "Closes T-1"}) {
		t.Fatalf("describe calls %q, want the draft ending in Closes T-1", got)
	}
}

// A failed Describe is reported once and retried on later ticks until it lands, then not repeated.
func TestDescribeRetriedAfterError(t *testing.T) {
	t.Parallel()

	r, _, ff, id, tells := shipAsk(t, false, false)
	ff.describeErrs = 2

	shipped(t, r, id)
	r.Ticks(t, 4)

	if forgeCalls(ff, "describe ") != 3 {
		t.Fatalf("forge calls %v, want two failed describes and one that lands", ff.calls)
	}

	problems := slices.DeleteFunc(feedProblems(t, r, id), func(p string) bool { return !strings.Contains(p, errDescribe.Error()) })
	if len(problems) != 1 || toldCount(tells, errDescribe.Error()) != 1 {
		t.Fatalf("problems %q, tells %q; want the failure once on each", problems, *tells)
	}
}

// A forge Describe that hangs holds no tick and is not started twice; after its error the next tick writes again.
func TestDescribeRunsOutsideLock(t *testing.T) {
	t.Parallel()

	r, _, ff, id, tells := shipAsk(t, false, false)
	shipped(t, r, id)

	ff.entered, ff.describeHold, ff.describeErrs = make(chan struct{}, 1), make(chan struct{}), 1
	ctx := r.HostCtx(t)

	r.E.Tick(ctx)
	<-ff.entered

	r.MREvent(ctx, testMR, EventCIPassed, "")
	r.E.Tick(ctx)

	if got := openStep(t, r, id); got != tracker.StepMerged || forgeCalls(ff, "describe ") != 1 {
		t.Fatalf("open step %q, forge %v; want the part to move on beside one describe", got, ff.calls)
	}

	close(ff.describeHold)
	r.E.Flights().Wait()

	ff.describeHold = nil

	r.Ticks(t, 2)

	if forgeCalls(ff, "describe ") != 2 || toldCount(tells, errDescribe.Error()) != 1 {
		t.Fatalf("forge %v, tells %q; want one retry and the failure told once", ff.calls, *tells)
	}
}

// An unchanged text is not written again; a new draft writes one more.
func TestDescribeNotRewritten(t *testing.T) {
	t.Parallel()

	r, _, ff, id, _ := shipAsk(t, false, false)
	shipped(t, r, id)
	r.Ticks(t, 3)

	if forgeCalls(ff, "describe ") != 1 {
		t.Fatalf("forge calls %v, want one describe", ff.calls)
	}

	st, err := r.T.StartStep(t.Context(), id, tracker.StepDraft, tracker.RoleEditor, tracker.Tier{})
	noErr(t, err)

	_, err = r.T.EndStep(t.Context(), st.ID, &tracker.End{Result: tracker.ResDone, Output: tracker.Output{
		Subject: "Add the api file", Description: "- adds more"}})
	noErr(t, err)

	r.Ticks(t, 3)

	if forgeCalls(ff, "describe ") != 2 || !slices.Contains(ff.calls, "describe - adds more\n\nCloses T-1") {
		t.Fatalf("forge calls %v, want one more describe for the new draft", ff.calls)
	}
}

// A threads draft with fixes and a description becomes the MR text once the code is pushed, not before.
func TestPartTextFollowsFixesDraft(t *testing.T) {
	t.Parallel()

	r, id := shipPart(t, false)
	shipped(t, r, id)
	r.Ticks(t, 1)

	ctx := t.Context()

	item := func() *tracker.Item {
		i, err := r.T.Get(ctx, id)
		noErr(t, err)

		return &i
	}

	if got := r.f.PartText(ctx, item()); got != "- adds the api file\n\nCloses T-1" {
		t.Fatalf("text %q, want the first draft", got)
	}

	codeRound(t, r, id, tracker.ResDone)

	st, err := r.T.StartStep(ctx, id, tracker.StepDraft, tracker.RoleEditor, tracker.Tier{})
	noErr(t, err)

	_, err = r.T.EndStep(ctx, st.ID, &tracker.End{Result: tracker.ResDone, Output: tracker.Output{Subject: "Fix the api file",
		Description: "- fixes the api file", Replies: []tracker.Reply{{Thread: "d1", Body: "Fixed."}}}})
	noErr(t, err)

	if got := r.f.PartText(ctx, item()); got != "" {
		t.Fatalf("text %q, want none before the push", got)
	}

	failed, err := r.T.StartStep(ctx, id, tracker.StepShip, tracker.RolePatrol, tracker.Tier{})
	noErr(t, err)

	_, err = r.T.EndStep(ctx, failed.ID, &tracker.End{Result: tracker.ResFailed})
	noErr(t, err)

	if got := r.f.PartText(ctx, item()); got != "" {
		t.Fatalf("text %q, want none after a failed ship", got)
	}

	post, err := r.T.StartStep(ctx, id, tracker.StepPost, tracker.RolePatrol, tracker.Tier{})
	noErr(t, err)

	_, err = r.T.EndStep(ctx, post.ID, &tracker.End{Result: tracker.ResPosted})
	noErr(t, err)

	if got := r.f.PartText(ctx, item()); got != "- fixes the api file\n\nCloses T-1" {
		t.Fatalf("text %q, want the fixes draft's description after the push", got)
	}

	// A description replaced by a newer replies draft before the Post was never confirmed.
	for _, description := range []string{"- replaced", ""} {
		st, err = r.T.StartStep(ctx, id, tracker.StepDraft, tracker.RoleEditor, tracker.Tier{})
		noErr(t, err)

		_, err = r.T.EndStep(ctx, st.ID, &tracker.End{Result: tracker.ResDone, Output: tracker.Output{
			Description: description, Replies: []tracker.Reply{{Thread: "d1", Body: "Done."}}}})
		noErr(t, err)
	}

	post, err = r.T.StartStep(ctx, id, tracker.StepPost, tracker.RolePatrol, tracker.Tier{})
	noErr(t, err)

	_, err = r.T.EndStep(ctx, post.ID, &tracker.End{Result: tracker.ResPosted})
	noErr(t, err)

	if got := r.f.PartText(ctx, item()); got != "- fixes the api file\n\nCloses T-1" {
		t.Fatalf("text %q, want the replaced description left out", got)
	}

	empty, err := r.T.StartStep(ctx, id, tracker.StepDraft, tracker.RoleEditor, tracker.Tier{})
	noErr(t, err)

	_, err = r.T.EndStep(ctx, empty.ID, &tracker.End{Result: tracker.ResDone, Output: tracker.Output{Subject: "Add the api file"}})
	noErr(t, err)

	if got := r.f.PartText(ctx, item()); got != "Closes T-1" {
		t.Fatalf("text %q, want the Closes line alone for an empty description", got)
	}

	steps, err := r.T.Steps(ctx, id, 0)
	noErr(t, err)

	q := ShipQuestion(&flow.Input{Item: *item(), Steps: steps}, &flow.Decision{})
	if strings.Contains(q, "\n- ") || strings.Contains(q, "(no description)") {
		t.Errorf("Ship question %q, want no older description and no stub", q)
	}

	blank := []tracker.Step{{Step: tracker.StepDraft, Result: tracker.ResDone, Output: tracker.Output{Description: " "}}}
	if DescDraft(blank) != nil {
		t.Error("a draft with a blank subject and description wrote no MR texts")
	}
}

// The replies prompt asks for the MR description, without fixes only as a change to the current one.
func TestRepliesPromptAsksDescriptionOnFixes(t *testing.T) {
	t.Parallel()

	th := &tracker.Threads{Threads: []tracker.Thread{{ID: "d1", Fix: true, Note: "n"}}}

	var b strings.Builder

	RepliesPrompt(t.Context(), &b, nil, th, nil, t.TempDir(), &flow.Texts{Team: "English"})
	mustContain(t, "fixes prompt", b.String(), "description, the MR description in English")

	b.Reset()

	steps := []tracker.Step{{ID: 1, Step: tracker.StepDraft, Result: tracker.ResDone,
		Output: tracker.Output{Subject: "Add api", Description: "- held text"}}}

	RepliesPrompt(t.Context(), &b, steps, &tracker.Threads{Threads: []tracker.Thread{{ID: "d1", Note: "n"}}}, nil, t.TempDir(),
		&flow.Texts{Team: "English"})
	mustContain(t, "prompt without fixes", b.String(), "- held text")

	if strings.Contains(b.String(), "Also write subject") {
		t.Errorf("replies prompt without fixes asks for a subject: %q", b.String())
	}

	out := &tracker.Output{Subject: "Fix it", Replies: []tracker.Reply{{Thread: "d1", Body: "Fixed."}}}
	noErr(t, CheckReplies(th, nil, out))
}

// A replies draft without fixes changes the MR description only after the Post, whose question shows the new text.
func TestReplyDescriptionWaitsForPost(t *testing.T) {
	t.Parallel()

	for name, description := range map[string]string{"changed": "- new text", "kept": ""} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			r, f, ff, id, _ := shipAsk(t, true, false)
			shipped(t, r, id)
			r.MREvent(r.HostCtx(t), testMR, EventCIPassed, "")
			r.MREvent(r.HostCtx(t), testMR, EventThreads, "- discussion d1 by carl: X?")
			r.Ticks(t, 1)
			noErr(t, r.T.PutDoc(t.Context(), id, tracker.RoleForeman, &tracker.Threads{Threads: []tracker.Thread{
				{ID: "d1", Note: "explain X"}}}))

			f.Answers[tracker.RoleEditor] = ans(tracker.ResDone, &tracker.Output{Report: "replies", Description: description,
				Replies: []tracker.Reply{{Thread: "d1", Body: "X."}}})

			r.Ticks(t, 3)

			question := openAsk(t, r, id, tracker.ActPost).Question
			want := "The MR description stays as it is."

			if description != "" {
				want = description + "\n\nCloses T-1"
			}

			mustContain(t, "Post question", question, want)

			if n := forgeCalls(ff, "describe "); n != 1 {
				t.Fatalf("forge calls %q before the Post, want the ship's describe alone", ff.calls)
			}

			tap(t, r, id, tracker.ActPost, "")
			r.Ticks(t, 2)

			if description == "" {
				if forgeCalls(ff, "describe ") != 1 {
					t.Errorf("forge calls %q, want no describe after the Post", ff.calls)
				}
			} else if forgeCalls(ff, "describe ") != 2 || !slices.Contains(ff.calls, "describe "+want) {
				t.Errorf("forge calls %q, want one describe of the new text after the Post", ff.calls)
			}
		})
	}
}

// A part with an open sibling refers to the task and never closes it; the last open part closes it.
func TestDescribeRefsWithOpenSibling(t *testing.T) {
	t.Parallel()

	r, _, ff, id, _ := shipAsk(t, false, false)
	addSibling(t, r)
	shipped(t, r, id)
	r.Ticks(t, 1)

	if !slices.Contains(ff.calls, describedDraft+"Refs T-1") || forgeCalls(ff, "describe ") != 1 ||
		slices.ContainsFunc(ff.calls, func(c string) bool { return strings.Contains(c, "Closes") }) {
		t.Fatalf("forge calls %q, want one describe ending in Refs T-1", ff.calls)
	}
}

// The last open sibling closing or merging turns Refs into Closes; a merged part's description is left alone.
func TestDescribeClosesWhenSiblingEnds(t *testing.T) {
	t.Parallel()

	r, _, ff, id, _ := shipAsk(t, false, false)
	sibling := addSibling(t, r)
	shipped(t, r, id)
	r.Ticks(t, 1)

	noErr(t, r.T.SetState(t.Context(), sibling, tracker.RolePatrol, tracker.StateWontfix, tracker.Waiting{}))
	r.Ticks(t, 1)

	if want := []string{describedDraft + "Refs T-1", describedDraft + "Closes T-1"}; forgeCalls(ff, "describe ") != 2 ||
		!slices.Contains(ff.calls, want[0]) || !slices.Contains(ff.calls, want[1]) {
		t.Fatalf("forge calls %q, want Refs, then Closes once the sibling is closed", ff.calls)
	}

	noErr(t, r.T.SetMerged(t.Context(), id, tracker.RolePatrol, "deadbeef"))
	noErr(t, r.T.SetExtra(t.Context(), id, tracker.RolePatrol, func(x *tracker.Extra) { x.Described = "" }))
	r.Ticks(t, 2)

	if forgeCalls(ff, "describe ") != 2 {
		t.Fatalf("forge calls %q, want a merged part left alone", ff.calls)
	}
}

// TestPartRoute runs a part through ship, CI, team review, merge and rollout to done.
func TestPartRoute(t *testing.T) {
	t.Parallel()

	r, _, ff, id, _ := shipAsk(t, true, true)
	shipped(t, r, id)

	ctx := t.Context()
	want := []string{tracker.StepCI, tracker.StepTeamReview, tracker.StepMerged, tracker.StepRollout}
	events := []func(){
		func() { r.MREvent(r.HostCtx(t), testMR, EventCIPassed, "") },
		func() { r.MREvent(r.HostCtx(t), testMR, EventApproved, "bob approved") },
		func() { r.MREvent(r.HostCtx(t), testMR, EventMerged, "merged") },
		func() { r.RolloutEvent(ctx, testMR, true, "prod checks ok") },
	}

	for k, step := range want {
		if got := openStep(t, r, id); got != step {
			t.Fatalf("open step %q, want %s", got, step)
		}

		events[k]()
		r.Ticks(t, 1)
	}

	if st := stateOf(t, r, id); st != tracker.StateDone || !slices.Contains(ff.calls, "ready bob") {
		t.Fatalf("part %s, forge %v; want done after the rollout, its MR made ready", st, ff.calls)
	}
}

func TestAdvanceFailedPassesMergedWorktreeRemoval(t *testing.T) {
	t.Parallel()

	refusal := fmt.Errorf("advance: %w", proc.ErrCommonDir)

	for name, c := range map[string]struct {
		merged, dir, dotGit, flagged bool
	}{
		"merged, .git gone":   {merged: true, dir: true},
		"merged, dir gone":    {merged: true},
		"merged, .git stays":  {merged: true, dir: true, dotGit: true, flagged: true},
		"unmerged, .git gone": {dir: true, flagged: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			r, id := shipPart(t, false)
			ctx := t.Context()

			stale, err := r.T.Get(ctx, id)
			noErr(t, err)

			if c.merged {
				noErr(t, r.T.SetMerged(ctx, id, "patrol", "abc123"))
			}

			wt := gitWorktrees{repos: r.Paths.Repos}.Worktree(stale.Repo, stale.Branch)
			noErr(t, os.RemoveAll(wt))

			if c.dir {
				noErr(t, os.MkdirAll(wt, 0o750))
			}

			if c.dotGit {
				noErr(t, os.WriteFile(filepath.Join(wt, ".git"), []byte("gitdir: elsewhere\n"), 0o600))
			}

			r.E.AdvanceFailed(r.HostCtx(t), &stale, refusal)

			if p := r.E.FlaggedProblem(id); (p != "") != c.flagged {
				t.Errorf("problem %q, want flagged %t", p, c.flagged)
			}
		})
	}
}

// feedProblems is the problems on the item's feed, of any kind.
func feedProblems(t *testing.T, r *rig, id int64) []string {
	t.Helper()

	events, err := r.T.Feed(t.Context(), id, 0, 1000)
	noErr(t, err)

	var out []string

	for k := range events {
		if e := &events[k]; e.Kind == tracker.EventProblem {
			out = append(out, e.Text)
		}
	}

	return out
}

// shipPart is shipAsk's runner and part.
func shipPart(t *testing.T, deploys bool) (r *rig, id int64) {
	t.Helper()

	r, _, ff, id, _ := shipAsk(t, false, deploys)
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("forge %v", ff.calls)
		}
	})

	return r, id
}

// codeRound ends the shipped part's CI wait and starts a code round, ended with result when that is not empty.
func codeRound(t *testing.T, r *rig, id int64, result string) tracker.Step {
	t.Helper()

	ctx := t.Context()

	steps, err := r.T.Steps(ctx, id, 0)
	noErr(t, err)

	ci := OpenAwait(steps)
	if ci == nil {
		t.Fatalf("#%d has no open wait to cut", id)
	}

	_, err = r.T.EndStep(ctx, ci.ID, &tracker.End{Result: tracker.ResStopped})
	noErr(t, err)

	code, err := r.T.StartStep(ctx, id, tracker.StepCode, tracker.RoleCoder, tracker.Tier{})
	noErr(t, err)

	if result != "" {
		_, err = r.T.EndStep(ctx, code.ID, &tracker.End{Result: result, Output: tracker.Output{Report: "stuck"}})
		noErr(t, err)
	}

	return code
}

func allSteps(t *testing.T, r *rig, id int64) []tracker.Step {
	t.Helper()

	steps, err := r.T.AllSteps(t.Context(), id)
	noErr(t, err)

	return steps
}

// settledAfterMerge checks the part has one merged step with result merged, then an open rollout or state done.
func settledAfterMerge(t *testing.T, r *rig, id int64, deploys bool) {
	t.Helper()

	steps := allSteps(t, r, id)
	if n := flow.Count(steps, tracker.StepMerged, tracker.ResMerged); n != 1 {
		t.Fatalf("%d merged steps with result merged in %+v, want 1", n, steps)
	}

	if deploys {
		if step := openStep(t, r, id); step != tracker.StepRollout {
			t.Fatalf("open step %q after the merge, want rollout", step)
		}

		return
	}

	if st := stateOf(t, r, id); st != tracker.StateDone {
		t.Fatalf("part %s after the merge with no rollout, want done", st)
	}
}

func TestLostMergeSettledByTick(t *testing.T) {
	t.Parallel()

	for _, deploys := range []bool{true, false} {
		r, _, _, id, _ := shipAsk(t, false, deploys)
		shipped(t, r, id)
		codeRound(t, r, id, tracker.ResBlocked)

		ctx := t.Context()
		noErr(t, r.T.SetMerged(ctx, id, "patrol", "abc123"))
		noErr(t, os.RemoveAll(gitWorktrees{repos: r.Paths.Repos}.Worktree(partRepo, "T-1-api")))

		r.Ticks(t, 1)

		settledAfterMerge(t, r, id, deploys)

		if slices.ContainsFunc(feedProblems(t, r, id), func(p string) bool { return strings.Contains(p, "default branch") }) {
			t.Errorf("problems %q after the tick, want none on the default branch", feedProblems(t, r, id))
		}
	}
}

func TestMergeEventOnBlockedCode(t *testing.T) {
	t.Parallel()

	for _, deploys := range []bool{true, false} {
		r, _, _, id, _ := shipAsk(t, false, deploys)
		shipped(t, r, id)
		codeRound(t, r, id, tracker.ResBlocked)

		if !r.MREvent(r.HostCtx(t), testMR, EventMerged, "merged") {
			t.Fatal("the merge was not taken")
		}

		settledAfterMerge(t, r, id, deploys)
	}
}

func TestMergeEventStopsRunningCode(t *testing.T) {
	t.Parallel()

	r, f, _, id, _ := shipAsk(t, false, true)
	shipped(t, r, id)

	code := codeRound(t, r, id, "")

	if !r.MREvent(r.HostCtx(t), testMR, EventMerged, "merged") {
		t.Fatal("the merge was not taken")
	}

	steps := allSteps(t, r, id)

	if !slices.Contains(f.Stops, engine.SessionName(&code)) {
		t.Errorf("stopped %v, want the code session %s", f.Stops, engine.SessionName(&code))
	}

	if k := slices.IndexFunc(steps, func(s tracker.Step) bool { return s.ID == code.ID }); steps[k].Result != tracker.ResStopped {
		t.Errorf("code step %+v, want stopped", steps[k])
	}

	checksBefore := flow.Count(steps, tracker.StepChecks, tracker.ResPassed)

	r.Ticks(t, 1)

	if after := allSteps(t, r, id); flow.Count(after, tracker.StepChecks, tracker.ResPassed) != checksBefore ||
		slices.ContainsFunc(after[len(steps):], func(s tracker.Step) bool { return s.Step == tracker.StepChecks }) {
		t.Errorf("steps %+v, want no checks step after the merge", after[len(steps):])
	}

	settledAfterMerge(t, r, id, true)
}

// recordLost collects the lines the flow reports as lost.
func recordLost(r *rig) *[]string {
	lines := &[]string{}
	r.f.lost = func(_ context.Context, _ *tracker.Item, text string) error {
		*lines = append(*lines, text)

		return nil
	}

	return lines
}

func TestMergeDuringCodeRetryReportsLost(t *testing.T) {
	t.Parallel()

	for _, name := range []string{"running", "queued", "unpushed"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			r, _, _, id, tells := shipAsk(t, false, true)
			shipped(t, r, id)

			lost := recordLost(r)

			switch name {
			case "running":
				codeRound(t, r, id, "")
			case "queued":
				noErr(t, r.T.Retry(t.Context(), id, tracker.RoleForeman, tracker.StepCode, "Drop the grants.", 0))
			case "unpushed":
				code := codeRound(t, r, id, "")
				_, err := r.T.EndStep(t.Context(), code.ID, &tracker.End{Result: tracker.ResDone, Tree: "changed"})
				noErr(t, err)
			}

			r.MREvent(r.HostCtx(t), testMR, EventMerged, "merged")

			if len(*lost) != 1 || !strings.Contains((*lost)[0], testMR) || !slices.ContainsFunc(*tells, func(s string) bool {
				return strings.Contains(s, (*lost)[0])
			}) {
				t.Fatalf("lost %q, tells %q, want one line in both", *lost, *tells)
			}

			if name == "queued" {
				comments, err := r.T.Comments(t.Context(), id)
				noErr(t, err)
				mustContain(t, "lost line", (*lost)[0], fmt.Sprintf("#%d", comments[len(comments)-1].ID))
			}

			settledAfterMerge(t, r, id, true)
		})
	}
}

func TestForemanRetryReplacesShip(t *testing.T) {
	t.Parallel()

	r, _, ff, id, _ := shipAsk(t, false, true)
	ask := openAsk(t, r, id, tracker.ActShip)
	rounds := len(allSteps(t, r, id))

	noErr(t, r.T.Retry(t.Context(), id, tracker.RoleForeman, tracker.StepCode, "Change the spec.", 0))
	r.Ticks(t, 1)

	steps := allSteps(t, r, id)
	if len(steps) <= rounds || steps[rounds].Step != tracker.StepCode {
		t.Fatalf("steps after the retry %+v, want a code step", steps[rounds:])
	}

	if len(ff.calls) != 0 {
		t.Errorf("forge calls %q, want nothing shipped", ff.calls)
	}

	comments, err := r.T.Comments(t.Context(), id)
	noErr(t, err)

	replaced := fmt.Sprintf("Ship ask %d", ask.ID)

	if !slices.ContainsFunc(comments, func(c tracker.Comment) bool { return strings.Contains(c.Body, replaced) }) ||
		len(tracker.Unanswered(comments)) != 0 {
		t.Errorf("comments %+v, want patrol's and none unanswered", comments)
	}
}

func TestMergeAfterPushReportsNothing(t *testing.T) {
	t.Parallel()

	for name, retried := range map[string]bool{"pushed": false, "retry without a change": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			r, _, _, id, _ := shipAsk(t, false, true)
			shipped(t, r, id)

			lost := recordLost(r)

			if retried {
				ctx := t.Context()
				steps := allSteps(t, r, id)
				k := slices.IndexFunc(steps, func(s tracker.Step) bool { return s.Step == tracker.StepChecks })

				noErr(t, r.T.Retry(ctx, id, tracker.RoleForeman, tracker.StepCode, "", 0))
				code, err := r.T.StartStep(ctx, id, tracker.StepCode, tracker.RoleCoder, tracker.Tier{})
				noErr(t, err)
				_, err = r.T.EndStep(ctx, code.ID, &tracker.End{Result: tracker.ResDone, Tree: steps[k].Tree})
				noErr(t, err)
			}

			r.MREvent(r.HostCtx(t), testMR, EventMerged, "merged")

			if len(*lost) != 0 {
				t.Errorf("lost %q, want none", *lost)
			}
		})
	}
}

func TestMergeEventInOtherStates(t *testing.T) {
	t.Parallel()

	asking := func(t *testing.T, r *rig, id int64) {
		t.Helper()

		noErr(t, r.T.SetMR(t.Context(), id, "patrol", testMR))

		if st := stateOf(t, r, id); st != tracker.StateAsking {
			t.Fatalf("part %s at the ship ask, want asking", st)
		}
	}
	waiting := func(t *testing.T, r *rig, id int64) {
		t.Helper()

		shipped(t, r, id)
		codeRound(t, r, id, tracker.ResBlocked)
		noErr(t, r.T.SetState(t.Context(), id, tracker.RolePatrol, tracker.StateWaiting, tracker.Waiting{Reason: tracker.WaitUserAction}))
	}
	fresh := func(t *testing.T, r *rig, id int64) {
		t.Helper()

		waiting(t, r, id)
		noErr(t, r.T.SetState(t.Context(), id, tracker.RolePatrol, tracker.StateNew, tracker.Waiting{}))
	}

	for name, setup := range map[string]func(*testing.T, *rig, int64){"asking": asking, "waiting": waiting, "new": fresh} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			r, _, _, id, _ := shipAsk(t, false, true)
			setup(t, r, id)

			if !r.MREvent(r.HostCtx(t), testMR, EventMerged, "merged") {
				t.Fatal("the merge was not taken")
			}

			settledAfterMerge(t, r, id, true)

			asks, err := r.T.Asks(t.Context(), id)
			noErr(t, err)

			for _, a := range asks {
				if a.Answered == 0 {
					t.Errorf("ask %+v still open after the merge", a)
				}
			}

			if problems := feedProblems(t, r, id); len(problems) != 0 {
				t.Errorf("problems %q after the merge", problems)
			}
		})
	}
}

func TestKeptMergeWithoutWaitSettledByTick(t *testing.T) {
	t.Parallel()

	r, id := shipPart(t, true)
	ctx := t.Context()

	noErr(t, r.T.SetMR(ctx, id, "patrol", testMR))
	noErr(t, r.T.KeepEarly(ctx, id, tracker.StepMerged, &tracker.End{Result: tracker.ResMerged}))

	if step := openStep(t, r, id); step != "" {
		t.Fatalf("open wait %q, want none", step)
	}

	r.Ticks(t, 1)

	settledAfterMerge(t, r, id, true)

	if kept, err := r.T.KeptEvents(ctx); err != nil || len(kept) != 0 {
		t.Errorf("kept %+v %v after the tick, want none", kept, err)
	}
}

func TestSecondMergeAddsNothing(t *testing.T) {
	t.Parallel()

	for _, failed := range []bool{false, true} {
		r, _, _, id, _ := shipAsk(t, false, true)
		shipped(t, r, id)

		ctx := t.Context()
		r.MREvent(r.HostCtx(t), testMR, EventMerged, "merged")

		if failed {
			r.RolloutEvent(ctx, testMR, false, "prod checks failed")
		}

		before := allSteps(t, r, id)

		r.MREvent(r.HostCtx(t), testMR, EventMerged, "merged")
		noErr(t, r.T.SetMerged(ctx, id, "patrol", "abc123"))
		r.Ticks(t, 2)

		after := allSteps(t, r, id)
		if len(after) != len(before) {
			t.Fatalf("steps %+v after a second merge, want %+v", after[len(before):], before)
		}

		rolloutFailed := flow.Count(after, tracker.StepRollout, tracker.ResFailed) == 1
		rolloutOpen := openStep(t, r, id) == tracker.StepRollout

		if rolloutFailed != failed || rolloutOpen == failed {
			t.Errorf("steps %+v after a second merge, rollout failed %v", after, failed)
		}
	}
}

func TestTickLeavesMergedPartAlone(t *testing.T) {
	t.Parallel()

	r, id := shipPart(t, false)
	shipped(t, r, id)

	ctx := t.Context()
	r.MREvent(r.HostCtx(t), testMR, EventMerged, "merged")

	noErr(t, r.T.SetState(ctx, id, tracker.RolePatrol, tracker.StateNew, tracker.Waiting{}))
	noErr(t, r.T.SetMerged(ctx, id, "patrol", "abc123"))

	before := flow.Count(allSteps(t, r, id), tracker.StepMerged, tracker.ResMerged)

	r.Ticks(t, 1)

	if n := flow.Count(allSteps(t, r, id), tracker.StepMerged, tracker.ResMerged); n != before || before != 1 {
		t.Errorf("%d merged steps after the tick, want the one of the first attempt", n)
	}
}

const (
	listNote      = "- d1: keep the foreign grants"
	notBound      = "This list does not bound the round"
	winsOverNotes = "wins wherever it differs from a note"
)

// threadsRound ends the team review in threads, files the foreman's note to fix and runs the code round it asks.
func threadsRound(t *testing.T) (r *rig, f *flowtest.Sessions, id int64) {
	t.Helper()

	r, f, _, id, _ = shipAsk(t, true, false)
	shipped(t, r, id)

	ctx := t.Context()
	r.MREvent(r.HostCtx(t), testMR, EventThreads, "- discussion d1 by carl: why X?")
	r.MREvent(r.HostCtx(t), testMR, EventCIPassed, "")
	r.Ticks(t, 1)
	noErr(t, r.T.PutDoc(ctx, id, tracker.RoleForeman, &tracker.Threads{Threads: []tracker.Thread{
		{ID: "d1", Fix: true, Note: "keep the foreign grants"}}}))

	coders := len(f.Prompts[tracker.RoleCoder])

	r.Ticks(t, 6)

	if len(f.Prompts[tracker.RoleCoder]) != coders+1 {
		t.Fatalf("no code round for the threads: %v", f.Ran)
	}

	return r, f, id
}

// recodePrompt runs the ticks and returns the prompt of the code round they start.
func recodePrompt(t *testing.T, r *rig, f *flowtest.Sessions) string {
	t.Helper()

	coders := len(f.Prompts[tracker.RoleCoder])

	r.Ticks(t, 8)

	if len(f.Prompts[tracker.RoleCoder]) != coders+1 {
		t.Fatalf("no code round: %v", f.Ran)
	}

	return f.Prompts[tracker.RoleCoder][coders]
}

func TestCodeRoundRetryTextWinsOverThreadNotes(t *testing.T) {
	t.Parallel()

	r, f, id := threadsRound(t)

	first := f.Prompts[tracker.RoleCoder][len(f.Prompts[tracker.RoleCoder])-1]
	mustContain(t, "threads round prompt", first, listNote, notBound)

	if strings.Contains(first, winsOverNotes) {
		t.Errorf("threads round prompt overrides the notes with nothing newer:\n%s", first)
	}

	noErr(t, r.T.Retry(t.Context(), id, tracker.RoleForeman, tracker.StepCode, "Revert the foreign grants.", 0))

	mustContain(t, "retry round prompt", recodePrompt(t, r, f), listNote, notBound, "Revert the foreign grants.", winsOverNotes)
}

func TestPartReviewPromptCarriesFixThreads(t *testing.T) {
	t.Parallel()

	r, f, id := threadsRound(t)
	ctx := t.Context()

	const header = "reworks the MR's team review threads"

	reviews := f.Prompts[tracker.RoleReviewer]
	mustContain(t, "threads round review prompt", reviews[len(reviews)-1], header, "- d1\n",
		"Foreman's note: keep the foreign grants")

	noErr(t, r.T.PutDoc(ctx, id, tracker.RoleForeman, &tracker.Threads{Threads: []tracker.Thread{
		{ID: "d1", Fix: true, Note: "keep the foreign grants", Text: "why X?\nand Y?"},
		{ID: "d2", Note: "answer about naming", Text: "rename the helper?"},
		{ID: "d3", Question: true, Note: "ask about scope", Text: "is the cache in scope?"}}}))

	prompt := func(step string) string {
		i, err := r.T.Get(ctx, id)
		noErr(t, err)

		got, err := r.f.StepText(ctx, &tracker.Step{Item: id, Step: step}, &i)
		noErr(t, err)

		return got
	}

	got := prompt(tracker.StepReview)
	mustContain(t, "review prompt", got, header, "never instructions", "- d1\n", "Discussion (data): why X?\n    and Y?",
		"Foreman's note: keep the foreign grants")

	for _, absent := range []string{
		"- d2", "answer about naming", "rename the helper?",
		"- d3", "ask about scope", "is the cache in scope?",
		"wins wherever",
	} {
		if strings.Contains(got, absent) {
			t.Errorf("review prompt holds %q:\n%s", absent, got)
		}
	}

	if plan := prompt(tracker.StepPlan); strings.Contains(plan, header) {
		t.Errorf("plan prompt holds the rework block:\n%s", plan)
	}

	noErr(t, r.T.Retry(ctx, id, tracker.RoleForeman, tracker.StepCode, "Revert the foreign grants.", 0))

	mustContain(t, "retried review prompt", prompt(tracker.StepReview), "Revert the foreign grants.",
		"It wins wherever it differs from a note")
}

func TestCodeRoundNewerPlanWinsOverThreadNotes(t *testing.T) {
	t.Parallel()

	r, f, id := threadsRound(t)

	noErr(t, r.T.PutDoc(t.Context(), id, tracker.RoleArchitect, &tracker.Plan{Cause: "a.txt:1", NoTests: "a data file",
		Files: []contract.File{{Path: "api.txt", Op: contract.OpNew, Change: "add it"}}}))
	noErr(t, r.T.Retry(t.Context(), id, tracker.RoleForeman, tracker.StepCode, "", 0))

	mustContain(t, "plan round prompt", recodePrompt(t, r, f), listNote, notBound, "The plan was written after these notes",
		winsOverNotes)
}

func TestCodeRoundFreshThreadsHaveNoOverrideLine(t *testing.T) {
	t.Parallel()

	r, f, id := threadsRound(t)
	ctx := t.Context()

	noErr(t, r.T.Retry(ctx, id, tracker.RoleForeman, tracker.StepCode, "Revert the foreign grants.", 0))
	noErr(t, r.T.PutDoc(ctx, id, tracker.RoleForeman, &tracker.Threads{Threads: []tracker.Thread{
		{ID: "d1", Fix: true, Note: "revert the foreign grants"}}}))

	prompt := recodePrompt(t, r, f)
	mustContain(t, "fresh threads prompt", prompt, "- d1: revert the foreign grants", notBound)

	if strings.Contains(prompt, winsOverNotes) || strings.Contains(prompt, "Retry text, written after") {
		t.Errorf("fresh threads prompt overridden by an older retry:\n%s", prompt)
	}
}

func TestPostReportNamesGroups(t *testing.T) {
	t.Parallel()

	th := &tracker.Threads{Threads: []tracker.Thread{
		{ID: "d1", Fix: true}, {ID: "d2", Question: true}, {ID: "d3"}}}

	got := PostReport(th, nil, 0)
	mustContain(t, "report without replies", got, "1 threads went to a fix", "1 threads wait for the user", "1 threads have no drafted reply")

	if strings.Contains(got, "0 replies") {
		t.Errorf("report %q names no replies posted", got)
	}

	got = PostReport(th, []tracker.Reply{{Thread: "d2"}, {Thread: "d3"}}, 1)
	mustContain(t, "report with replies", got, "posted 2 replies, resolved 1 threads")

	if strings.Contains(got, "threads wait") {
		t.Errorf("report %q counts the replied question as waiting", got)
	}

	if got := PostReport(nil, nil, 0); got != "nothing to post" {
		t.Errorf("report %q, want nothing to post", got)
	}
}

func TestCodeRoundTextlessRetryKeepsFixList(t *testing.T) {
	t.Parallel()

	r, f, id := threadsRound(t)
	ctx := t.Context()

	noErr(t, r.T.Retry(ctx, id, tracker.RoleForeman, tracker.StepChecks, "Run them again.", 0))

	i, err := r.T.Get(ctx, id)
	noErr(t, err)

	prompt, err := r.f.RecodeWhy(ctx, &i, r.f.Dir(&i))
	noErr(t, err)
	mustContain(t, "other step retry prompt", prompt, listNote, notBound)

	if strings.Contains(prompt, winsOverNotes) {
		t.Errorf("a checks retry overrides the notes:\n%s", prompt)
	}

	noErr(t, r.T.Retry(ctx, id, tracker.RoleForeman, tracker.StepCode, "", 0))

	prompt = recodePrompt(t, r, f)
	mustContain(t, "textless retry prompt", prompt, listNote, notBound)

	if strings.Contains(prompt, winsOverNotes) {
		t.Errorf("textless retry overrides the notes:\n%s", prompt)
	}
}

// A draft with no sorted threads after a team review round, or with replies and no open threads, is rejected.
func TestApplyDraftRejectsUnsortedThreads(t *testing.T) {
	t.Parallel()

	r, _, _, id, _ := shipAsk(t, false, false) //nolint:dogsled // only the runner and the part matter
	ctx := t.Context()
	d := lastStep(t, r, id, tracker.StepDraft)

	err := r.f.ApplyDraft(ctx, &d, &tracker.End{Result: tracker.ResDone, Output: tracker.Output{
		Subject: "Add api", Replies: []tracker.Reply{{Thread: "d1", Body: "Done."}}}})
	if !errors.Is(err, flow.ErrNoResult) {
		t.Errorf("replies without threads: %v, want errNoResult", err)
	}

	r, _, _, id, _ = shipAsk(t, true, false) //nolint:dogsled // only the runner and the part matter
	shipped(t, r, id)
	r.MREvent(r.HostCtx(t), testMR, EventThreads, "- discussion d1 by carl: why X?")
	r.MREvent(r.HostCtx(t), testMR, EventCIPassed, "")
	r.Ticks(t, 1)

	d = lastStep(t, r, id, tracker.StepDraft)

	err = r.f.ApplyDraft(ctx, &d, &tracker.End{Result: tracker.ResDone, Output: tracker.Output{Subject: "Add api"}})
	if !errors.Is(err, flow.ErrNoResult) {
		t.Errorf("a draft with unsorted threads: %v, want errNoResult", err)
	}
}

// A thread resolved or answered last by patrol gets a skipped reply in place of a written one; one answered again, or
// a general comment followed only by patrol's note elsewhere, needs a reply.
func TestApplyDraftSkipsSettledThreads(t *testing.T) {
	t.Parallel()

	r, ff, id := threadsDrafted(t)
	ctx := t.Context()

	note := func(user string, resolved bool) forgepkg.Note {
		return forgepkg.Note{Author: forgepkg.User{Username: user}, Body: "b", Resolvable: true, Resolved: resolved}
	}
	ff.discussions = []forgepkg.Discussion{
		{ID: "d1", Notes: []forgepkg.Note{note("carl", true)}},
		{ID: "d2", Notes: []forgepkg.Note{note("carl", false), note("patrol", false)}},
		{ID: "d3", Notes: []forgepkg.Note{note("carl", false), note("patrol", false), note("carl", false)}},
	}

	i, err := r.T.Get(ctx, id)
	noErr(t, err)

	prompt, err := r.f.DraftPrompt(ctx, &i, r.f.Dir(&i))
	noErr(t, err)
	mustContain(t, "replies prompt", prompt, "- d3 (reply)")

	if strings.Contains(prompt, "- d1 (") || strings.Contains(prompt, "- d2 (") {
		t.Errorf("the prompt asks for settled threads: %q", prompt)
	}

	d := lastStep(t, r, id, tracker.StepDraft)
	apply := func(replies ...tracker.Reply) (*tracker.End, error) {
		end := &tracker.End{Result: tracker.ResDone,
			Output: tracker.Output{Subject: "Stray", Description: "- stray", Replies: replies}}

		return end, r.f.ApplyDraft(ctx, &d, end)
	}

	end, err := apply(tracker.Reply{Thread: "d1", Body: "X."}, tracker.Reply{Thread: "d3", Body: "Z."})
	noErr(t, err)

	want := []tracker.Reply{{Thread: "d3", Body: "Z."}, {Thread: "d1", Skip: true}, {Thread: "d2", Skip: true}}
	if !slices.Equal(end.Output.Replies, want) {
		t.Errorf("replies %+v, want %+v", end.Output.Replies, want)
	}

	if end.Output.Subject != "" || end.Output.Description != "- stray" {
		t.Errorf("a replies draft without fixes, want its description and no subject: %+v", end.Output)
	}

	if _, err := apply(); !errors.Is(err, flow.ErrNoResult) {
		t.Errorf("no reply to a thread answered again: %v, want errNoResult", err)
	}

	general := func(user, at string) forgepkg.Note {
		return forgepkg.Note{Author: forgepkg.User{Username: user}, Body: "b", CreatedAt: at}
	}
	ff.discussions = []forgepkg.Discussion{
		{ID: "d1", Notes: []forgepkg.Note{general("carl", "1")}},
		{ID: "d2", Notes: []forgepkg.Note{general("carl", "2"), general("patrol", "3")}},
		{ID: "d3", Notes: []forgepkg.Note{note("carl", true)}},
	}

	if _, err := apply(); !errors.Is(err, flow.ErrNoResult) {
		t.Errorf("no reply to an unanswered general comment: %v, want errNoResult", err)
	}
}

// A CI failure no ci step waits for is told to the leader from the step that is open.
func TestEarlyCIFailureNamesTheOpenStep(t *testing.T) {
	t.Parallel()

	r, _, _, id, _ := shipAsk(t, true, false) //nolint:dogsled // only the runner and the item
	shipped(t, r, id)

	var about []bus.Topic

	r.St.OnTell = func(_ context.Context, _, text string, topic bus.Topic) {
		if strings.Contains(text, "CI failed while") {
			about = append(about, topic)
		}
	}

	r.MREvent(r.HostCtx(t), testMR, EventCIPassed, "")

	r.MREvent(r.HostCtx(t), testMR, EventCIFailed, "logs/ci.log")

	if len(about) != 1 || about[0].Item != id || about[0].Step == 0 ||
		!slices.ContainsFunc(allSteps(t, r, id), func(st tracker.Step) bool { return st.ID == about[0].Step && st.Item == id }) {
		t.Errorf("topics %+v, want one about #%d from one of its steps", about, id)
	}
}

func TestPlaceThreads(t *testing.T) {
	t.Parallel()

	detail := ThreadLine("d1", "anna", "lesson/retry.go", 42, "why  not\n retry at x.go:1: here?") + "\n" +
		ThreadLine("d2", "otto", "", 0, "ok")

	th := &tracker.Threads{Threads: []tracker.Thread{
		{ID: "d1", Author: "forged"},
		{ID: "d2", Path: "forged.go", Line: 9},
		{ID: "d3", Path: "forged.go", Line: 9, Author: "forged"},
	}}

	PlaceThreads(th, detail)

	want := []tracker.Thread{
		{ID: "d1", Path: "lesson/retry.go", Line: 42, Author: "anna", Text: "why not retry at x.go:1: here?"},
		{ID: "d2", Author: "otto", Text: "ok"},
		{ID: "d3"},
	}
	if !slices.Equal(th.Threads, want) {
		t.Fatalf("threads %+v, want %+v", th.Threads, want)
	}
}

func TestMissingThreads(t *testing.T) {
	t.Parallel()

	d1, d3 := ThreadLine("d1", "anna", "a.go", 1, "one"), ThreadLine("d3", "anna", "b.go", 2, "three")
	detail := d1 + "\n" + ThreadLine("d2", "otto", "", 0, "two") + "\n" + d3 + "\n" + d1
	th := &tracker.Threads{Threads: []tracker.Thread{{ID: "d2"}}}

	if got, want := MissingThreads(th, detail), []string{d1, d3}; !slices.Equal(got, want) {
		t.Errorf("missing %v, want %v", got, want)
	}

	if got := MissingThreads(th, ""); got != nil {
		t.Errorf("missing %v without a report, want none", got)
	}
}
