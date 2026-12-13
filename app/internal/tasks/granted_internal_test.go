package tasks

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"patrol/internal/paths"
	"patrol/internal/proc"
)

func TestCommitGranted(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	tk := &Tasks{paths: &paths.Paths{Root: root}}
	ctx := t.Context()
	files := []string{"docs/a.md"}
	clean := func(context.Context, string) (string, error) { return "", nil }
	git := func(args ...string) string {
		t.Helper()

		out, err := proc.GitEnv(ctx, root, proc.Unsigned(), args...)
		if err != nil {
			t.Fatal(err)
		}

		return out
	}

	if err := initRepo(ctx, root); err != nil {
		t.Fatal(err)
	}

	put(t, filepath.Join(root, "docs", "a.md"), "one\n")
	put(t, filepath.Join(root, "docs", "b.md"), "other\n")

	if sha, diff, err := tk.CommitGranted(ctx, files, "Update docs", clean); err != nil || sha == "" ||
		!strings.Contains(diff, "+one") {
		t.Fatalf("commit: %q %q %v", sha, diff, err)
	}

	if got := strings.TrimSpace(git("show", "--name-only", "--format=%s", "HEAD")); got != "Update docs\n\ndocs/a.md" {
		t.Errorf("commit holds %q", got)
	}

	if sha, _, err := tk.CommitGranted(ctx, files, "Again", clean); err != nil || sha != "" {
		t.Errorf("unchanged: %q %v", sha, err)
	}

	put(t, filepath.Join(root, "docs", "a.md"), "one\n-----BEGIN "+"PRIVATE KEY-----\nabcdefgh\n")

	_, _, err := tk.CommitGranted(ctx, files, "Leak", clean)

	var blocked *BlockedError
	if !errors.As(err, &blocked) || !errors.Is(err, ErrBlocked) || strings.Contains(blocked.Diff, "abcdefgh") {
		t.Fatalf("secret: %v", err)
	}

	if got := git("status", "--porcelain", "docs/a.md"); got != "" {
		t.Errorf("blocked file not restored: %q", got)
	}

	put(t, filepath.Join(root, "docs", "a.md"), "site word\n")

	named := func(context.Context, string) (string, error) { return "site name", nil }
	if _, _, err = tk.CommitGranted(ctx, files, "Named", named); !errors.Is(err, ErrBlocked) {
		t.Errorf("site name: %v", err)
	}

	if got := git("log", "--format=%s"); strings.Contains(got, "Leak") || strings.Contains(got, "Named") {
		t.Errorf("blocked commit landed: %q", got)
	}
}
