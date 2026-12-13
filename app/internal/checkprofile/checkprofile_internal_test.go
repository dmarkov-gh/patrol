package checkprofile

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"

	"patrol/internal/proc"
)

const baseTests = `package p

import (
	"testing"
	"time"
)

func TestKept(t *testing.T) {
	t.Run("sub", func(t *testing.T) { time.Sleep(200 * time.Millisecond) })
}

func TestGone(t *testing.T) {}
`

const headTests = `package p

import "testing"

func TestKept(t *testing.T) {
	t.Run("sub", func(t *testing.T) {})
}

func TestNew(t *testing.T) {}
`

func write(t *testing.T, dir, name, text string) {
	t.Helper()

	path := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func commit(t *testing.T, dir string) {
	t.Helper()

	for _, args := range [][]string{
		{"add", "-A"},
		{"-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false", "commit", "-q", "-m", "c"},
	} {
		if _, err := proc.Git(t.Context(), dir, args...); err != nil {
			t.Fatal(err)
		}
	}
}

// fixture is a committed module under app/ with the package p, and the commit's SHA.
func fixture(t *testing.T) (dir, sha string) {
	t.Helper()

	dir = t.TempDir()
	write(t, dir, "app/go.mod", "module fixture\n\ngo 1.24\n")
	write(t, dir, "app/p/p_test.go", baseTests)

	if _, err := proc.Git(t.Context(), dir, "init", "-q", "-b", "main"); err != nil {
		t.Fatal(err)
	}

	commit(t, dir)

	sha, err := proc.Git(t.Context(), dir, "rev-parse", "HEAD")
	if err != nil {
		t.Fatal(err)
	}

	return dir, sha
}

func want(t *testing.T, out string, patterns ...string) {
	t.Helper()

	for _, p := range patterns {
		if !regexp.MustCompile(`(?m)` + p).MatchString(out) {
			t.Errorf("no %q in:\n%s", p, out)
		}
	}
}

func run(ctx context.Context, dir, sha, pkg string, one bool, modes ...Mode) (string, error) {
	var out bytes.Buffer

	err := Run(ctx, Options{Repo: dir, Lane: dir, Base: sha, Pkg: pkg, Modes: modes, OneSide: one}, &out)

	return out.String(), err
}

func TestRunCompares(t *testing.T) {
	t.Parallel()

	dir, sha := fixture(t)
	write(t, dir, "app/p/p_test.go", headTests)
	write(t, dir, "app/added/a_test.go", "package added\n\nimport \"testing\"\n\nfunc TestAdded(t *testing.T) {}\n")

	out, err := run(t.Context(), dir, sha, "./p", false, Serial, Parallel)
	if err != nil {
		t.Fatal(err)
	}

	want(t, out, `^== serial`, `^== parallel`, `^\s+base\s+HEAD\s+delta`,
		`^wall\s+[\d.]+\s+[\d.]+\s+[+-][\d.]+`, `^user\s+[\d.]+\s+[\d.]+\s+[+-][\d.]+`, `^sys\s+[\d.]+\s+[\d.]+\s+[+-][\d.]+`,
		`^TestKept\s+0\.\d+\s+0\.00\s+-0\.\d+`, `^TestKept/sub\s+0\.\d+\s+0\.00\s+-0\.\d+`,
		`^TestGone\s+0\.00\s+-\s+[+-]0\.00\s+base only`, `^TestNew\s+-\s+0\.00\s+\+0\.00\s+HEAD only`)

	if strings.Index(out, "TestKept/sub") > strings.Index(out, "TestGone") {
		t.Errorf("not ordered by delta:\n%s", out)
	}

	out, err = run(t.Context(), dir, sha, "./added", false, Serial)
	if err != nil {
		t.Fatal(err)
	}

	want(t, out, `^base: package \./added is missing`, `^wall\s+-\s+[\d.]+\s+-`, `^TestAdded\s+-\s+0\.00\s+\+0\.00\s+HEAD only`)

	if strings.Contains(out, "== parallel") {
		t.Errorf("one mode ran both:\n%s", out)
	}

	out, err = run(t.Context(), dir, sha, "./p", true, Parallel)
	if err != nil {
		t.Fatal(err)
	}

	want(t, out, `running HEAD once`, `^TestNew\s+0\.00`)

	if strings.Contains(out, "delta") {
		t.Errorf("one side has a delta:\n%s", out)
	}
}

func TestRunHeadFromCommit(t *testing.T) {
	t.Parallel()

	dir, base := fixture(t)
	write(t, dir, "app/p/p_test.go", headTests)
	commit(t, dir)

	head, err := proc.Git(t.Context(), dir, "rev-parse", "HEAD")
	if err != nil {
		t.Fatal(err)
	}

	write(t, dir, "app/p/u_test.go", "package p\n\nimport \"testing\"\n\nfunc TestUncommitted(t *testing.T) {}\n")

	var out bytes.Buffer

	o := Options{Repo: dir, Base: base, Head: head, Pkg: "./p", Modes: []Mode{Serial}}
	if err = Run(t.Context(), o, &out); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}

	want(t, out.String(), `^HEAD is commit `+head, `^TestKept/sub\s+0\.\d+\s+0\.00`, `^TestNew\s.*HEAD only`)

	if strings.Contains(out.String(), "TestUncommitted") {
		t.Errorf("an uncommitted test ran:\n%s", out.String())
	}
}

