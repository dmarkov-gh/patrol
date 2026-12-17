package tracker

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"patrol/internal/contract"
)

func TestReviewedSince(t *testing.T) {
	t.Parallel()

	s, ctx := newStore(t), t.Context()
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

	s.SetClock(func() time.Time { return now })

	review := func(n string) int64 {
		id, _, err := s.UpsertReview(ctx, &MRReview{MR: "https://h/g/svc/-/merge_requests/" + n, Repo: "g/svc", Title: "T", Head: "a1"})
		noErr(t, err)
		noErr(t, s.SetState(ctx, id, RolePatrol, StateWorking, Waiting{}))

		return id
	}
	read := func(id int64, text string) {
		st, err := s.StartStep(ctx, id, StepReview, RoleReviewer, Tier{})
		noErr(t, err)
		_, err = s.EndReview(ctx, &st, &End{Result: ResFindings, Output: Output{Findings: []contract.Finding{
			{Severity: contract.SeverityShould, Text: text},
		}}})
		noErr(t, err)
	}
	reply := func(id int64, at time.Time, text string) {
		noErr(t, s.SetExtra(ctx, id, RolePatrol, func(x *Extra) {
			x.ReplyAt, x.Replies = at.Format(time.RFC3339), []string{text}
		}))
	}

	both, replied, quiet := review("1"), review("2"), review("3")
	read(both, "old")
	read(replied, "judged")
	read(quiet, "judged")
	reply(quiet, now, "stale")
	read(working(t, s), "not a review")

	now = now.Add(time.Hour)
	since := now.Unix()

	read(both, "new")

	now = now.Add(time.Hour)

	reply(replied, now, "no")
	read(working(t, s), "not a review")

	got, err := s.ReviewedSince(ctx, since)
	noErr(t, err)

	if len(got) != 2 || got[0].Item != replied || len(got[0].Findings) != 0 || len(got[0].Replies) != 1 ||
		got[1].Item != both || len(got[1].Findings) != 1 || got[1].Findings[0].Text != "new" || got[1].Findings[0].N != 2 {
		t.Errorf("reviewed since: %+v", got)
	}

	if all, aerr := s.ReviewedSince(ctx, 0); aerr != nil || len(all) != 3 {
		t.Errorf("reviewed since ever: %+v %v", all, aerr)
	}
}

func TestPushStartsAttempt(t *testing.T) {
	t.Parallel()

	s, ctx := newStore(t), t.Context()
	mr := &MRReview{MR: "https://h/g/svc/-/merge_requests/1", Repo: "g/svc", Branch: "feat", Title: "Feat", Author: "ann", Head: "a1",
		Pipeline: "success"}

	id, pushed, err := s.UpsertReview(ctx, mr)
	if err != nil || pushed {
		t.Fatalf("file: %v pushed %t", err, pushed)
	}

	if err = s.SetState(ctx, id, RolePatrol, StateWorking, Waiting{}); err != nil {
		t.Fatal(err)
	}

	if err = s.SetState(ctx, id, RolePatrol, StateWaiting, Waiting{Reason: WaitAuthor, Ref: mr.MR}); err != nil {
		t.Fatal(err)
	}

	if again, same, serr := s.UpsertReview(ctx, mr); serr != nil || same || again != id {
		t.Fatalf("same head: #%d pushed %t %v", again, same, serr)
	}

	mr.Head = "b2"

	if _, pushed, err = s.UpsertReview(ctx, mr); err != nil || !pushed {
		t.Fatalf("new head: pushed %t %v", pushed, err)
	}

	checkPushed(t, s, id)

	checkGone(t, s, mr.MR)
}

func TestPolledWontfixReviewLosesItsDecision(t *testing.T) {
	t.Parallel()

	s, ctx := newStore(t), t.Context()
	mr := &MRReview{MR: "https://h/g/svc/-/merge_requests/1", Repo: "g/svc", Branch: "feat", Title: "Feat", Author: "ann", Head: "a1"}

	id, _, err := s.UpsertReview(ctx, mr)
	if err != nil {
		t.Fatal(err)
	}

	if err = s.SetState(ctx, id, RolePatrol, StateWontfix, Waiting{}); err != nil {
		t.Fatal(err)
	}

	if err = s.SetDecision(ctx, id, "drop", "closes as wontfix: gone", 1); err != nil {
		t.Fatal(err)
	}

	if _, _, err = s.UpsertReview(ctx, mr); err != nil {
		t.Fatal(err)
	}

	if i, _ := s.Get(ctx, id); i.State != StateNew {
		t.Fatalf("polled wontfix review is %s, want new", i.State)
	}

	if d, ok, derr := s.Decision(ctx, id); derr != nil || ok {
		t.Fatalf("polled review keeps the decision %+v %t %v, want none", d, ok, derr)
	}
}

