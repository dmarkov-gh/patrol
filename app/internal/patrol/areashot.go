package patrol

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"patrol/internal/area"
	"patrol/internal/areabrief"
	"patrol/internal/bus"
	"patrol/internal/tracker"
)

// areaInstruction files a run's instruction as a proposal under the target it names; a target without the run's agent among
// its proposers is refused.
func (p *Patrol) areaInstruction(ctx context.Context, run *area.Run, in *area.Instruction) (int64, error) {
	return p.instructions.Propose(ctx, run.Area, in.Text, in.Detail, in.Target, in.Repos, tracker.OriginArea+run.Area)
}

func (p *Patrol) areaAsk(ctx context.Context, run *area.Run, a *area.Ask) (int64, error) {
	for _, shot := range a.Shots {
		data, err := p.readShot(run, shot)
		if err != nil {
			return 0, err
		}

		a.Files = append(a.Files, bus.Upload{Kind: bus.UploadImage, Name: filepath.Base(shot), Data: data})
	}

	return p.areaRuns().AddAsk(ctx, run.Area, run.ID, a)
}

var errShot = errors.New("a shot must be a png or jpeg in the run's shots dir")

// readShot reads a png or jpeg of the run's own shots dir; any other path is errShot.
func (p *Patrol) readShot(run *area.Run, shot string) ([]byte, error) {
	dir := areabrief.DesignDir(p.paths.Root, run)

	rel, err := filepath.Rel(dir, shot)
	if err != nil || !filepath.IsLocal(rel) || !slices.Contains([]string{".png", ".jpg", ".jpeg"}, strings.ToLower(filepath.Ext(rel))) {
		return nil, fmt.Errorf("%w: %s", errShot, shot)
	}

	data, err := os.ReadFile(filepath.Join(dir, rel))
	if err != nil {
		return nil, fmt.Errorf("shot: %w", err)
	}

	return data, nil
}

// attachShot attaches a designer's shot to the issue it filed.
func (p *Patrol) attachShot(ctx context.Context, id int64, run *area.Run, shot string) error {
	data, err := p.readShot(run, shot)
	if err != nil {
		return err
	}

	blob := []tracker.Blob{{Name: filepath.Base(shot), Data: data}}

	return p.tracker.Attach(ctx, p.paths.Work, id, tracker.Owner{}, blob, nil)
}
