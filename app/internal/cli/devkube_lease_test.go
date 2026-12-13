package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"patrol/internal/app"
	"patrol/internal/card"
	"patrol/internal/devkube"
	"patrol/internal/gate"
	"patrol/internal/session"
	"patrol/internal/tasks"
	"patrol/internal/tracker"
)

// livePlanner puts a running session named name on a real process that proc.IsClaude accepts.
func livePlanner(t *testing.T, a *app.App, name string) {
	t.Helper()

	sleep, err := exec.LookPath("sleep")
	if err != nil {
		t.Skip(err)
	}

	bin := filepath.Join(t.TempDir(), "claude")
	if err = os.Symlink(sleep, bin); err != nil {
		t.Skip(err)
	}

	cmd := exec.CommandContext(t.Context(), bin, "60")
	if err = cmd.Start(); err != nil {
		t.Skip(err)
	}

	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })

	s := &session.Session{Name: name, Kind: session.KindPlanner, State: session.StateRunning, PID: cmd.Process.Pid}
	if !s.Alive() {
		t.Skip("ps cannot see the fake claude")
	}

	if err = a.Sessions.Put(t.Context(), s); err != nil {
		t.Fatal(err)
	}
}

func gitRepoWith(t *testing.T, name, text string) string {
	t.Helper()

	wt := t.TempDir()

	for _, args := range [][]string{{"init", "-q"}, {"add", "."}, {"commit", "-q", "-m", "one"}} {
		if args[0] == "add" {
			if err := os.WriteFile(filepath.Join(wt, name), []byte(text), 0o600); err != nil {
				t.Fatal(err)
			}
		}

		if out, err := exec.CommandContext(t.Context(), "git", append([]string{"-C", wt}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}

	return wt
}

// A test step uses the lease its runner took: up never queues, is refused without the lease or after an edit, and
// down frees only the part's lease; the planner queues behind the part and its down leaves the part's lease be.
func TestDevkubeStepLease(t *testing.T) {
	t.Parallel()

	a := stewardApp(t, "")
	ctx := t.Context()

	if _, err := a.DB.ExecContext(ctx, `INSERT INTO task (key, stage) VALUES ('A-1', 'parts')`); err != nil {
		t.Fatal(err)
	}

	wt := gitRepoWith(t, "a.txt", "a\n")
	leases := devkube.NewLeases(a.DB, a.Devkube)
	mk := func(part int64) *devkubeLease {
		return &devkubeLease{leases: leases, a: a, step: 9,
			claim: devkube.Claim{Context: "kind-dev", Namespace: "core", Task: "A-1", Part: part, Worktree: wt, Session: "s"}}
	}

	step, planner := mk(7), mk(0)

	if err := step.admit(ctx, "up"); !errors.Is(err, errNotHeld) {
		t.Fatalf("up without the part's lease: %v, want a refusal", err)
	}

	if _, err := leases.Take(ctx, &step.claim, nil); err != nil {
		t.Fatal(err)
	}

	saveBaseline(t, a, wt)

	if err := step.admit(ctx, "up"); err != nil {
		t.Fatalf("up with the runner's lease: %v", err)
	}

	if err := os.WriteFile(filepath.Join(wt, "a.txt"), []byte("edited\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := step.admit(ctx, "deploy"); !errors.Is(err, errEdited) {
		t.Fatalf("deploy after an edit: %v, want a refusal", err)
	}

	checkRecheckedRuns(t, step, 1, errEdited)
	checkRecheckedRuns(t, planner, 2, nil)

	checkPlannerBehindPart(t, planner, leases)
	checkPartRelease(t, step, leases)
}

// checkRecheckedRuns calls make twice on an edited worktree: want is the second call's error, made how often make ran.
func checkRecheckedRuns(t *testing.T, l *devkubeLease, made int, want error) {
	t.Helper()

	runs := 0
	run := l.recheckedRuns(t.Context(), func() error {
		runs++

		return nil
	})

	if err := run(); err != nil {
		t.Fatalf("part %d, first make: %v", l.claim.Part, err)
	}

	if err := run(); !errors.Is(err, want) || runs != made {
		t.Fatalf("part %d, second make: %v after %d runs, want %v after %d", l.claim.Part, err, runs, want, made)
	}
}

// saveBaseline writes the baseline the runner keeps for part 7's step 9.
func saveBaseline(t *testing.T, a *app.App, wt string) {
	t.Helper()

	base, err := devkube.Capture(t.Context(), wt)
	if err != nil {
		t.Fatal(err)
	}

	path := devkube.BaselinePath(tracker.ItemDir(a.Paths.Work, 7), 9)
	if err = os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}

	if err = base.Save(path); err != nil {
		t.Fatal(err)
	}
}

// checkPartRelease says the part's down frees its lease, and then it holds none.
func checkPartRelease(t *testing.T, step *devkubeLease, leases *devkube.Leases) {
	t.Helper()

	if err := step.own(t.Context()); err != nil {
		t.Fatal(err)
	}

	if err := step.release(t.Context()); err != nil {
		t.Fatal(err)
	}

	if h, _ := leases.Holder(t.Context(), "kind-dev", "core"); h != nil {
		t.Fatalf("lease after the part's down: %+v", h)
	}

	if err := step.own(t.Context()); !errors.Is(err, errNotHeld) {
		t.Fatalf("own after the release: %v", err)
	}
}

// checkPlannerBehindPart says the planner's up queues behind the part, naming it, and its down leaves the part's lease be.
func checkPlannerBehindPart(t *testing.T, planner *devkubeLease, leases *devkube.Leases) {
	t.Helper()

	var ee exitError

	if err := planner.admit(t.Context(), "up"); !errors.As(err, &ee) || ee.code != exitLeaseBusy || !strings.Contains(err.Error(), "part #7") {
		t.Fatalf("planner's up against the part's lease: %v, want a wait naming the part", err)
	}

	if err := planner.admit(t.Context(), "down"); !errors.As(err, &ee) || ee.code != exitLeaseBusy {
		t.Fatalf("planner's down against the part's lease: %v, want a refusal", err)
	}

	if h, _ := leases.Holder(t.Context(), "kind-dev", "core"); h == nil || h.Part != 7 {
		t.Fatalf("holder %+v, want part 7 still", h)
	}
}

// The lease keeps the --tools and --full of the holder's up, and shows nothing to another claim.
func TestDevkubeLeaseFull(t *testing.T) {
	t.Parallel()

	a := stewardApp(t, "")
	ctx := t.Context()
	leases := devkube.NewLeases(a.DB, a.Devkube)
	mk := func(task string) *devkubeLease {
		return &devkubeLease{leases: leases, a: a,
			claim: devkube.Claim{Context: "kind-dev", Namespace: "core", Task: task, Worktree: "/w", Session: "s"}}
	}

	holder, other := mk("A-1"), mk("B-2")

	if _, err := leases.Take(ctx, &holder.claim, nil); err != nil {
		t.Fatal(err)
	}

	check := func(l *devkubeLease, wantTools, wantFull bool, wantSets []string, what string) {
		t.Helper()

		tools, full, sets, err := l.held(ctx)
		if err != nil || tools != wantTools || full != wantFull || !slices.Equal(sets, wantSets) {
			t.Fatalf("%s: held = %v, %v, %v, %v; want %v, %v, %v", what, tools, full, sets, err, wantTools, wantFull, wantSets)
		}
	}

	check(holder, false, false, nil, "new lease")

	if err := holder.setHeld(ctx, false, true, []string{"a=b"}); err != nil {
		t.Fatal(err)
	}

	check(holder, false, true, []string{"a=b"}, "holder after up --full --set")
	check(other, false, false, nil, "another claim")

	if err := holder.setHeld(ctx, false, false, nil); err != nil {
		t.Fatal(err)
	}

	check(holder, false, false, nil, "holder after a plain up")
}

// The verbs that reach the namespace refuse a test step whose part holds no lease, before they run kubectl or make.
func TestDevkubeVerbsNeedTheLease(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	a := stewardApp(t, "")
	a.Paths.Repos = t.TempDir()
	a.Cards = card.New(&card.Config{}, a.Paths, a.DB)
	a.Tasks = tasks.New(a.Paths, a.DB, a.Sessions, nil, a.Cards)
	a.Gate = &gate.Config{Contexts: []string{"kind-dev"}}
	a.Devkube = toolsDevkube()

	if err := a.Cards.Create(ctx, &card.Card{Key: "A-1", Title: "t"}, "## Next\n"); err != nil {
		t.Fatal(err)
	}

	if _, err := a.Tracker.EnsurePart(ctx, "A-1", "svc/core", "b"); err != nil {
		t.Fatal(err)
	}

	wt := a.Tasks.Worktree("svc/core", "b")
	if err := os.MkdirAll(wt, 0o750); err != nil {
		t.Fatal(err)
	}

	for _, args := range [][]string{
		{"wait", wt}, {"wait", wt, "api"}, {"logs", wt, "api"}, {"forward", wt, "api", "80"}, {"sql", wt, "demo-db", "SELECT 1"},
	} {
		err := runAs(t, a, tracker.StepSession(7, tracker.RoleTester, 9), append([]string{"devkube"}, args...)...)

		var ee exitError
		if !errors.Is(err, errNotHeld) || !errors.As(err, &ee) || ee.code != exitUsage {
			t.Errorf("devkube %v without the part's lease = %v, want a usage refusal", args, err)
		}
	}
}

// bodyServer serves one allowed devkube port and returns what it got, as "METHOD BODY".
func bodyServer(t *testing.T, a *app.App) (port string, got func() []string) {
	t.Helper()

	var (
		mu   sync.Mutex
		seen []string
	)

	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)

		mu.Lock()
		defer mu.Unlock()

		seen = append(seen, r.Method+" "+string(b))
	}))
	t.Cleanup(srv.Close)

	addr, ok := srv.Listener.Addr().(*net.TCPAddr)
	if !ok {
		t.Fatal("no TCP address")
	}

	a.Devkube = toolsDevkube()
	a.Devkube.Ports = devkube.Ports{First: addr.Port, Last: addr.Port}

	return strconv.Itoa(addr.Port), func() []string {
		mu.Lock()
		defer mu.Unlock()

		out := seen
		seen = nil

		return out
	}
}