func checkPushed(t *testing.T, s *Store, id int64) {
	t.Helper()

	i, err := s.Get(t.Context(), id)
	if err != nil || i.State != StateWorking || i.Attempt != 2 || i.Extra.Head != "b2" || i.Extra.Author != "ann" {
		t.Fatalf("after the push: %+v %v", i, err)
	}
}

func checkGone(t *testing.T, s *Store, listed string) {
	t.Helper()

	ctx := t.Context()

	other, _, err := s.UpsertReview(ctx, &MRReview{MR: "https://h/g/svc/-/merge_requests/2", Repo: "g/svc", Title: "Other", Head: "c"})
	if err != nil {
		t.Fatal(err)
	}

	if gone, err := s.GoneReviews(ctx, []string{listed}); err != nil || len(gone) != 1 || gone[0] != other {
		t.Fatalf("gone %v %v: the untaken one leaves", gone, err)
	}

	if o, _ := s.Get(ctx, other); o.State != StateWontfix {
		t.Fatalf("untaken and gone: %s", o.State)
	}
}

func TestSettleReview(t *testing.T) {
	t.Parallel()

	s, ctx := newStore(t), t.Context()

	file := func(n string, to ...State) *Item {
		id, _, err := s.UpsertReview(ctx, &MRReview{MR: "https://h/g/svc/-/merge_requests/" + n, Repo: "g/svc", Title: "T", Head: "a1"})
		noErr(t, err)

		for _, st := range to {
			wait := Waiting{}
			if st == StateWaiting {
				wait.Reason = WaitAuthor
			}

			noErr(t, s.SetState(ctx, id, RolePatrol, st, wait))
		}

		i, err := s.Get(ctx, id)
		noErr(t, err)

		return &i
	}

	for _, tc := range []struct {
		item *Item
		want State
	}{
		{file("1"), StateWontfix},
		{file("2", StateWorking, StateWaiting), StateDone},
		{file("3", StateWorking, StateDone), StateDone},
		{file("4", StateWorking), StateWorking},
	} {
		noErr(t, s.SettleReview(ctx, tc.item))

		if i, err := s.Get(ctx, tc.item.ID); err != nil || i.State != tc.want {
			t.Errorf("#%d was %s, now %s %v, want %s", tc.item.ID, tc.item.State, i.State, err, tc.want)
		}
	}
}

func TestUnstartedReviewFollowsItsCheckout(t *testing.T) {
	t.Parallel()

	s, ctx := newStore(t), t.Context()
	mr := &MRReview{MR: "https://h/g/svc/-/merge_requests/1", Repo: "g/svc", Branch: "feat", Title: "Feat", Head: "a1"}

	id, _, err := s.UpsertReview(ctx, mr)
	noErr(t, err)

	mr.Repo = "gitlab/g/svc"
	_, _, err = s.UpsertReview(ctx, mr)
	noErr(t, err)

	if i, _ := s.Get(ctx, id); i.Repo != "gitlab/g/svc" {
		t.Fatalf("unstarted review repo %q, want the checkout", i.Repo)
	}

	noErr(t, s.SetState(ctx, id, RolePatrol, StateWorking, Waiting{}))

	mr.Repo = "g/svc"
	_, _, err = s.UpsertReview(ctx, mr)
	noErr(t, err)

	if i, _ := s.Get(ctx, id); i.Repo != "gitlab/g/svc" {
		t.Fatalf("started review repo %q, want the one its worktree has", i.Repo)
	}
}

