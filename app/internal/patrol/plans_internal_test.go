package patrol

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"patrol/internal/leader"
	"patrol/internal/sandboxset"
	"patrol/internal/tracker"
	"patrol/internal/web"
)

func TestPlanWaits(t *testing.T) {
	t.Parallel()

	view := func(state tracker.State, edit func(v *tracker.ItemView)) *tracker.ItemView {
		v := &tracker.ItemView{State: state}
		if edit != nil {
			edit(v)
		}

		v.Wait = waitOf(v, &issueSlots{limit: 2, busy: 2})

		return v
	}

	dep := tracker.Waiting{Reason: tracker.WaitDep, Ref: "#4 #5"}
	check := func(id, due int64, agent string) tracker.Action {
		return tracker.Action{ID: id, Bind: tracker.BindAfterLand, State: bindOpen, Due: due, Agent: agent, Text: "read the log\nof today"}
	}

	for name, tc := range map[string]struct {
		v    *tracker.ItemView
		want *web.PlanWait
	}{
		"ask before a dep": {view(tracker.StateWaiting, func(v *tracker.ItemView) {
			v.Waiting, v.Asks = dep, []tracker.Ask{{ID: 6, Answered: 1}, {ID: 7, Question: "Which one?\nThis or that"}}
		}), &web.PlanWait{Kind: web.PlanWaitUser, Ask: 7, Text: "Which one?"}},
		"approval": {view(tracker.StateWorking, func(v *tracker.ItemView) {
			v.Asks = []tracker.Ask{{ID: 8, Question: "Approve?"}}
			v.Approvals = []tracker.Approval{{Bind: "before:code", By: tracker.ApproveUser, Open: true, Ask: 8}}
		}), &web.PlanWait{Kind: web.PlanWaitUser, Ask: 8, Text: "approval before code"}},
		"files to apply": {view(tracker.StateWaiting, func(v *tracker.ItemView) {
			v.Waiting = tracker.Waiting{Reason: tracker.WaitUserAction, Ref: tracker.RefProposals}
		}), &web.PlanWait{Kind: web.PlanWaitUser, Text: "the proposals to be applied"}},
		"the check due first": {view(tracker.StateLanded, func(v *tracker.ItemView) {
			v.Actions = []tracker.Action{check(1, 0, "guard"), check(2, 90, "guard"), check(3, 50, "keeper")}
		}), &web.PlanWait{Kind: web.PlanWaitCheck, Text: "check after land", Due: 50, Agent: "keeper"}},
		"a check handed to the user": {view(tracker.StateLanded, func(v *tracker.ItemView) {
			v.Actions = []tracker.Action{check(1, 50, "guard"), check(2, 90, "")}
		}), &web.PlanWait{Kind: web.PlanWaitUser, Ask: 2, Text: "read the log"}},
		"dep": {view(tracker.StateWaiting, func(v *tracker.ItemView) { v.Waiting = dep }),
			&web.PlanWait{Kind: web.PlanWaitIssue, Text: "waits for #4, #5 to land", Issues: []int64{4, 5}}},
		"breakage": {view(tracker.StateGroomed, func(v *tracker.ItemView) { v.HeldFor = []int64{9} }),
			&web.PlanWait{Kind: web.PlanWaitIssue, Text: "held until breakage #9 lands", Issues: []int64{9}}},
		"queue": {view(tracker.StateGroomed, nil), &web.PlanWait{Kind: web.PlanWaitSlot, Text: "every slot is busy: 2 of 2"}},
		"slot of a step": {view(tracker.StateWorking, func(v *tracker.ItemView) {
			v.SlotWait, v.Decided = true, &tracker.Decided{Reason: "the code step waits for a slot"}
		}), &web.PlanWait{Kind: web.PlanWaitSlot, Text: "the code step waits for a slot"}},
		"an agent's approval": {view(tracker.StateGroomed, func(v *tracker.ItemView) {
			v.Approvals = []tracker.Approval{{Bind: tracker.BindAfterGroom, By: "guard", Open: true}}
		}), &web.PlanWait{Kind: web.PlanWaitOther, Text: "waits for guard's approval after groom"}},
		"moving": {view(tracker.StateWorking, nil), nil},
	} {
		if got := planWait(tc.v); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: wait %+v, want %+v", name, got, tc.want)
		}
	}
}

// keepPlan writes a plan file of agent, last changed at at.
func keepPlan(t *testing.T, p *Patrol, agent, slug, text string, at int64) {
	t.Helper()

	file := filepath.Join(p.paths.Root, sandboxset.PlansDir(agent), slug+".md")

	noErr(t, os.MkdirAll(filepath.Dir(file), 0o755))
	noErr(t, os.WriteFile(file, []byte(text), 0o600))
	noErr(t, os.Chtimes(file, time.Unix(at, 0), time.Unix(at, 0)))
}

