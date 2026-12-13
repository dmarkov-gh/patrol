package tasks

import (
	"slices"
	"strings"
	"testing"

	"patrol/internal/tasktracker"
	"patrol/internal/tracker"
)

// Every stage has a step and the flow text names each stage and route.
func TestFlowCoversStages(t *testing.T) {
	t.Parallel()

	for _, name := range Stages() {
		if _, ok := Flow()[name]; !ok {
			t.Errorf("stage %s has no flow step", name)
		}
	}

	if len(Flow()) != len(Stages()) {
		t.Errorf("%d flow steps for %d stages", len(Flow()), len(Stages()))
	}
}

// Each route row is its kind's tracker route, so no copy drifts.
func TestFlowRoutesMatchTracker(t *testing.T) {
	t.Parallel()

	rows := map[string]string{}
	for _, r := range Routes() {
		rows[r[0]] = r[1]
	}

	for _, r := range tracker.Reg().Routes {
		var steps []string

		for _, s := range r.Steps {
			if r.Kind != tracker.KindReview || s != tracker.StepEdit {
				steps = append(steps, s)
			}
		}

		if got, want := rows[string(r.Kind)], strings.Join(steps, " → "); got != want {
			t.Errorf("%s route = %q, want %q", r.Kind, got, want)
		}
	}

	if !slices.Contains(strings.Split(rows["part"], " → "), tracker.StepTest) {
		t.Errorf("part route lacks test: %q", rows["part"])
	}
}

func TestFlowTextHasNoRetiredWords(t *testing.T) {
	t.Parallel()

	for _, name := range Stages() {
		for _, text := range []string{StepText(name), FlowText()} {
			if strings.Contains(text, "HQ") || strings.Contains(text, "patrol page") {
				t.Errorf("stage %s text holds a retired word:\n%s", name, text)
			}
		}
	}

	if !strings.Contains(FlowText(), "research  planner ") {
		t.Errorf("the Actor column does not align:\n%s", FlowText())
	}
}

// The stage follows the pending design and the parts: open, merged but open, settled.
func TestStageOf(t *testing.T) {
	t.Parallel()

	part := func(st tracker.State, sha string) tracker.Item {
		return tracker.Item{Kind: tracker.KindPart, State: st, SHA: sha}
	}

	for _, tt := range []struct {
		design string
		parts  []tracker.Item
		want   string
	}{
		{"", nil, StageResearch},
		{`[{"name":"api"}]`, nil, StageDesign},
		{`[{"name":"api"}]`, []tracker.Item{part(tracker.StateWorking, "")}, StageDesign},
		{"", []tracker.Item{part(tracker.StateNew, ""), part(tracker.StateDone, "abc")}, StageParts},
		{"", []tracker.Item{part(tracker.StateWorking, "abc"), part(tracker.StateWontfix, "")}, StageRelease},
		{"", []tracker.Item{part(tracker.StateDone, "abc"), part(tracker.StateWontfix, "")}, StageDone},
	} {
		if got := StageOf(tt.design, tt.parts); got != tt.want {
			t.Errorf("StageOf(%q, %+v) = %s, want %s", tt.design, tt.parts, got, tt.want)
		}
	}
}

// The Tasks table lists every open child with assignee, status and open blockers, released children move to the
// Released line, notes of an old three-column table and the prose around survive.
func TestRenderEpic(t *testing.T) {
	t.Parallel()

	text := "# [E-1](https://x/browse/E-1) — Epic\n\nGoal.\n\n## Tasks\n\n| Task | Card | Note |\n|---|---|---|\n" +
		"| [DEMO-1](https://x/browse/DEMO-1) One | [task.md](../../DEMO-1/task.md) | first |\n| [DEMO-2](https://x/browse/DEMO-2) Two |  |  |\n\n" +
		"Released: DEMO-0 Zero\n\n## Decisions\n\nKeep.\n"
	child := func(key, status, summary, who string, blockers ...tasktracker.Task) tasktracker.Child {
		return tasktracker.Child{Key: key, Status: status, Summary: summary, Assignee: who, Blockers: blockers}
	}
	children := []tasktracker.Child{
		child("DEMO-1", "In Progress", "One", "Me"),
		child("DEMO-2", "Finished", "Two", "Me"),
		child("DEMO-3", "Idle", "Three", "Ann", tasktracker.Task{Key: "DEMO-2", Status: "Finished"}),
		child("DEMO-4", "To Do", "Four", "", tasktracker.Task{Key: "DEMO-3", Status: "Idle"}),
	}

	statuses := tasktracker.Statuses{Done: []string{"Finished", "Nixed"}}
	statuses.Defaults()

	out, summary := renderEpic(text, children, func(k string) bool { return k == "DEMO-1" }, "https://x", &statuses)

	for _, want := range []string{
		"Goal.\n\n## Tasks\n",
		"| [DEMO-1](https://x/browse/DEMO-1) One | Me | In Progress |  | [task.md](../../DEMO-1/task.md) | first |\n",
		"| [DEMO-3](https://x/browse/DEMO-3) Three | Ann | Idle |  |  |  |\n",
		"| [DEMO-4](https://x/browse/DEMO-4) Four | — | To Do | DEMO-3 |  |  |\n",
		"\nReleased: DEMO-2 Two\n", "\n## Decisions\n\nKeep.\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in\n%s", want, out)
		}
	}

	if strings.Contains(out, "DEMO-0") || summary != "3 open, 1 blocked, 1 released" {
		t.Errorf("summary %q, out\n%s", summary, out)
	}

	if again, _ := renderEpic(out, children, func(k string) bool { return k == "DEMO-1" }, "https://x", &statuses); again != out {
		t.Errorf("a second render changed the card:\n%s", again)
	}
}

func TestInEpic(t *testing.T) {
	t.Parallel()

	text := "## Tasks\n\n| [DEMO-1](x) One |  |  |\n\nReleased: DEMO-2 Two; DEMO-30 Thirty\n"
	for key, want := range map[string]bool{"DEMO-1": true, "DEMO-2": true, "DEMO-30": true, "DEMO-3": false} {
		if got := inEpic(text, key); got != want {
			t.Errorf("%s: got %v", key, got)
		}
	}
}

func TestTemplated(t *testing.T) {
	t.Parallel()

	if !templated(prose) || templated(strings.Replace(prose, "In: <what the task changes>", "In: retries", 1)) {
		t.Fatal("templated misreads the card")
	}
}
