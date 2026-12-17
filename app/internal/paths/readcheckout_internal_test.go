package paths

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"patrol/internal/proc"
	"patrol/internal/testkit"
)

func TestReadCheckoutBehindNeedsAFetch(t *testing.T) {
	t.Parallel()

	repos, up := syncFixture(t)
	R := filepath.Join(repos, "x")

	got := ReadCheckout(t.Context(), R)
	if got.Err != "" || got.Default != "main" || got.Head != "main" || got.Dirty || got.Behind != 0 || len(got.Worktrees) != 0 {
		t.Fatalf("clean checkout = %+v", got)
	}

	writeText(t, filepath.Join(up, "f"), "two")
	gitIn(t, up, "commit", "-q", "-am", "two")
	gitIn(t, up, "push", "-q", "origin", "main")

	if got = ReadCheckout(t.Context(), R); got.Behind != 0 {
		t.Errorf("behind without a fetch = %d, want 0", got.Behind)
	}

	gitIn(t, R, "fetch", "-q", "origin")

	if got = ReadCheckout(t.Context(), R); got.Behind != 1 {
		t.Errorf("behind after a fetch = %d, want 1", got.Behind)
	}
}

func TestReadCheckoutBusy(t *testing.T) {
	t.Parallel()

	repos, _ := syncFixture(t)
	R := filepath.Join(repos, "x")
	wt1, wt2 := filepath.Join(R, ".claude", "worktrees", "one"), filepath.Join(R, ".claude", "worktrees", "two")

	gitIn(t, R, "worktree", "add", "-q", "-b", "one", wt1)
	gitIn(t, R, "worktree", "add", "-q", "--detach", wt2)
	writeText(t, filepath.Join(R, "g"), "new")
	gitIn(t, R, "checkout", "-q", "-b", "side")

	want := []Worktree{{wt1, "one"}, {wt2, "DETACHED"}}

	got := ReadCheckout(t.Context(), R)
	if got.Head != "side" || !got.Dirty || got.Default != "main" || !slices.Equal(got.Worktrees, want) {
		t.Errorf("busy checkout = %+v, want side, dirty and worktrees %v", got, want)
	}

	gitIn(t, R, "checkout", "-q", "--detach")

	if got = ReadCheckout(t.Context(), R); got.Head != "DETACHED" {
		t.Errorf("detached head = %q", got.Head)
	}
}

func TestReadCheckoutUnchangedRunsOneGit(t *testing.T) {
	t.Parallel()

	repos, up := syncFixture(t)
	R := filepath.Join(repos, "x")

	writeText(t, filepath.Join(up, "f"), "two")
	gitIn(t, up, "commit", "-q", "-am", "two")
	gitIn(t, up, "push", "-q", "origin", "main")
	gitIn(t, R, "fetch", "-q", "origin")

	h := proc.NewHost()
	ctx := proc.With(t.Context(), h)

	var traced []string

	stop := h.TraceGit(func(_ string, args []string) { traced = append(traced, strings.Join(args, " ")) })
	defer stop()

	again := func(want ...string) {
		t.Helper()

		first := ReadCheckout(ctx, R)
		traced = nil
		got := ReadCheckout(ctx, R)

		if got.Err != "" || got.Behind != 1 || !reflect.DeepEqual(got, first) {
			t.Errorf("second read = %+v, first %+v, want behind 1", got, first)
		}

		if !slices.Equal(traced, want) {
			t.Errorf("git of a second read = %q, want %q", traced, want)
		}
	}

	again("status --porcelain")

	gitIn(t, R, "worktree", "add", "-q", "-b", "one", filepath.Join(t.TempDir(), "one"))
	again("status --porcelain", "rev-parse --show-toplevel", "worktree list --porcelain")
}

func TestReadCheckoutNoOptionalLocks(t *testing.T) {
	t.Parallel()

	repos, up := syncFixture(t)
	R := filepath.Join(repos, "x")

	writeText(t, filepath.Join(up, "f"), "two")
	gitIn(t, up, "commit", "-q", "-am", "two")
	gitIn(t, up, "push", "-q", "origin", "main")
	gitIn(t, R, "fetch", "-q", "origin")
	gitIn(t, R, "worktree", "add", "-q", "-b", "one", filepath.Join(t.TempDir(), "one"))

	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}

	logFile := filepath.Join(t.TempDir(), "calls")
	ctx := testkit.FakeBin(t.Context(), t, "git",
		"#!/bin/sh\necho \"${GIT_OPTIONAL_LOCKS-unset} $*\" >> "+logFile+"\nexec "+realGit+" \"$@\"\n")

	if got := ReadCheckout(ctx, R); got.Err != "" || got.Behind != 1 || len(got.Worktrees) != 1 {
		t.Fatalf("read = %+v", got)
	}

	data, err := os.ReadFile(logFile)
	if err != nil {
		t.Fatal(err)
	}

	var seen bool

	for line := range strings.SplitSeq(strings.TrimSpace(string(data)), "\n") {
		if !strings.Contains(line, "status") {
			continue
		}

		seen = true

		if !strings.HasPrefix(line, "0 ") {
			t.Errorf("git call %q without GIT_OPTIONAL_LOCKS=0", line)
		}
	}

	if !seen {
		t.Error("git status never ran")
	}
}

func TestReadCheckoutExpiredContext(t *testing.T) {
	t.Parallel()

	repos, _ := syncFixture(t)
	R := filepath.Join(repos, "x")

	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	if got := ReadCheckout(ctx, R); got.Err == "" {
		t.Errorf("a read under an expired ctx = %+v, want Err", got)
	}
}

func TestReadCheckoutNotARepo(t *testing.T) {
	t.Parallel()

	if got := ReadCheckout(t.Context(), t.TempDir()); got.Err == "" {
		t.Errorf("a dir that is no repo = %+v, want Err", got)
	}
}
