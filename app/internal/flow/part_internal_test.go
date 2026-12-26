package flow

import (
	"maps"
	"slices"
	"strings"
	"testing"

	"patrol/internal/contract"
	"patrol/internal/tracker"
)

func part(sh *tracker.Shape) *hist {
	i := tracker.Item{ID: 2, Kind: tracker.KindPart, Task: "K-1", Repo: "g/api", Branch: "K-1-api", State: tracker.StateWorking,
		Size: tracker.SizeM, Shape: *sh}

	return &hist{in: Input{Item: i, Tree: tree}}
}

var (
	partS    = tracker.Shape{Review: tracker.ReviewSonnet, Rounds: 1, Ship: tracker.ShipTap}
	partFull = tracker.Shape{Plan: true, Review: tracker.ReviewSonnet, Rounds: 1, Ship: tracker.ShipTap, TeamReview: true,
		Rollout: true}
)

// reviewed is a part coded, checked and cleanly reviewed.
func (h *hist) reviewed() *hist { return h.passed().do(tracker.StepReview, tracker.ResClean) }

// shippedOnce is a reviewed part whose texts were drafted and whose branch went up.
func (h *hist) shippedOnce() *hist {
	return h.reviewed().do(tracker.StepDraft, tracker.ResDone).do(tracker.StepShip, tracker.ResPushed)
}

// move is the kind and step a decision should have.
type move struct{ kind, step string }

func want(t *testing.T, name string, in *Input, w move) {
	t.Helper()

	if got := Next(in); got.Kind != w.kind || got.Step != w.step {
		t.Errorf("%s: %+v, want %s %s", name, got, w.kind, w.step)
	}
}

// Steps the shape leaves out are skipped by the flow and marked so on the route.
func TestPartRouteSkips(t *testing.T) {
	t.Parallel()

	none := partS
	none.Review = tracker.ReviewNone
	auto := partS
	auto.Ship = tracker.ShipAuto
	mk := partS
	mk.Make = true

	for _, c := range []struct {
		name string
		h    *hist
		want move
	}{
		{"S codes first", part(&partS), move{Launch, tracker.StepCode}},
		{"a plan comes first", part(&partFull), move{Launch, tracker.StepPlan}},
		{"no review drafts", part(&none).passed(), move{Launch, tracker.StepDraft}},
		{"make follows a clean review", part(&mk).reviewed(), move{Make, tracker.StepMake}},
		{"made drafts", part(&mk).reviewed().do(tracker.StepMake, tracker.ResPassed), move{Launch, tracker.StepDraft}},
		{"a failed make recodes", part(&mk).reviewed().do(tracker.StepMake, tracker.ResFailed), move{Launch, tracker.StepCode}},
		{"a recode remakes", part(&mk).reviewed().do(tracker.StepMake, tracker.ResFailed).reviewed(), move{Make, tracker.StepMake}},
		{"a cut make reruns", part(&mk).reviewed().do(tracker.StepMake, tracker.ResLost), move{Make, tracker.StepMake}},
		{"three failed makes go to the leader", part(&mk).reviewed().do(tracker.StepMake, tracker.ResFailed).reviewed().
			do(tracker.StepMake, tracker.ResFailed).reviewed().do(tracker.StepMake, tracker.ResFailed), move{Leader, ""}},
		{"a draft asks to ship", part(&partS).reviewed().do(tracker.StepDraft, tracker.ResDone), move{AskUser, ""}},
		{"auto ships alone", part(&auto).reviewed().do(tracker.StepDraft, tracker.ResDone), move{Ship, tracker.StepShip}},
		{"a push awaits CI", part(&partS).shippedOnce(), move{Await, tracker.StepCI}},
		{"no team review awaits the merge", part(&partS).shippedOnce().do(tracker.StepCI, tracker.ResPassed),
			move{Await, tracker.StepMerged}},
		{"a team review awaits it", part(&partFull).shippedOnce().do(tracker.StepCI, tracker.ResPassed),
			move{Await, tracker.StepTeamReview}},
		{"no rollout is done at the merge", part(&partS).shippedOnce().do(tracker.StepCI, tracker.ResPassed).
			do(tracker.StepMerged, tracker.ResMerged), move{Done, ""}},
		{"a rollout follows the merge", part(&partFull).shippedOnce().do(tracker.StepCI, tracker.ResPassed).
			do(tracker.StepTeamReview, tracker.ResApproved).do(tracker.StepMerged, tracker.ResMerged), move{Await, tracker.StepRollout}},
		{"a passed rollout is done", part(&partFull).shippedOnce().do(tracker.StepMerged, tracker.ResMerged).
			do(tracker.StepRollout, tracker.ResPassed), move{Done, ""}},
		{"a closed MR drops", part(&partS).shippedOnce().do(tracker.StepMerged, tracker.ResClosed), move{Drop, ""}},
	} {
		want(t, c.name, &c.h.in, c.want)
	}

	checkPartRoute(t)
}

// An auto part with names to pick from stops at the ask, which carries them, and ships once it is answered.
func TestPartFinishAutoPick(t *testing.T) {
	t.Parallel()

	auto := partS
	auto.Ship = tracker.ShipAuto

	h := part(&auto).reviewed().do(tracker.StepDraft, tracker.ResDone)
	h.in.Pick = []string{"ann", "bob"}

	d := Next(&h.in)
	if d.Kind != AskUser || d.Ask == nil || !slices.Equal(d.Ask.Options[0].Pick, h.in.Pick) {
		t.Fatalf("auto with a pick: %+v", d)
	}

	for _, o := range d.Ask.Options[1:] {
		if o.Pick != nil {
			t.Errorf("option %s carries a pick", o.Key)
		}
	}

	h.asked(d.Ask.Options, "Ship")
	want(t, "the answer ships", &h.in, move{Ship, tracker.StepShip})

	h = part(&auto).reviewed().do(tracker.StepDraft, tracker.ResDone)
	want(t, "auto with no pick ships alone", &h.in, move{Ship, tracker.StepShip})
}

func TestPartFinishAutomationAsksShip(t *testing.T) {
	t.Parallel()

	auto := partS
	auto.Ship = tracker.ShipAuto

	for name, h := range map[string]*hist{
		"ship auto": part(&auto).reviewed().do(tracker.StepDraft, tracker.ResDone),
		"after a failed CI": part(&partS).shippedOnce().do(tracker.StepCI, tracker.ResFailed).reviewed().
			do(tracker.StepDraft, tracker.ResDone),
	} {
		h.in.Changed = []string{"main.go", ".gitlab-ci.yml"}

		if d := Next(&h.in); d.Kind != AskUser || d.Ask == nil || d.Ask.Kind != AskShip {
			t.Errorf("%s: %+v, want a Ship ask", name, d)
		}
	}
}

// A part with no spec starts neither plan nor a first code round; every later move stands.
func TestPartBare(t *testing.T) {
	t.Parallel()

	bare := func(h *hist) *hist {
		h.in.Bare = true

		return h
	}

	retry := func(h *hist, step string) *hist {
		h.in.RetryStep, h.in.RetriedAfter = step, h.next

		return h
	}

	for _, c := range []struct {
		name string
		h    *hist
		want move
	}{
		{"the first move waits", bare(part(&partS)), move{Hold, ""}},
		{"the first move of a plan waits", bare(part(&partFull)), move{Hold, ""}},
		{"a retry to plan waits", retry(bare(part(&partFull)).do(tracker.StepPlan, tracker.ResOpen), tracker.StepPlan),
			move{Hold, ""}},
		{"a retry to code before any plan or code waits", retry(bare(part(&partFull)).do(tracker.StepPlan, tracker.ResOpen),
			tracker.StepCode), move{Hold, ""}},
		{"a retry to code after a plan runs", retry(bare(part(&partFull)).do(tracker.StepPlan, tracker.ResPlan), tracker.StepCode),
			move{Launch, tracker.StepCode}},
		{"a planned part still codes after a failed CI", bare(part(&partFull)).do(tracker.StepPlan, tracker.ResPlan).
			do(tracker.StepCode, tracker.ResDone).do(tracker.StepChecks, tracker.ResPassed).do(tracker.StepReview, tracker.ResClean).
			do(tracker.StepDraft, tracker.ResDone).do(tracker.StepShip, tracker.ResPushed).do(tracker.StepCI, tracker.ResFailed),
			move{Launch, tracker.StepCode}},
		{"a merged step settles", bare(part(&partS)).shippedOnce().do(tracker.StepCI, tracker.ResPassed).
			do(tracker.StepMerged, tracker.ResMerged), move{Done, ""}},
		{"a spec plans as before", part(&partFull), move{Launch, tracker.StepPlan}},
	} {
		want(t, c.name, &c.h.in, c.want)
	}

	if d := Next(&bare(part(&partS)).in); !strings.Contains(d.Reason, "planner's design") {
		t.Errorf("hold reason %q", d.Reason)
	}
}