func TestRunCleansUp(t *testing.T) {
	tmp := t.TempDir()
	dir, sha := fixture(t)
	t.Setenv("TMPDIR", tmp)

	left := func(when string) {
		t.Helper()

		found, err := filepath.Glob(filepath.Join(tmp, "checkprofile*"))
		if err != nil || len(found) != 0 {
			t.Errorf("after %s: %v, %v", when, found, err)
		}
	}

	if out, err := run(t.Context(), dir, sha, "./p", false, Serial); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}

	left("success")

	write(t, dir, "app/p/p_test.go", "package p\n\nimport \"testing\"\n\nfunc TestKept(t *testing.T) { t.Fatal(\"boom\") }\n")

	out, err := run(t.Context(), dir, sha, "./p", false, Serial, Parallel)
	if !errors.Is(err, ErrFailed) {
		t.Fatalf("got %v, want ErrFailed\n%s", err, out)
	}

	want(t, out, `^TestKept\s.*FAIL HEAD`, `boom`, `^== parallel`)
	left("a failed test")

	write(t, dir, "app/p/p_test.go",
		"package p\n\nimport (\n\t\"testing\"\n\t\"time\"\n)\n\nfunc TestKept(t *testing.T) { time.Sleep(time.Minute) }\n")

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	if _, err = run(ctx, dir, sha, "./p", true, Serial); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("got %v, want the context's error", err)
	}

	left("a cancel")
}

func TestRunRepeats(t *testing.T) {
	t.Parallel()

	dir, _ := fixture(t)

	var many strings.Builder

	many.WriteString("package p\n\nimport \"testing\"\n\n")

	for k := range 25 {
		fmt.Fprintf(&many, "func TestN%02d(t *testing.T) {}\n\n", k)
	}

	write(t, dir, "app/p/p_test.go", many.String())
	commit(t, dir)

	sha, _ := proc.Git(t.Context(), dir, "rev-parse", "HEAD")

	many.WriteString("func TestOnlyHead(t *testing.T) {}\n")
	write(t, dir, "app/p/p_test.go", many.String())

	var out bytes.Buffer

	err := Run(t.Context(), Options{Repo: dir, Lane: dir, Base: sha, Pkg: "./p", Modes: []Mode{Serial}, Runs: 3}, &out)
	if err != nil {
		t.Fatal(err)
	}

	got := out.String()
	want(t, got, `^serial run 1/3 base: wall [\d.]+ s`, `^serial run 3/3 HEAD: wall [\d.]+ s`, `^\d+ more tests hidden`,
		`^TestOnlyHead\s+-\s+0\.00`)

	if strings.Index(got, "run 1/3 base") > strings.Index(got, "run 1/3 HEAD") || strings.Index(got, "run 1/3 HEAD") > strings.Index(got, "run 2/3 base") {
		t.Errorf("the runs do not alternate:\n%s", got)
	}
}

