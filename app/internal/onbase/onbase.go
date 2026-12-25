// Package onbase runs named Go tests of a worktree, its test files and testdata laid over the exported merge-base with
// the default branch; all must fail there. The worktree is only read.
package onbase

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"patrol/internal/checkprofile"
	"patrol/internal/proc"
	"patrol/internal/withdrafts"
)

var (
	// ErrArgs is a refused package or test name.
	ErrArgs = errors.New("onbase: bad arguments")
	// ErrNoBuild says the tests do not build on base, so none ran.
	ErrNoBuild = errors.New("onbase: the tests do not build on base, so no test ran")
	// ErrNotAllFailed says a named test passed, was skipped or did not run on base.
	ErrNotAllFailed = errors.New("onbase: not every named test failed on base")

	testName = regexp.MustCompile(`^Test[A-Za-z0-9_]*$`)
	pkgName  = regexp.MustCompile(`^\./[A-Za-z0-9_][A-Za-z0-9_./-]*$`)
)

// Options are the worktree, one package of its Go module (app/, else the root) and the tests to run.
type Options struct {
	Lane, Pkg string
	Tests     []string
}

func (o *Options) check() error {
	if o.Lane == "" || len(o.Tests) == 0 {
		return fmt.Errorf("%w: a worktree and at least one test are required", ErrArgs)
	}

	if !pkgName.MatchString(o.Pkg) || strings.Contains(o.Pkg, "..") || strings.Contains(o.Pkg, "...") {
		return fmt.Errorf("%w: %q is not one package of the module", ErrArgs, o.Pkg)
	}

	for _, t := range o.Tests {
		if !testName.MatchString(t) {
			return fmt.Errorf("%w: %q is not a test name", ErrArgs, t)
		}
	}

	return nil
}

// Run prints each named test's result on base to w; nil only when every one ran and failed.
func Run(ctx context.Context, o *Options, w io.Writer) error {
	if err := o.check(); err != nil {
		return err
	}

	tmp, err := os.MkdirTemp("", "onbase-")
	if err != nil {
		return fmt.Errorf("onbase: %w", err)
	}

	defer func() { _ = os.RemoveAll(tmp) }()

	base, err := mergeBase(ctx, o.Lane)
	if err != nil {
		return err
	}

	dir, err := checkprofile.Export(ctx, o.Lane, base, tmp, "base")
	if err != nil {
		return fmt.Errorf("onbase: %w", err)
	}

	fmt.Fprintf(w, "base %s\n", base)

	mod, err := moduleDir(dir)
	if err != nil {
		return err
	}

	if lerr := layTests(ctx, o.Lane, base, dir, mod, w); lerr != nil {
		return lerr
	}

	modDir := path.Join(dir, mod)

	bin := path.Join(tmp, "pkg.test")

	out, err := goCmd(ctx, modDir, "test", "-trimpath", proc.TestTags, "-vet=off", "-c", "-o", bin, o.Pkg)
	if nerr := notRun(modDir, err); nerr != nil {
		return nerr
	}

	if err != nil {
		fmt.Fprintf(w, "%s\nthe tests do not build on base: no test ran\n", strings.TrimSpace(out))

		return ErrNoBuild
	}

	out, err = goCmd(ctx, modDir, "test", "-trimpath", proc.TestTags, "-vet=off", "-count=1", "-json",
		"-run", "^("+strings.Join(o.Tests, "|")+")$", o.Pkg)
	if nerr := notRun(modDir, err); nerr != nil {
		return nerr
	}

	return verdicts(out, o.Tests, w)
}

// notRun is err when go never ran in dir, nil when it ran, whatever its exit.
func notRun(dir string, err error) error {
	var exit *exec.ExitError
	if err == nil || errors.As(err, &exit) {
		return nil
	}

	return fmt.Errorf("onbase: go did not run in %s: %w", dir, err)
}

// mergeBase is HEAD's nearest merge-base with local main and origin's default branch.
func mergeBase(ctx context.Context, lane string) (string, error) {
	refs := []string{"refs/heads/main", "refs/remotes/origin/HEAD"}
	best, ahead := "", 0

	for _, ref := range refs {
		if _, err := proc.Git(ctx, lane, "rev-parse", "--verify", "-q", ref+"^{commit}"); err != nil {
			if proc.ExitCode(err) == 1 {
				continue
			}

			return "", fmt.Errorf("onbase: %s: %w", ref, err)
		}

		base, err := proc.Git(ctx, lane, "merge-base", ref, "HEAD")
		if err != nil {
			return "", fmt.Errorf("onbase: merge-base with %s: %w", ref, err)
		}

		count, err := proc.Git(ctx, lane, "rev-list", "--count", base+"..HEAD")
		if err != nil {
			return "", fmt.Errorf("onbase: rev-list: %w", err)
		}

		n, err := strconv.Atoi(count)
		if err != nil {
			return "", fmt.Errorf("onbase: rev-list: %w", err)
		}

		if best == "" || n < ahead {
			best, ahead = base, n
		}
	}

	if best == "" {
		return "", fmt.Errorf("onbase: no base: neither %s nor %s exists", refs[0], refs[1])
	}

	return best, nil
}