// checkPartRoute: an open await step holds, and the route marks what the shape skips.
func checkPartRoute(t *testing.T) {
	t.Helper()

	running := part(&partS).shippedOnce()
	running.in.Steps = append(running.in.Steps, tracker.Step{ID: 99, Step: tracker.StepCI, Started: 999})

	if d := Next(&running.in); d.Kind != Hold || !strings.Contains(d.Reason, tracker.StepCI) {
		t.Errorf("open CI step: %+v", d)
	}

	if got := tracker.Route(tracker.KindPart, &partS); !slices.Equal(got, []string{tracker.StepCode, tracker.StepChecks,
		tracker.StepReview, tracker.StepDraft, tracker.StepShip, tracker.StepCI, tracker.StepMerged}) {
		t.Errorf("route %v", got)
	}

	statuses := map[string]string{}
	for _, rs := range tracker.RouteOf(tracker.KindPart, &partS, tracker.StateWorking, part(&partS).reviewed().in.Steps, nil) {
		statuses[rs.Step] = rs.Status
	}

	if !maps.Equal(statuses, map[string]string{tracker.StepPlan: tracker.RouteSkipped, tracker.StepCode: tracker.RouteDone,
		tracker.StepChecks: tracker.RouteDone, tracker.StepReview: tracker.RouteCurrent, tracker.StepMake: tracker.RouteSkipped,
		tracker.StepTest: tracker.RouteSkipped, tracker.StepDraft: tracker.RouteTodo,
		tracker.StepShip: tracker.RouteTodo, tracker.StepCI: tracker.RouteTodo, tracker.StepTeamReview: tracker.RouteSkipped,
		tracker.StepMerged: tracker.RouteTodo, tracker.StepRollout: tracker.RouteSkipped}) {
		t.Errorf("route of a reviewed part %v", statuses)
	}
}

// A part with test checks tries its branch in the devkube after the Ship or Post answer and before the push.
func TestPartTestFlow(t *testing.T) {
	t.Parallel()

	dev := partS
	dev.Test = true

	auto := dev
	auto.Ship = tracker.ShipAuto

	drafted := func(sh *tracker.Shape) *hist { return part(sh).reviewed().do(tracker.StepDraft, tracker.ResDone) }
	tapped := func() *hist { return drafted(&dev).asked(shipOptions(nil), keyShip) }
	tried := func(h *hist, result string) *hist { return h.do(tracker.StepTest, result) }
	again := func(h *hist) *hist { return h.reviewed().do(tracker.StepDraft, tracker.ResDone) }
	broken := func(h *hist) *hist { return tried(again(h), tracker.ResFailed) }
	refused := func(h *hist) *hist { return tried(again(h).asked(shipOptions(nil), keyShip), tracker.ResFailed) }

	fixed := tried(tapped(), tracker.ResPassed).do(tracker.StepShip, tracker.ResPushed).do(tracker.StepCI, tracker.ResFailed)
	fixed.in.Tree = "t2"
	again(fixed)

	moved := tried(tapped(), tracker.ResPassed)
	moved.in.Tree = "t2"

	retried := drafted(&dev).asked(shipOptions(nil), "")
	retried.in.RetryStep, retried.in.RetriedAfter = tracker.StepShip, retried.next

	for _, c := range []struct {
		name string
		h    *hist
		want move
	}{
		{"a clean review drafts", part(&dev).reviewed(), move{Launch, tracker.StepDraft}},
		{"the draft asks with no test", drafted(&dev), move{AskUser, ""}},
		{"a rework codes with no test", drafted(&dev).asked(shipOptions(nil), keyRework), move{Launch, tracker.StepCode}},
		{"Ship tests first", tapped(), move{Launch, tracker.StepTest}},
		{"a pass ships with no second ask", tried(tapped(), tracker.ResPassed), move{Ship, tracker.StepShip}},
		{"a skip ships with no second ask", tried(tapped(), tracker.ResSkipped), move{Ship, tracker.StepShip}},
		{"a failure recodes", tried(tapped(), tracker.ResFailed), move{Launch, tracker.StepCode}},
		{"the recoded part is asked again", again(tried(tapped(), tracker.ResFailed)), move{AskUser, ""}},
		{"a block goes to the leader", tried(tapped(), tracker.ResBlocked), move{Leader, ""}},
		{"a cut step reruns", tried(tapped(), tracker.ResLost), move{Launch, tracker.StepTest}},
		{"the third failure goes to the leader", broken(broken(broken(part(&auto)))), move{Leader, ""}},
		{"the third failure after Ship goes to the leader", refused(refused(refused(part(&dev)))), move{Leader, ""}},
		{"a rework starts the failures anew", refused(refused(refused(part(&dev)).asked(shipOptions(nil), keyRework))),
			move{Launch, tracker.StepCode}},
		{"Ship on a tested tree ships", tried(drafted(&dev), tracker.ResPassed).asked(shipOptions(nil), keyShip),
			move{Ship, tracker.StepShip}},
		{"a moved tree rechecks", moved, move{Launch, tracker.StepChecks}},
		{"auto tests first", drafted(&auto), move{Launch, tracker.StepTest}},
		{"auto ships after the pass", tried(drafted(&auto), tracker.ResPassed), move{Ship, tracker.StepShip}},
		{"a CI fix tests first", fixed, move{Launch, tracker.StepTest}},
		{"retry ship tests first", retried, move{Launch, tracker.StepTest}},
	} {
		want(t, c.name, &c.h.in, c.want)
	}

	sh := partFull
	sh.Test = true

	h := part(&sh).reviewed().do(tracker.StepTest, tracker.ResPassed).do(tracker.StepDraft, tracker.ResDone).
		do(tracker.StepShip, tracker.ResPushed).do(tracker.StepCI, tracker.ResPassed).do(tracker.StepTeamReview, tracker.ResThreads)
	h.in.Threads, h.in.ThreadsAt = &tracker.Threads{Threads: []tracker.Thread{{ID: "d1", Fix: true, Question: true}}}, h.next*10+5
	h.in.Tree = "t2"

	h.do(tracker.StepCode, tracker.ResDone).passed().do(tracker.StepReview, tracker.ResClean).do(tracker.StepDraft, tracker.ResDone).
		asked(threadsOptions(), keyPost).said("yes, keep it")
	want(t, "Post tests first", &h.in, move{Launch, tracker.StepTest})

	if d := Next(&h.do(tracker.StepTest, tracker.ResPassed).in); d.Kind != Post || d.Reason != "yes, keep it" {
		t.Errorf("a pass posts with the answer: %+v", d)
	}
}

