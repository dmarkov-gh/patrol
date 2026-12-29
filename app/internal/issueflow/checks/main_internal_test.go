package checks

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"patrol/internal/engine"
	"patrol/internal/flowtest"
	"patrol/internal/proc"
	"patrol/internal/tracker"
)

func TestMain(m *testing.M) {
	if os.Getenv(idleHelperEnv) != "" {
		idleHelper()
		os.Exit(0)
	}

	os.Exit(flowtest.Main(m))
}

// stubHost is the issue flow as the tests set it: main and lane bases from git, the rest from its funcs, nil for none.
type stubHost struct {
	root    string
	modules func(ctx context.Context, wt string) error
	wanted  func(ctx context.Context) bool
	holders func(ctx context.Context) (int, string)
	reload  func() bool
	hot     func() bool
	docker  func() error
}

func (h *stubHost) Modules(ctx context.Context, wt string) error {
	if h.modules == nil {
		return nil
	}

	return h.modules(ctx, wt)
}

func (h *stubHost) MainHead(ctx context.Context) (string, error) {
	return proc.RevParse(ctx, h.root, "main")
}

func (h *stubHost) LaneBase(ctx context.Context, wt string) (string, error) {
	return proc.Git(ctx, wt, "merge-base", "main", "HEAD")
}

func (h *stubHost) Wanted(ctx context.Context) bool { return h.wanted != nil && h.wanted(ctx) }

func (h *stubHost) Holders(ctx context.Context) (n int, list string) {
	if h.holders == nil {
		return 0, ""
	}

	return h.holders(ctx)
}

func (h *stubHost) ReloadPending() bool { return h.reload != nil && h.reload() }

func (h *stubHost) Hot(context.Context) bool { return h.hot != nil && h.hot() }

func (h *stubHost) DockerUp(context.Context) error {
	if h.docker == nil {
		return nil
	}

	return h.docker()
}

// newChecks is the checks of a harness engine over a stub host, make passing and every other command run.
func newChecks(tb testing.TB) (r *Checks, h *flowtest.Harness, root string) {
	tb.Helper()

	h = flowtest.New(tb, nil)
	r = New(h.E, &stubHost{root: h.Root}, 0)
	r.Exec = passMake

	return r, h, h.Root
}

// rebuilt is new checks over r's engine and host, as after a reload, running commands as r does.
func rebuilt(r *Checks) *Checks {
	again := New(r.e, r.host, r.idle)
	again.Exec = r.Exec

	return again
}

// stubOf is r's stub host.
func stubOf(r *Checks) *stubHost {
	h, _ := r.host.(*stubHost)

	return h
}

// worktree is issue id's lane, as the issue flow names it.
func worktree(r *Checks, id int64) string {
	return filepath.Join(r.paths.Work, "issues", "lanes", engine.Lane(id))
}

// git runs git outside proc's config gate, stderr in its output.
func git(tb testing.TB, dir string, args ...string) string {
	tb.Helper()

	out, err := exec.CommandContext(tb.Context(), "git", append([]string{"-C", dir}, args...)...).CombinedOutput()
	if err != nil {
		tb.Fatalf("git %v: %v\n%s", args, err, out)
	}

	return strings.TrimSpace(string(out))
}

func put(tb testing.TB, path, text string) {
	tb.Helper()
	flowtest.Put(tb, path, text)
}

func noErr(tb testing.TB, err error) {
	tb.Helper()
	flowtest.NoErr(tb, err)
}

func fileText(t *testing.T, path string) string {
	t.Helper()

	data, err := os.ReadFile(path)
	noErr(t, err)

	return string(data)
}

func mustContain(t *testing.T, what, text string, wants ...string) {
	t.Helper()

	for _, want := range wants {
		if !strings.Contains(text, want) {
			t.Errorf("%s lacks %q:\n%s", what, want, text)
		}
	}
}

func mustNotContain(t *testing.T, what, text string, nots ...string) {
	t.Helper()

	for _, no := range nots {
		if strings.Contains(text, no) {
			t.Errorf("%s holds %q: %q", what, no, text)
		}
	}
}

// passMake passes make, which the test repo has nothing for, and runs every other check.
func passMake(ctx context.Context, _ string, argv []string, out io.Writer) (int, error) {
	if argv[0] == "make" {
		return 0, nil
	}

	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Stdout, cmd.Stderr = out, out

	if err := cmd.Run(); err != nil {
		if ee, ok := errors.AsType[*exec.ExitError](err); ok {
			return ee.ExitCode(), nil
		}

		return 0, err
	}

	return 0, nil
}

// groomedIssue files a groomed issue.
func groomedIssue(t *testing.T, r *Checks) int64 {
	t.Helper()

	id, err := r.t.File(t.Context(), &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "groomed"})
	noErr(t, err)
	noErr(t, r.t.PutGroom(t.Context(), id, tracker.RoleLead, groom("docs/b.md")))

	return id
}

// queuedIssue files a groomed issue titled title, naming mainRed as main's failed tests.
func queuedIssue(t *testing.T, r *Checks, title string, mainRed ...string) int64 {
	t.Helper()

	id, err := r.t.File(t.Context(), &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: title,
		MainRed: mainRed})
	noErr(t, err)
	noErr(t, r.t.PutGroom(t.Context(), id, tracker.RoleLead, groom("docs/a.md")))

	return id
}

func groom(path string) *tracker.Groom {
	return &tracker.Groom{Cause: "c", Size: tracker.SizeS, DoneWhen: []tracker.DoneLine{{Text: "works", By: tracker.ByCode}}, Fix: []tracker.Fix{{Path: path, Change: "edit"}}}
}