// bodyWorktree is a new task's part with a git worktree, and the part's id.
func bodyWorktree(t *testing.T, a *app.App, key string) (wt string, part int64) {
	t.Helper()

	if err := a.Cards.Create(t.Context(), &card.Card{Key: key, Title: "t"}, "## Next\n"); err != nil {
		t.Fatal(err)
	}

	p, err := a.Tracker.EnsurePart(t.Context(), key, "svc/core", key)
	if err != nil {
		t.Fatal(err)
	}

	wt = a.Tasks.Worktree("svc/core", key)

	repo := filepath.Join(a.Paths.Repos, "svc", "core")
	if err = os.MkdirAll(repo, 0o750); err != nil {
		t.Fatal(err)
	}

	for _, args := range [][]string{
		{"init", "-q"},
		{"-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false", "commit", "-q", "--allow-empty", "-m", "one"},
		{"worktree", "add", "-q", "-b", key, wt},
	} {
		if out, gerr := exec.CommandContext(t.Context(), "git", append([]string{"-C", repo}, args...)...).CombinedOutput(); gerr != nil {
			t.Fatalf("git %v: %v\n%s", args, gerr, out)
		}
	}

	return wt, p.ID
}

// linkBodies puts in own link.json, a symlink to target, and hard.json, a hardlink to an outside file holding content.
func linkBodies(t *testing.T, own, target, content string) {
	t.Helper()

	if err := os.Symlink(target, filepath.Join(own, "link.json")); err != nil {
		t.Skip(err)
	}

	linked := filepath.Join(t.TempDir(), "linked.json")
	writeFiles(t, map[string]string{linked: content})

	if err := os.Link(linked, filepath.Join(own, "hard.json")); err != nil {
		t.Skip(err)
	}
}

