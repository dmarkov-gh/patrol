package cli

import (
	"maps"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"patrol/internal/proc"
	"patrol/internal/touched"
)

const touchedBase = `package p

import "testing"

func TestKept(t *testing.T) {}

// TestDoc has a doc comment.
func TestDoc(t *testing.T) {}

func TestGone(t *testing.T) {}

func TestMain(m *testing.M) {}
`

func TestTouchedTestsListsContract(t *testing.T) {
	t.Parallel()

	lane := t.TempDir()
	profileWrite(t, filepath.Join(lane, "app", "p", "p_test.go"),
		"package p\n\nfunc TestBoth(t *testing.T) { repotest.Contract(t) }\n")
	profileWrite(t, filepath.Join(lane, "app", "r", "r_test.go"),
		"package r\n\nfunc TestRepo(t *testing.T) { repotest.Contract(t) }\n")

	got := withContract(lane, []touched.Pkg{{Pkg: "./p", Tests: []string{"TestBoth", "TestNew"}}})
	want := []touched.Pkg{{Pkg: "./p", Tests: []string{"TestBoth", "TestNew"}}, {Pkg: "./r", Tests: []string{"TestRepo"}}}

	if !reflect.DeepEqual(got, want) {
		t.Errorf("withContract = %v, want %v", got, want)
	}
}

func TestTouchedTests(t *testing.T) {
	t.Parallel()

	a, lane := profileRepo(t)
	root := a.Paths.Root

	profileWrite(t, filepath.Join(root, "app", "p", "p_test.go"), touchedBase)
	profileWrite(t, filepath.Join(root, "app", "q", "q_test.go"), "package q\n\nimport \"testing\"\n\nfunc TestQ(t *testing.T) {}\n")
	profileGit(t, root, "add", "app")
	profileGit(t, root, "commit", "-q", "-m", "base")
	profileGit(t, lane, "merge", "-q", "--ff-only", "main")

	// A commit on main after the merge-base touches nothing of the lane's.
	profileWrite(t, filepath.Join(root, "app", "q", "q_test.go"), "package q\n\nimport \"testing\"\n\nfunc TestQ(t *testing.T) { _ = 1 }\n")
	profileGit(t, root, "commit", "-qam", "main moves")

	touch := func() ([]touched.Pkg, error) {
		base, err := proc.Git(t.Context(), lane, "merge-base", mainRef, "HEAD")
		if err != nil {
			t.Fatal(err)
		}

		return touched.Tests(t.Context(), lane, base)
	}

	got := func() map[string]string {
		t.Helper()

		pkgs, err := touch()
		if err != nil {
			t.Fatal(err)
		}

		out := map[string]string{}
		for _, p := range pkgs {
			out[p.Pkg] = strings.Join(p.Tests, ",")
		}

		return out
	}

	if g := got(); len(g) != 0 {
		t.Fatalf("nothing changed, got %v", g)
	}

	// Committed: a changed test; uncommitted: a new one; untracked: a new file; a test deleted; one moved unchanged.
	profileWrite(t, filepath.Join(lane, "app", "p", "p_test.go"), strings.Replace(strings.Replace(touchedBase,
		"func TestKept(t *testing.T) {}", "func TestKept(t *testing.T) { _ = 1 }", 1), "func TestGone(t *testing.T) {}\n\n", "", 1))
	profileGit(t, lane, "commit", "-qam", "change")
	profileWrite(t, filepath.Join(lane, "app", "p", "p_test.go"), strings.Replace(strings.Replace(touchedBase,
		"func TestKept(t *testing.T) {}", "func TestKept(t *testing.T) { _ = 1 }", 1), "func TestGone(t *testing.T) {}\n\n", "", 1)+
		"\nfunc TestNew(t *testing.T) {}\n")
	profileWrite(t, filepath.Join(lane, "app", "p", "moved_test.go"), "package p\n\nimport \"testing\"\n\n// TestDoc has a doc comment.\nfunc TestDoc(t *testing.T) {}\n\nfunc TestFresh(t *testing.T) {}\n")

	want := map[string]string{"./p": "TestFresh,TestKept,TestNew"}
	if g := got(); !maps.Equal(g, want) {
		t.Errorf("got %v, want %v", g, want)
	}

	profileWrite(t, filepath.Join(lane, "app", "p", "bad_test.go"), "package p\n\nfunc (")

	if _, err := touch(); err == nil || !strings.Contains(err.Error(), "bad_test.go") {
		t.Errorf("an unparsable test file: %v, want an error naming it", err)
	}
}
