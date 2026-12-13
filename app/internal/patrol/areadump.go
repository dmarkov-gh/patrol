package patrol

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"time"

	"patrol/internal/preview"
	"patrol/internal/tracker"
	"patrol/internal/web"
)

func (p *Patrol) startDumpMain(ctx context.Context, dump string) (string, error) {
	if p.dumpMainStart != nil {
		return p.dumpMainStart(ctx, dump)
	}

	bin, err := p.previewBinary(ctx)
	if err != nil {
		return "", err
	}

	return p.previews.StartBesideDump(ctx, bin, dump)
}

const (
	dumpFile = "dump.json"
)

var errNoPage = errors.New("patrol serves no page")

// takeDump writes a fresh dump of the live board to dir and removes the old ones.
func (p *Patrol) takeDump(ctx context.Context, dir string) (string, error) {
	d, err := p.buildDump(ctx)
	if err != nil {
		return "", err
	}

	return p.writeDump(dir, d)
}

// buildDump dumps the live board; concurrent callers share one build and only read its dump, and a caller's
// cancel leaves the build running.
func (p *Patrol) buildDump(ctx context.Context) (*web.Dump, error) {
	shared := context.WithoutCancel(ctx)
	done := p.dumpFlight.DoChan("board", func() (any, error) { return p.dumpRetried(shared) })

	select {
	case <-ctx.Done():
		return nil, fmt.Errorf("dump: %w", ctx.Err())
	case r := <-done:
		d, _ := r.Val.(*web.Dump)

		return d, r.Err
	}
}

// dumpRetried dumps once more under the dump retry timeout when the dump overruns the dump timeout.
func (p *Patrol) dumpRetried(ctx context.Context) (*web.Dump, error) {
	d, err := p.dumpWithin(ctx, p.cfg.DumpTimeout)
	if errors.Is(err, context.DeadlineExceeded) {
		return p.dumpWithin(ctx, p.cfg.DumpRetryTimeout)
	}

	return d, err
}

func (p *Patrol) dumpWithin(ctx context.Context, timeout time.Duration) (*web.Dump, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	if p.dumpBoard != nil {
		return p.dumpBoard(ctx)
	}

	if p.web == nil {
		return nil, errNoPage
	}

	return p.web.Dump(ctx)
}

// writeDump writes d to dir and removes the old dumps.
func (p *Patrol) writeDump(dir string, d *web.Dump) (string, error) {
	path := filepath.Join(dir, dumpFile)
	if werr := web.WriteDump(path, d); werr != nil {
		return "", werr
	}

	pruneDumps(p.paths.Work, p.cfg.DumpKeep, time.Now())

	return path, nil
}

// pruneDumps removes the dumps older than keep from the agents' run dirs, the lanes' dump dirs and the steward's scratch
// dir.
func pruneDumps(work string, keep time.Duration, now time.Time) {
	dumps, _ := filepath.Glob(filepath.Join(work, "team", "*", "runs", "*", dumpFile))
	lanes, _ := filepath.Glob(filepath.Join(work, "issues", "dumps", "*", dumpFile))
	dumps = append(append(dumps, lanes...), filepath.Join(work, "issues", dumpFile))

	for _, f := range dumps {
		if st, err := os.Stat(f); err == nil && now.Sub(st.ModTime()) > keep {
			_ = os.Remove(f)
		}
	}
}

// endAreaPreview stops main's page on the dump, and main's fixture page unless a design or mockup step still shows it.
func (p *Patrol) endAreaPreview(ctx context.Context) {
	if p.dumpMainStop != nil {
		p.dumpMainStop(ctx)
	} else if err := preview.StopBesideDump(ctx, p.paths.Work, io.Discard); err != nil {
		p.board.Errorf(ctx, "area-designer-dump-preview", "  area designer: stop main's dump page: %v", err)
	}

	open, err := p.tracker.OpenSteps(ctx)
	if err != nil {
		p.board.Errorf(ctx, "area-designer", "  area designer: %v", err)

		return
	}

	if slices.ContainsFunc(open, func(s tracker.Step) bool { return s.Step == tracker.StepDesign || s.Step == tracker.StepMockup }) {
		return
	}

	if p.previewStop != nil {
		p.previewStop(ctx, "", true)

		return
	}

	if err = preview.StopBeside(ctx, p.paths.Work, io.Discard); err != nil {
		p.board.Errorf(ctx, "area-designer-preview", "  area designer: stop main's preview: %v", err)
	}
}
