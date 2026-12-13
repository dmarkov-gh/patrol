package paths

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestResolve(t *testing.T) {
	t.Parallel()
	root := t.TempDir()

	for _, d := range []string{"a/b/pictures", "x/pictures", "y/gw"} {
		if err := os.MkdirAll(filepath.Join(root, d, ".git"), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	p := &Paths{Repos: root}

	for repo, want := range map[string]string{"x/pictures": "x/pictures", "gw": "y/gw"} {
		if got, err := p.Resolve(repo); err != nil || got != want {
			t.Errorf("Resolve(%q) = %q, %v; want %q", repo, got, err, want)
		}
	}

	for repo, want := range map[string]string{
		"pictures": "a/b/pictures, x/pictures",
		"nope":     "no checkout",
		"../x":     "bad repo",
	} {
		_, err := p.Resolve(repo)
		if !errors.Is(err, ErrRepo) || !strings.Contains(err.Error(), want) {
			t.Errorf("Resolve(%q) error = %v; want %q", repo, err, want)
		}
	}
}

func TestNewWork(t *testing.T) {
	t.Parallel()
	root := t.TempDir()

	p, err := New(Root(root), &Config{Repos: "../acme", DB: "patrol.db"})
	if err != nil || p.Work != filepath.Join(root, WorkDir) {
		t.Fatalf("New without Work = %+v, %v; want %s", p, err, filepath.Join(root, WorkDir))
	}
}

func TestNewRefusesOverlap(t *testing.T) {
	t.Parallel()
	base := t.TempDir()
	root := filepath.Join(base, "planner")

	for repos, bad := range map[string]bool{
		root:                                 true,
		filepath.Join(root, "repos"):         true,
		base:                                 true,
		"/":                                  true,
		filepath.Join(base, "acme"):          false,
		filepath.Join(base, "planner-repos"): false,
		"../acme":                            false,
	} {
		_, err := New(Root(root), &Config{Repos: repos, DB: "patrol.db"})
		if bad != errors.Is(err, ErrRepo) {
			t.Errorf("repos %q: refused=%v, err %v", repos, !bad, err)
		}
	}
}
