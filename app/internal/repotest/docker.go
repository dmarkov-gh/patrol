package repotest

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

const (
	// checksEnv marks a command of the checks step and of the CI job, where docker has to answer.
	checksEnv  = "PATROL_CHECKS"
	dockerWait = 30 * time.Second
)

// Docker marks a test that needs docker: the checks start docker before its package. It skips the test in a sandbox that
// closes unix sockets and fails it wherever else docker does not answer.
func Docker(tb testing.TB) {
	tb.Helper()

	// Read inside the test, the variable keys go test's cache, so the checks never take a sandbox's skip for a pass.
	checks := os.Getenv(checksEnv) != ""

	ctx, cancel := context.WithTimeout(tb.Context(), dockerWait)
	defer cancel()

	out, down := exec.CommandContext(ctx, "docker", "version").CombinedOutput() //nolint:forbidigo // proc's own tests import repotest
	if down != nil {
		down = fmt.Errorf("docker version: %w: %s", down, bytes.TrimSpace(out))
	}

	skip, err := dockerDecision(down, checks, func() error { return bindSocket(tb.Context()) })
	switch {
	case err != nil:
		tb.Fatal(err)
	case skip != "":
		tb.Skip(skip)
	}
}

// dockerDecision is why the test is skipped, "" to run it, and an error to fail it, for docker's answer and what a bind
// of a unix socket says.
func dockerDecision(down error, checks bool, bind func() error) (skip string, err error) {
	switch {
	case down == nil:
		return "", nil
	case !checks && errors.Is(bind(), syscall.EPERM):
		return "the sandbox closes the docker socket", nil
	}

	return "", fmt.Errorf("the test needs docker: %w", down)
}

func bindSocket(ctx context.Context) error {
	dir, err := os.MkdirTemp("", "d")
	if err != nil {
		return fmt.Errorf("socket dir: %w", err)
	}
	defer os.RemoveAll(dir)

	var lc net.ListenConfig

	l, err := lc.Listen(ctx, "unix", filepath.Join(dir, "s"))
	if err != nil {
		return fmt.Errorf("bind: %w", err)
	}

	_ = l.Close()

	return nil
}