// -d @FILE sends a .json of an allowed worktree as the body, and a refusal never prints the content.
func TestDevkubeHTTPBodyFile(t *testing.T) {
	t.Parallel()

	a := stewardApp(t, "")
	a.Paths.Repos = t.TempDir()
	a.Cards = card.New(&card.Config{}, a.Paths, a.DB)
	a.Tasks = tasks.New(a.Paths, a.DB, a.Sessions, nil, a.Cards)
	a.Gate = &gate.Config{Contexts: []string{"kind-dev"}}
	port, got := bodyServer(t, a)

	own, part := bodyWorktree(t, a, "A-1")
	other, _ := bodyWorktree(t, a, "B-2")
	outside := t.TempDir()

	const content = `{"k":"s3cret"}`

	body := filepath.Join(own, "body.json")

	files := map[string]string{
		body: content, filepath.Join(other, "body.json"): content, filepath.Join(outside, "body.json"): content,
		filepath.Join(own, ".gitignore"): "ignored.json\n", filepath.Join(own, "ignored.json"): content,
		filepath.Join(own, "sub", ".git", "x.json"): content, filepath.Join(own, ".env.json"): content,
		filepath.Join(own, "body.txt"): content, filepath.Join(own, "empty.json"): "",
		filepath.Join(own, "at.json"): "@s3cret",
	}
	if err := os.MkdirAll(filepath.Join(own, "sub", ".git"), 0o750); err != nil {
		t.Fatal(err)
	}

	writeFiles(t, files)

	linkBodies(t, own, filepath.Join(outside, "body.json"), content)

	tester := tracker.StepSession(part, tracker.RoleTester, 9)
	send := func(sess, file string, more ...string) error {
		return runAs(t, a, sess, append([]string{"devkube", "http", port, "/x", "-d", "@" + file}, more...)...)
	}

	checkBodyRefused(t, send, tester, body)

	claim := devkube.Claim{Context: "kind-dev", Namespace: "core", Task: "A-1", Part: part, Worktree: own, Session: tester}
	if _, err := devkube.NewLeases(a.DB, a.Devkube).Take(t.Context(), &claim, nil); err != nil {
		t.Fatal(err)
	}

	for _, c := range []struct{ sess, file string }{{tester, body}, {"", body}, {"", filepath.Join(other, "body.json")}} {
		if err := send(c.sess, c.file); err != nil {
			t.Fatalf("%q sends %s: %v", c.sess, c.file, err)
		}

		if seen := got(); !slices.Equal(seen, []string{"POST " + content}) {
			t.Fatalf("%q sends %s: server got %q", c.sess, c.file, seen)
		}
	}

	if err := send(tester, body, "--parallel", "2", "--requests", "3"); err != nil {
		t.Fatal(err)
	}

	if seen := got(); !slices.Equal(seen, slices.Repeat([]string{"POST " + content}, 3)) {
		t.Fatalf("--parallel: server got %q", seen)
	}

	checkBodyRefused(t, send, "", filepath.Join(outside, "body.json"))

	for _, name := range []string{
		"link.json", "hard.json", "ignored.json", "sub/.git/x.json", ".env.json", "body.txt", "empty.json", "none.json", "at.json",
	} {
		checkBodyRefused(t, send, tester, filepath.Join(own, name))
	}

	checkBodyRefused(t, send, tester, filepath.Join(other, "body.json"))

	if seen := got(); len(seen) != 0 {
		t.Fatalf("a refused call reached the server: %q", seen)
	}
}