func TestPartChecksFail(t *testing.T) {
	t.Parallel()

	failed := func(h *hist) *hist {
		return h.do(tracker.StepCode, tracker.ResDone).do(tracker.StepChecks, tracker.ResFailed)
	}

	want(t, "one failure recodes", &failed(part(&partS)).in, move{Launch, tracker.StepCode})
	want(t, "three go to the leader", &failed(failed(failed(part(&partS)))).in, move{Leader, ""})
	want(t, "a block goes to the leader", &part(&partS).do(tracker.StepCode, tracker.ResDone).
		do(tracker.StepChecks, tracker.ResBlocked).in, move{Leader, ""})

	stale := part(&partS).reviewed()
	stale.in.Tree = "t2"
	want(t, "a moved tree rechecks", &stale.do(tracker.StepDraft, tracker.ResDone).in, move{Launch, tracker.StepChecks})
}

// A CI failure goes back through code, checks and review and ships again without asking; the second goes to the leader.
func TestPartCIFailedRecodes(t *testing.T) {
	t.Parallel()

	h := part(&partS).shippedOnce().do(tracker.StepCI, tracker.ResFailed)
	want(t, "a failed CI recodes", &h.in, move{Launch, tracker.StepCode})

	h.in.Tree = "t2"

	h.do(tracker.StepCode, tracker.ResDone)
	want(t, "the fix is checked", &h.in, move{Launch, tracker.StepChecks})

	h.do(tracker.StepChecks, tracker.ResPassed)
	want(t, "and reviewed", &h.in, move{Launch, tracker.StepReview})

	h.do(tracker.StepReview, tracker.ResClean)
	want(t, "the texts are drafted again", &h.in, move{Launch, tracker.StepDraft})

	h.do(tracker.StepDraft, tracker.ResDone)
	want(t, "and shipped with no ask", &h.in, move{Ship, tracker.StepShip})

	h.do(tracker.StepShip, tracker.ResPushed).do(tracker.StepCI, tracker.ResFailed)
	want(t, "the second failure goes to the leader", &h.in, move{Leader, ""})

	recoded := part(&partFull).shippedOnce().do(tracker.StepCI, tracker.ResPassed).passed().do(tracker.StepReview, tracker.ResClean)
	want(t, "a code round after a passed CI redrafts first", &recoded.in, move{Launch, tracker.StepDraft})

	want(t, "then asks to ship again", &recoded.do(tracker.StepDraft, tracker.ResDone).in, move{AskUser, ""})

	conflict := part(&partS).reviewed().do(tracker.StepDraft, tracker.ResDone).do(tracker.StepShip, tracker.ResFailed)
	conflict.in.Conflict = []string{"go.mod"}
	want(t, "a squash conflict goes to the coder", &conflict.in, move{Launch, tracker.StepCode})

	conflict.in.Conflict = nil
	want(t, "the resolved ship continues", &conflict.do(tracker.StepCode, tracker.ResDone).in, move{Ship, tracker.StepShip})
}

func TestPartCIAccessDeniedAsks(t *testing.T) {
	t.Parallel()

	denied := func() *hist {
		return part(&partS).shippedOnce().do(tracker.StepCI, tracker.ResFailed).shippedOnce().
			step(tracker.StepCI, tracker.ResFailed, &tracker.Output{Access: "refused"})
	}

	h := denied()

	d := Next(&h.in)
	if d.Kind != AskUser || d.Ask.Kind != AskCI {
		t.Fatalf("a refusal past CIFails: %+v", d)
	}

	h.asked(d.Ask.Options, "Retry")
	want(t, "Retry waits for CI", &h.in, move{Await, tracker.StepCI})

	h = denied().asked(d.Ask.Options, keyRework)
	want(t, "Rework codes", &h.in, move{Launch, tracker.StepCode})
}

// failedShip is a part whose Ship ask was answered Ship and whose ship then failed on the push.
func failedShip() *hist {
	h := part(&partS).reviewed().do(tracker.StepDraft, tracker.ResDone).asked(shipOptions(nil), keyShip)

	return h.step(tracker.StepShip, tracker.ResFailed, &tracker.Output{Report: "push refused"})
}

func TestFailedShipAsksShipAgain(t *testing.T) {
	t.Parallel()

	h := failedShip()
	got := Next(&h.in)

	if got.Kind != AskUser || got.Ask == nil || got.Ask.Kind != AskShip || got.Ask.Step != h.next {
		t.Fatalf("%+v, want an AskShip on step %d", got, h.next)
	}

	if !slices.ContainsFunc(got.Ask.Options, func(o tracker.Option) bool { return o.Action == tracker.ActShip }) {
		t.Errorf("options %+v hold no Ship", got.Ask.Options)
	}
}

func TestDeferredShipAsksShipAgain(t *testing.T) {
	t.Parallel()

	asked := part(&partS).reviewed().do(tracker.StepDraft, tracker.ResDone).asked(shipOptions(nil), "Later")

	moved := part(&partS).reviewed().do(tracker.StepDraft, tracker.ResDone).asked(shipOptions(nil), "Later")
	moved.in.Tree = "merged"

	auto := partS
	auto.Ship = tracker.ShipAuto
	failed := part(&auto).reviewed().do(tracker.StepDraft, tracker.ResDone).do(tracker.StepShip, tracker.ResFailed).
		asked(shipOptions(nil), "Later")

	want(t, "main moved since the review", &moved.in, move{Launch, tracker.StepChecks})
	moved.do(tracker.StepChecks, tracker.ResPassed).do(tracker.StepReview, tracker.ResClean)

	for name, h := range map[string]*hist{"clean": asked, "main moved": moved, "failed auto ship": failed} {
		got := Next(&h.in)
		if got.Kind != AskUser || got.Ask == nil || got.Ask.Kind != AskShip ||
			!slices.ContainsFunc(got.Ask.Options, func(o tracker.Option) bool { return o.Action == tracker.ActDefer }) {
			t.Errorf("%s: %+v, want a Ship ask with Later", name, got)
		}
	}
}

func TestFailedShipAnsweredShipReships(t *testing.T) {
	t.Parallel()

	h := failedShip().asked(shipOptions(nil), keyShip)
	want(t, "the Ship answer reships", &h.in, move{Ship, tracker.StepShip})
}

func TestShipConflictStillGoesToCoder(t *testing.T) {
	t.Parallel()

	h := failedShip()
	h.in.Conflict = []string{"go.mod"}
	want(t, "a squash conflict goes to the coder", &h.in, move{Launch, tracker.StepCode})

	h.in.Conflict = nil
	h.do(tracker.StepCode, tracker.ResDone)
	want(t, "the resolved conflict ships again", &h.in, move{Ship, tracker.StepShip})
}

func TestCodeAfterAskedFailedShipDoesNotReship(t *testing.T) {
	t.Parallel()

	for name, key := range map[string]string{"closed by a retry": tracker.AnswerClosed, "reworked": "Rework"} {
		h := failedShip().asked(shipOptions(nil), key).do(tracker.StepCode, tracker.ResDone)
		want(t, name, &h.in, move{Launch, tracker.StepChecks})
	}
}

func TestPartFirstStepConflictLaunchesCode(t *testing.T) {
	t.Parallel()

	h := part(&partFull)
	want(t, "a plan comes first", &h.in, move{Launch, tracker.StepPlan})

	h.in.Conflict = []string{"a.txt"}
	want(t, "a sync conflict before any step codes", &h.in, move{Launch, tracker.StepCode})
}

