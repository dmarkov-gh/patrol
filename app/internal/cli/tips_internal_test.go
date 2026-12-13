package cli

import (
	"slices"
	"strings"
	"testing"
)

func TestTipsOf(t *testing.T) {
	t.Parallel()

	k, err := newParser(&CLI{})
	if err != nil {
		t.Fatal(err)
	}

	tips := tipsOf(k.Model.Node)
	if len(tips) == 0 {
		t.Fatal("no tips")
	}

	if !slices.IsSorted(tips) {
		t.Error("tips are not sorted")
	}

	var show bool

	for _, tip := range tips {
		path, help, ok := strings.Cut(strings.TrimPrefix(tip, "scripts/patrol "), " — ")
		if !ok || help == "" {
			t.Errorf("tip %q is no `path — help` line", tip)
		}

		switch path {
		case "run", "task", "issue":
			t.Errorf("tip %q is the run command or a group", tip)
		case "task show":
			show = true
		}
	}

	if !show {
		t.Error("no tip for `task show`")
	}
}