// A file swapped between the checks and the read is refused, and the new target's content never comes back.
func TestReadBodyFileSwap(t *testing.T) {
	t.Parallel()

	const content = `{"k":"own"}`

	for name, swap := range map[string]func(from, to string) error{
		"symlink": func(outside, body string) error {
			if err := os.Remove(body); err != nil {
				return err
			}

			return os.Symlink(outside, body)
		},
		"another file": os.Rename,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			wt := t.TempDir()
			if out, err := exec.CommandContext(t.Context(), "git", "-C", wt, "init", "-q").CombinedOutput(); err != nil {
				t.Fatalf("git init: %v\n%s", err, out)
			}

			body, outside := filepath.Join(wt, "body.json"), filepath.Join(t.TempDir(), "outside.json")
			writeFiles(t, map[string]string{body: content, outside: "s3cret"})

			got, err := readBodyFile(t.Context(), []string{wt}, body, nil)
			if err != nil || got != content {
				t.Fatalf("no swap = %q, %v", got, err)
			}

			got, err = readBodyFile(t.Context(), []string{wt}, body, func() {
				if serr := swap(outside, body); serr != nil {
					t.Error(serr)
				}
			})
			if got != "" || !errors.Is(err, devkube.ErrArg) || strings.Contains(err.Error(), "s3cret") {
				t.Errorf("swapped = %q, %v, want a refusal without the content", got, err)
			}
		})
	}
}

func checkBodyRefused(t *testing.T, send func(sess, file string, more ...string) error, sess, file string) {
	t.Helper()

	err := send(sess, file)

	var ee exitError
	if !errors.As(err, &ee) || ee.code != exitUsage || !errors.Is(err, devkube.ErrArg) ||
		!strings.Contains(err.Error(), "-d @FILE") && !strings.Contains(err.Error(), file) || strings.Contains(err.Error(), "s3cret") {
		t.Errorf("%q sends %s = %v, want a usage refusal without the content", sess, file, err)
	}
}

