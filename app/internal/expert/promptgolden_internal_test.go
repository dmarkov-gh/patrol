package expert

import (
	"flag"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"patrol/internal/agents"
)

var update = flag.Bool("update", false, "rewrite testdata/prompts")

func TestExpertPromptGolden(t *testing.T) {
	t.Parallel()

	c := &Caller{Session: "item:7:code", Agent: "coder", Item: 7, Step: 3}

	for _, ag := range agents.All() {
		if !slices.Contains(ag.Roles, agents.RoleExpert) {
			continue
		}

		got := Prompt(c, "Your `notes.md`:\nThe runs live in area_run.\n", "The app lives under app/.",
			"Instructions: ...\n- #1 [on] keep it short\n", "Which store owns the run?")
		path := filepath.Join("testdata", "prompts", ag.Name+".ask.txt")

		if *update {
			if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
				t.Fatal(err)
			}

			if err := os.WriteFile(path, []byte(got), 0o600); err != nil {
				t.Fatal(err)
			}

			continue
		}

		want, err := os.ReadFile(path)
		if err != nil {
			t.Errorf("%s: %v; rerun with -update", path, err)
		} else if got != string(want) {
			t.Errorf("%s: the prompt changed; review it and rerun with -update:\n%s", path, got)
		}
	}
}