// moduleDir is the Go module's dir in the tree dir, relative to it: "app", else ".".
func moduleDir(dir string) (string, error) {
	for _, mod := range []string{"app", "."} {
		_, err := os.Stat(filepath.Join(dir, mod, "go.mod"))
		if err == nil {
			return mod, nil
		}

		if !errors.Is(err, fs.ErrNotExist) {
			return "", fmt.Errorf("onbase: %w", err)
		}
	}

	return "", errors.New("onbase: base has no module: neither app/go.mod nor go.mod")
}

// testSide says rel is a file of the tests: a _test.go file or one under a testdata dir, in the module dir mod.
func testSide(mod, rel string) bool {
	if mod != "." && !strings.HasPrefix(rel, mod+"/") {
		return false
	}

	return strings.HasSuffix(rel, "_test.go") || slices.Contains(strings.Split(rel, "/"), "testdata")
}

// layTests puts the worktree's test files that differ from base over the exported base: a file present is copied, one
// the worktree deleted is removed.
func layTests(ctx context.Context, lane, base, dir, mod string, w io.Writer) error {
	status, err := proc.GitRaw(ctx, lane, "diff", "--name-status", "-z", "--no-renames", base)
	if err != nil {
		return fmt.Errorf("onbase: diff: %w", err)
	}

	others, err := proc.GitRaw(ctx, lane, "ls-files", "-z", "--others", "--exclude-standard")
	if err != nil {
		return fmt.Errorf("onbase: untracked: %w", err)
	}

	root, err := os.OpenRoot(dir)
	if err != nil {
		return fmt.Errorf("onbase: %w", err)
	}

	defer func() { _ = root.Close() }()

	fields := strings.Split(status, "\x00")
	for k := 0; k+1 < len(fields); k += 2 {
		if !testSide(mod, fields[k+1]) {
			continue
		}

		if lerr := lay(lane, fields[k], fields[k+1], root, w); lerr != nil {
			return lerr
		}
	}

	for rel := range strings.SplitSeq(others, "\x00") {
		if testSide(mod, rel) {
			if lerr := lay(lane, "A", rel, root, w); lerr != nil {
				return lerr
			}
		}
	}

	return nil
}

func lay(lane, st, rel string, root *os.Root, w io.Writer) error {
	if st == "D" {
		if err := root.Remove(rel); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("onbase: %w", err)
		}

		fmt.Fprintf(w, "removed %s\n", rel)

		return nil
	}

	if err := withdrafts.CopyFile(lane, rel, root); err != nil {
		return fmt.Errorf("onbase: %w", err)
	}

	fmt.Fprintf(w, "taken from the worktree: %s\n", rel)

	return nil
}

// goCmd runs go in dir without the session's name and workspace; it returns the combined output.
func goCmd(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "go", args...)
	cmd.Dir = dir

	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "PATROL_SESSION=") {
			cmd.Env = append(cmd.Env, kv)
		}
	}

	cmd.Env = append(cmd.Env, "GOWORK=off")

	var out bytes.Buffer

	cmd.Stdout, cmd.Stderr = &out, &out
	err := cmd.Run()

	return out.String(), err
}

//nolint:tagliatelle // go test wire format
type event struct {
	Action string `json:"Action"`
	Test   string `json:"Test"`
	Output string `json:"Output"`
}

const (
	actionFail   = "fail"
	actionPass   = "pass"
	actionSkip   = "skip"
	stateRunning = "running"
	stateNoRun   = "did not run"
	maxLine      = 16 << 20
)

// verdictLabel is how a test's final state reads.
func verdictLabel(state string) string {
	switch state {
	case actionFail:
		return "failed"
	case actionPass:
		return "passed"
	case actionSkip:
		return "skipped"
	case stateRunning:
		return "did not finish"
	}

	return stateNoRun
}

// readEvents is each test's last state and output in go test -json's out.
func readEvents(out string) (state map[string]string, output map[string]*strings.Builder) {
	state, output = map[string]string{}, map[string]*strings.Builder{}

	sc := bufio.NewScanner(strings.NewReader(out))
	sc.Buffer(nil, maxLine)

	for sc.Scan() {
		var e event
		if json.Unmarshal(sc.Bytes(), &e) != nil || e.Test == "" {
			continue
		}

		if output[e.Test] == nil {
			output[e.Test] = &strings.Builder{}
		}

		switch e.Action {
		case "run":
			state[e.Test] = stateRunning
		case actionPass, actionFail, actionSkip:
			state[e.Test] = e.Action
		case "output":
			output[e.Test].WriteString(e.Output)
		}
	}

	return state, output
}

// verdicts prints the result of each named test and the output of each failed one; nil when all failed.
func verdicts(out string, tests []string, w io.Writer) error {
	state, output := readEvents(out)
	all := true

	for _, t := range tests {
		got := cmp.Or(state[t], stateNoRun)

		fmt.Fprintf(w, "%s: %s\n", t, verdictLabel(got))

		if got != actionFail {
			all = false

			continue
		}

		fmt.Fprintf(w, "%s\n", strings.TrimRight(output[t].String(), "\n"))
	}

	if !all {
		return ErrNotAllFailed
	}

	return nil
}
