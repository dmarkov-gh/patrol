package patrol

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"runtime/debug"
	"strings"
	"time"
)

// crashFile, in the run dir, holds what the last process died of; empty after a clean end.
const crashFile = "patrol.crash"

type crashReport struct {
	At   time.Time
	Dump string
}

// armCrash takes the dump the last process left in path and has the Go runtime write this one's there.
func armCrash(path string) (crashReport, error) {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_APPEND, 0o600) //nolint:gosec // patrol's own file in the run dir
	if err != nil {
		return crashReport{}, fmt.Errorf("open crash file: %w", err)
	}

	// SetCrashOutput duplicates the descriptor.
	defer func() { _ = f.Close() }()

	info, err := f.Stat()
	if err != nil {
		return crashReport{}, fmt.Errorf("stat crash file: %w", err)
	}

	data, err := io.ReadAll(f)
	if err != nil {
		return crashReport{}, fmt.Errorf("read crash file: %w", err)
	}

	r := crashReport{At: info.ModTime(), Dump: strings.TrimSpace(string(data))}

	if err := f.Truncate(0); err != nil {
		return r, fmt.Errorf("truncate crash file: %w", err)
	}

	if err := debug.SetCrashOutput(f, debug.CrashOptions{}); err != nil {
		return r, fmt.Errorf("arm crash file: %w", err)
	}

	return r, nil
}

// takeCrash is armCrash of the run dir's crash file; a failure never stops the start.
func (p *Patrol) takeCrash(ctx context.Context) crashReport {
	r, err := armCrash(p.paths.RunPath(crashFile))
	if err != nil {
		p.board.Errorf(ctx, "crash-file", "%v", err)
	}

	return r
}

// reportCrash lists the dump of the last process, if it left one, among the problems.
func (p *Patrol) reportCrash(ctx context.Context, r crashReport) {
	if r.Dump == "" {
		return
	}

	first, _, _ := strings.Cut(r.Dump, "\n")

	p.board.Failf(ctx, "crash", "patrol crashed at %s: %s\n%s", r.At.Format(time.DateTime), first, r.Dump)
}

// noteCrash leaves a recovered panic that ends patrol for the next start; any other error is none.
func (p *Patrol) noteCrash(err error) {
	if !errors.Is(err, errPanic) {
		return
	}

	werr := os.WriteFile(p.paths.RunPath(crashFile), []byte(err.Error()), 0o600)
	if werr != nil {
		fmt.Fprintln(p.log, "patrol: note crash:", werr)
	}
}
