package flow

import (
	"reflect"
	"strings"
	"testing"

	"patrol/internal/tracker"
)

func ended(id int64, step, result string) tracker.Step {
	return tracker.Step{ID: id, Step: step, Result: result, Started: id, Ended: id + 1, Output: tracker.Output{Report: "r"}}
}

// waitedBack is a groom send-back that named an open issue.
func waitedBack(id int64) tracker.Step {
	s := ended(id, tracker.StepGroom, tracker.ResBack)
	s.Output.Deps = []int64{9}

	return s
}

// wantDeclined checks the ask on the last of steps, which declined the issue, and that its Answer names that step.
func wantDeclined(t *testing.T, steps []tracker.Step, step string) {
	t.Helper()

	d := Intake(steps, "", 0, DefaultLimits().SentBack)
	if d.Kind != AskUser || d.Ask == nil || d.Ask.Kind != AskTriage || d.Ask.Step != steps[len(steps)-1].ID || d.Reason != "r" ||
		!reflect.DeepEqual(d.Ask.Options, TriageOptions(step)) || !strings.HasSuffix(d.Ask.Options[0].Label, step) {
		t.Fatalf("a declined %s: %+v", step, d)
	}
}

func TestAfterIntakeWontfixAsks(t *testing.T) {
	t.Parallel()

	tri, gro := tracker.StepTriage, tracker.StepGroom
	steps := []tracker.Step{ended(1, tri, tracker.ResWontfix)}

	wantDeclined(t, steps, tri)
	wantDeclined(t, []tracker.Step{ended(1, tri, tracker.ResAccept), ended(2, gro, tracker.ResWontfix)}, gro)

	d := Intake(steps, tri, 0, DefaultLimits().SentBack)
	if d.Kind != AskUser {
		t.Fatalf("a spent retry: %+v", d)
	}

	if d = Intake(steps, tri, 1, DefaultLimits().SentBack); d.Kind != Launch || d.Step != tri {
		t.Fatalf("a triage retried after the answer: %+v", d)
	}
}

func TestIntake(t *testing.T) {
	t.Parallel()

	tri, gro := tracker.StepTriage, tracker.StepGroom

	cases := []struct {
		name  string
		steps []tracker.Step
		retry string
		after int64
		kind  string
		step  string
	}{
		{"new issue is triaged", nil, "", 0, Launch, tri},
		{"a running triage holds", []tracker.Step{{ID: 1, Step: tri, Started: 1}}, "", 0, Hold, ""},
		{"accepted is groomed", []tracker.Step{ended(1, tri, tracker.ResAccept)}, "", 0, Launch, gro},
		{"a lost triage reruns", []tracker.Step{ended(1, tri, tracker.ResLost)}, "", 0, Launch, tri},
		{"two lost triages go to the steward",
			[]tracker.Step{ended(1, tri, tracker.ResLost), ended(2, tri, tracker.ResLost)}, "", 0, Leader, ""},
		{"a lost groom reruns", []tracker.Step{ended(1, tri, tracker.ResAccept), ended(2, gro, tracker.ResLost)}, "", 0, Launch, gro},
		{"sent back goes to triage", []tracker.Step{ended(1, tri, tracker.ResAccept), ended(2, gro, tracker.ResBack)}, "", 0, Launch, tri},
		{"sent back twice goes to the steward", []tracker.Step{ended(1, tri, tracker.ResAccept), ended(2, gro, tracker.ResBack),
			ended(3, tri, tracker.ResAccept), ended(4, gro, tracker.ResBack)}, "", 0, Leader, ""},
		{"a send-back with deps is not counted", []tracker.Step{ended(1, tri, tracker.ResAccept), waitedBack(2),
			ended(3, tri, tracker.ResAccept), ended(4, gro, tracker.ResBack)}, "", 0, Launch, tri},
		{"a send-back with deps regrooms after the wait", []tracker.Step{ended(1, tri, tracker.ResAccept), waitedBack(2)}, "", 0, Launch, gro},
		{"a retried groom after a waited send-back reruns", []tracker.Step{ended(1, tri, tracker.ResAccept), waitedBack(2)}, gro, 2,
			Launch, gro},
		{"a stopped step goes to the steward", []tracker.Step{ended(1, tri, tracker.ResStopped)}, "", 0, Leader, ""},
		{"a retried triage reruns", []tracker.Step{ended(1, tri, tracker.ResLost), ended(2, tri, tracker.ResLost)}, tri, 2, Launch, tri},
		{"a retried groom reruns", []tracker.Step{ended(1, tri, tracker.ResAccept), ended(2, gro, tracker.ResBack),
			ended(3, tri, tracker.ResAccept), ended(4, gro, tracker.ResBack)}, gro, 4, Launch, gro},
		{"a retry a step followed is spent", []tracker.Step{ended(1, tri, tracker.ResLost), ended(2, tri, tracker.ResLost)}, tri, 1, Leader, ""},
		{"later attempts are not the intake", []tracker.Step{{ID: 1, Attempt: 1, Step: gro, Started: 1}}, "", 0, Launch, tri},
	}

	for _, c := range cases {
		d := Intake(c.steps, c.retry, c.after, DefaultLimits().SentBack)
		if d.Kind != c.kind || d.Step != c.step {
			t.Errorf("%s: got %s %s, want %s %s", c.name, d.Kind, d.Step, c.kind, c.step)
		}

		if d.Kind == Launch && d.Role != roleOf(d.Step) {
			t.Errorf("%s: role %s", c.name, d.Role)
		}
	}
}
