package cli

import (
	"log/slog"
	"os"
	"strings"
	"syscall"
	"testing"
	"time"
)

type lineWriter chan string

func (w lineWriter) Write(p []byte) (int, error) {
	w <- string(p)

	return len(p), nil
}

func TestKeepOnQuit(t *testing.T) { //nolint:paralleltest // sets the default logger and signals the process
	lines := make(lineWriter, 8)
	old := slog.Default()

	slog.SetDefault(slog.New(slog.NewTextHandler(lines, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })

	stop := keepOnQuit()
	defer stop()

	if err := syscall.Kill(os.Getpid(), syscall.SIGQUIT); err != nil {
		t.Fatal(err)
	}

	select {
	case line := <-lines:
		if !strings.Contains(line, "SIGQUIT") || !strings.Contains(line, "signal=quit") {
			t.Errorf("log line %q, want it to name SIGQUIT", line)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("no log line for SIGQUIT")
	}
}
