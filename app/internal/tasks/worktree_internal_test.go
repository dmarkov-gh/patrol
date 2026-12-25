package tasks

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"patrol/internal/card"
	"patrol/internal/paths"
	"patrol/internal/proc"
	"patrol/internal/repocfg"
	"patrol/internal/session"
	"patrol/internal/store/storetest"
	"patrol/internal/tasktracker"
)

func TestCopyIgnoredRefresh(t *testing.T) {
	t.Parallel()
	R, W := t.TempDir(), t.TempDir()
	sh(t, R, "git init -q -b main && printf 'a.local\\nd/\\n' | tee .worktreeinclude > .gitignore && mkdir d")

	write := func(path, text string, mod time.Time) {
		t.Helper()

		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}

		if err := os.Chtimes(path, mod, mod); err != nil {
			t.Fatal(err)
		}
	}
	read := func(path string) string {
		t.Helper()

		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}

		return string(data)
	}

	old, mid, now := time.Now().Add(-2*time.Hour), time.Now().Add(-time.Hour), time.Now()
	tk := &Tasks{}
	run := func() {
		t.Helper()

		if err := tk.copyIgnored(t.Context(), R, W); err != nil {
			t.Fatal(err)
		}
	}

	write(filepath.Join(R, "a.local"), "r1", mid)
	write(filepath.Join(R, "d", "f"), "r", mid)
	run()

	if got := read(filepath.Join(W, "a.local")); got != "r1" {
		t.Fatalf("missing file: got %q", got)
	}

	write(filepath.Join(R, "a.local"), "r2", now)
	write(filepath.Join(W, "d", "f"), "w", old)
	run()

	if got := read(filepath.Join(W, "a.local")); got != "r2" {
		t.Fatalf("newer in R: got %q", got)
	}

	if got := read(filepath.Join(W, "d", "f")); got != "w" {
		t.Fatalf("directory entry: got %q", got)
	}

	write(filepath.Join(W, "a.local"), "w", now.Add(time.Hour))
	run()

	if got := read(filepath.Join(W, "a.local")); got != "w" {
		t.Fatalf("newer in W: got %q", got)
	}
}

func TestCopyIgnoredMirror(t *testing.T) {
	t.Parallel()
	repos, W := t.TempDir(), t.TempDir()
	R := filepath.Join(repos, "grp", "svc")

	if err := os.MkdirAll(R, 0o755); err != nil {
		t.Fatal(err)
	}

	sh(t, R, "git init -q -b main && printf 'rules/\\nkeep/\\nabsent/\\n' | tee .worktreeinclude > .gitignore")

	for _, p := range []string{"rules/stale", "keep/old"} {
		writeAt(t, filepath.Join(R, p), "r", time.Now())
	}

	writeAt(t, filepath.Join(repos, "src", "rules", "new"), "s", time.Now())
	writeAt(t, filepath.Join(W, "rules", "stale"), "w", time.Now())

	var errOut bytes.Buffer

	tk := &Tasks{paths: &paths.Paths{Repos: repos}, stderr: &errOut, worktree: DefaultWorktree()}
	tk.worktree.Mirror = []repocfg.Mirror{
		{Path: "rules", From: "src/rules"},
		{Path: "absent", From: "src/rules"},
		{Path: "keep", From: "src/none"},
	}

	if err := tk.copyIgnored(t.Context(), R, W); err != nil {
		t.Fatal(err)
	}

	for path, want := range map[string]string{
		"rules/new":   "s",
		"rules/stale": "<missing>",
		"absent":      "<missing>",
		"keep/old":    "r",
	} {
		data, err := os.ReadFile(filepath.Join(W, path))
		if err != nil {
			data = []byte("<missing>")
		}

		if string(data) != want {
			t.Errorf("%s = %q, want %q", path, data, want)
		}
	}

	if !strings.Contains(errOut.String(), "src/none") {
		t.Errorf("no warning for the missing source: %q", errOut.String())
	}
}

func TestCopyIgnoredFillsMissing(t *testing.T) {
	t.Parallel()
	R, W, away := t.TempDir(), t.TempDir(), t.TempDir()
	sh(t, R, "git init -q -b main && printf '.runtime/\\nvendor/\\n' | tee .worktreeinclude > .gitignore")

	for _, p := range []string{
		".runtime/phpstan/resultCache.php", ".runtime/phpstan/new.php", ".runtime/php-cs-fixer/cache",
		".runtime/sub/deep/x", ".runtime/link/f", "vendor/pkg/new",
	} {
		writeAt(t, filepath.Join(R, p), "r", time.Now())
	}

	for _, p := range []string{".runtime/phpstan/resultCache.php", "vendor/pkg/old"} {
		writeAt(t, filepath.Join(W, p), "w", time.Now().Add(-2*time.Hour))
	}

	err := errors.Join(
		os.MkdirAll(filepath.Join(W, ".runtime", "php-cs-fixer"), 0o755),
		os.Symlink(away, filepath.Join(W, ".runtime", "link")),
	)
	if err != nil {
		t.Fatal(err)
	}

	if err = (&Tasks{}).copyIgnored(t.Context(), R, W); err != nil {
		t.Fatal(err)
	}

	for path, want := range map[string]string{
		".runtime/phpstan/resultCache.php": "w",
		".runtime/phpstan/new.php":         "r",
		".runtime/php-cs-fixer/cache":      "r",
		".runtime/sub/deep/x":              "r",
		"vendor/pkg/old":                   "w",
		"vendor/pkg/new":                   "<missing>",
		away + "/f":                        "<missing>",
	} {
		if !filepath.IsAbs(path) {
			path = filepath.Join(W, path)
		}

		data, rerr := os.ReadFile(path)
		if rerr != nil {
			data = []byte("<missing>")
		}

		if string(data) != want {
			t.Errorf("%s: got %q, want %q", path, data, want)
		}
	}
}

func TestIgnoredFilesSpaces(t *testing.T) {
	t.Parallel()
	R, W := t.TempDir(), t.TempDir()
	sh(t, R, "git init -q -b main && printf '*.txt\\ne/\\n' | tee .worktreeinclude > .gitignore")
	writeAt(t, filepath.Join(R, "a b.txt"), "r", time.Now())
	writeAt(t, filepath.Join(R, "e", "local - developer.bru"), "r", time.Now())

	files, err := ignoredFiles(t.Context(), R, &WorktreeSetup{})
	if err != nil {
		t.Fatal(err)
	}

	for _, want := range []string{"a b.txt", "e"} {
		if !slices.Contains(files, want) {
			t.Errorf("ignoredFiles = %q, missing %q", files, want)
		}
	}

	if err = (&Tasks{}).copyIgnored(t.Context(), R, W); err != nil {
		t.Fatal(err)
	}

	for _, p := range []string{"a b.txt", "e/local - developer.bru"} {
		if _, err = os.Stat(filepath.Join(W, p)); err != nil {
			t.Errorf("%s not copied: %v", p, err)
		}
	}
}

func TestCopyIgnoredNpmrcByDefault(t *testing.T) {
	t.Parallel()
	R, W := t.TempDir(), t.TempDir()
	sh(t, R, "git init -q -b main && printf '.npmrc\\n' > .gitignore")
	writeAt(t, filepath.Join(R, ".npmrc"), "token", time.Now())

	if err := (&Tasks{worktree: DefaultWorktree()}).copyIgnored(t.Context(), R, W); err != nil {
		t.Fatal(err)
	}

	if got := readFile(t, filepath.Join(W, ".npmrc")); got != "token" {
		t.Errorf(".npmrc = %q, want %q", got, "token")
	}
}

func TestCopyIgnoredSkipsTrackedCopyEntry(t *testing.T) {
	t.Parallel()
	R, W := t.TempDir(), t.TempDir()
	sh(t, R, "git init -q -b main && echo branch > .npmrc && git add .npmrc && git commit -q -m init")
	writeAt(t, filepath.Join(R, ".npmrc"), "checkout", time.Now())
	writeAt(t, filepath.Join(W, ".npmrc"), "branch", time.Now().Add(-2*time.Hour))

	if err := (&Tasks{worktree: DefaultWorktree()}).copyIgnored(t.Context(), R, W); err != nil {
		t.Fatal(err)
	}

	if got := readFile(t, filepath.Join(W, ".npmrc")); got != "branch" {
		t.Errorf(".npmrc = %q, want %q", got, "branch")
	}
}