// Threads wait for the leader's sort; fixes run code, checks and review, the replies are drafted and asked once, and the
// Post tap posts them with the user's answers to the questions.
func TestPartThreadsBatch(t *testing.T) {
	t.Parallel()

	h := part(&partFull).shippedOnce().do(tracker.StepCI, tracker.ResPassed).do(tracker.StepTeamReview, tracker.ResThreads)
	want(t, "threads go to the leader", &h.in, move{Leader, ""})

	replies := *h
	replies.in.Threads, replies.in.ThreadsAt = &tracker.Threads{Threads: []tracker.Thread{{ID: "d1"}}}, h.next*10+5
	want(t, "replies only are drafted", &replies.in, move{Launch, tracker.StepDraft})

	h.in.Threads = &tracker.Threads{Threads: []tracker.Thread{{ID: "d1", Fix: true}, {ID: "d2", Question: true}}}
	h.in.ThreadsAt = h.next*10 + 5
	want(t, "a fix thread recodes", &h.in, move{Launch, tracker.StepCode})

	h.in.Tree = "t2"

	h.do(tracker.StepCode, tracker.ResDone).do(tracker.StepChecks, tracker.ResPassed)
	want(t, "the fix is reviewed", &h.in, move{Launch, tracker.StepReview})

	h.do(tracker.StepReview, tracker.ResClean)
	want(t, "then the replies drafted", &h.in, move{Launch, tracker.StepDraft})

	h.do(tracker.StepDraft, tracker.ResDone)

	d := Next(&h.in)
	if d.Kind != AskUser || d.Ask.Kind != AskThreads {
		t.Fatalf("one ask for the batch: %+v", d)
	}

	h.asked(d.Ask.Options, "Post")
	h.in.Asks[len(h.in.Asks)-1].AnswerText = "yes, v2 only"

	if d = Next(&h.in); d.Kind != Post || d.Reason != "yes, v2 only" {
		t.Errorf("the tap posts with the answers: %+v", d)
	}

	h.do(tracker.StepPost, tracker.ResPosted)
	want(t, "posted replies await the team again", &h.in, move{Await, tracker.StepTeamReview})

	h.do(tracker.StepTeamReview, tracker.ResApproved)
	want(t, "an approval awaits the merge", &h.in, move{Await, tracker.StepMerged})
}

// threadsAsked is a part whose team review left questions-only threads, drafted and asked once.
func threadsAsked(t *testing.T) (*hist, Decision) {
	t.Helper()

	h := part(&partFull).shippedOnce().do(tracker.StepCI, tracker.ResPassed).do(tracker.StepTeamReview, tracker.ResThreads)
	h.in.Threads, h.in.ThreadsAt = &tracker.Threads{Threads: []tracker.Thread{{ID: "d1", Question: true}}}, h.next*10+5
	h.do(tracker.StepDraft, tracker.ResDone)

	d := Next(&h.in)
	if d.Kind != AskUser || d.Ask.Kind != AskThreads {
		t.Fatalf("one ask for the batch: %+v", d)
	}

	return h, d
}

// A Post that leaves a question thread unanswered asks again; an answer or no question awaits the team.
func TestPartFinishQuestionLeftAfterPost(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		name     string
		answer   string
		question bool
		resolved bool
		unread   bool
		posted   bool
		want     move
	}{
		{"blank answer", "", true, false, false, false, move{AskUser, ""}},
		{"answered", "yes, v2 only", true, false, false, false, move{Await, tracker.StepTeamReview}},
		{"no question", "", false, false, false, false, move{Await, tracker.StepTeamReview}},
		{"resolved on the MR", "", true, true, false, false, move{Await, tracker.StepTeamReview}},
		{"threads unread", "", true, false, true, false, move{Hold, ""}},
		{"reply posted", "", true, false, false, true, move{Await, tracker.StepTeamReview}},
	} {
		h, d := threadsAsked(t)
		h.in.Threads.Threads[0].Question = c.question
		h.in.ThreadsUnread = c.unread

		if c.resolved {
			h.in.ResolvedThreads = []string{"d1"}
		}

		h.asked(d.Ask.Options, "Post")
		h.in.Asks[len(h.in.Asks)-1].AnswerText = c.answer

		out := &tracker.Output{}
		if c.posted {
			out.Replies = []tracker.Reply{{Thread: "d1", Body: "Yes."}}
		}

		h.step(tracker.StepPost, tracker.ResPosted, out)
		h.in.ThreadsAt = h.next * 10

		got := Next(&h.in)
		if got.Kind != c.want.kind || got.Step != c.want.step || c.want.kind == AskUser && got.Ask.Kind != AskThreads {
			t.Errorf("%s: %+v, want %s %s", c.name, got, c.want.kind, c.want.step)
		}
	}
}

// A Post answer with no text after a Post starts no new Post and opens no second ask for the same step; with text it
// posts and tells the foreman.
func TestPostReplyNeedsFreshDraft(t *testing.T) {
	t.Parallel()

	h, d := threadsAsked(t)
	h.asked(d.Ask.Options, "Post")
	h.do(tracker.StepPost, tracker.ResPosted)
	h.in.ThreadsAt = h.next * 10

	if got := Next(&h.in); got.Kind != AskUser || got.Ask.Kind != AskThreads {
		t.Fatalf("first blank answer: %+v, want the questions ask", got)
	}

	h.asked(d.Ask.Options, "Post")
	h.in.Asks[len(h.in.Asks)-1].Step = h.in.Steps[len(h.in.Steps)-1].ID

	if got := Next(&h.in); got.Kind != Hold {
		t.Fatalf("second blank answer: %+v, want a hold", got)
	}

	draft := LastEnded(h.in.Steps, tracker.StepDraft)
	draft.Output.Replies = []tracker.Reply{{Thread: "d1", Body: "Yes."}}

	if got := Next(&h.in); got.Kind != Post {
		t.Fatalf("blank answer over an unsent reply: %+v, want Post", got)
	}

	draft.Output.Replies = nil

	h.in.Asks[len(h.in.Asks)-1].AnswerText = "yes, v2 only"

	if got := Next(&h.in); got.Kind == Hold || got.Step != tracker.StepPost || got.Reason != "yes, v2 only" {
		t.Fatalf("answer with text: %+v, want Post with the text", got)
	}
}

// A Post answer with no text after a code round that changed the tree runs Post to push the head, whatever is left.
func TestPostAnswerPushesRebasedHead(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		name     string
		question bool
	}{
		{"questions left", true},
		{"no question", false},
	} {
		h, d := threadsAsked(t)
		h.in.Threads.Threads[0].Question = c.question
		h.asked(d.Ask.Options, "Post")
		h.do(tracker.StepPost, tracker.ResPosted)

		h.in.Tree = "t2"

		h.do(tracker.StepCode, tracker.ResDone).passed().do(tracker.StepReview, tracker.ResClean).do(tracker.StepDraft, tracker.ResDone)
		h.in.ThreadsAt = h.next * 10
		h.asked(d.Ask.Options, "Post")
		h.in.Asks[len(h.in.Asks)-1].Step = h.in.Steps[len(h.in.Steps)-1].ID

		want(t, c.name, &h.in, move{Post, tracker.StepPost})
	}
}

// Ship and threads asks make the step they wait on current; the others leave the newest step.
func TestPartAskRouteCurrent(t *testing.T) {
	t.Parallel()

	two := partS
	two.Rounds = 2

	blocked := part(&two).passed().blockers().passed().blockers()
	blocked.in.RetryStep, blocked.in.RetriedAfter = tracker.StepCode, blocked.next
	blocked.passed().blockers().passed().blockers().passed().blockers().passed().blockers()

	foreign := part(&partFull).reviewed().do(tracker.StepDraft, tracker.ResDone).
		step(tracker.StepShip, tracker.ResPushed, &tracker.Output{Foreign: true})
	threads, _ := threadsAsked(t)

	for _, c := range []struct {
		name    string
		h       *hist
		kind    string
		options []tracker.Option
		current string
	}{
		{"ship", part(&partS).reviewed().do(tracker.StepDraft, tracker.ResDone), AskShip, nil, tracker.StepShip},
		{"threads", threads, AskThreads, nil, tracker.StepTeamReview},
		{"done", foreign, AskDone, nil, tracker.StepShip},
		{"blocked", blocked, AskBlocked, nil, tracker.StepReview},
		{"cap", part(&partS).reviewed(), AskCap, capOptions(), tracker.StepReview},
	} {
		in, options := &c.h.in, c.options

		if options == nil {
			d := Next(in)
			if d.Kind != AskUser || d.Ask.Kind != c.kind {
				t.Fatalf("%s: %+v, want an ask of kind %s", c.name, d, c.kind)
			}

			options = d.Ask.Options
		}

		asks := []tracker.Ask{{ID: 1, Options: options}}

		var current []string

		for _, rs := range tracker.RouteOf(tracker.KindPart, &in.Item.Shape, tracker.StateAsking, in.Steps, asks) {
			if rs.Status == tracker.RouteCurrent {
				current = append(current, rs.Step)
			}
		}

		if !slices.Equal(current, []string{c.current}) {
			t.Errorf("%s ask: current steps %v, want [%s]", c.name, current, c.current)
		}
	}
}