func TestMedian(t *testing.T) {
	t.Parallel()

	if got := midDuration([]time.Duration{3 * time.Second, time.Second, 2 * time.Second}); got != 2*time.Second {
		t.Errorf("odd: %v", got)
	}

	if got := midDuration([]time.Duration{4 * time.Second, time.Second, 2 * time.Second, 3 * time.Second}); got != 2500*time.Millisecond {
		t.Errorf("even: %v", got)
	}

	status, log := gitCall{"c", "status"}, gitCall{"c", "log"}
	counts := func(byArg map[string]int, calls map[gitCall]int) *gitCounts {
		return &gitCounts{tests: map[string]map[string]int{"T": byArg}, calls: calls}
	}

	m := median([]measure{
		{
			wall: time.Second, tests: map[string]result{"T": {seconds: 1}, "U": {seconds: 5}},
			git: counts(map[string]int{"status": 4, "log": 9}, map[gitCall]int{status: 4, log: 9}),
		},
		{
			wall: 3 * time.Second, failed: true, tail: "boom", tests: map[string]result{"T": {seconds: 3, failed: true}},
			git: counts(map[string]int{"status": 1}, map[gitCall]int{status: 1}),
		},
		{
			wall: 2 * time.Second, tests: map[string]result{"T": {seconds: 2}},
			git: counts(map[string]int{"status": 3, "add": 2}, map[gitCall]int{status: 3, log: 2}),
		},
	})

	if m.wall != 2*time.Second || !m.failed || m.tail != "boom" || m.tests["T"].seconds != 2 || !m.tests["T"].failed || m.tests["U"].seconds != 5 {
		t.Errorf("median %+v", m)
	}

	if want := counts(map[string]int{"status": 3}, map[gitCall]int{status: 3, log: 2}); !reflect.DeepEqual(m.git, want) {
		t.Errorf("git %+v", m.git)
	}

	even := medianGit([]*gitCounts{
		counts(map[string]int{"status": 2, "log": 1}, map[gitCall]int{}), nil,
		{tests: map[string]map[string]int{}, calls: map[gitCall]int{}},
	})
	if want := counts(map[string]int{"status": 1, "log": 1}, map[gitCall]int{}); !reflect.DeepEqual(even, want) {
		t.Errorf("even git %+v", even)
	}

	if got := median([]measure{{}, {}}).git; got != nil {
		t.Errorf("no git %+v", got)
	}
}

func TestParseEventsTimeout(t *testing.T) {
	t.Parallel()

	stream := `{"Action":"run","Test":"TestDone"}
{"Action":"pass","Test":"TestDone","Elapsed":0.5}
{"Action":"run","Test":"TestHung"}
{"Action":"output","Test":"TestHung","Output":"panic: test timed out after 1h0m0s\n"}
{"Action":"fail","Test":"TestDone","Elapsed":3600}
{"Action":"fail","Test":"TestHung","Elapsed":3600}
`

	tests, text, cut, err := parseEvents(strings.NewReader(stream))
	if err != nil {
		t.Fatal(err)
	}

	if !cut || tests["TestDone"] != (result{seconds: 0.5}) || tests["TestHung"] != (result{failed: true}) {
		t.Errorf("cut %v, tests %+v", cut, tests)
	}

	want(t, failureTail(text, cut, Serial.timeout()), `-test\.timeout=1h0m0s$`)
}

func TestRunSetsParallelAndProcs(t *testing.T) {
	t.Parallel()

	dir, sha := fixture(t)
	write(t, dir, "app/p/p_test.go", "package p\n\nimport (\n\t\"flag\"\n\t\"runtime\"\n\t\"testing\"\n)\n\n"+
		"func TestKept(t *testing.T) {\n\tif p := flag.Lookup(\"test.parallel\").Value.String(); p != \"3\" || runtime.GOMAXPROCS(0) != 2 {\n"+
		"\t\tt.Fatalf(\"parallel %s procs %d\", p, runtime.GOMAXPROCS(0))\n\t}\n}\n")

	var out bytes.Buffer

	o := Options{Repo: dir, Lane: dir, Base: sha, Pkg: "./p", Modes: []Mode{Parallel, Serial}, OneSide: true, Parallel: 3, Procs: 2}
	if err := Run(t.Context(), o, &out); !errors.Is(err, ErrFailed) {
		t.Fatalf("serial still runs one test at a time and must fail the check: %v\n%s", err, out.String())
	}

	want(t, out.String(), `^parallel: -test\.parallel=3 GOMAXPROCS=2`, `^serial: -test\.parallel=1 GOMAXPROCS=2`)

	out.Reset()

	if err := Run(t.Context(), Options{Repo: dir, Lane: dir, Base: sha, Pkg: "./p", Modes: []Mode{Parallel}, OneSide: true, Parallel: 3, Procs: 2}, &out); err != nil {
		t.Fatalf("parallel mode: %v\n%s", err, out.String())
	}
}