func TestPushRestartsAReviewInWork(t *testing.T) {
	t.Parallel()

	s, ctx := newStore(t), t.Context()
	mr := &MRReview{MR: "https://h/g/svc/-/merge_requests/1", Repo: "g/svc", Branch: "feat", Title: "Feat", Author: "ann", Head: "a1",
		Pipeline: "success"}

	id, _, err := s.UpsertReview(ctx, mr)
	noErr(t, err)
	noErr(t, s.SetState(ctx, id, RolePatrol, StateWorking, Waiting{}))

	_, err = s.AskUser(ctx, &Ask{Item: id, Question: "pick?", Options: []Option{{Key: "Post", Label: "post", Action: ActPost}}})
	noErr(t, err)

	mr.Head = "b2"

	if _, pushed, uerr := s.UpsertReview(ctx, mr); uerr != nil || !pushed {
		t.Fatalf("new head on an asking review: pushed %t %v", pushed, uerr)
	}

	checkPushed(t, s, id)

	if asks, aerr := s.Asks(ctx, id); aerr != nil || len(asks) != 1 || asks[0].AnswerKey != AnswerClosed {
		t.Fatalf("asks %+v %v, want the old attempt's closed", asks, aerr)
	}
}

func TestEarlyKeepsThreadsOverApproved(t *testing.T) {
	t.Parallel()

	s, ctx := newStore(t), t.Context()

	id, err := s.File(ctx, &NewItem{Category: CategoryBug, Origin: OriginUser, Title: "x"})
	noErr(t, err)

	noErr(t, s.KeepEarly(ctx, id, StepTeamReview, &End{Result: ResThreads, Output: Output{Report: "d1"}}))
	noErr(t, s.KeepEarly(ctx, id, StepTeamReview, &End{Result: ResApproved}))
	noErr(t, s.KeepEarly(ctx, id, StepCI, &End{Result: ResFailed}))
	noErr(t, s.KeepEarly(ctx, id, StepCI, &End{Result: ResPassed}))

	if e, ok, terr := s.TakeEarly(ctx, id, StepTeamReview); terr != nil || !ok || e.Result != ResThreads || e.Output.Report != "d1" {
		t.Fatalf("team review kept %+v %t %v, want the threads", e, ok, terr)
	}

	if _, ok, terr := s.TakeEarly(ctx, id, StepTeamReview); terr != nil || ok {
		t.Fatalf("taken twice: %t %v", ok, terr)
	}

	noErr(t, s.DropEarly(ctx, id))

	if kept, eerr := s.KeptEvents(ctx); eerr != nil || len(kept) != 0 {
		t.Fatalf("kept %+v %v after the drop", kept, eerr)
	}
}

func TestPruneKeepsASplitParent(t *testing.T) {
	t.Parallel()

	s, ctx := newStore(t), t.Context()

	parent, err := s.File(ctx, &NewItem{Category: CategoryBug, Origin: OriginUser, Title: "whole"})
	noErr(t, err)

	part, err := s.File(ctx, &NewItem{Category: CategoryBug, Origin: OriginSteward, Parent: parent, Title: "half"})
	noErr(t, err)

	for _, id := range []int64{parent, part} {
		noErr(t, s.SetState(ctx, id, RolePatrol, StateWontfix, Waiting{}))
	}

	gone, err := s.Prune(ctx, t.TempDir(), KindIssue, s.now().Unix()+1, false)
	if err != nil || len(gone) != 1 || gone[0] != part {
		t.Fatalf("pruned %v %v, want the half only", gone, err)
	}

	if gone, err = s.Prune(ctx, t.TempDir(), KindIssue, s.now().Unix()+1, false); err != nil || len(gone) != 1 || gone[0] != parent {
		t.Fatalf("pruned %v %v, want the whole once its half is gone", gone, err)
	}
}

func TestSweepDirsRemovesOrphans(t *testing.T) {
	t.Parallel()

	s, ctx, work := newStore(t), t.Context(), t.TempDir()

	part, err := s.EnsurePart(ctx, "K-1", "g/svc", "K-1-api")
	noErr(t, err)

	live, err := s.File(ctx, &NewItem{Category: CategoryBug, Origin: OriginUser, Title: "live"})
	noErr(t, err)

	for _, id := range []int64{part.ID, live, 9999} {
		noErr(t, os.MkdirAll(filepath.Join(ItemDir(work, id), "steps"), 0o750))
	}

	other := filepath.Join(work, "shared", "items", "notes")
	noErr(t, os.MkdirAll(other, 0o750))

	file := filepath.Join(work, "shared", "items", "12")
	noErr(t, os.WriteFile(file, nil, 0o600))

	noErr(t, s.DropParts(ctx, "K-1", "", ""))

	gone, err := s.SweepDirs(ctx, work)
	if err != nil || len(gone) != 2 {
		t.Fatalf("swept %v %v, want the part's dir and the unknown one", gone, err)
	}

	for id, want := range map[int64]bool{part.ID: false, 9999: false, live: true} {
		if _, serr := os.Stat(ItemDir(work, id)); (serr == nil) != want {
			t.Fatalf("dir of #%d kept %t, want %t", id, serr == nil, want)
		}
	}

	for _, p := range []string{other, file} {
		if _, serr := os.Stat(p); serr != nil {
			t.Fatalf("%s: %v", p, serr)
		}
	}
}