func TestCopyIgnoredNoNpmrc(t *testing.T) {
	t.Parallel()
	R, W := t.TempDir(), t.TempDir()
	sh(t, R, "git init -q -b main")

	if err := (&Tasks{worktree: DefaultWorktree()}).copyIgnored(t.Context(), R, W); err != nil {
		t.Fatal(err)
	}

	if _, err := os.Stat(filepath.Join(W, ".npmrc")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf(".npmrc stat err = %v, want not exist", err)
	}
}

// envWorktree is a config whose setup remakes .env through make when .gitlab-ci.yml is newer.
func envWorktree() *WorktreeConfig {
	c := DefaultWorktree()
	c.Setup, c.After = []string{"make", "env"}, ".gitlab-ci.yml"

	return c
}

func writeAt(t *testing.T, path, text string, mod time.Time) {
	t.Helper()

	err := os.MkdirAll(filepath.Dir(path), 0o755)
	if err == nil {
		err = os.WriteFile(path, []byte(text), 0o600)
	}

	if err == nil {
		err = os.Chtimes(path, mod, mod)
	}

	if err != nil {
		t.Fatal(err)
	}
}

func TestCopyIgnoredEnvStale(t *testing.T) {
	t.Parallel()

	now := time.Now()

	for _, tc := range []struct {
		name string
		env  time.Time
		want string
	}{
		{"ci newer", now.Add(-time.Hour), "generated"},
		{"env newer", now.Add(time.Hour), "hand"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			R, W := t.TempDir(), t.TempDir()
			sh(t, R, "git init -q")

			for name, text := range map[string]string{"Makefile": "env:\n\tprintf generated > .env\n", ".env": "hand", ".gitlab-ci.yml": "ci"} {
				if err := os.WriteFile(filepath.Join(W, name), []byte(text), 0o600); err != nil {
					t.Fatal(err)
				}
			}

			if err := os.Chtimes(filepath.Join(W, ".gitlab-ci.yml"), now, now); err != nil {
				t.Fatal(err)
			}

			if err := os.Chtimes(filepath.Join(W, ".env"), tc.env, tc.env); err != nil {
				t.Fatal(err)
			}

			if err := (&Tasks{worktree: envWorktree()}).copyIgnored(t.Context(), R, W); err != nil {
				t.Fatal(err)
			}

			data, err := os.ReadFile(filepath.Join(W, ".env"))
			if err != nil || string(data) != tc.want {
				t.Fatalf("got %q, %v; want %q", data, err, tc.want)
			}
		})
	}
}

func writeOldEnv(t *testing.T, dir string) {
	t.Helper()

	path := filepath.Join(dir, ".env")
	if err := os.WriteFile(path, []byte("hand"), 0o600); err != nil {
		t.Fatal(err)
	}

	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
}

func TestCopyIgnoredEnvFailure(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name     string
		makefile string
		env      bool
		wantErr  bool
		warn     string
	}{
		{"stale env", "env:\n\tfalse\n", true, false, "keeps a stale .env: make env:"},
		{"missing env", "env:\n\tfalse\n", false, true, ""},
		{"missing env partly written", "env:\n\tprintf part > .env\n\tfalse\n", false, true, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			R, W := t.TempDir(), t.TempDir()
			sh(t, R, "git init -q")

			for name, text := range map[string]string{"Makefile": tc.makefile, ".gitlab-ci.yml": "ci"} {
				if err := os.WriteFile(filepath.Join(W, name), []byte(text), 0o600); err != nil {
					t.Fatal(err)
				}
			}

			if tc.env {
				writeOldEnv(t, W)
			}

			var buf bytes.Buffer

			err := (&Tasks{stderr: &buf, worktree: envWorktree()}).copyIgnored(t.Context(), R, W)
			if (err != nil) != tc.wantErr {
				t.Fatalf("err = %v; want error %v", err, tc.wantErr)
			}

			if (buf.Len() != 0) != (tc.warn != "") {
				t.Fatalf("stderr = %q; want output only if warn %q is set", buf.String(), tc.warn)
			}

			if !strings.Contains(buf.String(), tc.warn) {
				t.Fatalf("stderr = %q; want it to contain %q", buf.String(), tc.warn)
			}

			if data, _ := os.ReadFile(filepath.Join(W, ".env")); tc.env && string(data) != "hand" {
				t.Fatalf(".env = %q; want unchanged", data)
			}
		})
	}
}

func TestCopyIgnoredEnv(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct{ name, makefile, want string }{
		{"target", "env:\n\tprintf generated > .env\n", "generated"},
		{"none", "all:\n", "checkout"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			R, W := t.TempDir(), t.TempDir()
			sh(t, R, "git init -q")

			for dir, files := range map[string]map[string]string{R: {".env": "checkout", ".worktreeinclude": ".env\n", "Makefile": tc.makefile}, W: {"Makefile": tc.makefile}} {
				for name, text := range files {
					if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
						t.Fatal(err)
					}
				}
			}

			if err := (&Tasks{worktree: envWorktree()}).copyIgnored(t.Context(), R, W); err != nil {
				t.Fatal(err)
			}

			got, err := os.ReadFile(filepath.Join(W, ".env"))
			if err != nil || string(got) != tc.want {
				t.Fatalf(".env = %q, %v; want %q", got, err, tc.want)
			}
		})
	}
}

func TestSyncWorktreeFetchesAndSetsUp(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	sh(t, dir, `git init -q --bare -b main origin.git
git clone -q origin.git repos/x 2>/dev/null
cd repos/x && printf 'env:\n\tprintf generated > .env\n' > Makefile && git add Makefile && git commit -q -m base
git push -q origin main && git remote set-head origin main
git worktree add -q -b W-1 .claude/worktrees/W-1 main
cd ../.. && git clone -q origin.git other 2>/dev/null
cd other && git checkout -q -b fresh && git commit -q --allow-empty -m fresh && git push -q origin fresh`)

	W := filepath.Join(dir, "repos", "x", ".claude", "worktrees", "W-1")
	env := filepath.Join(W, ".env")
	tk := &Tasks{worktree: envWorktree()}

	sync := func(want string) {
		t.Helper()

		if err := tk.SyncUnowned(t.Context(), W); err != nil {
			t.Fatal(err)
		}

		if got, err := os.ReadFile(env); err != nil || string(got) != want {
			t.Fatalf(".env = %q, %v; want %q", got, err, want)
		}
	}

	sync("generated")
	sh(t, W, "git rev-parse --verify -q refs/remotes/origin/fresh")

	now := time.Now()
	writeAt(t, env, "hand", now)
	sync("hand")

	writeAt(t, filepath.Join(W, ".gitlab-ci.yml"), "ci", now.Add(time.Hour))
	sync("generated")
}

func normalize(lines []string) []string {
	out := slices.Clone(lines)

	for i, l := range out {
		if strings.HasPrefix(l, "keep    x BB-1: ") {
			out[i] = l[:strings.LastIndex(l, " ")]
		}
	}

	slices.Sort(out)

	return out
}

func pruneLines(t *testing.T, tk *Tasks, apply bool, discard ...string) []string {
	t.Helper()

	lines, err := tk.PruneWorktrees(t.Context(), apply, discard...)
	if err != nil {
		t.Fatal(err)
	}

	return lines
}

func execFatal(t *testing.T, db *sql.DB, query string, args ...any) {
	t.Helper()

	if _, err := db.ExecContext(t.Context(), query, args...); err != nil {
		t.Fatal(err)
	}
}

func checkPresent(t *testing.T, tk *Tasks, want map[string]bool) {
	t.Helper()

	for branch, w := range want {
		if _, err := os.Stat(tk.Worktree("x", branch)); (err == nil) != w {
			t.Errorf("%s present %v, want %v", branch, err == nil, w)
		}
	}
}

func wantExists(t *testing.T, path, format string) {
	t.Helper()

	if _, err := os.Stat(path); err != nil {
		t.Errorf(format, err)
	}
}

func wantDiscardError(t *testing.T, tk *Tasks, text, msg string, discard ...string) {
	t.Helper()

	if _, err := tk.PruneWorktrees(t.Context(), true, discard...); err == nil || !strings.Contains(err.Error(), text) {
		t.Fatalf("%s: %v", msg, err)
	}
}

func checkSubmoduleOutput(t *testing.T, out string) {
	t.Helper()

	for _, want := range []string{"removed x AA-1", "keep    x AA-2: ", "keep    x UU-1: ", "keep    x SS-1: ", "keep    x DD-1: ", "keep    x HH-1: "} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q:\n%s", want, out)
		}
	}

	if i := strings.Index(out, "keep    x HH-1: "); i < 0 || !strings.Contains(strings.SplitN(out[i:], "\n", 2)[0], "submodules") {
		t.Errorf("HH-1 not kept by the submodules error:\n%s", out)
	}
}

