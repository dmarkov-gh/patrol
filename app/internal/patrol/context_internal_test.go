package patrol

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"patrol/internal/session"
)

// fakeClaude starts sleep under the name claude and returns its pid; it skips the test where that cannot work.
func fakeClaude(t *testing.T, dir string) int {
	t.Helper()

	sleep, err := exec.LookPath("sleep")
	if err != nil {
		t.Skip(err)
	}

	bin := filepath.Join(dir, "claude")
	if err = os.Symlink(sleep, bin); err != nil {
		t.Fatal(err)
	}

	cmd := exec.CommandContext(t.Context(), bin, "60")
	if err = cmd.Start(); err != nil {
		t.Skip(err)
	}

	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })

	if !(&session.Session{PID: cmd.Process.Pid}).Alive() {
		t.Skip("ps cannot see the fake claude")
	}

	return cmd.Process.Pid
}
