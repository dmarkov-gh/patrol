package paths

import "testing"

func TestStepMayWrite(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		rel   string
		item  int64
		coder bool
		want  bool
	}{
		{"shared/items/7/shot.png", 7, false, true},
		{"shared/items/7/a/b.md", 7, true, true},
		{"shared/items/8/shot.png", 7, false, false},
		{"shared/items/7", 7, false, false},
		{"shared/items/70/x", 7, false, false},
		{"shared/make/x", 7, true, false},
		{"issues/fix-1.md", 7, false, true},
		{"issues/fix-1/x", 7, false, false},
		{"issues/fix-1/x", 7, true, true},
		{"issues/notes.md", 7, false, false},
		{"issues/lanes/i7/a.go", 7, false, false},
		{"issues/lanes/i7/a.go", 7, true, true},
		{"issues/lanes/i7", 7, true, false},
		{"issues/lanes/i8/a.go", 7, true, false},
		{"issues/lanes/i70/a.go", 7, true, false},
		{"issues/lanes/s7/a.go", 7, true, false},
		{"issues/lanes/s8/a.go", 7, true, false},
		{"issues", 7, true, false},
		{"tasks/K-1/task.md", 7, true, false},
		{"team/keeper/notes.md", 7, true, false},
	} {
		if got := StepMayWrite(c.rel, c.item, c.coder); got != c.want {
			t.Errorf("StepMayWrite(%q, %d, coder %t) = %t, want %t", c.rel, c.item, c.coder, got, c.want)
		}
	}
}