func TestPruneWorktrees(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	sh(t, dir, `git init -q --bare -b main origin.git
git clone -q origin.git repos/x 2>/dev/null
cd repos/x && git commit -q --allow-empty -m base && git push -q origin main && git remote set-head origin main
for b in AA-1 AA-2-part BB-1 BB-2 CC-1 feature-y AB2-12-x; do git worktree add -q -b $b .claude/worktrees/$b main; done
git worktree lock .claude/worktrees/CC-1
git worktree add -q --detach .claude/worktrees/review-x main
git worktree add -q -b DD-1-other .claude/worktrees/DD-1 main
cd .claude/worktrees/BB-1 && echo w > w && git add w && git commit -q -m work
cd ../BB-2 && echo d > d && git add d`)

	p := &paths.Paths{Root: dir, Work: filepath.Join(dir, "_work"), Run: filepath.Join(dir, ".run"), Repos: filepath.Join(dir, "repos"), DB: filepath.Join(dir, "patrol.db")}

	db, err := storetest.Open(t, p)
	if err != nil {
		t.Fatal(err)
	}

	cards := card.New(&card.Config{Tracker: tasktracker.Settings{Site: "https://x"}}, p, db)
	tk := New(p, db, session.New(p, db), nil, cards)
	ctx := t.Context()

	if cerr := cards.Create(ctx, &card.Card{Key: "AA-2", Title: "t"}, ""); cerr != nil {
		t.Fatal(cerr)
	}

	execFatal(t, db, `INSERT INTO session (name, kind, repo, branch, cwd, state, started_at) VALUES ('AA-1:x', 'step', 'x', 'AA-1', ?, 'running', 0)`,
		tk.Worktree("x", "AA-1"))

	lines := pruneLines(t, tk, false)

	if slices.Contains(lines, "clean   x AA-1") {
		t.Fatalf("live session's worktree listed:\n%s", strings.Join(lines, "\n"))
	}

	execFatal(t, db, `DELETE FROM session`)

	lines = pruneLines(t, tk, false)

	want := []string{
		"clean   x AA-1",
		"clean   x AB2-12-x",
		"keep    x BB-1: branch BB-1 has commits the default branch lacks",
		"keep    x BB-2: worktree BB-2 has uncommitted changes or is broken",
	}

	if got := normalize(lines); !slices.Equal(got, want) {
		t.Fatalf("dry run:\n%s", strings.Join(got, "\n"))
	}

	if _, serr := os.Stat(tk.Worktree("x", "AA-1")); serr != nil {
		t.Fatalf("dry run removed AA-1: %v", serr)
	}

	lines = pruneLines(t, tk, true)

	want = append(want[2:], "removed x AA-1", "removed x AB2-12-x")

	if got := normalize(lines); !slices.Equal(got, want) {
		t.Fatalf("apply:\n%s", strings.Join(got, "\n"))
	}

	checkPresent(t, tk, map[string]bool{"AA-1": false, "AB2-12-x": false, "AA-2-part": true, "BB-1": true, "BB-2": true, "CC-1": true, "DD-1": true, "review-x": true, "feature-y": true})
}

func TestPruneWorktreesSubmodulesAndDiscard(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	sh(t, dir, `D=$(pwd)
git init -q -b main sub && git -C sub commit -q --allow-empty -m sub
git init -q --bare -b main origin.git
git clone -q origin.git repos/x 2>/dev/null
cd repos/x && git -c protocol.file.allow=always submodule add -q "$D/sub" s && git commit -q -m base && git push -q origin main && git remote set-head origin main
for b in AA-1 AA-2 UU-1 SS-1 DD-1 BB-1 HH-1; do
git worktree add -q -b $b .claude/worktrees/$b main
git -C .claude/worktrees/$b -c protocol.file.allow=always submodule update -q --init
done
echo d > .claude/worktrees/AA-2/s/dirty
mkdir -p .git/info && echo /hand >> .git/info/exclude
git init -q .claude/worktrees/HH-1/hand && git -C .claude/worktrees/HH-1/hand -c user.name=t -c user.email=t@t commit -q --allow-empty -m hand
git -C .claude/worktrees/SS-1/s -c user.name=t -c user.email=t@t commit -q --allow-empty -m local
git -C .claude/worktrees/DD-1/s -c user.name=t -c user.email=t@t commit -q --allow-empty -m local
git -C .claude/worktrees/DD-1 submodule deinit -q -f s
cd .claude/worktrees/UU-1 && echo w > w && git add w && git commit -q -m work`)

	p := &paths.Paths{Root: dir, Work: filepath.Join(dir, "_work"), Run: filepath.Join(dir, ".run"), Repos: filepath.Join(dir, "repos"), DB: filepath.Join(dir, "patrol.db")}

	db, err := storetest.Open(t, p)
	if err != nil {
		t.Fatal(err)
	}

	cards := card.New(&card.Config{Tracker: tasktracker.Settings{Site: "https://x"}}, p, db)
	tk := New(p, db, session.New(p, db), nil, cards)
	ctx := t.Context()

	if cerr := cards.Create(ctx, &card.Card{Key: "BB-1", Title: "t"}, ""); cerr != nil {
		t.Fatal(cerr)
	}

	out := strings.Join(pruneLines(t, tk, true), "\n")

	checkSubmoduleOutput(t, out)
	checkPresent(t, tk, map[string]bool{"AA-1": false, "AA-2": true, "UU-1": true, "SS-1": true, "DD-1": true, "BB-1": true, "HH-1": true})

	wantDiscardError(t, tk, "BB-1", "discard of a task row", "BB-1")
	wantDiscardError(t, tk, "TYPO", "discard of a typo", "UU-1", "TYPO")

	if _, serr := os.Stat(tk.Worktree("x", "UU-1")); serr != nil {
		t.Fatalf("UU-1 removed despite a typo name: %v", serr)
	}

	out = strings.Join(pruneLines(t, tk, true, "UU-1", "AA-2"), "\n")

	if !strings.Contains(out, "discarded x UU-1: ") || strings.Contains(out, "discarded x AA-2") || !strings.Contains(out, "keep    x AA-2: ") {
		t.Fatalf("discard:\n%s", out)
	}

	checkPresent(t, tk, map[string]bool{"UU-1": false})

	wantExists(t, tk.Worktree("x", "SS-1"), "SS-1 with a local submodule commit removed: %v")
	wantExists(t, tk.Worktree("x", "DD-1"), "DD-1 with a deinit'ed submodule's local commit removed: %v")
	wantExists(t, filepath.Join(tk.Worktree("x", "HH-1"), "hand", ".git"), "HH-1 with a hand-cloned repo removed: %v")
	wantExists(t, tk.Worktree("x", "AA-2"), "dirty AA-2 removed: %v")

	if _, err := git(ctx, filepath.Join(p.Repos, "x"), "rev-parse", "-q", "--verify", "refs/heads/UU-1"); err == nil {
		t.Error("branch UU-1 kept")
	}
}

// A repo override with copy: [] copies nothing and runs no setup; the config still copies vendor and runs make env.
func TestCopyIgnoredRepoOverride(t *testing.T) {
	t.Parallel()

	repos := t.TempDir()
	tk := &Tasks{paths: &paths.Paths{Repos: repos}, worktree: envWorktree()}
	tk.repositories = repocfg.Config{"bare": {Worktree: WorktreeSetup{Copy: []string{}}}}

	for repo, want := range map[string]bool{"bare": false, "full": true} {
		R, W := filepath.Join(repos, repo), t.TempDir()
		if err := os.MkdirAll(filepath.Join(R, "vendor"), 0o755); err != nil {
			t.Fatal(err)
		}

		sh(t, R, "git init -q")

		for dir, name := range map[string]string{R: "Makefile", W: "Makefile"} {
			if err := os.WriteFile(filepath.Join(dir, name), []byte("env:\n\tprintf made > .env\n"), 0o600); err != nil {
				t.Fatal(err)
			}
		}

		if err := tk.copyIgnored(t.Context(), R, W); err != nil {
			t.Fatal(err)
		}

		_, verr := os.Stat(filepath.Join(W, "vendor"))
		_, eerr := os.Stat(filepath.Join(W, ".env"))

		if (verr == nil) != want || (eerr == nil) != want {
			t.Errorf("%s: vendor %v, .env %v; want copied %v", repo, verr, eerr, want)
		}
	}
}

const refreshMakefile = "a:\n\tprintf a > cache\nb:\n\ttest -f cache\n\tprintf b > cache2\nfail:\n\techo boom\n\tfalse\n" +
	"edit:\n\techo changed > f\nadd:\n\techo new > g\n"

