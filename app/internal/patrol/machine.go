package patrol

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"patrol/internal/devkube"
	"patrol/internal/machine"
	"patrol/internal/preview"
	"patrol/internal/proc"
	"patrol/internal/session"
	"patrol/internal/store"
	"patrol/internal/tracker"
)

// hotSamples are the samples machineHot looks back over for one with a host.
const hotSamples = 3

// machineHot says the hottest CPU sensor is near or over machine_temp_stop; without a current reading it is not.
func (p *Patrol) machineHot(ctx context.Context) bool {
	list, err := machine.NewRepository(p.readDB()).Recent(ctx, hotSamples)
	if err != nil {
		if ctx.Err() == nil {
			p.board.Errorf(ctx, "machine-hot", "  temperature for the checks: %v", err)
		}

		return false
	}

	last := machine.LastHost(list)

	return last != nil && time.Since(last.At) < machine.StaleAfter && last.Host.NearStop(p.cfg.MachineTempStop)
}

// MachineOwners are the pids patrol knows an owner of.
func (p *Patrol) MachineOwners(ctx context.Context) (map[int]machine.Owner, error) {
	return p.machineOwners(ctx, proc.StartTime)
}

// machineOwners reads the sources in turn, a later one winning a pid; patrol's own pid is set last, so a lock it holds
// never names all its children.
func (p *Patrol) machineOwners(ctx context.Context, startTime func(pid int) (int64, error)) (map[int]machine.Owner, error) {
	owners := map[int]machine.Owner{}

	if err := p.sessionOwners(ctx, owners, startTime); err != nil {
		return nil, err
	}

	scripts, err := p.scriptsOn(p.readDB()).OpenDetached(ctx)
	if err != nil {
		return nil, err
	}

	for i := range scripts {
		// A script job's id names its agent already.
		owners[scripts[i].Pid] = machine.Owner{Name: scripts[i].Job}
	}

	longBuildOwners(filepath.Join(p.paths.Work, "shared", "make"), owners, time.Now())

	for pid, holder := range preview.LivePreviews(p.paths.Work) {
		owners[pid] = machine.Owner{Name: "preview " + holder}
	}

	for pid, l := range proc.From(ctx).Marks() {
		owners[pid] = machine.Owner{Name: l.Name, Item: l.Item, Step: l.Step}
	}

	owners[os.Getpid()] = machine.Owner{Name: machine.SelfOwner}

	return owners, nil
}

type sessionPID struct {
	name, task, step string
	kind             session.Kind
	pid              int
	pidStart, item   int64
}

// sessionOwners adds the running sessions; a row whose pid now belongs to another process is left out.
func (p *Patrol) sessionOwners(ctx context.Context, owners map[int]machine.Owner,
	startTime func(pid int) (int64, error),
) error {
	list, err := store.All(ctx, p.readDB(), func(s store.Scanner) (sessionPID, error) {
		var r sessionPID

		err := s.Scan(&r.name, &r.kind, &r.task, &r.pid, &r.pidStart, &r.item, &r.step)

		return r, err
	}, `SELECT s.name, s.kind, s.task_key, s.pid, s.pid_start, coalesce(st.item, 0), coalesce(st.step, '')
		FROM session s LEFT JOIN item_step st ON st.session = s.name AND st.ended = 0
		WHERE s.state = ? AND s.pid > 0 ORDER BY s.name, st.id`, session.StateRunning)
	if err != nil {
		return fmt.Errorf("read session pids: %w", err)
	}

	for i := range list {
		r := &list[i]

		if r.pidStart != 0 {
			if got, serr := startTime(r.pid); serr != nil || got != r.pidStart {
				continue
			}
		}

		owners[r.pid] = r.owner()
	}

	return nil
}

func (r *sessionPID) owner() machine.Owner {
	o := machine.Owner{Name: r.name, Item: r.item, Step: r.step, Session: r.name}

	if step, ok := tracker.ParseStepSession(r.name); ok && o.Item == 0 {
		o.Item = step.Item
	}

	if r.task != "" && (r.kind == session.KindPlanner || r.kind == session.KindChat) {
		o.Name = r.task
	}

	return o
}

// longBuildOwners adds the running tasks.make.long builds and `checks profile`, `checks vitest` and `checks lint` runs,
// whose process outlives the call that started it.
func longBuildOwners(makeDir string, owners map[int]machine.Owner, now time.Time) {
	dirs, _ := filepath.Glob(devkube.LongBuildDir(makeDir, "*"))

	for _, dir := range dirs {
		b, err := devkube.ReadLongBuild(dir)
		if err != nil || b == nil || b.PID <= 0 || !b.Running(now) {
			continue
		}

		owners[b.PID] = machine.Owner{Name: b.Name(), Item: b.Item, Step: tracker.StepMake}
	}
}
