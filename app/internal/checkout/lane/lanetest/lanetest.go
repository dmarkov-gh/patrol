// Package lanetest holds the test helpers shared by the lane package and the cli commands that call it.
package lanetest

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func Git(t *testing.T, dir string, args ...string) string {
	t.Helper()

	cmd := exec.CommandContext(t.Context(), "git", append([]string{"-C", dir}, args...)...)

	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("git %v: %v", args, err)
	}

	return strings.TrimSpace(string(out))
}

func Dir(t *testing.T) string {
	t.Helper()

	d, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	return d
}

func Blob(n int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(i*31 + i>>8)
	}

	return b
}

// Source is a checkout at dir on main with origin/HEAD set, holding the files the tests copy.
func Source(t *testing.T, dir string) string {
	t.Helper()

	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}

	origin := filepath.Join(Dir(t), "origin.git")
	if out, err := exec.CommandContext(t.Context(), "git", "init", "-q", "--bare", "-b", "main", origin).CombinedOutput(); err != nil {
		t.Fatalf("init bare: %v: %s", err, out)
	}

	Git(t, dir, "init", "-q", "-b", "main")

	files := map[string][]byte{
		"big.bin":         Blob(3_500_000),
		"nul.dat":         []byte("a\x00b \r\n\t \n\n "),
		"run.sh":          []byte("#!/bin/sh\n"),
		"good.txt":        []byte("good\n"),
		"dir/one.txt":     []byte("one\n"),
		"dir/sub/two.ttf": Blob(4096),
		"Makefile":        []byte("all:\n"),
		"a.mk":            []byte("x:\n"),
		".gitlab-ci.yml":  []byte("x: {}\n"),
		"CLAUDE.md":       []byte("x\n"),
		".claude/x":       []byte("x\n"),
		".gitignore":      []byte("dir/ignored.txt\n"),
	}

	for name, data := range files {
		p := filepath.Join(dir, name)

		if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
			t.Fatal(err)
		}

		if err := os.WriteFile(p, data, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	if err := os.Symlink("good.txt", filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}

	Git(t, dir, "-c", "core.autocrlf=false", "add", "-A")
	Git(t, dir, "update-index", "--chmod=+x", "run.sh")

	if err := os.Chmod(filepath.Join(dir, "run.sh"), 0o755); err != nil {
		t.Fatal(err)
	}

	Git(t, dir, "update-index", "--add", "--cacheinfo", "160000,"+strings.Repeat("a", 40)+",sub")

	if err := os.Mkdir(filepath.Join(dir, "sub"), 0o750); err != nil {
		t.Fatal(err)
	}

	Git(t, dir, "-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false", "commit", "-q", "-m", "one")
	Git(t, dir, "remote", "add", "origin", origin)
	Git(t, dir, "push", "-q", "-u", "origin", "main")
	Git(t, dir, "remote", "set-head", "origin", "main")

	if err := os.WriteFile(filepath.Join(dir, "dir", "ignored.txt"), []byte("ignored\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	return dir
}

func Empty(t *testing.T, dst string) {
	t.Helper()

	if list, err := os.ReadDir(dst); err != nil || len(list) != 0 {
		t.Errorf("worktree holds %v, %v; want nothing", list, err)
	}
}

func Write(t *testing.T, lane, name string) {
	t.Helper()

	p := filepath.Join(lane, name)

	if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(p, []byte("x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

// Index is the lane's index entries.
func Index(t *testing.T, lane string) string {
	t.Helper()

	return Git(t, lane, "ls-files", "-s")
}

func FileMode(t *testing.T, name string) os.FileMode {
	t.Helper()

	fi, err := os.Stat(name)
	if err != nil {
		t.Fatal(err)
	}

	return fi.Mode()
}

func Content(t *testing.T, p, content string, mode os.FileMode) {
	t.Helper()

	if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := os.Chmod(p, mode); err != nil {
		t.Fatal(err)
	}
}

func Read(t *testing.T, p string) string {
	t.Helper()

	data, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}

	return string(data)
}

// Repo is a repo on main holding a.txt, with a worktree wt on branch part.
func Repo(t *testing.T) (repo, wt string) {
	t.Helper()

	repo = filepath.Join(Dir(t), "repo")
	if err := os.MkdirAll(repo, 0o750); err != nil {
		t.Fatal(err)
	}

	Git(t, repo, "init", "-q", "-b", "main")
	Git(t, repo, "config", "user.name", "Part Coder")
	Git(t, repo, "config", "user.email", "coder@example.com")
	Commit(t, repo, "base", map[string]string{"a.txt": "base\n"})

	wt = filepath.Join(Dir(t), "wt")
	Git(t, repo, "worktree", "add", "-q", "-b", "part", wt, "main")

	return repo, wt
}

// Commit writes files in dir and commits them as Alice, unsigned.
func Commit(t *testing.T, dir, subject string, files map[string]string) string {
	t.Helper()

	for name, data := range files {
		p := filepath.Join(dir, name)

		if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
			t.Fatal(err)
		}

		if err := os.WriteFile(p, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}

		Git(t, dir, "add", "--", name)
	}

	Git(t, dir, "-c", "commit.gpgsign=false", "commit", "-q", "--author", "Alice <alice@example.com>", "-m", subject)

	return Git(t, dir, "rev-parse", "HEAD")
}

// Side commits files on a new branch off main of repo and returns the commit.
func Side(t *testing.T, repo, branch, subject string, files map[string]string) string {
	t.Helper()

	Git(t, repo, "checkout", "-q", "-b", branch, "main")

	sha := Commit(t, repo, subject, files)

	Git(t, repo, "checkout", "-q", "main")

	return sha
}

func FileExists(p string) bool {
	_, err := os.Lstat(p)

	return err == nil
}

// Protected is a repo whose main holds .claude/rules/a.md, and a side commit changing it, adding a Makefile and
// writing a.txt.
func Protected(t *testing.T) (wt, sha string) {
	t.Helper()

	repo, wt := Repo(t)
	Commit(t, repo, "rules", map[string]string{".claude/rules/a.md": "old\n"})
	Git(t, wt, "merge", "-q", "--ff-only", "main")

	sha = Side(t, repo, "side", "side a", map[string]string{".claude/rules/a.md": "new\n", "Makefile": "x\n", "a.txt": "side\n"})

	return wt, sha
}

// Picked checks the last commit of wt keeps sha's author and message and its trailer names sha.
func Picked(t *testing.T, wt, sha string) {
	t.Helper()

	if got := Git(t, wt, "log", "-1", "--format=%an <%ae>|%s"); got != "Alice <alice@example.com>|side a" {
		t.Errorf("author and subject %q", got)
	}

	if got, want := Git(t, wt, "log", "-1", "--format=%ad"), Git(t, wt, "log", "-1", "--format=%ad", sha); got != want {
		t.Errorf("author date %q, want %q", got, want)
	}

	want := "(cherry picked from commit " + sha + ", protected paths skipped)"
	if body := Git(t, wt, "log", "-1", "--format=%B"); !strings.Contains(body, want) {
		t.Errorf("no trailer %q: %q", want, body)
	}

	if got := Git(t, wt, "diff-tree", "--no-commit-id", "--name-only", "-r", "HEAD"); got != "a.txt" {
		t.Errorf("the commit touches %q, want a.txt", got)
	}
}