// refreshTasks is a Tasks over a clean checkout "x" whose Makefile is refreshMakefile and whose cache files are ignored.
func refreshTasks(t *testing.T, cmds [][]string) (tk *Tasks, dir, logPath string) {
	t.Helper()

	repos, work := t.TempDir(), t.TempDir()
	dir = filepath.Join(repos, "x")

	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}

	for name, text := range map[string]string{"Makefile": refreshMakefile, ".gitignore": "cache*\n", "f": "one\n"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	sh(t, dir, "git init -q && git add . && git commit -q -m one")

	tk = &Tasks{paths: &paths.Paths{Repos: repos, Work: work, Run: filepath.Join(work, ".run")}, worktree: DefaultWorktree()}
	if cmds != nil {
		tk.repositories = repocfg.Config{"x": {Worktree: WorktreeSetup{Refresh: cmds}}}
	}

	return tk, dir, filepath.Join(work, ".run", "refresh-x.log")
}

func readFile(t *testing.T, path string) string {
	t.Helper()

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	return string(data)
}

func TestRefreshCheckoutUnset(t *testing.T) {
	t.Parallel()

	tk, _, logPath := refreshTasks(t, nil)

	if tk.HasRefresh(filepath.Join(tk.paths.Repos, "x")) {
		t.Error("HasRefresh with no refresh set")
	}

	if err := tk.RefreshCheckout(t.Context(), "x"); err != nil {
		t.Fatal(err)
	}

	if _, err := os.Stat(logPath); err == nil {
		t.Error("a log was written for a repo without refresh")
	}
}

func TestRefreshCheckoutOrder(t *testing.T) {
	t.Parallel()

	tk, R, _ := refreshTasks(t, [][]string{{"make", "a"}, {"make", "b"}})

	if !tk.HasRefresh(R) {
		t.Error("HasRefresh false with refresh set")
	}

	if err := tk.RefreshCheckout(t.Context(), "x"); err != nil {
		t.Fatal(err)
	}

	for _, f := range []string{"cache", "cache2"} {
		if _, err := os.Stat(filepath.Join(R, f)); err != nil {
			t.Errorf("%s: %v", f, err)
		}
	}

	if out, _ := git(t.Context(), R, "status", "--porcelain"); out != "" {
		t.Errorf("status = %q, want clean", out)
	}
}

func TestRefreshCheckoutFailureStops(t *testing.T) {
	t.Parallel()

	tk, R, logPath := refreshTasks(t, [][]string{{"make", "a"}, {"make", "fail"}, {"make", "b"}})

	err := tk.RefreshCheckout(t.Context(), "x")
	if err == nil || !strings.Contains(err.Error(), "make fail") {
		t.Fatalf("err = %v, want the failed command", err)
	}

	if _, serr := os.Stat(filepath.Join(R, "cache2")); serr == nil {
		t.Error("a command ran after the failed one")
	}

	if _, serr := os.Stat(filepath.Join(R, "cache")); serr != nil {
		t.Errorf("ignored file of the first command: %v", serr)
	}

	if log := readFile(t, logPath); !strings.Contains(log, "boom") || !strings.Contains(log, "make fail") {
		t.Errorf("log = %q, want the command and its output", log)
	}
}

func TestRefreshCheckoutDirtyAfter(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct{ target, file, want string }{
		{"edit", "f", "changed\n"},
		{"add", "g", "new\n"},
	} {
		t.Run(tc.target, func(t *testing.T) {
			t.Parallel()

			tk, R, logPath := refreshTasks(t, [][]string{{"make", "a"}, {"make", tc.target}})

			err := tk.RefreshCheckout(t.Context(), "x")
			if !errors.Is(err, ErrDirty) || !strings.Contains(err.Error(), tc.file) {
				t.Fatalf("err = %v, want ErrDirty naming %s", err, tc.file)
			}

			if got := readFile(t, filepath.Join(R, tc.file)); got != tc.want {
				t.Errorf("%s = %q, want it left in place as %q", tc.file, got, tc.want)
			}

			if log := readFile(t, logPath); !strings.Contains(log, "after refresh") || !strings.Contains(log, tc.file) {
				t.Errorf("log = %q, want the dirty status", log)
			}
		})
	}
}