func TestPlansOrderAndCount(t *testing.T) {
	t.Parallel()

	p, ctx := stewardPatrol(t), t.Context()

	keepPlan(t, p, "keeper", "shut", "State: closed\n", 10)
	keepPlan(t, p, "keeper", "later", "State: postponed\nUntil: #12 lands.\n", 20)
	keepPlan(t, p, "keeper", "fresh", "State: open\n", 5000)
	keepPlan(t, p, "guard", "old", "Goal: one thing. Two.\n\n## 9. Unfiled\n\nWaits: item 2\n\n## 8. Decided\n\nClosed: no gain\n\n"+
		"## 1. One\n\nClosed: not so, the issue is open\n\n## 7. Pruned\n\n- State: filed #900\n\n## 6. With 2\n\nFiled: #2\n", 9000)

	at := func(id, updated int64) {
		_, err := p.db.ExecContext(ctx, `UPDATE item SET updated = ? WHERE id = ?`, updated, id)
		noErr(t, err)
	}

	for n, state := range []tracker.State{tracker.StateNew, tracker.StateDone, tracker.StateWontfix, tracker.StateLanded, tracker.StateLanded} {
		id := filePlanItem(t, p, "guard", "old "+string(rune('1'+n)), state)
		if id != int64(n+1) {
			t.Fatalf("issue %d, want %d", id, n+1)
		}

		if n == 4 {
			_, err := p.areaRuns().AddItemCheck(ctx, id, 0, "guard", &tracker.StepAsk{Text: "read it", Bind: tracker.BindAfterLand})
			noErr(t, err)
		}

		at(id, int64(100+n))
	}

	// An issue closed before the board's window keeps its state.
	_, err := p.db.ExecContext(ctx, `UPDATE item SET closed = 1 WHERE id = 2`)
	noErr(t, err)

	plans, err := p.Plans(ctx)
	noErr(t, err)

	order := make([]string, 0, len(plans))
	for i := range plans {
		order = append(order, plans[i].Slug)
	}

	if want := []string{"old", "fresh", "later", "shut"}; !reflect.DeepEqual(order, want) {
		t.Fatalf("order %q, want %q", order, want)
	}

	if got := plans[2].Until; got != "#12 lands" {
		t.Errorf("until of the postponed plan %q", got)
	}

	old := plans[0]
	if old.Goal != "one thing" || old.At != 104 || old.Closed != 6 || old.Total != 9 {
		t.Errorf("plan %+v, want its goal, the newest update 104 and 6 of 9 closed", old)
	}

	type row struct {
		n, title string
		issue    int64
		state    string
		done     bool
		closed   string
		wait     web.PlanWaitKind
	}

	got := make([]row, 0, len(old.Items))

	for _, e := range old.Items {
		r := row{e.N, e.Title, e.Issue, e.State, e.Done, e.Closed, ""}
		if e.Wait != nil {
			r.wait = e.Wait.Kind
		}

		got = append(got, r)
	}

	want := []row{
		{"1", "One", 1, "new", false, "", ""},
		{"2", "guard old 2", 2, "done", true, "", ""},
		{"3", "guard old 3", 3, "wontfix", true, "", ""},
		{"4", "guard old 4", 4, "landed", true, "", ""},
		{"5", "guard old 5", 5, "landed", false, "", web.PlanWaitCheck},
		{"6", "With 2", 2, "done", true, "", ""},
		{"7", "Pruned", 0, "", true, "#900 settled", ""},
		{"8", "Decided", 0, "", true, "no gain", ""},
		{"9", "Unfiled", 0, "", false, "", web.PlanWaitUnfiled},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("items\n%+v\nwant\n%+v", got, want)
	}
}

func TestBoardMarksPlanIssues(t *testing.T) {
	t.Parallel()

	p := stewardPatrol(t)
	writePlan(t, p, "keeper", "k")

	want := map[int64]string{
		filePlanItem(t, p, "keeper", "k 1", tracker.StateNew):    "k 1",
		filePlanItem(t, p, "keeper", "gone 1", tracker.StateNew): "",
		filePlanItem(t, p, "keeper", "", tracker.StateNew):       "",
	}

	issues, err := p.boardStore().Board(t.Context(), 0)
	noErr(t, err)

	var d web.Dashboard

	p.stewardCard(t.Context(), &d, issues, nil)

	cards := d.Leader(leader.Steward).Cards
	if len(cards) != len(want) {
		t.Fatalf("%d cards, want %d", len(cards), len(want))
	}

	for i := range cards {
		if cards[i].Plan != want[cards[i].ID] {
			t.Errorf("#%d has plan %q, want %q", cards[i].ID, cards[i].Plan, want[cards[i].ID])
		}
	}
}
