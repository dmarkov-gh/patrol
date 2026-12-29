package patrol

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"time"

	"patrol/internal/config"
	"patrol/internal/confine"
	"patrol/internal/gate"
	"patrol/internal/proc"
	"patrol/internal/remote"
	"patrol/internal/sandboxset"
	"patrol/internal/tracker"
)

const (
	gateReplayCalls  = 500
	gateBuildTimeout = 10 * time.Minute
	gateJudgeTimeout = 2 * time.Minute
	gateSettingsPath = ".claude/settings.json"
	gateJudgeBinGlob = "patrol.judge.*"
)

// gateReplay lists the recent audited calls whose verdict differs between `audit judge` of the worktree's build and of
// root's bin/patrol; a stop, timeout or cancel is the error, any other failure goes to Error with no lists.
func (p *Patrol) gateReplay(ctx context.Context, worktree string, changed []string) (tracker.GateReplay, error) {
	res := tracker.GateReplay{Commit: p.runningRev()}

	calls, err := gate.NewAudit(p.db).List(ctx, "", gateReplayCalls)
	if err != nil {
		return failedReplay(&res, err)
	}

	judged, skipped, noSnapshot := gate.Judgeable(calls)
	res.Judged, res.Skipped = len(judged), skipped+noSnapshot

	var settings string
	if slices.Contains(changed, gateSettingsPath) {
		settings = filepath.Join(worktree, gateSettingsPath)
	}

	r, err := p.gateCompare(ctx, worktree, judged, settings, &res)
	if err != nil {
		return failedReplay(&res, err)
	}

	res.NewlyAllowed, res.NewlyRefused = gateDrifts(r.NewlyAllowed), gateDrifts(r.NewlyRefused)

	return res, nil
}

// failedReplay returns an interrupted replay's err, else res holding err as its Error.
func failedReplay(res *tracker.GateReplay, err error) (tracker.GateReplay, error) {
	if errors.Is(err, proc.ErrStopped) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return *res, err
	}

	res.Error = err.Error()

	return *res, nil
}

// endedBy adds ctx's end to the failure of a command ctx killed, whose own error does not say why.
func endedBy(ctx context.Context, err error) error {
	if cerr := ctx.Err(); cerr != nil && !errors.Is(err, cerr) {
		return fmt.Errorf("%w (%w)", err, cerr)
	}

	return err
}

// gateCompare builds the worktree's patrol beside root's bin/patrol, so both take root as theirs, sets res's changed
// defaults with it and compares their verdicts.
func (p *Patrol) gateCompare(ctx context.Context, worktree string, calls []gate.Call, settings string,
	res *tracker.GateReplay,
) (gate.ReplayResult, error) {
	binDir := filepath.Join(p.paths.Root, "bin")
	sweepJudgeBins(binDir, time.Now())

	f, err := os.CreateTemp(binDir, gateJudgeBinGlob)
	if err != nil {
		return gate.ReplayResult{}, fmt.Errorf("gate replay: %w", err)
	}

	cand := f.Name()
	_ = f.Close()

	defer func() { _ = os.Remove(cand) }()

	bctx, cancel := context.WithTimeout(ctx, gateBuildTimeout)
	defer cancel()

	buildFn := p.gateBuild
	if buildFn == nil {
		buildFn = config.Build
	}

	if err = buildFn(bctx, filepath.Join(worktree, "app"), cand); err != nil {
		return gate.ReplayResult{}, fmt.Errorf("gate replay: the worktree's build: %w", endedBy(bctx, err))
	}

	box, err := p.readBox()
	if err != nil {
		return gate.ReplayResult{}, fmt.Errorf("gate replay: %w", err)
	}

	if err = p.compareDefaults(ctx, worktree, cand, config.Worktree(box), res); err != nil {
		return gate.ReplayResult{}, fmt.Errorf("gate replay: the defaults: %w", err)
	}

	judge := p.gateJudge
	if judge == nil {
		judge = p.judgeWith
	}

	was, err := judge(ctx, filepath.Join(binDir, "patrol"), config.Own(), calls, "")
	if err != nil {
		return gate.ReplayResult{}, fmt.Errorf("gate replay: the running build: %w", err)
	}

	// The gate refuses the LAN entry by the name in its public certificate.
	leaf := remote.LANLeaf(filepath.Join(p.paths.Root, sandboxset.TasksDir, "remote-lan"))

	now, err := judge(ctx, cand, config.Worktree(box, leaf), calls, settings)
	if err != nil {
		return gate.ReplayResult{}, fmt.Errorf("gate replay: the worktree's build: %w", err)
	}

	r, err := gate.Compare(calls, was, now)
	if err != nil {
		return r, fmt.Errorf("gate replay: %w", err)
	}

	return r, nil
}

// readBox is what a build of worktree code may not read.
func (p *Patrol) readBox() (*confine.Box, error) {
	var dirs []string
	if p.sessions != nil {
		dirs = p.sessions.ConfigDirs()
	}

	return sandboxset.Box(p.paths.Root, dirs)
}

// sweepJudgeBins removes the candidates a reload or kill left in binDir, those older than a whole replay may run.
func sweepJudgeBins(binDir string, now time.Time) {
	old, _ := filepath.Glob(filepath.Join(binDir, gateJudgeBinGlob))
	for _, f := range old {
		if st, err := os.Stat(f); err == nil && now.Sub(st.ModTime()) > gateBuildTimeout+2*gateJudgeTimeout {
			_ = os.Remove(f)
		}
	}
}

// judgeWith runs `audit judge` of bin on calls from root, outside any session.
func (p *Patrol) judgeWith(ctx context.Context, bin string, from config.Origin, calls []gate.Call, settings string,
) ([]gate.Verdict, error) {
	in, err := json.Marshal(calls)
	if err != nil {
		return nil, fmt.Errorf("audit judge: %w", err)
	}

	jctx, cancel := context.WithTimeout(ctx, gateJudgeTimeout)
	defer cancel()

	args := []string{"audit", "judge"}
	if settings != "" {
		args = append(args, "--settings", settings)
	}

	out, err := config.RunBuild(jctx, bin, p.paths.Root, from, in, args...)
	if err != nil {
		return nil, fmt.Errorf("audit judge: %w", endedBy(jctx, err))
	}

	var verdicts []gate.Verdict
	if err = json.Unmarshal(out, &verdicts); err != nil {
		return nil, fmt.Errorf("audit judge: read verdicts: %w", err)
	}

	return verdicts, nil
}

// gateDrifts are the drifts as commands, one per command and verdict pair.
func gateDrifts(ds []gate.Drift) []tracker.GateDrift {
	var out []tracker.GateDrift

	for i := range ds {
		d := tracker.GateDrift{Command: ds[i].Call.Command, Was: ds[i].Was, Now: ds[i].Now, Reason: ds[i].Reason}
		if !slices.ContainsFunc(out, func(o tracker.GateDrift) bool { return o.Command == d.Command && o.Was == d.Was && o.Now == d.Now }) {
			out = append(out, d)
		}
	}

	return out
}