func TestRefreshCheckoutDirtyAtStart(t *testing.T) {
	t.Parallel()

	tk, R, logPath := refreshTasks(t, [][]string{{"make", "a"}})

	if err := os.WriteFile(filepath.Join(R, "f"), []byte("mine\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := tk.RefreshCheckout(t.Context(), "x"); err != nil {
		t.Fatal(err)
	}

	if _, err := os.Stat(filepath.Join(R, "cache")); err == nil {
		t.Error("a command ran in a dirty checkout")
	}

	if log := readFile(t, logPath); !strings.Contains(log, "skipped") {
		t.Errorf("log = %q, want skipped", log)
	}
}

func TestWorktreeRefreshValidate(t *testing.T) {
	t.Parallel()

	top := DefaultWorktree()
	top.Refresh = [][]string{{"make", "env"}}

	if err := top.Validate(); !errors.Is(err, ErrWorktreeConfig) {
		t.Errorf("top level refresh: err = %v, want ErrWorktreeConfig", err)
	}

	if err := DefaultWorktree().Validate(); err != nil {
		t.Errorf("default: %v", err)
	}

	tk := &Tasks{paths: &paths.Paths{Repos: "/r"}, worktree: DefaultWorktree(),
		repositories: repocfg.Config{"x": {Worktree: WorktreeSetup{Refresh: [][]string{{"make", "env"}}}}}}

	if got := tk.worktreeSetup("/r/x").Refresh; len(got) != 1 || got[0][1] != "env" {
		t.Errorf("refresh of x = %v", got)
	}

	if got := tk.worktreeSetup("/r/y").Refresh; got != nil {
		t.Errorf("refresh of y = %v, want none", got)
	}
}

func TestWorktreeSetupOf(t *testing.T) {
	t.Parallel()

	global := []repocfg.Mirror{{Path: "g", From: "g/src"}}
	own := []repocfg.Mirror{{Path: "o", From: "o/src"}}
	tk := &Tasks{paths: &paths.Paths{Repos: "/r"}, worktree: DefaultWorktree(),
		repositories: repocfg.Config{
			"x": {Worktree: WorktreeSetup{Setup: []string{"make", "dev"}}},
			"m": {Worktree: WorktreeSetup{Mirror: own}},
		}}
	tk.worktree.Mirror = global

	if got, _ := tk.WorktreeSetupOf("m"); !slices.Equal(got.Mirror, own) {
		t.Errorf("repo m mirror: %+v", got.Mirror)
	}

	if got, _ := tk.WorktreeSetupOf("x"); !slices.Equal(got.Mirror, global) {
		t.Errorf("repo x mirror: %+v", got.Mirror)
	}

	got, by := tk.WorktreeSetupOf("y")
	if want := DefaultWorktree().WorktreeSetup; !slices.Equal(got.Copy, want.Copy) || !slices.Equal(got.Setup, want.Setup) ||
		got.After != want.After || by != (WorktreeOverride{}) {
		t.Errorf("unlisted repo: %+v, %+v", got, by)
	}

	got, by = tk.WorktreeSetupOf("x")
	if !slices.Equal(got.Setup, []string{"make", "dev"}) || !slices.Equal(got.Copy, DefaultWorktree().Copy) ||
		got.After != DefaultWorktree().After || by != (WorktreeOverride{Setup: true}) {
		t.Errorf("repo x: %+v, %+v", got, by)
	}
}

func TestForgetRowCommitsCard(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("GIT_CEILING_DIRECTORIES", dir)
	os.Unsetenv("GIT_DIR")
	os.Unsetenv("GIT_WORK_TREE")
	sh(t, dir, "git init -q _work && git init -q repos/x")

	p := &paths.Paths{Root: dir, Work: filepath.Join(dir, "_work"), Run: filepath.Join(dir, ".run"), Repos: filepath.Join(dir, "repos"), DB: filepath.Join(dir, "patrol.db")}

	db, err := storetest.Open(t, p)
	if err != nil {
		t.Fatal(err)
	}

	cards := card.New(&card.Config{Tracker: tasktracker.Settings{Site: "https://x"}}, p, db)
	tk := New(p, db, session.New(p, db), nil, cards)
	ctx := t.Context()

	row := card.Row{Repo: "x", Branch: "A-1"}
	if cerr := cards.Create(ctx, &card.Card{Key: "A-1", Title: "t", Worktrees: []card.Row{row}}, ""); cerr != nil {
		t.Fatal(cerr)
	}

	if ferr := tk.ForgetRow(ctx, "A-1", "x", "A-1"); ferr != nil {
		t.Fatal(ferr)
	}

	st, err := tk.workGit(ctx, "status", "--porcelain", "A-1")
	if err != nil || strings.TrimSpace(st) != "" {
		t.Errorf("card dirty: %q, %v", st, err)
	}

	log, err := tk.workGit(ctx, "log", "-1", "--format=%s")
	if err != nil || !strings.Contains(log, "Forget x A-1 in A-1") {
		t.Errorf("%q, %v", log, err)
	}
}

// dropTasks is a Tasks whose card A-1 has the rows A-1, A-2 (a staged change) and A-3 (a running session) in repo x,
// which also holds the worktree B-1 of no row.
func dropTasks(t *testing.T) (tk *Tasks, dir string) {
	t.Helper()

	dir = t.TempDir()
	t.Setenv("GIT_CEILING_DIRECTORIES", dir)
	os.Unsetenv("GIT_DIR")
	os.Unsetenv("GIT_WORK_TREE")
	sh(t, dir, `git init -q _work && git init -q -b main repos/x
cd repos/x && git commit -q --allow-empty -m base
for b in A-1 A-2 A-3 B-1; do git worktree add -q -b $b .claude/worktrees/$b main; done
cd .claude/worktrees/A-2 && echo d > d && git add d`)

	p := &paths.Paths{Root: dir, Work: filepath.Join(dir, "_work"), Run: filepath.Join(dir, ".run"), Repos: filepath.Join(dir, "repos"), DB: filepath.Join(dir, "patrol.db")}

	db, err := storetest.Open(t, p)
	if err != nil {
		t.Fatal(err)
	}

	cards := card.New(&card.Config{Tracker: tasktracker.Settings{Site: "https://x"}}, p, db)
	tk = New(p, db, session.New(p, db), nil, cards)
	rows := []card.Row{{Repo: "x", Branch: "A-1"}, {Repo: "x", Branch: "A-2"}, {Repo: "x", Branch: "A-3"}}

	if cerr := cards.Create(t.Context(), &card.Card{Key: "A-1", Title: "t", Worktrees: rows}, ""); cerr != nil {
		t.Fatal(cerr)
	}

	execFatal(t, db, `INSERT INTO session (name, kind, repo, branch, cwd, state, started_at) VALUES ('A-3:x', 'step', 'x', 'A-3', ?, 'running', 0)`,
		tk.Worktree("x", "A-3"))

	return tk, dir
}

func TestDropRowWorktree(t *testing.T) { //nolint:paralleltest // sets GIT_* env
	tk, dir := dropTasks(t)
	ctx := t.Context()

	for branch, want := range map[string]error{"B-1": ErrNoRow, "A-3": ErrRunning} {
		if derr := tk.DropRowWorktree(ctx, "A-1", "x", branch); !errors.Is(derr, want) {
			t.Errorf("%s: %v", branch, derr)
		}
	}

	if derr := tk.DropRowWorktree(ctx, "A-1", "x", "A-2"); derr == nil {
		t.Error("dirty worktree dropped")
	}

	if ferr := tk.ForgetRow(ctx, "A-1", "x", "A-2"); !errors.Is(ferr, ErrDirty) || !strings.Contains(ferr.Error(), "--worktree") {
		t.Errorf("forget with worktree: %v", ferr)
	}

	checkPresent(t, tk, map[string]bool{"A-1": true, "A-2": true, "A-3": true, "B-1": true})

	if derr := tk.DropRowWorktree(ctx, "A-1", "x", "A-1"); derr != nil {
		t.Fatal(derr)
	}

	if ferr := tk.ForgetRow(ctx, "A-1", "x", "A-1"); ferr != nil {
		t.Fatal(ferr)
	}

	checkPresent(t, tk, map[string]bool{"A-1": false, "A-2": true, "A-3": true, "B-1": true})
	sh(t, dir, "git -C repos/x rev-parse -q --verify refs/heads/A-1")

	c, err := tk.cards.Read(ctx, "A-1")
	if err != nil || len(c.Worktrees) != 2 {
		t.Errorf("rows %+v, %v", c.Worktrees, err)
	}
}

func TestDiscardRowWorktree(t *testing.T) { //nolint:paralleltest // sets GIT_* env
	tk, dir := dropTasks(t)
	ctx := t.Context()

	for branch, want := range map[string]error{"B-1": ErrNoRow, "A-3": ErrRunning} {
		if derr := tk.DiscardRowWorktree(ctx, "A-1", "x", branch); !errors.Is(derr, want) {
			t.Errorf("%s: %v", branch, derr)
		}
	}

	checkPresent(t, tk, map[string]bool{"A-1": true, "A-2": true, "A-3": true, "B-1": true})

	if derr := tk.DiscardRowWorktree(ctx, "A-1", "x", "A-2"); derr != nil {
		t.Fatalf("dirty worktree: %v", derr)
	}

	if derr := tk.DiscardRowWorktree(ctx, "A-1", "x", "A-2"); derr != nil {
		t.Errorf("worktree already gone: %v", derr)
	}

	checkPresent(t, tk, map[string]bool{"A-1": true, "A-2": false, "A-3": true, "B-1": true})
	sh(t, dir, "git -C repos/x rev-parse -q --verify refs/heads/A-2")

	c, err := tk.cards.Read(ctx, "A-1")
	if err != nil || len(c.Worktrees) != 3 {
		t.Errorf("rows %+v, %v", c.Worktrees, err)
	}

	if ferr := tk.ForgetRow(ctx, "A-1", "x", "A-2"); ferr != nil {
		t.Errorf("forget after discard: %v", ferr)
	}
}

// Reusing a local branch behind origin default warns with the count and the rebase command; a new or current branch does not.
func TestAddWorktreeReuseWarns(t *testing.T) {
	t.Parallel()

	tk, dir := noMRTasks(t)
	ctx := t.Context()

	sh(t, dir, `cd repos/x && git branch B-2 main
echo b > b && git add b && git commit -q -m two && echo c > c && git add c && git commit -q -m three && git push -q origin main
git branch B-3 main`)

	_, warning, err := tk.AddWorktree(ctx, "B-1", "x", "B-2")
	if err != nil {
		t.Fatal(err)
	}

	if !strings.Contains(warning, "2 commits") {
		t.Fatalf("warning %q", warning)
	}

	for _, branch := range []string{"B-3", "B-5"} {
		if _, warning, err = tk.AddWorktree(ctx, "B-1", "x", branch); err != nil || warning != "" {
			t.Fatalf("%s: warning %q, err %v", branch, warning, err)
		}
	}
}

// headOf is the commit rev names in dir.
func headOf(t *testing.T, dir, rev string) string {
	t.Helper()

	out, err := git(t.Context(), dir, "rev-parse", rev)
	if err != nil {
		t.Fatal(err)
	}

	return out
}

func TestSyncWorktreeFastForward(t *testing.T) {
	t.Parallel()

	tk, dir := noMRTasks(t)
	sh(t, dir, `git -C repos/x worktree add -q -b B-2 .claude/worktrees/B-2 main
git clone -q origin.git seed 2>/dev/null && cd seed && echo b > b && git add b && git commit -q -m two && git push -q origin main`)

	W := tk.Worktree("x", "B-2")
	if headOf(t, W, "refs/remotes/origin/main") == headOf(t, filepath.Join(dir, "seed"), "HEAD") {
		t.Fatal("the clone already knows origin's new head")
	}

	base, head, moved, err := tk.SyncWorktree(t.Context(), "x", "B-2")
	if err != nil || !moved {
		t.Fatalf("sync: moved %v, %v", moved, err)
	}

	if want := headOf(t, W, "refs/remotes/origin/main"); base != want || head != want || headOf(t, W, "HEAD") != want {
		t.Fatalf("base %s, head %s, want both at origin main %s", base, head, want)
	}
}

func TestSyncWorktreeRebasesOwnCommits(t *testing.T) {
	t.Parallel()

	tk, dir := noMRTasks(t)
	sh(t, dir, "cd repos/x && echo b > b && git add b && git commit -q -m two && git push -q origin main")

	W := tk.Worktree("x", "B-1")

	base, head, moved, err := tk.SyncWorktree(t.Context(), "x", "B-1")
	if err != nil || !moved {
		t.Fatalf("sync: moved %v, %v", moved, err)
	}

	if !ancestor(t.Context(), W, base, head) || head == base {
		t.Fatalf("head %s does not sit on base %s", head, base)
	}

	if log, _ := git(t.Context(), W, gitLog, "--format=%s %G?", base+"..HEAD"); log != "one N" {
		t.Fatalf("own commits after the rebase %q, want one unsigned", log)
	}
}

func TestSyncWorktreeStopsOnConflict(t *testing.T) {
	t.Parallel()

	tk, dir := noMRTasks(t)
	sh(t, dir, "cd repos/x && echo other > f && git add f && git commit -q -m other && git push -q origin main")

	W := tk.Worktree("x", "B-1")

	base, _, moved, err := tk.SyncWorktree(t.Context(), "x", "B-1")
	if !errors.Is(err, ErrConflict) || !strings.Contains(err.Error(), "f") || moved {
		t.Fatalf("sync: moved %v, %v", moved, err)
	}

	if base != headOf(t, W, "refs/remotes/origin/main") || !rebasing(t.Context(), W) || conflicted(t.Context(), W) != "f" {
		t.Fatalf("base %s, rebasing %v, conflicts %q", base, rebasing(t.Context(), W), conflicted(t.Context(), W))
	}
}

func TestSyncWorktreeContinuesResolved(t *testing.T) {
	t.Parallel()

	tk, dir := noMRTasks(t)
	ctx := t.Context()
	W := tk.Worktree("x", "B-1")

	sh(t, dir, "cd repos/x && echo other > f && git add f && git commit -q -m other && git push -q origin main")

	if _, _, _, err := tk.SyncWorktree(ctx, "x", "B-1"); !errors.Is(err, ErrConflict) {
		t.Fatalf("sync: %v", err)
	}

	if _, _, _, err := tk.SyncWorktree(ctx, "x", "B-1"); !errors.Is(err, ErrConflict) {
		t.Fatalf("sync with conflicts left: %v", err)
	}

	sh(t, W, "echo resolved > f && git add f")

	base, head, moved, err := tk.SyncWorktree(ctx, "x", "B-1")
	if err != nil || !moved || rebasing(ctx, W) {
		t.Fatalf("sync after resolving: moved %v, rebasing %v, %v", moved, rebasing(ctx, W), err)
	}

	if !ancestor(ctx, W, base, head) || head != headOf(t, W, "HEAD") {
		t.Fatalf("head %s does not sit on base %s", head, base)
	}
}

func TestSyncWorktreeSkipsDirty(t *testing.T) {
	t.Parallel()

	tk, dir := noMRTasks(t)
	W := tk.Worktree("x", "B-1")
	was := headOf(t, W, "HEAD")

	sh(t, dir, "cd repos/x && echo b > b && git add b && git commit -q -m two && git push -q origin main")
	sh(t, W, "echo edited > f")

	_, head, moved, err := tk.SyncWorktree(t.Context(), "x", "B-1")
	if !errors.Is(err, ErrDirty) || moved || head != was || headOf(t, W, "HEAD") != was {
		t.Fatalf("sync: head %s, moved %v, %v; want %s untouched", head, moved, err, was)
	}

	if data, rerr := os.ReadFile(filepath.Join(W, "f")); rerr != nil || string(data) != "edited\n" {
		t.Fatalf("edit %q, %v", data, rerr)
	}
}

func TestSyncWorktreeSkipsPushed(t *testing.T) {
	t.Parallel()

	tk, dir := mrTasks(t, fakeGitLab())
	W := tk.Worktree("x", "A-1")
	was := headOf(t, W, "HEAD")

	sh(t, dir, "cd repos/x && echo b > b && git add b && git commit -q -m two && git push -q origin main")

	_, head, moved, err := tk.SyncWorktree(t.Context(), "x", "A-1")
	if err != nil || moved || head != was || headOf(t, W, "HEAD") != was {
		t.Fatalf("sync: head %s, moved %v, %v; want %s untouched", head, moved, err, was)
	}
}

func TestSyncWorktreeRebasesRequestedPushed(t *testing.T) {
	t.Parallel()

	tk, dir := mrTasks(t, fakeGitLab())
	ctx := t.Context()
	W := tk.Worktree("x", "A-1")

	sh(t, dir, "cd repos/x && echo b > b && git add b && git commit -q -m two && git push -q origin main")

	if err := tk.RequestRebase(ctx, "x", "A-1"); err != nil {
		t.Fatal(err)
	}

	base, head, moved, err := tk.SyncWorktree(ctx, "x", "A-1")
	if err != nil || !moved {
		t.Fatalf("sync: moved %v, %v", moved, err)
	}

	if want := headOf(t, W, "refs/remotes/origin/main"); base != want || !ancestor(ctx, W, base, head) || head == base {
		t.Fatalf("base %s, head %s: want head on origin main %s", base, head, want)
	}

	wantBase(t, tk, "A-1", base)
}

// foreignPush commits the file g to origin's A-1 from a clone of its own and returns the commit.
func foreignPush(t *testing.T, dir string) string {
	t.Helper()

	sh(t, dir, `git clone -q -b A-1 origin.git foreign 2>/dev/null && cd foreign &&
echo theirs > g && git add g && git commit -q -m g && git push -q origin A-1`)

	return trimmed(t, filepath.Join(dir, "foreign"), "HEAD")
}

// takingTasks is mrTasks with the open part that has the MR.
func takingTasks(t *testing.T) (tk *Tasks, dir string) {
	t.Helper()

	tk, dir = mrTasks(t, fakeGitLab())
	mrPart(t, tk, "A-1")

	return tk, dir
}

func TestSyncWorktreeTakesOriginCommits(t *testing.T) {
	t.Parallel()

	tk, dir := takingTasks(t)
	ctx := t.Context()
	W := tk.Worktree("x", "A-1")
	main := trimmed(t, W, "refs/remotes/origin/HEAD")
	theirs := foreignPush(t, dir)

	base, head, moved, err := tk.SyncWorktree(ctx, "x", "A-1")
	if err != nil || !moved || head != theirs || base != main || trimmed(t, W, "HEAD") != theirs {
		t.Fatalf("sync: base %s, head %s, moved %v, %v; want %s on %s", base, head, moved, err, theirs, main)
	}

	if tip, terr := tk.lastTip(ctx, "A-1", "x", "A-1", kindFollow); terr != nil || tip != theirs {
		t.Fatalf("follow tip %q, %v; want %s", tip, terr, theirs)
	}
}

func TestSyncWorktreeTakenCommitsPush(t *testing.T) {
	t.Parallel()

	tk, dir := takingTasks(t)
	ctx := t.Context()
	W := tk.Worktree("x", "A-1")

	logPushed(t, tk)
	foreignPush(t, dir)

	if _, _, moved, err := tk.SyncWorktree(ctx, "x", "A-1"); err != nil || !moved {
		t.Fatalf("sync: moved %v, %v", moved, err)
	}

	sh(t, W, "echo mine > h && git add h && git commit -q -m mine")

	head, err := tk.Squash(ctx, "A-1", "x", "A-1", "s")
	if err != nil {
		t.Fatalf("squash: %v", err)
	}

	if err = tk.Push(ctx, "A-1", "x", "A-1", ""); err != nil {
		t.Fatalf("push: %v", err)
	}

	origin := filepath.Join(dir, "origin.git")
	if got := trimmed(t, origin, "A-1"); got != strings.TrimSpace(head) {
		t.Fatalf("origin at %s, want %s", got, head)
	}

	if got := headOf(t, origin, "A-1:g"); strings.TrimSpace(got) == "" {
		t.Fatal("origin lost the foreign file")
	}
}

func TestSyncWorktreeKeepsDivergedPushed(t *testing.T) {
	t.Parallel()

	const commit = "echo mine > h && git add h && git commit -q -m mine"

	for name, c := range map[string]struct {
		foreign bool
		local   string
		want    error
	}{
		"diverged": {foreign: true, local: commit},
		"ahead":    {local: commit},
		"dirty":    {foreign: true, local: "echo edited > f", want: ErrDirty},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			tk, dir := takingTasks(t)
			W := tk.Worktree("x", "A-1")

			if c.foreign {
				foreignPush(t, dir)
			}

			sh(t, W, c.local)
			wantSyncLeft(t, tk, c.want)
		})
	}
}