func TestOrphanDirsLists(t *testing.T) {
	t.Parallel()

	s, ctx, work := newStore(t), t.Context(), t.TempDir()

	live, err := s.File(ctx, &NewItem{Category: CategoryBug, Origin: OriginUser, Title: "live"})
	noErr(t, err)

	for _, id := range []int64{live, 9999} {
		noErr(t, os.MkdirAll(ItemDir(work, id), 0o750))
	}

	noErr(t, os.MkdirAll(filepath.Join(work, "shared", "items", "notes"), 0o750))

	got, err := s.OrphanDirs(ctx, work)
	if err != nil || len(got) != 1 || got[0] != 9999 {
		t.Fatalf("orphans %v %v, want 9999", got, err)
	}

	if _, serr := os.Stat(ItemDir(work, 9999)); serr != nil {
		t.Fatalf("orphan dir removed: %v", serr)
	}
}

const mrURL = "https://h/g/svc/-/merge_requests/1"

func poll(t *testing.T, s *Store, head string, draft bool, pipeline string) (id int64, pushed bool) {
	t.Helper()

	id, pushed, err := s.UpsertReview(t.Context(), &MRReview{MR: mrURL, Repo: "g/svc", Branch: "feat", Title: "Feat", Author: "ann",
		Head: head, Draft: draft, Pipeline: pipeline})
	noErr(t, err)

	return id, pushed
}

func reviewAt(t *testing.T, s *Store, id int64) Item {
	t.Helper()

	i, err := s.Get(t.Context(), id)
	noErr(t, err)

	return i
}

func TestReviewMRStateRefreshes(t *testing.T) {
	t.Parallel()

	s := newStore(t)
	id, _ := poll(t, s, "a1", true, "running")

	if x := reviewAt(t, s, id).Extra; !x.Draft || x.Pipeline != "running" || !x.WaitsOnMR() {
		t.Fatalf("filed %+v, want a draft with a running pipeline", x)
	}

	poll(t, s, "a1", false, "success")

	if x := reviewAt(t, s, id).Extra; x.Draft || x.Pipeline != "success" || x.WaitsOnMR() {
		t.Fatalf("refreshed %+v, want out of draft and passed", x)
	}

	for status, want := range map[string]bool{"failed": true, "success": false, "canceled": false, "skipped": false, "manual": false} {
		if got := (&Extra{Pipeline: status}).WaitsOnMR(); got != want {
			t.Errorf("pipeline %q: WaitsOnMR = %v, want %v", status, got, want)
		}
	}
}

func TestNoPipelineOverTwoPolls(t *testing.T) {
	t.Parallel()

	s := newStore(t)
	id, _ := poll(t, s, "a1", false, "")

	if x := reviewAt(t, s, id).Extra; x.Pipeline != "pending" || !x.WaitsOnMR() {
		t.Fatalf("first poll %+v, want pending", x)
	}

	poll(t, s, "a1", false, "")

	if x := reviewAt(t, s, id).Extra; x.Pipeline != "" || x.WaitsOnMR() {
		t.Fatalf("second poll %+v, want none and no wait", x)
	}

	poll(t, s, "b2", false, "")

	if x := reviewAt(t, s, id).Extra; x.Pipeline != "pending" {
		t.Fatalf("new head %+v, want pending again", x)
	}
}

