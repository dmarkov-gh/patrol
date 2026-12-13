package patrol

import (
	"log/slog"
	"os"
	"os/exec"
	"runtime/debug"
	"strings"
	"testing"

	"patrol/internal/dashboard"
	"patrol/internal/paths"
)

const crashEnv = "PATROL_TEST_CRASH_FILE"

func TestCrashShownAfterRestart(t *testing.T) { //nolint:paralleltest // the crash output is process-wide
	if path := os.Getenv(crashEnv); path != "" {
		_, err := armCrash(path)
		noErr(t, err)

		go panic("boom-in-goroutine")

		select {}
	}

	t.Cleanup(func() { noErr(t, debug.SetCrashOutput(nil, debug.CrashOptions{})) })

	run := t.TempDir()
	path := (&paths.Paths{Run: run}).RunPath(crashFile)

	child := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestCrashShownAfterRestart$") //nolint:gosec // this test binary

	child.Env = append(os.Environ(), crashEnv+"="+path)

	if out, err := child.CombinedOutput(); err == nil {
		t.Fatalf("the child did not crash: %s", out)
	}

	// restart arms the file as the next start does and returns the board's crash problem, "" for none.
	restart := func() (*Patrol, string) {
		r, err := armCrash(path)
		noErr(t, err)

		p := &Patrol{paths: &paths.Paths{Run: run}, board: dashboard.NewKeeper("", testManifest(), jobSpecs())}
		// stress reads a logged line starting with "panic: " as a cut run.
		p.board.SetLogger(slog.New(slog.DiscardHandler))
		p.reportCrash(t.Context(), r)

		var text string

		p.board.View(func(b *dashboard.Board) {
			if problem := b.Problems["crash"]; problem != nil {
				text = problem.Text
			}
		})

		if text != "" && (r.At.IsZero() || !strings.Contains(text, r.At.Format("2006-01-02 15:04:05"))) {
			t.Errorf("problem %q lacks the crash time %v", text, r.At)
		}

		return p, text
	}

	p, text := restart()
	if first, _, _ := strings.Cut(text, "\n"); !strings.Contains(first, "boom-in-goroutine") || !strings.Contains(text, "goroutine ") {
		t.Errorf("after a crash the problem is %q, want the panic and its stack", text)
	}

	if _, again := restart(); again != "" {
		t.Errorf("a clean stop left %q", again)
	}

	p.noteCrash(recovering(func() error { panic("loop broke") }))

	p, text = restart()
	if first, _, _ := strings.Cut(text, "\n"); !strings.Contains(first, "loop broke") {
		t.Errorf("after a recovered panic the problem is %q", text)
	}

	p.noteCrash(ErrStopping)

	if _, again := restart(); again != "" {
		t.Errorf("a returned error left %q", again)
	}
}