// wantSyncLeft syncs A-1 and checks that HEAD and the files stay, with want as the error and no follow event.
func wantSyncLeft(t *testing.T, tk *Tasks, want error) {
	t.Helper()

	W := tk.Worktree("x", "A-1")
	was, status := trimmed(t, W, "HEAD"), gitOut(t, W, "status", "--porcelain")

	base, head, moved, err := tk.SyncWorktree(t.Context(), "x", "A-1")
	if !errors.Is(err, want) || moved || base == "" || strings.TrimSpace(head) != was {
		t.Fatalf("sync: base %q, head %s, moved %v, %v; want %s, %v", base, head, moved, err, was, want)
	}

	if trimmed(t, W, "HEAD") != was || gitOut(t, W, "status", "--porcelain") != status {
		t.Fatal("the sync touched the worktree")
	}

	wantNoFollow(t, tk)
}

func TestSyncWorktreeRequestedRebaseTakesOriginCommits(t *testing.T) {
	t.Parallel()

	for _, mainMoved := range []bool{false, true} {
		tk, dir := takingTasks(t)
		ctx := t.Context()
		W := tk.Worktree("x", "A-1")

		if mainMoved {
			sh(t, dir, "cd repos/x && echo b > b && git add b && git commit -q -m two && git push -q origin main")
		}

		theirs := foreignPush(t, dir)

		if err := tk.RequestRebase(ctx, "x", "A-1"); err != nil {
			t.Fatal(err)
		}

		base, head, moved, err := tk.SyncWorktree(ctx, "x", "A-1")
		if err != nil || !moved || !ancestor(ctx, W, base, head) || headOf(t, W, "HEAD:g") == "" {
			t.Fatalf("main moved %v: base %s, head %s, moved %v, %v", mainMoved, base, head, moved, err)
		}

		if !mainMoved && strings.TrimSpace(head) != theirs {
			t.Fatalf("head %s, want origin's tip %s", head, theirs)
		}
	}
}