// reachState takes the filed review at id to the named point of its run.
func reachState(t *testing.T, s *Store, id int64, name string) {
	t.Helper()

	ctx := t.Context()
	noErr(t, s.SetState(ctx, id, RolePatrol, StateWorking, Waiting{}))

	switch name {
	case "asking":
		_, err := s.AskUser(ctx, &Ask{Item: id, Question: "pick?", Options: []Option{{Key: "Post", Label: "post", Action: ActPost}}})
		noErr(t, err)
	case "author":
		noErr(t, s.SetState(ctx, id, RolePatrol, StateWaiting, Waiting{Reason: WaitAuthor, Ref: mrURL}))
	case "done":
		noErr(t, s.SetState(ctx, id, RolePatrol, StateDone, Waiting{}))
	}
}

func noAskOpen(t *testing.T, s *Store, id int64) {
	t.Helper()

	asks, err := s.Asks(t.Context(), id)
	noErr(t, err)

	for k := range asks {
		if asks[k].Answered == 0 {
			t.Fatalf("ask %+v left open", asks[k])
		}
	}
}

func TestReviewAgain(t *testing.T) {
	t.Parallel()

	for _, name := range []string{"done", "author"} {
		for verdict, kept := range map[string]string{contract.VerdictApprove: contract.VerdictApprove, contract.VerdictNeedWork: ""} {
			s, ctx := newStore(t), t.Context()
			id, _ := poll(t, s, "a1", false, "success")
			noErr(t, s.SetShape(ctx, id, &Shape{Level: LevelComment}))
			reachState(t, s, id, name)
			noErr(t, s.SetExtra(ctx, id, RolePatrol, func(x *Extra) {
				x.Auto, x.Commented, x.Unseen, x.Verdict = true, true, true, verdict
			}))

			before := reviewAt(t, s, id)

			noErr(t, s.ReviewAgain(ctx, id, " look at the lock "))

			i := reviewAt(t, s, id)
			if i.State != StateWorking || i.Attempt != before.Attempt+1 || i.Shape.Level != LevelReview || i.Run != RunStart {
				t.Errorf("%s: %s attempt %d level %q run %q, want a new attempt in work at review, started", name, i.State,
					i.Attempt, i.Shape.Level, i.Run)
			}

			if x := i.Extra; !x.Auto || x.Commented || x.Unseen || x.Verdict != kept {
				t.Errorf("%s: marks %+v, want only the standing approval's", name, x)
			}

			cs, err := s.Comments(ctx, id)
			if err != nil || len(cs) != 2 || cs[0].Author != AuthorUser || cs[0].Body != "look at the lock" ||
				len(Unanswered(cs)) != 0 {
				t.Errorf("%s: comments %+v %v, want the user's note answered", name, cs, err)
			}
		}
	}

	for _, name := range []string{"working", "asking", "mr"} {
		s := newStore(t)
		id, _ := poll(t, s, "a1", false, "success")
		reachState(t, s, id, name)

		if name == "mr" {
			poll(t, s, "b2", false, "running")
		}

		if err := s.ReviewAgain(t.Context(), id, ""); !errors.Is(err, ErrState) {
			t.Errorf("%s: %v, want a refusal", name, err)
		}
	}
}

func TestReviewCoversReplies(t *testing.T) {
	t.Parallel()

	for result, unread := range map[string]int{ResClean: 0, ResFindings: 0, ResLost: 2} {
		s, ctx := newStore(t), t.Context()
		id, _ := poll(t, s, "a1", false, "success")

		noErr(t, s.SetExtra(ctx, id, RolePatrol, func(x *Extra) { x.Replies = []string{"one", "two"} }))
		noErr(t, s.SetState(ctx, id, RolePatrol, StateWorking, Waiting{}))

		st, err := s.StartStep(ctx, id, StepReview, RoleReviewer, Tier{})
		noErr(t, err)
		_, err = s.EndReview(ctx, &st, &End{Result: result, Tree: "a1"})
		noErr(t, err)

		i := reviewAt(t, s, id)
		if got := len(i.Extra.Unread()); got != unread || len(i.Extra.Replies) != 2 {
			t.Errorf("%s: %d unread of %q, want %d", result, got, i.Extra.Replies, unread)
		}

		noErr(t, s.SetExtra(ctx, id, RolePatrol, func(x *Extra) { x.Replies = append(x.Replies, "three") }))

		if i = reviewAt(t, s, id); len(i.Extra.Unread()) != unread+1 {
			t.Errorf("%s: a later reply leaves %q unread", result, i.Extra.Unread())
		}
	}
}