func TestEffectiveDefaults(t *testing.T) {
	t.Setenv("GOMAXPROCS", "5")

	o := &Options{}

	if p, m := o.effective(Parallel); p != 5 || m != 5 {
		t.Errorf("parallel defaults %d %d", p, m)
	}

	if p, m := o.effective(Serial); p != 1 || m != 5 {
		t.Errorf("serial %d %d", p, m)
	}

	if p, m := (&Options{Parallel: 9, Procs: 2}).effective(Parallel); p != 9 || m != 2 {
		t.Errorf("set %d %d", p, m)
	}
}

func TestCountedGitNamesTestsByTempDir(t *testing.T) {
	t.Parallel()

	sep := proc.GitCountSep
	file := filepath.Join(t.TempDir(), "count")
	lines := "/tmp/TestA123456/001" + sep + "add" + sep + "-A\n/tmp/TestA123456/001" + sep + "diff\n/tmp/TestB_sub77/x" + sep + "add\n" +
		"/repo" + sep + "status\n/tmp/TestA987654" + sep + "add\n"
	write(t, filepath.Dir(file), filepath.Base(file), lines)

	got := countedGit(file)
	if got.tests["TestA"]["add"] != 2 || got.tests["TestA"]["diff"] != 1 || got.tests["TestB_sub"]["add"] != 1 || got.tests[otherGit]["status"] != 1 {
		t.Errorf("counts %v", got.tests)
	}

	call := func(caller string, args ...string) string {
		return "/tmp/TestC1/r" + sep + proc.GitCountCaller + caller + sep + strings.Join(args, sep) + "\n"
	}

	lines += call("runner.read", "-c", "a.b=c", "diff", "--diff-filter=U", "--merge-base=main/x", "abc1234", "--", "-p") +
		call("runner.read", "diff", "--diff-filter=U", "--merge-base=0123abc", "def5678") +
		call("runner.read", "diff", "--diff-filter=U", "--merge-base=0123abc") +
		call("tasks.add", "-C", "/repo", "worktree", "add", "-q", "--output=/tmp/o", "/tmp/w") +
		call("tasks.log", "--git-dir=/x", "log", "--path=go.mod") +
		call("patrol.desk", "--literal-pathspecs", "diff", "--name-only")

	var many strings.Builder

	for k := range gitCallTop {
		many.WriteString(call(fmt.Sprintf("z.f%02d", k), "status"))
	}

	write(t, filepath.Dir(file), filepath.Base(file), lines+many.String())

	var out bytes.Buffer

	reportGit(&out, Parallel, []Side{{Label: "HEAD"}}, map[string]measure{"HEAD": {git: countedGit(file)}})
	want(t, out.String(), `^== parallel HEAD git processes: 51 in all, by test`, `^TestC\s+46\s`, `^TestA\s+3\s+add 2, diff 1`,
		`^\(other\)\s+1\s+status 1`, `^== parallel HEAD git processes: 51 in all, by caller`,
		`^runner\.read\s+diff --diff-filter=U --merge-base=\s+3$`, `^\(unknown\)\s+add -A\s+1$`,
		`^tasks\.add\s+worktree add -q --output=\s+1$`, `^tasks\.log\s+log --path=\s+1$`,
		`^patrol\.desk\s+diff --name-only\s+1$`, `^8 more rows hidden, 8 processes$`)

	if strings.Index(out.String(), "runner.read") > strings.Index(out.String(), "(unknown)") {
		t.Errorf("not ordered by count:\n%s", out.String())
	}
}
