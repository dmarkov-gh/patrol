package paths

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func writeFile(t *testing.T, root, rel string) {
	t.Helper()

	p := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(p, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestEnsureLocalLinksCreates(t *testing.T) {
	t.Parallel()
	root := t.TempDir()

	if got := EnsureLocalLinks(root); len(got) != 0 {
		t.Fatalf("missing targets: said %q", got)
	}

	writeFile(t, root, "local/claude/settings.json")
	writeFile(t, root, "local/claude/mcp.json")
	writeFile(t, root, "local/CLAUDE.md")

	got := EnsureLocalLinks(root)

	want := []string{"links: linked .claude/settings.local.json", "links: linked .mcp.json", "links: linked CLAUDE.local.md"}
	if !slices.Equal(got, want) {
		t.Fatalf("said %q", got)
	}

	if tgt, err := os.Readlink(filepath.Join(root, ".mcp.json")); err != nil || tgt != "local/claude/mcp.json" {
		t.Fatalf("link %q %v", tgt, err)
	}

	if _, err := os.ReadFile(filepath.Join(root, ".claude", "settings.local.json")); err != nil {
		t.Fatalf("settings link dangling: %v", err)
	}

	if again := EnsureLocalLinks(root); len(again) != 0 {
		t.Fatalf("second run said %q", again)
	}
}

func TestEnsureLocalLinksKeepsForeign(t *testing.T) {
	t.Parallel()
	root := t.TempDir()

	writeFile(t, root, "local/claude/mcp.json")
	writeFile(t, root, ".mcp.json")

	got := EnsureLocalLinks(root)
	if len(got) != 1 || !strings.HasPrefix(got[0], "links: .mcp.json") {
		t.Fatalf("said %q", got)
	}

	if _, err := os.Readlink(filepath.Join(root, ".mcp.json")); err == nil {
		t.Fatal("regular file replaced")
	}
}

func TestEnsureLocalLinksWrongTarget(t *testing.T) {
	t.Parallel()
	root := t.TempDir()

	writeFile(t, root, "local/claude/mcp.json")
	writeFile(t, root, "other.json")

	if err := os.Symlink("other.json", filepath.Join(root, ".mcp.json")); err != nil {
		t.Fatal(err)
	}

	got := EnsureLocalLinks(root)
	if len(got) != 1 || !strings.HasPrefix(got[0], "links: .mcp.json links to other.json") {
		t.Fatalf("said %q", got)
	}

	if tgt, err := os.Readlink(filepath.Join(root, ".mcp.json")); err != nil || tgt != "other.json" {
		t.Fatalf("link %q %v", tgt, err)
	}
}

func TestEnsureLocalLinksDangling(t *testing.T) {
	t.Parallel()
	root := t.TempDir()

	writeFile(t, root, "local/claude/mcp.json")

	if err := os.Symlink("missing.json", filepath.Join(root, ".mcp.json")); err != nil {
		t.Fatal(err)
	}

	got := EnsureLocalLinks(root)
	if len(got) != 1 || !strings.HasPrefix(got[0], "links: .mcp.json") {
		t.Fatalf("said %q", got)
	}

	if tgt, err := os.Readlink(filepath.Join(root, ".mcp.json")); err != nil || tgt != "missing.json" {
		t.Fatalf("link %q %v", tgt, err)
	}
}