func TestGatedPushWaits(t *testing.T) {
	t.Parallel()

	for _, name := range []string{"working", "asking", "author", "done"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			s := newStore(t)
			id, _ := poll(t, s, "a1", false, "success")
			reachState(t, s, id, name)

			before := reviewAt(t, s, id)

			if _, pushed := poll(t, s, "b2", false, "running"); pushed {
				t.Fatal("pushed on a running pipeline")
			}

			i := reviewAt(t, s, id)
			if i.State != StateWaiting || i.Waiting.Reason != WaitMR || i.Extra.Head != "b2" {
				t.Fatalf("after the push: %s %+v head %s, want waiting on the MR", i.State, i.Waiting, i.Extra.Head)
			}

			if inWork := name == "working" || name == "asking"; inWork && i.Attempt <= before.Attempt {
				t.Fatalf("attempt %d, want past %d", i.Attempt, before.Attempt)
			}

			noAskOpen(t, s, id)
		})
	}
}

func TestPollKeepsStoppedReview(t *testing.T) {
	t.Parallel()

	s := newStore(t)
	id, _ := poll(t, s, "a1", false, "success")
	noErr(t, s.SetState(t.Context(), id, RolePatrol, StateWorking, Waiting{}))
	noErr(t, s.SetState(t.Context(), id, RolePatrol, StateWaiting, Waiting{Reason: WaitUserAction, Ref: "review stopped"}))

	for _, head := range []string{"b2", "c3"} {
		if _, pushed := poll(t, s, head, head == "c3", "success"); pushed {
			t.Fatalf("head %s restarted a stopped review", head)
		}

		i := reviewAt(t, s, id)
		if i.State != StateWaiting || i.Waiting.Reason != WaitUserAction || i.Extra.Head != head {
			t.Fatalf("after head %s: %s %+v head %s, want stopped with the new head", head, i.State, i.Waiting, i.Extra.Head)
		}
	}
}

func TestGateClearStartsAttempt(t *testing.T) {
	t.Parallel()

	s := newStore(t)
	id, _ := poll(t, s, "a1", false, "success")
	noErr(t, s.SetState(t.Context(), id, RolePatrol, StateWorking, Waiting{}))
	poll(t, s, "b2", false, "running")

	if _, pushed := poll(t, s, "b2", false, "running"); pushed || reviewAt(t, s, id).State != StateWaiting {
		t.Fatalf("pipeline still running: pushed %t", pushed)
	}

	if _, pushed := poll(t, s, "b2", false, "success"); !pushed {
		t.Fatal("a passed pipeline did not release the review")
	}

	if i := reviewAt(t, s, id); i.State != StateWorking || i.Waiting.Reason != "" {
		t.Fatalf("released review is %s %+v", i.State, i.Waiting)
	}
}

func TestDraftHoldsRuleLevels(t *testing.T) {
	t.Parallel()

	for level, want := range map[string]State{LevelComment: StateWaiting, LevelApprove: StateWaiting, LevelReview: StateWorking} {
		t.Run(level, func(t *testing.T) {
			t.Parallel()

			s := newStore(t)
			id, _ := poll(t, s, "a1", false, "success")
			noErr(t, s.SetShape(t.Context(), id, &Shape{Level: level}))
			noErr(t, s.SetState(t.Context(), id, RolePatrol, StateWorking, Waiting{}))
			poll(t, s, "a1", true, "success")

			if i := reviewAt(t, s, id); i.State != want {
				t.Fatalf("a draft under a review in work at level %s: %s, want %s", level, i.State, want)
			}
		})
	}

	s := newStore(t)
	id, _ := poll(t, s, "a1", false, "success")
	noErr(t, s.SetShape(t.Context(), id, &Shape{Level: LevelReview}))
	noErr(t, s.SetState(t.Context(), id, RolePatrol, StateWorking, Waiting{}))

	_, err := s.AskUser(t.Context(), &Ask{Item: id, Question: "pick?", Options: []Option{{Key: "Post", Label: "post", Action: ActPost}}})
	noErr(t, err)
	poll(t, s, "a1", true, "success")

	if i := reviewAt(t, s, id); i.State != StateAsking {
		t.Fatalf("an open pick when the MR turned draft: %s, want asking", i.State)
	}
}

