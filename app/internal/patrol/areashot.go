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

var (
	errAreaScope = errors.New("outside the area's scope")
	errNoTarget  = errors.New("an instruction needs a repo or an agent")
)

// areaInstruction files a run's instruction for a repo, an agent or both as a proposal; only an agent that knows the
// repos may.
func (p *Patrol) areaInstruction(ctx context.Context, run *area.Run, in *area.Instruction) (int64, error) {
	if a, _ := p.cfg.Areas.Get(run.Area); !a.MayInstruct() {
		return 0, fmt.Errorf("%w: %s knows this repo only", errAreaScope, run.Area)
	}

	var target []string
	if in.Repo != "" {
		target = append(target, "repo:"+in.Repo)
	}

	if in.Agent != "" {
		target = append(target, "agent:"+in.Agent)
	}

	// An empty target reaches everyone.
	if len(target) == 0 {
		return 0, errNoTarget
	}

	return p.instructions.Add(ctx, in.Text, "", strings.Join(target, " "), tracker.OriginArea+run.Area, false)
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
