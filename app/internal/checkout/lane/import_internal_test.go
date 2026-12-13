package lane

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"patrol/internal/checkout/lane/lanetest"
	"patrol/internal/gate"
)

func impSameBlob(t *testing.T, src, dst, name string) {
	t.Helper()

	got := lanetest.Git(t, dst, "hash-object", name)
	if want := lanetest.Git(t, src, "rev-parse", "HEAD:"+name); got != want {
		t.Errorf("%s: blob %s, want %s", name, got, want)
	}
}

func TestWorktreeImportBinaryExact(t *testing.T) {
	t.Parallel()

	src := lanetest.Source(t, filepath.Join(lanetest.Dir(t), "src"))
	dst := lanetest.Dir(t)

	if err := os.WriteFile(filepath.Join(dst, "nul.dat"), []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}

	lines, err := ImportFiles(t.Context(), gate.DefaultConfig(), src, dst, []string{"big.bin", "nul.dat", "run.sh"})
	if err != nil {
		t.Fatal(err)
	}

	for _, name := range []string{"big.bin", "nul.dat", "run.sh"} {
		impSameBlob(t, src, dst, name)

		want := map[string]os.FileMode{"big.bin": 0o644, "nul.dat": 0o644, "run.sh": 0o755}[name]
		if fi, serr := os.Stat(filepath.Join(dst, name)); serr != nil || fi.Mode().Perm() != want {
			t.Errorf("%s: %v, %v; want mode %o", name, fi, serr, want)
		}
	}

	if want := []string{"big.bin 3500000", "nul.dat 11", "run.sh 10"}; strings.Join(lines, "|") != strings.Join(want, "|") {
		t.Errorf("lines %q, want %q", lines, want)
	}

	if list, _ := filepath.Glob(filepath.Join(dst, ".import-*")); len(list) != 0 {
		t.Errorf("temp files left: %v", list)
	}
}

func TestWorktreeImportDirectory(t *testing.T) {
	t.Parallel()

	src := lanetest.Source(t, filepath.Join(lanetest.Dir(t), "src"))
	dst := lanetest.Dir(t)

	if _, err := ImportFiles(t.Context(), gate.DefaultConfig(), src, dst, []string{"dir", "nope"}); !errors.Is(err, ErrUsage) {
		t.Fatalf("unmatched path: %v", err)
	}

	lanetest.Empty(t, dst)

	lines, err := ImportFiles(t.Context(), gate.DefaultConfig(), src, dst, []string{"dir/"})
	if err != nil || len(lines) != 2 {
		t.Fatalf("lines %q, %v", lines, err)
	}

	for _, name := range []string{"dir/one.txt", "dir/sub/two.ttf"} {
		impSameBlob(t, src, dst, name)
	}

	if _, err = os.Stat(filepath.Join(dst, "dir", "ignored.txt")); !os.IsNotExist(err) {
		t.Errorf("an ignored file was copied: %v", err)
	}
}

func TestWorktreeImportRefusesPaths(t *testing.T) {
	t.Parallel()

	src := lanetest.Source(t, filepath.Join(lanetest.Dir(t), "src"))

	for _, bad := range []string{"../x", "dir/../../x", "/etc/passwd", ".", "", "link", "sub", "Makefile", "a.mk", ".gitlab-ci.yml",
		"CLAUDE.md", ".claude", ".claude/x"} {
		dst := lanetest.Dir(t)

		if _, err := ImportFiles(t.Context(), gate.DefaultConfig(), src, dst, []string{"good.txt", bad}); !errors.Is(err, ErrUsage) {
			t.Errorf("%q: %v, want a usage refusal", bad, err)
		}

		lanetest.Empty(t, dst)
	}
}

func TestWorktreeImportRefusesDestination(t *testing.T) {
	t.Parallel()

	src := lanetest.Source(t, filepath.Join(lanetest.Dir(t), "src"))
	dst, outside := lanetest.Dir(t), lanetest.Dir(t)

	for name, link := range map[string]string{"dir": outside, "good.txt": filepath.Join(outside, "t")} {
		if err := os.Symlink(link, filepath.Join(dst, name)); err != nil {
			t.Fatal(err)
		}
	}

	for _, p := range []string{"dir", "good.txt"} {
		if _, err := ImportFiles(t.Context(), gate.DefaultConfig(), src, dst, []string{"nul.dat", p}); !errors.Is(err, ErrUsage) {
			t.Errorf("symlink %s in the worktree: %v", p, err)
		}
	}

	if list, _ := os.ReadDir(outside); len(list) != 0 {
		t.Errorf("wrote through a symlink: %v", list)
	}

	if _, err := os.Lstat(filepath.Join(dst, "nul.dat")); !os.IsNotExist(err) {
		t.Errorf("a refused run wrote nul.dat: %v", err)
	}

	dst = lanetest.Dir(t)
	if err := os.MkdirAll(filepath.Join(dst, "good.txt"), 0o750); err != nil {
		t.Fatal(err)
	}

	if _, err := ImportFiles(t.Context(), gate.DefaultConfig(), src, dst, []string{"good.txt"}); !errors.Is(err, ErrUsage) {
		t.Errorf("a directory in place of the file: %v", err)
	}
}

