package cli

import (
	"os"
	"path/filepath"
	"testing"

	"patrol/internal/perm"
)

func TestSettingsSourcesOfAWorktree(t *testing.T) {
	t.Parallel()

	repo := t.TempDir()
	wt := filepath.Join(repo, ".claude", "worktrees", "K-1")

	for path, text := range map[string]string{
		filepath.Join(wt, ".claude", "settings.json"):         `{"permissions":{"deny":["Edit(/gen/**)"]}}`,
		filepath.Join(repo, ".claude", "settings.local.json"): `{"permissions":{"deny":["Edit(secret.txt)"]}}`,
	} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}

		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	rules := perm.Compile(settingsSources(wt, t.TempDir()), wt, "/h")

	for path, want := range map[string]bool{
		filepath.Join(wt, "gen", "a.go"):     true,
		filepath.Join(wt, "x", "secret.txt"): true,
		filepath.Join(wt, "main.go"):         false,
	} {
		if _, got := rules.Deny(path); got != want {
			t.Errorf("%s: %v, want %v", path, got, want)
		}
	}
}