// resorted stores the leader's new sort after the Rework answer.
func resorted(h *hist) {
	h.in.Threads = &tracker.Threads{Threads: []tracker.Thread{{ID: "d1", Fix: true}}}
	h.in.ThreadsAt = h.in.Asks[len(h.in.Asks)-1].Answered + 1
}

// A Rework goes to the leader's sort; the code round then redrafts the replies before the ask comes back.
func TestThreadsReworkRedraftsReplies(t *testing.T) {
	t.Parallel()

	h, d := threadsAsked(t)
	h.asked(d.Ask.Options, "Rework")
	want(t, "rework is sorted again", &h.in, move{Leader, ""})

	resorted(h)
	want(t, "the fix is coded", &h.in, move{Launch, tracker.StepCode})

	h.in.Tree = "t2"

	h.do(tracker.StepCode, tracker.ResDone).do(tracker.StepChecks, tracker.ResPassed)
	want(t, "the change is reviewed", &h.in, move{Launch, tracker.StepReview})

	h.do(tracker.StepReview, tracker.ResClean)
	want(t, "the replies are drafted again", &h.in, move{Launch, tracker.StepDraft})

	h.do(tracker.StepDraft, tracker.ResDone)

	if d = Next(&h.in); d.Kind != AskUser || d.Ask.Kind != AskThreads {
		t.Errorf("the redrafted replies are asked: %+v", d)
	}
}

// A code round that changed nothing redrafts once, then asks.
func TestThreadsIdleReworkRedraftsOnce(t *testing.T) {
	t.Parallel()

	h, d := threadsAsked(t)
	h.asked(d.Ask.Options, "Rework")
	resorted(h)
	h.do(tracker.StepCode, tracker.ResDone).do(tracker.StepChecks, tracker.ResPassed)
	want(t, "an idle round redrafts", &h.in, move{Launch, tracker.StepDraft})

	h.do(tracker.StepDraft, tracker.ResDone)

	if d = Next(&h.in); d.Kind != AskUser || d.Ask.Kind != AskThreads {
		t.Errorf("asked again without another draft: %+v", d)
	}
}

// A code round after a pushed ship redrafts the MR texts before the Ship ask.
func TestPartFinishRedraftsAfterShippedRework(t *testing.T) {
	t.Parallel()

	h := part(&partFull).shippedOnce().do(tracker.StepCI, tracker.ResPassed).do(tracker.StepCode, tracker.ResDone)
	h.in.Tree = "t2"

	h.passed().do(tracker.StepReview, tracker.ResClean)
	want(t, "the texts are redrafted", &h.in, move{Launch, tracker.StepDraft})

	h.do(tracker.StepDraft, tracker.ResDone)

	if d := Next(&h.in); d.Kind != AskUser || d.Ask.Kind != AskShip {
		t.Errorf("the redrafted texts are asked once: %+v", d)
	}
}

func TestPartFinishRedraftsBeforeShip(t *testing.T) {
	t.Parallel()

	h := part(&partS).reviewed().do(tracker.StepDraft, tracker.ResDone).do(tracker.StepCode, tracker.ResDone)
	h.in.Tree = "t2"

	h.passed().do(tracker.StepReview, tracker.ResClean)
	want(t, "an unshipped part redrafts", &h.in, move{Launch, tracker.StepDraft})

	h.do(tracker.StepDraft, tracker.ResDone)

	if d := Next(&h.in); d.Kind != AskUser || d.Ask.Kind != AskShip {
		t.Errorf("the redrafted texts are asked once: %+v", d)
	}
}

func failedPushes(t *testing.T, h *hist) {
	t.Helper()

	for _, step := range []string{tracker.StepPost, tracker.StepShip} {
		h.do(step, tracker.ResFailed)

		if !Unpushed(h.in.Steps) {
			t.Errorf("a failed %s leaves the new tree pushed", step)
		}
	}
}

func TestUnpushedAfterThreadsCode(t *testing.T) {
	t.Parallel()

	h := part(&partFull)
	if Unpushed(h.in.Steps) {
		t.Error("no code step is unpushed")
	}

	h.shippedOnce()

	if Unpushed(h.in.Steps) {
		t.Error("a shipped tree is unpushed")
	}

	for _, res := range []string{tracker.ResBlocked, tracker.ResDone} {
		h.do(tracker.StepCode, res)

		if Unpushed(h.in.Steps) {
			t.Errorf("a %s code round on the shipped tree is unpushed", res)
		}
	}

	h.in.Tree = "t2"
	h.do(tracker.StepCode, tracker.ResBlocked)

	if !Unpushed(h.in.Steps) {
		t.Error("a blocked code round on a new tree is pushed")
	}

	h.do(tracker.StepCode, tracker.ResBlocked)

	if !Unpushed(h.in.Steps) {
		t.Error("a changed tree is pushed after an idle round")
	}

	failedPushes(t, h)
	h.do(tracker.StepPost, tracker.ResPosted)

	if Unpushed(h.in.Steps) {
		t.Error("a post after the code step is unpushed")
	}

	h.in.Tree = "t3"
	h.do(tracker.StepCode, tracker.ResDone)

	if !Unpushed(h.in.Steps) {
		t.Error("a code round with a new tree after the post is pushed")
	}

	failedPushes(t, h)
	h.do(tracker.StepShip, tracker.ResPushed)

	if Unpushed(h.in.Steps) {
		t.Error("a ship after the code step is unpushed")
	}

	h.do(tracker.StepCode, tracker.ResDone)
	h.in.Tree = "t4"
	h.do(tracker.StepChecks, tracker.ResPassed)

	if !Unpushed(h.in.Steps) {
		t.Error("a tree changed after an idle code round is pushed")
	}
}

// A ship that pushed off GitLab asks for Done instead of awaiting CI; an ordinary push still awaits it.
func TestPartForeignShip(t *testing.T) {
	t.Parallel()

	foreign := func() *hist {
		return part(&partFull).reviewed().do(tracker.StepDraft, tracker.ResDone).
			step(tracker.StepShip, tracker.ResPushed, &tracker.Output{Foreign: true})
	}

	h := foreign()
	d := Next(&h.in)

	if d.Kind != AskUser || d.Ask == nil || d.Ask.Kind != AskDone {
		t.Fatalf("a foreign push asks Done: %+v", d)
	}

	for _, c := range []struct {
		key  string
		want move
	}{
		{"Done", move{Done, ""}},
		{"Rework", move{Launch, tracker.StepCode}},
		{"Drop", move{Drop, ""}},
	} {
		want(t, c.key, &foreign().asked(d.Ask.Options, c.key).in, c.want)
	}

	want(t, "the unanswered ask holds", &h.asked(d.Ask.Options, "").in, move{Hold, ""})
	want(t, "an ordinary push awaits CI", &part(&partFull).shippedOnce().in, move{Await, tracker.StepCI})
}

