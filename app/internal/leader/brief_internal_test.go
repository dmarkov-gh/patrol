package leader

import (
	"strings"
	"testing"

	"patrol/internal/tasks"
	"patrol/internal/tasktracker"
)

func TestBriefQueueHeld(t *testing.T) {
	t.Parallel()

	status := "To Do"

	var b strings.Builder

	BriefQueue(&b, []tasks.Task{{Key: "T-1", Status: &status, Hold: "waits for T-2"}},
		&tasktracker.Statuses{Startable: []string{status}})

	for _, w := range []string{"T-1", "waits for T-2"} {
		if !strings.Contains(b.String(), w) {
			t.Errorf("missing %q in %q", w, b.String())
		}
	}
}

func TestBriefEpics(t *testing.T) {
	t.Parallel()

	st := &tasktracker.Statuses{Done: []string{"Done"}}
	epic := func(key string, led bool, children ...tasks.EpicChild) tasks.Task {
		return tasks.Task{Key: key, Summary: "S", Epic: true, Led: led, Children: children}
	}
	child := func(key, status string, blocked ...string) tasks.EpicChild {
		return tasks.EpicChild{Key: key, Summary: "c" + key, Status: status, BlockedBy: blocked}
	}

	for _, tc := range []struct {
		name string
		list []tasks.Task
		want []string
	}{
		{"none", []tasks.Task{epic("E-1", false, child("A", "To Do")), {Key: "T-1"}}, nil},
		{
			"first open is blocked",
			[]tasks.Task{epic("E-1", true, child("A", "Done"), child("B", "To Do", "X"), child("C", "To Do"))},
			[]string{"- E-1 S: 1/3 done", "next: C cC [To Do]"},
		},
		{
			"all open blocked",
			[]tasks.Task{epic("E-1", true, child("A", "To Do", "X"))},
			[]string{"0/1 done", "next: none, every open task is blocked"},
		},
		{
			"all done",
			[]tasks.Task{epic("E-1", true, child("A", "Done"), child("B", "Done"))},
			[]string{"2/2 done", "all done: offer the user to release the epic"},
		},
	} {
		if tc.name == "all done" {
			foreign := tc.list[0]
			foreign.Foreign = true

			var b strings.Builder
			BriefEpics(&b, []tasks.Task{foreign}, st)

			if strings.Contains(b.String(), "release") {
				t.Errorf("foreign epic offered: %q", b.String())
			}
		}

		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			var b strings.Builder

			BriefEpics(&b, tc.list, st)

			if tc.want == nil {
				if b.Len() != 0 {
					t.Fatalf("want empty, got %q", b.String())
				}

				return
			}

			for _, w := range tc.want {
				if !strings.Contains(b.String(), w) {
					t.Errorf("missing %q in %q", w, b.String())
				}
			}
		})
	}
}