func TestWaitMRColumn(t *testing.T) {
	t.Parallel()

	wait := func(reason string) *ItemView {
		var c ItemView

		c.Kind, c.State, c.Waiting = KindReview, StateWaiting, Waiting{Reason: reason}

		return &c
	}

	if got := reviewColumn(wait(WaitMR)); got != ColNew {
		t.Fatalf("waiting on the MR: %s, want %s", got, ColNew)
	}

	if got := reviewColumn(wait(WaitAuthor)); got != ColAuthor {
		t.Fatalf("waiting for the author: %s, want %s", got, ColAuthor)
	}

	if got := reviewColumn(wait(WaitUserAction)); got != ColPick {
		t.Fatalf("stopped by the user: %s, want %s", got, ColPick)
	}
}

// markUnseen is a review that reached state with the rule's marks set.
func markUnseen(t *testing.T, s *Store, state string, auto, commented bool) int64 {
	t.Helper()

	id, _ := poll(t, s, "a1", false, "success")
	reachState(t, s, id, state)
	noErr(t, s.SetExtra(t.Context(), id, RolePatrol, func(x *Extra) { x.Auto, x.Commented, x.Unseen = auto, commented, true }))

	return id
}

func TestRuleMarksRoundTrip(t *testing.T) {
	t.Parallel()

	s := newStore(t)
	id := markUnseen(t, s, "author", false, true)

	checkMarks(t, s, id, "stored", true)

	poll(t, s, "a1", false, "success")
	checkMarks(t, s, id, "same head", true)

	_, err := s.GoneReviews(t.Context(), nil)
	noErr(t, err)

	if i := reviewAt(t, s, id); i.State != StateDone {
		t.Fatalf("gone review is %s, want done", i.State)
	}

	checkMarks(t, s, id, "gone", true)

	_, pushed, err := s.UpsertReview(t.Context(), &MRReview{MR: mrURL, Repo: "g/svc", Branch: "feat", Title: "Feat", Author: "ann",
		Head: "b2", Rebased: true, Pipeline: "success"})
	if err != nil || pushed {
		t.Fatalf("rebase: pushed %t %v", pushed, err)
	}

	checkMarks(t, s, id, "rebased head", true)

	poll(t, s, "c3", false, "success")
	checkMarks(t, s, id, "moved head", false)
}

// checkMarks: the review has its commented and unseen marks, or has none of the rule's marks.
func checkMarks(t *testing.T, s *Store, id int64, when string, want bool) {
	t.Helper()

	if x := reviewAt(t, s, id).Extra; x.Auto || x.Commented != want || x.Unseen != want {
		t.Fatalf("%s: %+v, want the marks %t", when, x, want)
	}
}

func TestCardsKeepOldUnseen(t *testing.T) {
	t.Parallel()

	s := newStore(t)
	unseen := markUnseen(t, s, "done", true, false)

	seen := func() int64 {
		id, _, err := s.UpsertReview(t.Context(), &MRReview{MR: "https://h/g/svc/-/merge_requests/2", Repo: "g/svc", Branch: "x",
			Title: "Seen", Author: "ann", Head: "a1", Pipeline: "success"})
		noErr(t, err)
		reachState(t, s, id, "done")
		noErr(t, s.SetExtra(t.Context(), id, RolePatrol, func(x *Extra) { x.Auto = true }))

		return id
	}()

	cards, err := s.Cards(t.Context(), KindReview, s.now().Unix()+10)
	noErr(t, err)

	if len(cards) != 1 || cards[0].ID != unseen || cards[0].Stats == nil || !cards[0].Lean {
		t.Fatalf("cards %d, want the unseen #%d only, lean with its stats, not #%d", len(cards), unseen, seen)
	}
}

func TestPruneSparesUnseen(t *testing.T) {
	t.Parallel()

	s, ctx := newStore(t), t.Context()
	id := markUnseen(t, s, "done", true, false)
	after := s.now().Unix() + 10

	if gone, err := s.Prune(ctx, t.TempDir(), KindReview, after, false); err != nil || len(gone) != 0 {
		t.Fatalf("pruned %v %v, want the unseen review kept", gone, err)
	}

	noErr(t, s.SetExtra(ctx, id, AuthorUser, func(x *Extra) { x.Unseen = false }))

	if gone, err := s.Prune(ctx, t.TempDir(), KindReview, after, false); err != nil || len(gone) != 1 || gone[0] != id {
		t.Fatalf("pruned %v %v, want #%d once seen", gone, err, id)
	}
}