// A skipped step moves the part on as if it passed, with its shape flag off.
func TestPartAfterSkip(t *testing.T) {
	t.Parallel()

	noTeam := partFull
	noTeam.TeamReview = false
	noRollout := partFull
	noRollout.Rollout = false
	bare := partS

	for _, c := range []struct {
		name string
		h    *hist
		want move
	}{
		{"a skipped review drafts", part(&bare).passed().do(tracker.StepReview, tracker.ResSkipped), move{Launch, tracker.StepDraft}},
		{"a skipped make drafts", part(&bare).reviewed().do(tracker.StepMake, tracker.ResSkipped), move{Launch, tracker.StepDraft}},
		{"a skipped ci awaits the team review", part(&partFull).shippedOnce().do(tracker.StepCI, tracker.ResSkipped),
			move{Await, tracker.StepTeamReview}},
		{"a skipped ci awaits the merge", part(&bare).shippedOnce().do(tracker.StepCI, tracker.ResSkipped),
			move{Await, tracker.StepMerged}},
		{"a skipped team review awaits the merge", part(&noTeam).shippedOnce().do(tracker.StepCI, tracker.ResPassed).
			do(tracker.StepTeamReview, tracker.ResSkipped), move{Await, tracker.StepMerged}},
		{"a skipped rollout is done", part(&noRollout).shippedOnce().do(tracker.StepMerged, tracker.ResMerged).
			do(tracker.StepRollout, tracker.ResSkipped), move{Done, ""}},
		{"posted replies go to the merge without a team review", part(&noTeam).shippedOnce().do(tracker.StepCI, tracker.ResPassed).
			do(tracker.StepTeamReview, tracker.ResThreads).do(tracker.StepPost, tracker.ResPosted), move{Await, tracker.StepMerged}},
	} {
		want(t, c.name, &c.h.in, c.want)
	}
}

// With the team review skipped, sorted threads wait for no replies.
func TestPartSkipTeamReviewOff(t *testing.T) {
	t.Parallel()

	noTeam := partFull
	noTeam.TeamReview = false

	h := part(&noTeam).shippedOnce().do(tracker.StepCI, tracker.ResPassed).do(tracker.StepTeamReview, tracker.ResThreads)
	h.in.Threads, h.in.ThreadsAt = &tracker.Threads{Threads: []tracker.Thread{{ID: "d1", Fix: true}}}, h.next*10+5
	h.in.Tree = "t2"

	h.do(tracker.StepCode, tracker.ResDone).do(tracker.StepChecks, tracker.ResPassed).do(tracker.StepReview, tracker.ResClean)
	want(t, "a fix round redrafts the texts", &h.in, move{Launch, tracker.StepDraft})

	h.do(tracker.StepDraft, tracker.ResDone)

	if d := Next(&h.in); d.Kind != AskUser || d.Ask.Kind != AskShip {
		t.Errorf("a fix round without a team review: %+v, want the ship ask", d)
	}
}

// A later code round runs no review or make the user skipped.
func TestPartSkipLaterRound(t *testing.T) {
	t.Parallel()

	noReview := partS
	noReview.Review = tracker.ReviewNone

	h := part(&noReview).passed().do(tracker.StepReview, tracker.ResSkipped).do(tracker.StepDraft, tracker.ResDone)
	h.in.Tree = "t2"

	h.do(tracker.StepCode, tracker.ResDone).do(tracker.StepChecks, tracker.ResPassed)
	want(t, "no review in the next round", &h.in, move{Launch, tracker.StepDraft})

	noMake := noReview
	noMake.Make = false

	m := part(&noMake).passed().do(tracker.StepMake, tracker.ResSkipped).do(tracker.StepDraft, tracker.ResDone)
	m.in.Tree = "t2"

	m.do(tracker.StepCode, tracker.ResDone).do(tracker.StepChecks, tracker.ResPassed)
	want(t, "no make in the next round", &m.in, move{Launch, tracker.StepDraft})

	noRollout := partFull
	noRollout.Rollout = false

	o := part(&noRollout).shippedOnce().do(tracker.StepCI, tracker.ResPassed).do(tracker.StepMerged, tracker.ResMerged)
	want(t, "no rollout after the merge", &o.in, move{Done, ""})

	c := part(&partFull).shippedOnce().do(tracker.StepCI, tracker.ResSkipped)
	c.in.Tree = "t2"

	c.do(tracker.StepCode, tracker.ResDone).do(tracker.StepChecks, tracker.ResPassed).do(tracker.StepReview, tracker.ResClean)
	want(t, "a ci skipped earlier redrafts", &c.in, move{Launch, tracker.StepDraft})

	c.do(tracker.StepDraft, tracker.ResDone)
	want(t, "then asks to ship again", &c.in, move{AskUser, ""})

	c.do(tracker.StepShip, tracker.ResPushed)
	want(t, "the next ship waits for ci again", &c.in, move{Await, tracker.StepCI})
}

// A retry of code or plan after a stopped ci or team review launches that step; while the wait is open it holds.
func TestPartRetryAfterStoppedWait(t *testing.T) {
	t.Parallel()

	for _, wait := range []string{tracker.StepCI, tracker.StepTeamReview, tracker.StepMerged} {
		for _, retry := range []string{tracker.StepCode, tracker.StepPlan} {
			h := part(&partFull).shippedOnce()
			if wait != tracker.StepCI {
				h.do(tracker.StepCI, tracker.ResPassed)
			}

			id := h.next + 1
			h.in.Steps = append(h.in.Steps, tracker.Step{ID: id, Step: wait, Started: id * 10})
			h.in.RetryStep, h.in.RetriedAfter = retry, id

			want(t, "open "+wait+" before "+retry, &h.in, move{Hold, ""})

			h.in.Steps[len(h.in.Steps)-1].Ended = id*10 + 1
			h.in.Steps[len(h.in.Steps)-1].Result = tracker.ResStopped

			want(t, "stopped "+wait+" before "+retry, &h.in, move{Launch, retry})
		}
	}

	for _, stopped := range []string{tracker.StepTeamReview, tracker.StepMerged} {
		h := part(&partFull).shippedOnce().do(tracker.StepCI, tracker.ResPassed).do(stopped, tracker.ResStopped)
		h.in.RetryStep, h.in.RetriedAfter = tracker.StepCode, h.next
		h.in.Tree = "t2"

		h.do(tracker.StepCode, tracker.ResDone).do(tracker.StepChecks, tracker.ResPassed).do(tracker.StepReview, tracker.ResClean)
		want(t, "the code round after a stopped "+stopped+" redrafts", &h.in, move{Launch, tracker.StepDraft})

		h.do(tracker.StepDraft, tracker.ResDone)

		if d := Next(&h.in); d.Kind != AskUser || d.Ask.Kind != AskShip {
			t.Errorf("the code round after a stopped %s: %+v, want the ship ask", stopped, d)
		}
	}
}

// A part waiting on its deps, or not yet taken, holds.
func TestPartDepWaitsHolds(t *testing.T) {
	t.Parallel()

	for _, st := range []tracker.State{tracker.StateWaiting, tracker.StateNew} {
		h := part(&partS)
		h.in.Item.State, h.in.Item.Waiting = st, tracker.Waiting{}

		if st == tracker.StateWaiting {
			h.in.Item.Waiting = tracker.Waiting{Reason: tracker.WaitDep, Ref: "#1"}
		}

		if d := Next(&h.in); d.Kind != Hold {
			t.Errorf("%s: %+v", st, d)
		}
	}
}

func (h *hist) reviewed2(findings ...contract.Finding) {
	h.passed().step(tracker.StepReview, tracker.ResFindings, &tracker.Output{Findings: findings})
}

func TestPartCodeOutsidePlan(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		name   string
		h      *hist
		kind   string
		step   string
		reason string
	}{
		{"unplanned file goes back to code", part(&partFull).codeOutside("x.go"), Launch, tracker.StepCode, ""},
		{"planned files go to checks", part(&partFull).do(tracker.StepCode, tracker.ResDone), Launch, tracker.StepChecks, ""},
		{"same file twice goes to the leader", part(&partFull).codeOutside("x.go").codeOutside("x.go", "y.go"), Leader, "",
			"code left files outside the plan again: x.go; retry plan with these paths, or retry code to revert them"},
		{"another file launches code again", part(&partFull).codeOutside("x.go").codeOutside("y.go"), Launch, tracker.StepCode, ""},
		{"checks between rounds start over", part(&partFull).codeOutside("x.go").do(tracker.StepChecks, tracker.ResFailed).
			codeOutside("x.go"), Launch, tracker.StepCode, ""},
	} {
		d := Next(&c.h.in)

		if d.Kind != c.kind || d.Step != c.step || d.Reason != c.reason {
			t.Errorf("%s: %+v", c.name, d)
		}
	}
}