// impResearch is a work dir holding tasks/research/slug with a nested binary file.
func impResearch(t *testing.T) (work, src string) {
	t.Helper()

	work = lanetest.Dir(t)
	src = filepath.Join(work, "tasks", "research", "slug")

	for name, data := range map[string][]byte{"a/b/big.bin": lanetest.Blob(500_000), "a/one.txt": []byte("one\n")} {
		p := filepath.Join(src, name)

		if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
			t.Fatal(err)
		}

		if err := os.WriteFile(p, data, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	return work, src
}

func TestWorktreeImportResearchExact(t *testing.T) {
	t.Parallel()

	work, src := impResearch(t)
	dst := lanetest.Dir(t)

	got, ok, err := ResearchSource(work, "_work/tasks/research/slug")
	if err != nil || !ok || got != src {
		t.Fatalf("ResearchSource: %q, %v, %v", got, ok, err)
	}

	lines, err := ImportResearch(gate.DefaultConfig(), src, dst, []string{"a"})
	if err != nil {
		t.Fatal(err)
	}

	if want := "a/b/big.bin 500000|a/one.txt 4"; strings.Join(lines, "|") != want {
		t.Errorf("lines %q, want %q", lines, want)
	}

	want, _ := os.ReadFile(filepath.Join(src, "a", "b", "big.bin"))
	if data, rerr := os.ReadFile(filepath.Join(dst, "a", "b", "big.bin")); rerr != nil || !bytes.Equal(data, want) {
		t.Errorf("big.bin differs: %v", rerr)
	}
}

func TestWorktreeImportResearchRefusesEscape(t *testing.T) {
	t.Parallel()

	work, src := impResearch(t)
	outside := lanetest.Dir(t)

	if err := os.Symlink(outside, filepath.Join(src, "dirlink")); err != nil {
		t.Fatal(err)
	}

	if err := os.Symlink(filepath.Join(src, "a", "one.txt"), filepath.Join(src, "a", "filelink")); err != nil {
		t.Fatal(err)
	}

	for _, bad := range []string{"../x", "a/../../x", "/etc/passwd", ".", "", "dirlink", "a/filelink", "nope", "a/b/nope"} {
		dst := lanetest.Dir(t)

		if _, err := ImportResearch(gate.DefaultConfig(), src, dst, []string{"a/one.txt", bad}); !errors.Is(err, ErrUsage) {
			t.Errorf("%q: %v, want a usage refusal", bad, err)
		}

		lanetest.Empty(t, dst)
	}

	for _, repo := range []string{"tasks/research/../x", "tasks/research/a/b", "_work/tasks/research/"} {
		if _, _, err := ResearchSource(work, repo); !errors.Is(err, ErrUsage) {
			t.Errorf("%q: %v, want a usage refusal", repo, err)
		}
	}

	if _, ok, err := ResearchSource(work, "gl/docs"); ok || err != nil {
		t.Errorf("plain repo: %v, %v", ok, err)
	}
}

func TestWorktreeImportSwappedParent(t *testing.T) {
	t.Parallel()

	for _, rel := range []string{"d/f", "d/new/deeper/g"} {
		for i := range 3 {
			lane, targets := swapLane(t)

			if err := checkImportTarget(lane, rel); err != nil {
				t.Fatal(err)
			}

			swapLink(t, filepath.Join(lane, "d"), targets[i])

			if err := writeBytes(lane, rel, []byte("new\n"), false); !errors.Is(err, ErrUsage) {
				t.Errorf("%s -> %s: %v, want a usage refusal", rel, targets[i], err)
			}

			swapKept(t, targets[i])
		}
	}
}

func TestWorktreeImportResearchSwappedSource(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		swapped string
		hard    bool
	}{{"a/one.txt", false}, {"a/one.txt", true}, {"a", false}} {
		_, src := impResearch(t)
		src = evalPrefix(src)
		dst, outside := lanetest.Dir(t), lanetest.Dir(t)
		lanetest.Content(t, filepath.Join(outside, "one.txt"), "secret\n", 0o600)

		files, err := listResearch(gate.DefaultConfig(), src, "a/one.txt")
		if err != nil {
			t.Fatal(err)
		}

		p := filepath.Join(src, c.swapped)

		switch {
		case c.hard:
			fmtRemove(t, p)

			if err := os.Link(filepath.Join(outside, "one.txt"), p); err != nil {
				t.Fatal(err)
			}
		case c.swapped == "a":
			swapLink(t, p, outside)
		default:
			swapLink(t, p, filepath.Join(outside, "one.txt"))
		}

		if _, err := writeResearch(src, dst, files); !errors.Is(err, ErrUsage) {
			t.Errorf("%+v: %v, want a usage refusal", c, err)
		}

		lanetest.Empty(t, dst)
	}
}

func TestWorktreeImportResearchRefusesDestination(t *testing.T) {
	t.Parallel()

	_, src := impResearch(t)
	dst, outside := lanetest.Dir(t), lanetest.Dir(t)

	if err := os.Symlink(outside, filepath.Join(dst, "a")); err != nil {
		t.Fatal(err)
	}

	if _, err := ImportResearch(gate.DefaultConfig(), src, dst, []string{"a"}); !errors.Is(err, ErrUsage) {
		t.Errorf("symlinked destination: %v", err)
	}

	if list, _ := os.ReadDir(outside); len(list) != 0 {
		t.Errorf("wrote through a symlink: %v", list)
	}
}
