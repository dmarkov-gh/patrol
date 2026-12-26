package deputy

import (
	"flag"
	"os"
	"path/filepath"
	"testing"

	"patrol/internal/flow"
	"patrol/internal/tracker"
)

var update = flag.Bool("update", false, "rewrite the prompt goldens")

func TestDeputyPromptGolden(t *testing.T) {
	t.Parallel()

	c := Case{Ask: 11, Item: 96, Card: 3, Kind: flow.AskMockup, Approver: Self, Level: 3,
		Offers:       []Offer{{Key: "Approve", Action: tracker.ActApprove}, {Key: "Rework", Action: tracker.ActReply}},
		Instructions: []string{"No new dependency without my word"},
		Data:         []Block{{Name: "card", Text: "Show the age"}, {Name: "shots", Text: "/shots/1.png"}}}

	got := c.Prompt()
	path := filepath.Join("testdata", "prompts", "deputy.mockup.txt")

	if *update {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}

		if err := os.WriteFile(path, []byte(got), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	if got != string(want) {
		t.Errorf("prompt differs from %s; rewrite it with -update:\n%s", path, got)
	}
}