// Plan-check blockers alone name their paths in the leader's reason; any other blocker keeps the plain reason.
func TestPlanCheckBlockersNameThePaths(t *testing.T) {
	t.Parallel()

	two := partS
	two.Rounds = 2

	outside := func(path string) contract.Finding {
		return contract.Finding{Check: contract.CheckPlan, Severity: contract.SeverityBlocker, Path: path, Text: "outside the plan"}
	}
	other := contract.Finding{Check: "correctness", Severity: contract.SeverityBlocker, Text: "nil deref"}
	paths := "review still blocked after 2 rounds; only plan-check blockers (a.go, b.go): " +
		"retry plan with these paths in text, or retry code to revert them"

	h := part(&two)
	for range 2 {
		h.reviewed2(outside("a.go"), outside("b.go"), outside("a.go"))
	}

	if d := Next(&h.in); d.Kind != Leader || d.Reason != paths {
		t.Fatalf("leader rung: %+v", d)
	}

	for range 2 {
		h.reviewed2(outside("a.go"), outside("b.go"))
	}

	if d := Next(&h.in); d.Kind != Leader || d.Reason != paths+"; "+AskSage {
		t.Fatalf("sage rung: %+v", d)
	}

	mixed := part(&two)
	for range 2 {
		mixed.reviewed2(outside("a.go"), other)
	}

	if d := Next(&mixed.in); d.Kind != Leader || d.Reason != "review still blocked after 2 rounds" {
		t.Fatalf("mixed blockers: %+v", d)
	}
}

// Blocked rounds climb: the leader, the leader with the sage, then the user, whose answer starts the climb again.
func TestPartLadder(t *testing.T) {
	t.Parallel()

	two := partS
	two.Rounds = 2

	h := part(&two).passed().blockers()
	want(t, "a round under the cap recodes", &h.in, move{Launch, tracker.StepCode})

	h.passed().blockers()

	d := Next(&h.in)
	if d.Kind != Leader || strings.HasSuffix(d.Reason, AskSage) {
		t.Fatalf("first rung is the leader alone: %+v", d)
	}

	h.in.RetryStep, h.in.RetriedAfter = tracker.StepCode, h.next
	want(t, "the leader's retry recodes", &h.in, move{Launch, tracker.StepCode})

	h.passed().blockers().passed().blockers()

	if d = Next(&h.in); d.Kind != Leader || !strings.HasSuffix(d.Reason, AskSage) {
		t.Fatalf("second rung asks the sage: %+v", d)
	}

	h.passed().blockers().passed().blockers()

	if d = Next(&h.in); d.Kind != AskUser || d.Ask.Kind != AskBlocked || len(d.Dispute) == 0 {
		t.Fatalf("third rung asks the user: %+v", d)
	}

	shipIt := *h
	shipIt.in.Asks = slices.Clone(h.in.Asks)
	shipIt.asked(d.Ask.Options, "Ship")
	want(t, "shipping with blockers drafts", &shipIt.in, move{Launch, tracker.StepDraft})

	h.asked(d.Ask.Options, keyRework)
	want(t, "a rework recodes", &h.in, move{Launch, tracker.StepCode})

	h.passed().blockers().passed().blockers()

	if d = Next(&h.in); d.Kind != Leader || strings.HasSuffix(d.Reason, AskSage) {
		t.Errorf("after the user's answer the climb restarts: %+v", d)
	}
}

// A code round that left the tree as it was and only proposed files waits for the user until none is open.
func TestPartWaitsForProposals(t *testing.T) {
	t.Parallel()

	coded := func(h *hist, proposals int) *hist {
		h.do(tracker.StepCode, tracker.ResDone)
		h.in.Proposals = proposals

		return h
	}

	empty := func() *hist {
		h := part(&partS)
		h.in.Tree = tracker.TreeEmpty

		return h
	}

	want(t, "an empty first round with proposals waits", &coded(empty(), 1).in, move{Wait, ""})
	want(t, "an empty first round without proposals checks", &coded(empty(), 0).in, move{Launch, tracker.StepChecks})
	want(t, "an idle round after committed ones waits", &coded(part(&partS).passed().blockers(), 2).in, move{Wait, ""})

	moved := part(&partS).passed().blockers()
	moved.in.Tree = "t2"
	want(t, "a round that changed the tree and left a proposal waits", &coded(moved, 1).in, move{Wait, ""})

	moveTree := func() *hist {
		h := coded(empty(), 0)
		h.in.Tree = "t2"

		return h
	}
	apply := func() *hist {
		h := moveTree()
		h.in.AppliedAt = h.in.Steps[len(h.in.Steps)-1].Started + 1

		return h
	}

	want(t, "an applied proposal goes to checks", &apply().in, move{Launch, tracker.StepChecks})
	want(t, "a moved tree with nothing applied goes to code", &moveTree().in, move{Launch, tracker.StepCode})

	both := apply()
	both.in.RejectedAt = both.in.AppliedAt
	want(t, "a rejection beside an apply goes to code", &both.in, move{Launch, tracker.StepCode})

	want(t, "failed checks after an apply go to code", &apply().do(tracker.StepChecks, tracker.ResFailed).in,
		move{Launch, tracker.StepCode})

	rejected := coded(empty(), 0)
	rejected.in.RejectedAt = rejected.in.Steps[len(rejected.in.Steps)-1].Ended + 1
	want(t, "a rejected proposal with nothing else goes to the leader", &rejected.in, move{Leader, ""})

	old := coded(empty(), 0)
	old.in.RejectedAt = 1
	want(t, "a rejection before the round checks", &old.in, move{Launch, tracker.StepChecks})

	waiting := coded(empty(), 1)
	waiting.in.Item.State, waiting.in.Item.Waiting = tracker.StateWaiting,
		tracker.Waiting{Reason: tracker.WaitUserAction, Ref: ReasonProposals}
	want(t, "a waiting part holds", &waiting.in, move{Hold, ""})

	if d := Next(&coded(empty(), 1).in); d.Reason != ReasonProposals {
		t.Errorf("the wait names %q, want %q", d.Reason, ReasonProposals)
	}

	auto := partS
	auto.Ship = tracker.ShipAuto
	drafted := func(sh *tracker.Shape) *hist { return part(sh).reviewed().do(tracker.StepDraft, tracker.ResDone) }

	for name, h := range map[string]*hist{
		"auto ship":     drafted(&auto),
		"Ship ask":      drafted(&partS),
		"failed ship":   drafted(&partS).do(tracker.StepShip, tracker.ResFailed),
		"answered Ship": drafted(&partS).asked(shipOptions(nil), keyShip),
		"answered Post": part(&partFull).shippedOnce().asked(threadsOptions(), keyPost).said("yes, keep it"),
	} {
		h.in.Proposals = 1

		if d := Next(&h.in); d.Kind != Wait || d.Reason != ReasonProposals {
			t.Errorf("%s with a proposal filed after the code step: %+v, want a wait", name, d)
		}
	}
}

func TestNotesOfSkipsAcceptedFindings(t *testing.T) {
	t.Parallel()

	should := contract.Finding{Severity: contract.SeverityShould, Path: "a.go", Line: 10, Text: "read once"}
	nit := contract.Finding{Severity: contract.SeverityNit, Path: "b.go", Line: 3, Text: "rename"}
	h := part(&partS).passed().do(tracker.StepReview, tracker.ResClean)
	h.in.Steps[len(h.in.Steps)-1].Output.Findings = []contract.Finding{should, nit}
	h.in.Steps[len(h.in.Steps)-3].Output.Unmet = []string{"retry budget"}

	if got := notesOf(&h.in); len(got) != 3 {
		t.Fatalf("notes %+v, want the unmet line, should and nit", got)
	}

	moved := should
	moved.Line = 42
	h.in.AcceptedNotes = []contract.Finding{
		moved,
		{Severity: contract.SeverityShould, Text: "not met: retry budget"},
	}

	got := notesOf(&h.in)
	if len(got) != 1 || !contract.SameFinding(&got[0], &nit) {
		t.Errorf("notes %+v, want only the nit", got)
	}
}