func TestSyncWorktreeRequestedStopsOnConflict(t *testing.T) {
	t.Parallel()

	tk, dir := mrTasks(t, fakeGitLab())
	ctx := t.Context()
	W := tk.Worktree("x", "A-1")

	sh(t, dir, "cd repos/x && echo other > f && git add f && git commit -q -m other && git push -q origin main")

	if err := tk.RequestRebase(ctx, "x", "A-1"); err != nil {
		t.Fatal(err)
	}

	if _, _, moved, err := tk.SyncWorktree(ctx, "x", "A-1"); !errors.Is(err, ErrConflict) || moved || !rebasing(ctx, W) {
		t.Fatalf("sync: moved %v, rebasing %v, %v", moved, rebasing(ctx, W), err)
	}

	sh(t, W, "echo resolved > f && git add f")

	base, head, moved, err := tk.SyncWorktree(ctx, "x", "A-1")
	if err != nil || !moved || rebasing(ctx, W) || !ancestor(ctx, W, base, head) {
		t.Fatalf("sync after resolving: moved %v, rebasing %v, %v", moved, rebasing(ctx, W), err)
	}
}

func wantBase(t *testing.T, tk *Tasks, branch, want string) {
	t.Helper()

	got, err := tk.WorktreeBase(t.Context(), "x", branch)
	if err != nil || got != want {
		t.Fatalf("base of %s: %q, %v; want %q", branch, got, err, want)
	}
}

func TestCreateWorktreeRecordsBase(t *testing.T) {
	t.Parallel()

	tk, dir := noMRTasks(t)
	ctx := t.Context()
	R := filepath.Join(dir, "repos", "x")

	wantBase(t, tk, "B-2", "")

	if _, _, _, err := tk.CreateWorktree(ctx, "x", "B-2"); err != nil {
		t.Fatal(err)
	}

	wantBase(t, tk, "B-2", headOf(t, R, "refs/remotes/origin/main"))

	sh(t, dir, "cd repos/x && echo b > b && git add b && git commit -q -m two && git push -q origin main")

	if _, _, _, err := tk.CreateWorktree(ctx, "x", "B-3"); err != nil {
		t.Fatal(err)
	}

	wantBase(t, tk, "B-3", headOf(t, R, "refs/remotes/origin/main"))
	wantBase(t, tk, "B-2", headOf(t, R, "refs/remotes/origin/main~1"))
}

func TestSyncWorktreeRecordsBase(t *testing.T) {
	t.Parallel()

	tk, dir := noMRTasks(t)
	W := tk.Worktree("x", "B-1")

	sh(t, dir, "cd repos/x && echo b > b && git add b && git commit -q -m two && git push -q origin main")

	base, _, moved, err := tk.SyncWorktree(t.Context(), "x", "B-1")
	if err != nil || !moved {
		t.Fatalf("sync: moved %v, %v", moved, err)
	}

	wantBase(t, tk, "B-1", base)

	sh(t, dir, "cd repos/x && echo c > c && git add c && git commit -q -m three && git push -q origin main")
	sh(t, W, "echo edited > f")

	if _, _, _, err = tk.SyncWorktree(t.Context(), "x", "B-1"); !errors.Is(err, ErrDirty) {
		t.Fatalf("sync: %v", err)
	}

	wantBase(t, tk, "B-1", base)
}

// chatTasks is a Tasks over checkouts x and g/y, each cloned from its own origin with one commit on main.
func chatTasks(t *testing.T) (tk *Tasks, dir string) {
	t.Helper()

	dir = t.TempDir()

	for _, repo := range []string{"x", "g/y"} {
		bare := strings.ReplaceAll(repo, "/", "-") + ".git"
		sh(t, dir, `git init -q --bare -b main `+bare+`
git clone -q `+bare+` repos/`+repo+` 2>/dev/null
cd repos/`+repo+` && echo a > a && git add a && git commit -q -m base && git push -q origin main && git remote set-head origin main`)
	}

	p := &paths.Paths{Root: dir, Work: filepath.Join(dir, "_work"), Run: filepath.Join(dir, ".run"), Repos: filepath.Join(dir, "repos"), DB: filepath.Join(dir, "patrol.db")}
	sh(t, dir, "mkdir _work && git -C _work init -q")

	db, err := storetest.Open(t, p)
	if err != nil {
		t.Fatal(err)
	}

	tk = New(p, db, session.New(p, db), nil, card.New(&card.Config{Tracker: tasktracker.Settings{Site: "https://x"}}, p, db))
	tk.stderr = io.Discard

	return tk, dir
}

func gitOut(t *testing.T, dir string, args ...string) string {
	t.Helper()

	out, err := proc.Git(t.Context(), dir, args...)
	if err != nil {
		t.Fatalf("git %v: %v", args, err)
	}

	return out
}

func hasBranch(t *testing.T, repoDir, branch string) bool {
	t.Helper()

	_, err := proc.Git(t.Context(), repoDir, "rev-parse", "-q", "--verify", "refs/heads/"+branch)

	return err == nil
}

func TestAddChatWorktrees(t *testing.T) {
	t.Parallel()

	tk, dir := chatTasks(t)
	ctx := t.Context()

	dirs, err := tk.AddChatWorktrees(ctx, []string{"x", "g/y", "x"}, "feat/a")
	if err != nil {
		t.Fatal(err)
	}

	if want := []string{tk.Worktree("g/y", "feat/a"), tk.Worktree("x", "feat/a")}; !slices.Equal(dirs, want) {
		t.Fatalf("dirs %v, want %v", dirs, want)
	}

	for _, repo := range []string{"x", "g/y"} {
		wantChatTree(t, tk, filepath.Join(dir, "repos", repo), repo, "feat/a")
	}

	if n := countRows(t, tk.db, `SELECT count(*) FROM item WHERE kind = 'part'`); n != 0 {
		t.Errorf("%d parts filed", n)
	}
}

// wantChatTree expects repo's worktree on branch at origin main with its base recorded.
func wantChatTree(t *testing.T, tk *Tasks, repoDir, repo, branch string) {
	t.Helper()

	if got, want := gitOut(t, tk.Worktree(repo, branch), "rev-parse", "HEAD"), gitOut(t, repoDir, "rev-parse", "origin/main"); got != want {
		t.Errorf("%s worktree at %s, want origin main %s", repo, got, want)
	}

	if base, _ := tk.WorktreeBase(t.Context(), repo, branch); base == "" {
		t.Errorf("%s: no worktree base", repo)
	}
}

