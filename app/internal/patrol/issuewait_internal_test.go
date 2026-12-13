package patrol

import (
	"testing"

	"patrol/internal/tracker"
)

func TestWaitOf(t *testing.T) {
	t.Parallel()

	view := func(state tracker.State, queue int) *tracker.ItemView {
		return &tracker.ItemView{State: state, Queue: queue}
	}

	decided := func(c *tracker.ItemView, reason string) *tracker.ItemView {
		c.Decided = &tracker.Decided{Step: tracker.StepCode, Reason: reason, At: 1}

		return c
	}

	startedQueued := func(queue int) *tracker.ItemView {
		c := view(tracker.StateGroomed, queue)
		c.Run = tracker.RunStart

		return c
	}

	dep := view(tracker.StateWaiting, 0)
	dep.Waiting = tracker.Waiting{Reason: tracker.WaitDep, Ref: "#4"}

	const slotReason = "the code step waits for a slot: 2 of 2 busy, held by #1, #2"

	slot := decided(view(tracker.StateWorking, 0), slotReason)
	slot.SlotWait, slot.NextStep = true, tracker.StepCode

	running := decided(view(tracker.StateWorking, 0), "a step runs")
	running.Steps = []tracker.Step{{Step: tracker.StepCode}}

	barred := view(tracker.StateGroomed, 1)
	barred.HeldFor = []int64{104}

	barredWorking := decided(view(tracker.StateWorking, 0), "held for the breakage #104")
	barredWorking.HeldFor = []int64{104}

	waiter := view(tracker.StateWaiting, 1)
	waiter.Waiting = tracker.Waiting{Reason: tracker.WaitSlot}
	decided(waiter, "waits for a slot: 2 of 2 busy, held by #1, #2")

	userAction := decided(view(tracker.StateWaiting, 0), "waits for the user's action: apply the proposal")
	userAction.Waiting = tracker.Waiting{Reason: tracker.WaitUserAction, Ref: "apply the proposal"}

	approval := func(state tracker.State, bind, by string) *tracker.ItemView {
		c := view(state, 1)
		c.Approvals = []tracker.Approval{{Bind: bind, By: by, Open: true}}

		return c
	}
	guarded := decided(approval(tracker.StateWorking, "before:code", "guard"), "waits for guard's approval before code")
	barredGuarded := approval(tracker.StateGroomed, tracker.BindAfterGroom, "guard")
	barredGuarded.HeldFor = []int64{104}
	handed := decided(approval(tracker.StateWorking, "before:code", "guard"), "waits for guard's approval before code")
	handed.Approvals[0].Handed = true

	building := decided(view(tracker.StateWorking, 0), "patrol works on its worktree outside the tick")
	building.Preparing = tracker.StepDesign

	for _, tc := range []struct {
		c    *tracker.ItemView
		s    issueSlots
		want string
	}{
		{building, issueSlots{limit: 2}, "builds the preview before the design step"},
		{slot, issueSlots{limit: 2, busy: 2}, slotReason},
		{running, issueSlots{limit: 2}, ""},
		{barredWorking, issueSlots{limit: 2}, "held for the breakage #104"},
		{waiter, issueSlots{limit: 2, busy: 2}, "waits for a slot: 2 of 2 busy, held by #1, #2"},
		{guarded, issueSlots{limit: 2}, "waits for guard's approval before code"},
		{handed, issueSlots{limit: 2}, ""},
		{userAction, issueSlots{limit: 2}, ""},
		{view(tracker.StateWorking, 0), issueSlots{limit: 2}, ""},
		{decided(view(tracker.StateAsking, 0), "asks the user: a question"), issueSlots{limit: 2}, ""},
		{barred, issueSlots{limit: 2, busy: 2, mainRed: true}, "held until breakage #104 lands"},
		{approval(tracker.StateGroomed, tracker.BindAfterGroom, "guard"), issueSlots{limit: 2}, "waits for guard's approval after groom"},
		{barredGuarded, issueSlots{limit: 2}, "held until breakage #104 lands"},
		{dep, issueSlots{limit: 2}, "waits for #4 to land"},
		{view(tracker.StateGroomed, 2), issueSlots{limit: 2, paused: true}, "the steward's intake is off · 2 in the queue"},
		{view(tracker.StateGroomed, 1), issueSlots{limit: 2, busy: 2}, "every slot is busy: 2 of 2 · 1 in the queue"},
		{view(tracker.StateGroomed, 0), issueSlots{limit: 2, mainRed: true}, "main fails its checks: only the issue that fixes main is taken"},
		{startedQueued(2), issueSlots{limit: 2, busy: 2, paused: true}, "started by you: next free slot"},
		{startedQueued(1), issueSlots{limit: 2, busy: 2}, "started by you: next free slot"},
		{startedQueued(0), issueSlots{limit: 2, paused: true}, "the steward's intake is off"},
	} {
		if got := waitOf(tc.c, &tc.s); got != tc.want {
			t.Errorf("waitOf(%s) = %q, want %q", tc.c.State, got, tc.want)
		}
	}
}

func TestWaitingWaitMarksVerified(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		ref     string
		unbuilt []int64
		want    string
	}{
		{"#4 #7 #2", nil, "waits for #2, #7 to be done, #4 to land"},
		{"#7", nil, "waits for #7 to be done"},
		{"#9 #2 #7", nil, "waits for #2, #7, #9 to be done"},
		{"#9 #2", nil, "waits for #2, #9 to land"},
		{"#7", []int64{7}, "waits for a reload that runs #7"},
		{"#9 #7", []int64{9, 7}, "waits for a reload that runs #7, #9"},
		{"#7 #4 #2", []int64{7}, "waits for #2 to be done, #4 to land, a reload that runs #7"},
	} {
		c := &tracker.ItemView{
			State:    tracker.StateWaiting,
			Waiting:  tracker.Waiting{Reason: tracker.WaitDep, Ref: tc.ref},
			Verified: []int64{7, 2, 9},
		}
		if tc.ref == "#4 #7 #2" || tc.ref == "#7 #4 #2" {
			c.Verified = []int64{7, 2}
		}

		if tc.ref == "#9 #2" {
			c.Verified = nil
		}

		if got := waitingWait(c, &issueSlots{limit: 2, unbuilt: tc.unbuilt}); got != tc.want {
			t.Errorf("waitingWait(%q) = %q, want %q", tc.ref, got, tc.want)
		}
	}
}

func TestMainMoves(t *testing.T) {
	t.Parallel()

	c := &tracker.ItemView{Attempt: 1, Steps: []tracker.Step{
		{Attempt: 0, Base: "x"}, {Attempt: 1, Base: "a"}, {Attempt: 1}, {Attempt: 1, Base: "b"}, {Attempt: 1, Base: "b"},
	}}

	if n, behind := mainMoves(c, "c"); n != 1 || !behind {
		t.Errorf("mainMoves = %d, %t; want 1, true", n, behind)
	}

	if _, behind := mainMoves(c, "b"); behind {
		t.Error("behind on main's own commit")
	}
}