// The new verbs refuse a write before they look for a lease.
func TestDevkubeSQLRefusesWrites(t *testing.T) {
	t.Parallel()

	a := stewardApp(t, "")

	for _, sql := range []string{"UPDATE applications SET secret_id = 1", "SELECT 1; SELECT 2", "SET default_transaction_read_only = off"} {
		err := runArgs(t, a, "devkube", "sql", "/work/tree", "demo-db", sql)

		var ee exitError
		if !errors.As(err, &ee) || ee.code != exitUsage || !errors.Is(err, devkube.ErrArg) {
			t.Errorf("devkube sql %q = %v, want a usage refusal", sql, err)
		}
	}

	for _, args := range [][]string{
		{"  ;", "--write"},
		{"--write"},
		{},
		{"--file", "/work/s.sql", "SELECT 1", "--write"},
		{"SELECT 1", "--wait", "5m", "--write"},
		{"SELECT 1", "--wait=-1s"},
		{"SELECT 1", "--wait", "10m"},
	} {
		err := runArgs(t, a, append([]string{"devkube", "sql", "/work/tree", "demo-db"}, args...)...)

		var ee exitError
		if !errors.As(err, &ee) || ee.code != exitUsage || !errors.Is(err, devkube.ErrArg) {
			t.Errorf("devkube sql %q = %v, want a usage refusal", args, err)
		}
	}
}

// A write on a lease another task holds is refused by the ownership check, before psql runs.
func TestDevkubeSQLWriteForeignLease(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	a := stewardApp(t, "")
	a.Paths.Repos = t.TempDir()
	a.Cards = card.New(&card.Config{}, a.Paths, a.DB)
	a.Tasks = tasks.New(a.Paths, a.DB, a.Sessions, nil, a.Cards)
	a.Gate = &gate.Config{Contexts: []string{"kind-dev"}}
	a.Devkube = toolsDevkube()

	if err := a.Cards.Create(ctx, &card.Card{Key: "A-1", Title: "t"}, "## Next\n"); err != nil {
		t.Fatal(err)
	}

	if _, err := a.Tracker.EnsurePart(ctx, "A-1", "svc/core", "b"); err != nil {
		t.Fatal(err)
	}

	wt := a.Tasks.Worktree("svc/core", "b")
	if err := os.MkdirAll(wt, 0o750); err != nil {
		t.Fatal(err)
	}

	other := devkube.Claim{Context: "kind-dev", Namespace: "core", Task: "B-2", Part: 3, Worktree: "/w/b", Session: "other"}
	if _, err := devkube.NewLeases(a.DB, a.Devkube).Take(ctx, &other, nil); err != nil {
		t.Fatal(err)
	}

	err := runAs(t, a, tracker.StepSession(7, tracker.RoleTester, 9), "devkube", "sql", wt, "demo-db", "CREATE TABLE x (a int)", "--write")

	var ee exitError
	if !errors.Is(err, errNotHeld) || !errors.As(err, &ee) || ee.code != exitUsage {
		t.Fatalf("devkube sql --write on another lease = %v, want a usage refusal", err)
	}
}

