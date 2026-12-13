package cli

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"patrol/internal/agents"
	"patrol/internal/repotest"
)

func TestPromptRender(t *testing.T) {
	t.Parallel()

	dir, outside := t.TempDir(), t.TempDir()
	golden := filepath.Join(dir, "app", "internal", "x", "testdata", "prompts", "coder.part-code.txt")
	agent := filepath.Join(dir, ".claude", "agents", "coder.md")
	draft := filepath.Join(outside, "draft.md")
	text := "Part #1, code step.\nAnswer with the JSON the schema names."
	secret := strings.Repeat("hidden ", 8)

	write := func(file, body string) {
		t.Helper()

		if err := os.MkdirAll(filepath.Dir(file), 0o750); err != nil {
			t.Fatal(err)
		}

		if err := os.WriteFile(file, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	render := func(draft string) (string, error) {
		var out bytes.Buffer

		err := renderPrompt(&out, dir, "coder", "part-code", draft)

		return out.String(), err
	}

	write(golden, text)
	write(draft, secret)

	prompt := fmt.Sprintf("%s\n≈%d tokens (bytes/4 estimate of this prompt)\n", text, len(text)/4)

	check := func(draft, want string) {
		t.Helper()

		if got, err := render(draft); err != nil || got != want {
			t.Errorf("render with draft %q: %q, %v, want %q", draft, got, err, want)
		}
	}

	check("", prompt)
	write(agent, strings.Repeat("a", 40))
	check("", prompt+"≈10 tokens (bytes/4 estimate of .claude/agents/coder.md)\n")
	check(draft, fmt.Sprintf("%s≈%d tokens (bytes/4 estimate of %s)\n", prompt, len(secret)/4, draft))

	if _, err := render(outside); !errors.Is(err, errNotRegular) {
		t.Errorf("directory draft: %v", err)
	}

	err := renderPrompt(&bytes.Buffer{}, dir, "coder", "issue-code", "")
	if !errors.Is(err, errNoPrompt) || !strings.Contains(err.Error(), "\ncoder part-code") {
		t.Errorf("unknown pair: %v, want the pairs listed", err)
	}

	for _, file := range []string{agent, golden} {
		if err := os.Remove(file); err != nil {
			t.Fatal(err)
		}

		if err := os.Symlink(draft, file); err != nil {
			t.Fatal(err)
		}

		if got, err := render(""); err == nil || got != "" {
			t.Errorf("symlink %s out of DIR: %q, %v, want refused", file, got, err)
		}

		if err := os.Remove(file); err != nil {
			t.Fatal(err)
		}

		write(file, text)
	}
}

func TestEveryPromptAgentHasAGolden(t *testing.T) {
	t.Parallel()

	goldens, err := promptGoldens(repotest.RootOf())
	if err != nil {
		t.Fatal(err)
	}

	for _, a := range agents.All() {
		if a.Model == "" {
			continue
		}

		found := false

		for pair := range goldens {
			if strings.HasPrefix(pair, a.Name+" ") {
				found = true

				break
			}
		}

		if !found {
			t.Errorf("agent %s has no golden under app/internal/*/testdata/prompts", a.Name)
		}
	}
}
