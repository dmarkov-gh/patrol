// Package promptpins holds every agent to a prompt golden, over app/internal/*/testdata/prompts.
package promptpins

import (
	"io/fs"
	"os"
	"path"
	"strings"
	"testing"

	"patrol/internal/agents"
	"patrol/internal/repotest"
)

func TestEveryPromptAgentHasAGolden(t *testing.T) {
	t.Parallel()
	repotest.Contract(t)

	goldens, err := fs.Glob(os.DirFS(".."), "*/testdata/prompts/*.txt")
	if err != nil {
		t.Fatal(err)
	}

	found := map[string]bool{}

	for _, golden := range goldens {
		agent, _, _ := strings.Cut(path.Base(golden), ".")
		found[agent] = true
	}

	for _, a := range agents.All() {
		if a.Model != "" && !found[a.Name] {
			t.Errorf("agent %s has no golden under app/internal/*/testdata/prompts", a.Name)
		}
	}
}