// --file reads only a file that resolves inside the worktree.
func TestDevkubeSQLFileOutsideWorktree(t *testing.T) {
	t.Parallel()

	w, out := t.TempDir(), t.TempDir()
	inside, outside := filepath.Join(w, "s.sql"), filepath.Join(out, "s.sql")

	for _, p := range []string{inside, outside} {
		if err := os.WriteFile(p, []byte("CREATE TABLE t (a int);\nINSERT INTO t VALUES (1);\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	link := filepath.Join(w, "link.sql")
	if err := os.Symlink(outside, link); err != nil {
		t.Skip(err)
	}

	empty := filepath.Join(w, "empty.sql")
	if err := os.WriteFile(empty, []byte(" ;\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	got, err := readScript(w, inside)
	if err != nil || !strings.HasPrefix(got, "CREATE TABLE t") {
		t.Fatalf("readScript inside = %q, %v, want the script", got, err)
	}

	for name, path := range map[string]string{
		"outside": outside, "symlink out": link, "missing": filepath.Join(w, "none.sql"), "empty": empty,
	} {
		if _, err = readScript(w, path); !errors.Is(err, devkube.ErrArg) {
			t.Errorf("readScript %s = %v, want a usage refusal", name, err)
		}
	}

	checkFileFlags(t, w, inside)
}

// checkFileFlags says --file with sql is refused as a usage error.
func checkFileFlags(t *testing.T, w, file string) {
	t.Helper()

	a := stewardApp(t, "")
	err := runArgs(t, a, "devkube", "sql", w, "demo-db", "--file", file, "SELECT 1", "--write")

	var ee exitError
	if !errors.As(err, &ee) || ee.code != exitUsage || !errors.Is(err, devkube.ErrArg) {
		t.Errorf("devkube sql --file with sql = %v, want a usage refusal", err)
	}
}

// --file without --write takes one read-only statement.
func TestDevkubeSQLFileReadOnly(t *testing.T) {
	t.Parallel()

	w, out := t.TempDir(), t.TempDir()
	files := map[string]string{
		"select.sql": "SELECT a.id, 'x y'\nFROM t a\nWHERE a.b = 'q';\n",
		"insert.sql": "INSERT INTO t VALUES (1);\n",
		"two.sql":    "SELECT 1; SELECT 2;\n",
	}

	for name, text := range files {
		if err := os.WriteFile(filepath.Join(w, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	outside := filepath.Join(out, "s.sql")
	if err := os.WriteFile(outside, []byte("SELECT 1"), 0o600); err != nil {
		t.Fatal(err)
	}

	got, err := readSQLFile(w, filepath.Join(w, "select.sql"), false)
	if err != nil || !strings.Contains(got, "FROM t a") {
		t.Fatalf("readSQLFile select = %q, %v, want the statement", got, err)
	}

	for _, name := range []string{"insert.sql", "two.sql"} {
		if _, err = readSQLFile(w, filepath.Join(w, name), false); !errors.Is(err, devkube.ErrArg) {
			t.Errorf("readSQLFile %s read-only = %v, want a usage refusal", name, err)
		}

		if _, err = readSQLFile(w, filepath.Join(w, name), true); err != nil {
			t.Errorf("readSQLFile %s with write = %v, want it accepted", name, err)
		}
	}

	if _, err = readSQLFile(w, outside, false); !errors.Is(err, devkube.ErrArg) {
		t.Errorf("readSQLFile outside = %v, want a usage refusal", err)
	}
}

func TestDevkubeSQLFileNeedsNoWrite(t *testing.T) {
	t.Parallel()

	if _, err := (&DevkubeSQL{File: "s.sql"}).checkInput(); err != nil {
		t.Errorf("checkInput --file without --write = %v, want it accepted", err)
	}
}

var errExit = errors.New("exit")

func TestWaitDeployDone(t *testing.T) {
	t.Parallel()

	const poll = 5 * time.Millisecond

	t.Run("no marker", func(t *testing.T) {
		t.Parallel()

		if err := waitDeployDone(t.Context(), filepath.Join(t.TempDir(), "none.pid"), poll, time.Second); err != nil {
			t.Fatalf("no marker: %v", err)
		}
	})

	t.Run("dead pid", func(t *testing.T) {
		t.Parallel()

		dead := exec.CommandContext(t.Context(), "true")
		if err := dead.Run(); err != nil {
			t.Fatal(err)
		}

		stale := filepath.Join(t.TempDir(), "stale.pid")
		if err := os.WriteFile(stale, []byte(strconv.Itoa(dead.Process.Pid)), 0o600); err != nil {
			t.Fatal(err)
		}

		if err := waitDeployDone(t.Context(), stale, poll, time.Second); err != nil {
			t.Fatalf("dead pid: %v", err)
		}

		if _, err := os.Stat(stale); err == nil {
			t.Fatal("the stale marker stays")
		}
	})

	t.Run("live pid", func(t *testing.T) {
		t.Parallel()

		testWaitLive(t, filepath.Join(t.TempDir(), "live.pid"), poll)
	})
}

func TestWaitDeployment(t *testing.T) {
	t.Parallel()

	const poll = time.Millisecond

	t.Run("appears late", func(t *testing.T) {
		t.Parallel()

		calls := 0
		exists := func(context.Context) (bool, error) {
			calls++

			return calls == 4, nil
		}

		if err := waitDeployment(t.Context(), "api", exists, poll, time.Minute); err != nil || calls != 4 {
			t.Fatalf("waitDeployment = %v after %d calls", err, calls)
		}
	})

	for name, exists := range map[string]func(context.Context) (bool, error){
		"never appears": func(context.Context) (bool, error) { return false, nil },
		"limit during the call": func(ctx context.Context) (bool, error) {
			<-ctx.Done()

			return false, errExit
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			const limit = 20 * time.Millisecond

			err := waitDeployment(t.Context(), "api", exists, poll, limit)

			ee, ok := errors.AsType[exitError](err)
			if !ok || ee.code != 1 || !errors.Is(err, errNoDeployment) ||
				!strings.Contains(err.Error(), "deploy/api within "+limit.String()) {
				t.Fatalf("waitDeployment = %v", err)
			}
		})
	}

	t.Run("exists error", func(t *testing.T) {
		t.Parallel()

		calls := 0
		exists := func(context.Context) (bool, error) {
			calls++

			return false, errExit
		}

		if err := waitDeployment(t.Context(), "api", exists, poll, time.Minute); !errors.Is(err, errExit) || calls != 1 {
			t.Fatalf("waitDeployment = %v after %d calls", err, calls)
		}
	})
}

func testWaitLive(t *testing.T, live string, poll time.Duration) {
	t.Helper()

	remove, err := writeDeployMarker(live)
	if err != nil {
		t.Fatal(err)
	}

	done := make(chan error, 1)

	go func() { done <- waitDeployDone(t.Context(), live, poll, time.Minute) }()

	select {
	case err = <-done:
		t.Fatalf("returned with the deploy running: %v", err)
	case <-time.After(50 * time.Millisecond):
	}

	remove()

	if err = <-done; err != nil {
		t.Fatalf("after the marker went: %v", err)
	}

	remove, err = writeDeployMarker(live)
	if err != nil {
		t.Fatal(err)
	}
	defer remove()

	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	if err = waitDeployDone(ctx, live, poll, time.Minute); !errors.Is(err, errDeployWait) {
		t.Fatalf("cancelled: %v", err)
	}

	if err = waitDeployDone(t.Context(), live, poll, 20*time.Millisecond); !errors.Is(err, errDeployWait) {
		t.Fatalf("limit: %v", err)
	}
}

// retryRun runs deployRetry with make failing as fails says and lists as the successive job lists, "!" a kubectl error.
func retryRun(t *testing.T, lists []string, fails []bool, waitFor string, waitErr error) (calls string, err error) {
	t.Helper()

	var trace []string

	runs, listed := 0, 0
	deploy := func() error {
		trace = append(trace, "make")
		runs++

		if fails[runs-1] {
			return fmt.Errorf("make %d: %w", runs, errExit)
		}

		return nil
	}
	kube := deployKube{
		waitFor: waitFor,
		output: func(context.Context, []string) ([]byte, error) {
			name := lists[listed]
			listed++

			switch name {
			case "!":
				return nil, errNoDeployment
			case "":
				return []byte(`{"items":[]}`), nil
			}

			return []byte(`{"items":[{"metadata":{"name":"` + name +
				`"},"status":{"conditions":[{"type":"Failed","status":"True"}]}}]}`), nil
		},
		attached: func(_ context.Context, argv []string) error {
			trace = append(trace, argv[3])
			if argv[3] == "rollout" {
				return waitErr
			}

			return nil
		},
	}

	err = deployRetry(t.Context(), "kind-dev", "core", deploy, kube)

	return strings.Join(trace, " "), err
}

func TestDeployRetry(t *testing.T) {
	t.Parallel()

	const job = "core-migrations"

	for name, c := range map[string]struct {
		lists []string
		fails []bool
		first string
		wait  error
		calls string
		err   string
	}{
		"success":        {lists: []string{""}, fails: []bool{false}, calls: "make"},
		"leftover job":   {lists: []string{job}, fails: []bool{false}, calls: "delete make"},
		"retried":        {lists: []string{"", job}, fails: []bool{true, false}, first: "db", calls: "make logs delete rollout make"},
		"waits for none": {lists: []string{"", job}, fails: []bool{true, false}, calls: "make logs delete make"},
		"no failed job":  {lists: []string{"", ""}, fails: []bool{true}, calls: "make", err: "make 1"},
		"second failure": {lists: []string{"", job, job}, fails: []bool{true, true}, first: "db", calls: "make logs delete rollout make logs", err: "make 2"},
		"kubectl error":  {lists: []string{"!", "!"}, fails: []bool{true}, calls: "make", err: "make 1"},
		"wait fails":     {lists: []string{"", job}, fails: []bool{true, false}, first: "db", wait: errNoDeployment, calls: "make logs delete rollout make"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			calls, err := retryRun(t, c.lists, c.fails, c.first, c.wait)
			if calls != c.calls {
				t.Errorf("calls %q, want %q", calls, c.calls)
			}

			if (c.err == "") != (err == nil) || err != nil && (!errors.Is(err, errExit) || !strings.HasPrefix(err.Error(), c.err)) {
				t.Errorf("deployRetry = %v, want %q", err, c.err)
			}
		})
	}
}

func TestKeepForward(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(t.Context())
	runs := 0

	err := keepForward(ctx, func(context.Context) error {
		runs++
		if runs == 3 {
			cancel()
		}

		time.Sleep(30 * time.Millisecond)

		return errExit
	}, 20*time.Millisecond, time.Millisecond)

	if !errors.Is(err, errExit) || runs != 3 {
		t.Fatalf("keepForward = %v after %d runs, want 3 runs and the exit error", err, runs)
	}

	runs = 0

	err = keepForward(t.Context(), func(context.Context) error {
		runs++

		return nil
	}, time.Hour, time.Millisecond)
	if !errors.Is(err, errForwardExit) || runs != 1 {
		t.Fatalf("keepForward on a quick exit = %v after %d runs, want one run and an error", err, runs)
	}
}

func TestDevkubeTakeQueuesBehindLiveHolder(t *testing.T) {
	t.Parallel()

	a := stewardApp(t, "")

	for _, k := range []string{"A-1", "B-2"} {
		if _, err := a.DB.ExecContext(t.Context(), `INSERT INTO task (key, stage) VALUES (?, 'parts')`, k); err != nil {
			t.Fatal(err)
		}
	}

	livePlanner(t, a, "A-1")

	mk := func(task string) *devkubeLease {
		return &devkubeLease{leases: devkube.NewLeases(a.DB, a.Devkube), a: a,
			claim: devkube.Claim{Context: "kind-dev", Namespace: "core", Task: task, Worktree: "/w/" + task, Session: task}}
	}

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	t.Cleanup(cancel)

	if err := mk("A-1").take(ctx); err != nil {
		t.Fatal(err)
	}

	err := mk("B-2").take(ctx)

	var ee exitError
	if !errors.As(err, &ee) || ee.code != exitLeaseBusy || !strings.Contains(err.Error(), "waiting for A-1's devkube in core (position 1)") {
		t.Fatalf("take = %v, want a refusal waiting for A-1 at position 1", err)
	}
}

func TestDevkubeSQLWaitPolls(t *testing.T) {
	t.Parallel()

	t.Run("a header-only output repeats until a row, an empty value included", func(t *testing.T) {
		t.Parallel()

		runs := 0
		out, err := pollSQL(t.Context(), func(context.Context) ([]byte, error) {
			runs++

			if runs < 3 {
				return []byte("id\n"), nil
			}

			return []byte("id\n\n"), nil
		}, time.Millisecond, time.Minute)

		if err != nil || runs != 3 || string(out) != "id\n\n" {
			t.Errorf("out %q, err %v after %d runs", out, err, runs)
		}
	})

	t.Run("expiry returns the last output and no-row", func(t *testing.T) {
		t.Parallel()

		out, err := pollSQL(t.Context(), func(context.Context) ([]byte, error) { return []byte("id\n"), nil },
			time.Millisecond, 20*time.Millisecond)
		if !errors.Is(err, errNoRow) || string(out) != "id\n" {
			t.Errorf("out %q, err %v", out, err)
		}
	})

	t.Run("a run error stops at once", func(t *testing.T) {
		t.Parallel()

		runs := 0
		_, err := pollSQL(t.Context(), func(context.Context) ([]byte, error) {
			runs++

			return nil, errPsqlFailed
		}, time.Millisecond, time.Minute)

		if !errors.Is(err, errPsqlFailed) || runs != 1 {
			t.Errorf("err %v after %d runs", err, runs)
		}
	})
}

var errPsqlFailed = errors.New("psql failed")