func TestPartShipAskCarriesDraftGaps(t *testing.T) {
	t.Parallel()

	auto := partS
	auto.Ship = tracker.ShipAuto
	gap := contract.Finding{Severity: contract.SeverityShould, Text: "a lock set before the deploy stays"}
	gapped := func(h *hist) *hist {
		h.do(tracker.StepDraft, tracker.ResDone)
		h.in.Steps[len(h.in.Steps)-1].Output = tracker.Output{Subject: "Lock payouts", Gaps: []string{gap.Text}}

		return h
	}

	for name, h := range map[string]*hist{
		"auto ship":   gapped(part(&auto).reviewed()),
		"failed ship": gapped(part(&partS).reviewed()).do(tracker.StepShip, tracker.ResFailed),
	} {
		d := Next(&h.in)
		if d.Kind != AskUser || d.Ask.Kind != AskShip || !slices.Contains(d.Notes, gap) {
			t.Errorf("%s: %+v, want a Ship ask with the gap", name, d)
		}
	}

	fixed := gapped(part(&auto).reviewed().do(tracker.StepShip, tracker.ResPushed).do(tracker.StepCI, tracker.ResFailed).reviewed())
	want(t, "the push after a failed CI stays automatic", &fixed.in, move{Ship, tracker.StepShip})

	accepted := gapped(gapped(part(&auto).reviewed()))
	accepted.in.AcceptedNotes = []contract.Finding{gap}
	want(t, "an accepted gap does not hold auto ship", &accepted.in, move{Ship, tracker.StepShip})

	if got := shipNotes(&accepted.in); len(got) != 0 {
		t.Errorf("notes %+v, want the accepted gap gone", got)
	}
}

func TestNotesOfCarriesDropped(t *testing.T) {
	t.Parallel()

	nit := contract.Finding{Severity: contract.SeverityNit, Path: "a.tsx", Line: 4, Text: "gap", Confidence: 70}
	h := part(&partS).passed().do(tracker.StepDesign, tracker.ResClean)
	h.in.Steps[len(h.in.Steps)-1].Output.Dropped = []contract.Finding{nit}

	if got := notesOf(&h.in); len(got) != 1 || got[0] != nit {
		t.Errorf("notes %+v, want the dropped nit", got)
	}

	h.in.AcceptedNotes = []contract.Finding{nit}

	if got := notesOf(&h.in); len(got) != 0 {
		t.Errorf("notes %+v, want the accepted nit gone", got)
	}
}

func TestNotesOfCarriesRouted(t *testing.T) {
	t.Parallel()

	away := contract.Finding{Severity: contract.SeverityNit, Path: "a.md", Line: 19, Text: "no log line", Routed: "docs", Instruction: 7}
	h := part(&partS).passed().do(tracker.StepReview, tracker.ResClean)
	h.in.Steps[len(h.in.Steps)-1].Output.Findings = []contract.Finding{away}
	h.do(tracker.StepReview, tracker.ResClean)

	again := away
	again.Line, again.Instruction = 21, 0
	h.in.AcceptedNotes = []contract.Finding{away}

	for _, later := range [][]contract.Finding{nil, {again}} {
		h.in.Steps[len(h.in.Steps)-1].Output.Findings = later

		want := away
		if later != nil {
			want.Line = 21
		}

		if got := notesOf(&h.in); len(got) != 1 || got[0] != want {
			t.Errorf("notes %+v, want %+v", got, want)
		}

		if d := deltaOf(&h.in); len(d.Findings) != 0 || len(d.Routed) != 1 {
			t.Errorf("delta findings %+v, routed %+v", d.Findings, d.Routed)
		}
	}

	first, second := away, away
	first.Line, second.Line, second.Text = 0, 0, "no index entry"
	h.in.Steps[len(h.in.Steps)-1].Output.Findings = []contract.Finding{first, second}

	if got := routedOf(h.in.Steps[len(h.in.Steps)-1:]); len(got) != 2 {
		t.Errorf("findings without a line merged: %+v", got)
	}
}

// A Ship answer after a team review round with unposted threads posts the replies before the ship.
func TestPartAfterAskShipPostsOpenThreads(t *testing.T) {
	t.Parallel()

	h := part(&partFull).shippedOnce().do(tracker.StepCI, tracker.ResPassed).do(tracker.StepTeamReview, tracker.ResThreads)
	h.in.Threads, h.in.ThreadsAt = &tracker.Threads{Threads: []tracker.Thread{{ID: "d1"}}}, h.next*10+5
	h.do(tracker.StepDraft, tracker.ResDone).asked(shipOptions(nil), keyShip)

	want(t, "Ship posts the open threads", &h.in, move{Post, tracker.StepPost})

	h.in.Threads = nil
	want(t, "unsorted threads go to the leader", &h.in, move{Leader, ""})

	old := part(&partFull).shippedOnce().do(tracker.StepDraft, tracker.ResDone).do(tracker.StepCI, tracker.ResPassed).
		do(tracker.StepTeamReview, tracker.ResThreads)
	old.in.Threads, old.in.ThreadsAt = &tracker.Threads{Threads: []tracker.Thread{{ID: "d1"}}}, old.next*10+5
	old.asked(shipOptions(nil), keyShip)

	want(t, "a draft older than the team review is redrafted", &old.in, move{Launch, tracker.StepDraft})
}

// A code round after a team review with unsorted threads, clean again, goes to the leader, not to the texts or the Ship ask.
func TestPartFinishUnsortedThreadsGoToLeader(t *testing.T) {
	t.Parallel()

	h := part(&partFull).shippedOnce().do(tracker.StepCI, tracker.ResPassed).do(tracker.StepTeamReview, tracker.ResThreads).reviewed()

	want(t, "no sorted threads", &h.in, move{Leader, ""})

	h.in.Threads, h.in.ThreadsAt = &tracker.Threads{Threads: []tracker.Thread{{ID: "d1"}}}, 1

	want(t, "threads sorted before the team review ended", &h.in, move{Leader, ""})
}

func TestThreadsUnpostedSkipsStopped(t *testing.T) {
	t.Parallel()

	h := part(&partFull).shippedOnce().do(tracker.StepCI, tracker.ResPassed).do(tracker.StepTeamReview, tracker.ResThreads)

	h.do(tracker.StepTeamReview, tracker.ResStopped).reviewed()

	if !threadsUnposted(&h.in) {
		t.Fatal("a stopped team review hid the threads of the round before it")
	}

	want(t, "stopped after threads", &h.in, move{Leader, ""})

	h.do(tracker.StepTeamReview, tracker.ResApproved)

	if threadsUnposted(&h.in) {
		t.Error("an approved team review left the threads unposted")
	}
}

// A part's check_fails is its own, apart from an issue's.
func TestPartCheckFailsFromItsLimits(t *testing.T) {
	t.Parallel()

	cfg := DefaultConfig()
	cfg.Issues.CheckFails, cfg.Parts.CheckFails = 5, 1

	mk := partS
	mk.Make = true

	h := part(&mk).reviewed().do(tracker.StepMake, tracker.ResFailed)

	h.in.Limits = cfg.For(tracker.KindPart)
	want(t, "one failed make hands a part over", &h.in, move{Leader, ""})

	h.in.Limits = cfg.For(tracker.KindIssue)
	want(t, "an issue's limit does not apply to a part", &h.in, move{Launch, tracker.StepCode})
}