func TestAddChatWorktreesRefuses(t *testing.T) {
	t.Parallel()

	tk, dir := chatTasks(t)
	ctx := t.Context()

	sh(t, dir, "git -C repos/g/y branch taken main")

	if _, err := tk.AddChatWorktrees(ctx, []string{"x", "g/y"}, "taken"); !errors.Is(err, ErrChatTree) {
		t.Fatalf("an existing branch: %v", err)
	}

	if _, serr := os.Stat(tk.Worktree("x", "taken")); serr == nil || hasBranch(t, filepath.Join(dir, "repos", "x"), "taken") {
		t.Error("a refused chat left a worktree or branch in x")
	}

	for name, c := range map[string]struct {
		repos  []string
		branch string
	}{"a bad branch name": {[]string{"x"}, "bad..name"}, "no repo": {nil, "c-1"}} {
		if _, err := tk.AddChatWorktrees(ctx, c.repos, c.branch); !errors.Is(err, ErrChatTree) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestCheckChatBranchKeepsGitError(t *testing.T) {
	t.Parallel()

	tk, _ := chatTasks(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	if err := tk.CheckChatBranch(ctx, []string{"x"}, "c-1"); err == nil || errors.Is(err, ErrChatTree) {
		t.Errorf("a git call with no exit status: %v", err)
	}
}

func countRows(t *testing.T, db *sql.DB, query string, args ...any) int {
	t.Helper()

	var n int
	if err := db.QueryRowContext(t.Context(), query, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}

	return n
}

// handTasks is chatTasks with chat worktrees chat-7 of x and g/y, x edited and its hooks failing, and card A-1.
func handTasks(t *testing.T) (tk *Tasks, dir, x string) {
	t.Helper()

	tk, dir = chatTasks(t)

	if _, err := tk.AddChatWorktrees(t.Context(), []string{"x", "g/y"}, "chat-7"); err != nil {
		t.Fatal(err)
	}

	if err := tk.cards.Create(t.Context(), &card.Card{Key: "A-1", Title: "t"}, ""); err != nil {
		t.Fatal(err)
	}

	x = tk.Worktree("x", "chat-7")
	sh(t, dir, `mkdir -p repos/x/.git/hooks
printf '#!/bin/sh\nexit 1\n' > repos/x/.git/hooks/pre-commit && chmod +x repos/x/.git/hooks/pre-commit
cp repos/x/.git/hooks/pre-commit repos/x/.git/hooks/commit-msg && echo new > `+x+`/new`)

	return tk, dir, x
}

func TestHandChatWorktrees(t *testing.T) {
	t.Parallel()

	tk, dir, x := handTasks(t)
	ctx := t.Context()

	base, _ := tk.WorktreeBase(ctx, "x", "chat-7")
	trees := ParseChatTrees(tk.paths.Repos, ChatTreesWords([]string{x, tk.Worktree("g/y", "chat-7")}))

	moved, err := tk.HandChatWorktrees(ctx, "A-1", trees)
	if err != nil {
		t.Fatal(err)
	}

	if want := []Adopted{{Repo: "x", Branch: "A-1-x"}, {Repo: "g/y", Branch: "A-1-y"}}; !slices.Equal(moved, want) {
		t.Errorf("moved %+v, want %+v", moved, want)
	}

	wantHanded(t, tk.Worktree("x", "A-1-x"), "Chat changes for A-1")

	if got := gitOut(t, tk.Worktree("g/y", "A-1-y"), "symbolic-ref", "--short", "HEAD"); got != "A-1-y" {
		t.Errorf("y branch %q", got)
	}

	if _, serr := os.Stat(x); serr == nil || hasBranch(t, filepath.Join(dir, "repos", "x"), "chat-7") {
		t.Error("the chat worktree or branch of x stayed")
	}

	if got, _ := tk.WorktreeBase(ctx, "x", "A-1-x"); got != base || base == "" {
		t.Errorf("x base %q, want %q", got, base)
	}

	if c, rerr := tk.cards.Read(ctx, "A-1"); rerr != nil || len(c.Worktrees) != 2 {
		t.Errorf("card rows %+v, %v", c.Worktrees, rerr)
	}
}

func TestHandChatWorktreesRefusesNestedGit(t *testing.T) {
	t.Parallel()

	tk, _, x := handTasks(t)
	sh(t, x, "mkdir -p sub/.git")

	if _, err := tk.HandChatWorktrees(t.Context(), "A-1", []ChatTree{{Repo: "x", Branch: "chat-7"}}); !errors.Is(err, ErrChatTree) {
		t.Fatalf("a nested .git: %v", err)
	}

	if _, err := os.Stat(x); err != nil {
		t.Errorf("a refused handover moved the worktree: %v", err)
	}
}

// wantHanded expects the worktree wt clean, its last commit subject.
func wantHanded(t *testing.T, wt, subject string) {
	t.Helper()

	if got := gitOut(t, wt, "log", "-1", "--format=%s"); got != subject {
		t.Errorf("%s head %q, want %q", wt, got, subject)
	}

	if got := gitOut(t, wt, "status", "--porcelain"); got != "" {
		t.Errorf("%s left uncommitted: %q", wt, got)
	}
}

func TestHandChatWorktreeOneRepo(t *testing.T) {
	t.Parallel()

	tk, dir := chatTasks(t)
	ctx := t.Context()

	if _, err := tk.AddChatWorktrees(ctx, []string{"x"}, "c-1"); err != nil {
		t.Fatal(err)
	}

	trees := []ChatTree{{Repo: "x", Branch: "c-1"}}

	sh(t, dir, "git -C repos/x branch A-2 main")

	if _, err := tk.HandChatWorktrees(ctx, "A-2", trees); !errors.Is(err, ErrChatTree) {
		t.Fatalf("an existing target branch: %v", err)
	}

	if _, err := os.Stat(tk.Worktree("x", "c-1")); err != nil {
		t.Fatalf("a refused handover moved the worktree: %v", err)
	}

	wantNewCardAdopts(t, tk, trees)
}

// wantNewCardAdopts hands trees to a task with no card yet and expects the card NewCard makes to adopt them.
func wantNewCardAdopts(t *testing.T, tk *Tasks, trees []ChatTree) {
	t.Helper()

	ctx, key := t.Context(), "NOTASK-a3"

	moved, err := tk.HandChatWorktrees(ctx, key, trees)
	if err != nil || !slices.Equal(moved, []Adopted{{Repo: "x", Branch: key}}) {
		t.Fatalf("moved %+v, %v", moved, err)
	}

	if got := gitOut(t, tk.Worktree("x", key), "symbolic-ref", "--short", "HEAD"); got != key {
		t.Errorf("branch %q, want %s", got, key)
	}

	if _, _, err = tk.NewCard(ctx, key, "Title"); err != nil {
		t.Fatal(err)
	}

	if c, rerr := tk.cards.Read(ctx, key); rerr != nil || len(c.Worktrees) != 1 || c.Worktrees[0].Branch != key {
		t.Errorf("the new card's rows %+v, %v; want the chat's worktree", c.Worktrees, rerr)
	}
}

func TestChatPartBranch(t *testing.T) {
	t.Parallel()

	trees := []ChatTree{{Repo: "a/Pay_Ments"}, {Repo: "b/pay_ments"}, {Repo: "c/Core"}}

	for repo, want := range map[string]string{"a/Pay_Ments": "K-1-a-pay-ments", "b/pay_ments": "K-1-b-pay-ments", "c/Core": "K-1-core"} {
		if got := ChatPartBranch("K-1", trees, repo); got != want {
			t.Errorf("%s: %q, want %q", repo, got, want)
		}
	}

	if got := ChatPartBranch("K-1", trees[:1], "a/Pay_Ments"); got != "K-1" {
		t.Errorf("one repo: %q", got)
	}
}

func TestRemoveChatWorktrees(t *testing.T) {
	t.Parallel()

	tk, dir := chatTasks(t)
	ctx := t.Context()

	dirs, err := tk.AddChatWorktrees(ctx, []string{"x", "g/y"}, "feat/b")
	if err != nil {
		t.Fatal(err)
	}

	sh(t, dirs[0], "echo dirty > dirty")

	outside := filepath.Join(dir, "elsewhere", ".claude", "worktrees", "z")
	words := ChatTreesWords(append(slices.Clone(dirs), outside, filepath.Join(dir, "repos", "x"))) + " --other " + dirs[0]

	trees := ParseChatTrees(tk.paths.Repos, words)
	if want := []ChatTree{{Repo: "g/y", Branch: "feat/b"}, {Repo: "x", Branch: "feat/b"}}; !slices.Equal(trees, want) {
		t.Fatalf("parsed %+v, want %+v", trees, want)
	}

	if err = tk.RemoveChatWorktrees(ctx, trees); err != nil {
		t.Fatal(err)
	}

	for _, repo := range []string{"x", "g/y"} {
		R := filepath.Join(dir, "repos", repo)
		if _, serr := os.Stat(filepath.Join(R, ".claude", "worktrees", "feat")); serr == nil || hasBranch(t, R, "feat/b") {
			t.Errorf("%s keeps the chat worktree or branch", repo)
		}

		if base, _ := tk.WorktreeBase(ctx, repo, "feat/b"); base != "" {
			t.Errorf("%s keeps the base row", repo)
		}
	}

	if err = tk.RemoveChatWorktrees(ctx, trees); err != nil {
		t.Errorf("a second remove: %v", err)
	}
}
