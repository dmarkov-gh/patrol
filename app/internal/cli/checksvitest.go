package cli

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"syscall"

	"patrol/internal/app"
	"patrol/internal/devkube"
	"patrol/internal/issueflow"
	"patrol/internal/proc"
	"patrol/internal/session"
	"patrol/internal/tracker"
	"patrol/internal/vitestcmp"
)

// ChecksVitest is `patrol checks vitest`.
type ChecksVitest struct {
	Workers *int     `help:"run the files with this many workers instead of one at a time; 1 or more"`
	Runs    int      `default:"1" help:"run each side this many times, alternating base and worktree, and print each file's median tests time and the sum of the medians; 1 to 10"`
	Files   []string `arg:"" help:"test files such as src/a.test.ts, with or without ui/"`
}

// maxVitestRuns is the most `--runs` repeats of each side.
const maxVitestRuns = 10

// Run times the files on main (lead) or on the worktree and its merge-base with main (coder, reviewer).
func (c *ChecksVitest) Run(k *Ctx) error {
	a, err := k.App()
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(k.Context, syscall.SIGTERM)
	defer stop()

	lane, err := vitestStepDir(ctx, a)
	if err != nil {
		return laneExit(err)
	}

	files, err := vitestcmp.CheckFiles(c.Files)
	if err != nil {
		return exitError{err, exitUsage}
	}

	workers := 0

	if c.Workers != nil {
		if *c.Workers < 1 {
			return exitError{fmt.Errorf("%w: --workers is 1 or more", errUsage), exitUsage}
		}

		workers = *c.Workers
	}

	if c.Runs < 1 || c.Runs > maxVitestRuns {
		return exitError{fmt.Errorf("%w: --runs is 1 to %d", errUsage, maxVitestRuns), exitUsage}
	}

	if terr := k.useHostEnv(ctx); terr != nil {
		return terr
	}

	lb := longBuilds{dir: filepath.Join(a.Paths.Work, "shared", "make"), start: startLongBuild, wait: a.Gate.LongWait(),
		poll: makeLongPoll}

	return vitestLong(ctx, lb, k.caller().session, lane, a.Paths.Root,
		&vitestcmp.Options{Files: files, Workers: workers, Runs: c.Runs})
}

// storedVitest is vitestcmp.Options as a build record keeps them.
type storedVitest struct {
	Root    string   `json:"root"`
	Lane    string   `json:"lane"`
	Files   []string `json:"files"`
	Workers int      `json:"workers"`
	Runs    int      `json:"runs"`
}

const vitestKeyTarget = "checks vitest"

// vitestLong runs the files of o detached, or joins the run going, and waits up to lb.wait.
func vitestLong(ctx context.Context, lb longBuilds, sess, lane, root string, o *vitestcmp.Options) error {
	data, err := json.Marshal(storedVitest{Root: root, Lane: lane, Files: o.Files, Workers: o.Workers, Runs: o.Runs})
	if err != nil {
		return fmt.Errorf("vitest options: %w", err)
	}

	key, worktree, err := vitestKey(ctx, sess, lane, root, data)
	if err != nil {
		return exitError{err, 2}
	}

	n, _ := tracker.ParseStepSession(sess)

	return lb.run(ctx, &devkube.LongBuild{Key: key, Worktree: worktree, Target: vitestKeyTarget, Vitest: data, Item: n.Item,
		Limit: measureLimit}, sess)
}

// vitestKey names a run by lane's tree and the options. With no lane (the lead) it names it by session and options, and
// the run's worktree is root, as longHalt stops a run whose worktree is gone.
func vitestKey(ctx context.Context, sess, lane, root string, options []byte) (key, worktree string, err error) {
	if lane == "" {
		sum := sha256.Sum256(fmt.Appendf(nil, "%s\x00%s\x00%s", vitestKeyTarget, sess, options))

		return hex.EncodeToString(sum[:]), root, nil
	}

	// longKey runs git in the lane, and a repointed .git would have it run another gitdir's config.
	if cerr := proc.CheckCommonDir(ctx, lane, filepath.Join(root, ".git")); cerr != nil {
		return "", "", cerr
	}

	key, err = longKey(ctx, lane, vitestKeyTarget, []string{string(options)}, nil)

	return key, lane, err
}

// vitestJob is the detached vitest run of b, written to w.
func vitestJob(ctx context.Context, b *devkube.LongBuild, lr *longRun, items itemGetter, w io.Writer,
	run func(context.Context, *vitestcmp.Options, io.Writer) error) error {
	var s storedVitest
	if err := json.Unmarshal(b.Vitest, &s); err != nil {
		return exitError{fmt.Errorf("vitest options: %w", err), 2}
	}

	o := &vitestcmp.Options{Root: s.Root, Lane: s.Lane, Files: s.Files, Workers: s.Workers, Runs: s.Runs}

	return measureJob(ctx, b, lr, items, vitestcmp.ErrFailed, func(ctx context.Context) error {
		return run(ctx, o, w)
	})
}

// vitestStepDir is the worktree to compare, empty for the lead; any caller but an issue's lead, coder or reviewer step
// is a usage error, so another person's code never runs outside the sandbox.
func vitestStepDir(ctx context.Context, a *app.App) (lane string, err error) {
	errOnly := fmt.Errorf("%w: only an issue's lead, coder or reviewer step runs this", errUsage)

	n, ok, err := vitestIssueStep(ctx, a)
	if err != nil {
		return "", err
	}

	if !ok {
		return "", errOnly
	}

	if n.Role == tracker.RoleLead {
		return "", nil
	}

	lane = issueflow.LaneDir(a.Paths.Work, n.Item)
	if fi, serr := os.Stat(lane); serr != nil || !fi.IsDir() {
		return "", errOnly
	}

	return lane, nil
}

// vitestIssueStep is the calling session's step; ok only for an allowed role on an issue, outside a part's worktree.
func vitestIssueStep(ctx context.Context, a *app.App) (n tracker.StepName, ok bool, err error) {
	name := os.Getenv(session.Env)

	n, ok = tracker.ParseStepSession(name)
	if !ok || !slices.Contains([]string{tracker.RoleLead, tracker.RoleCoder, tracker.RoleReviewer}, n.Role) {
		return n, false, nil
	}

	s, err := a.Sessions.Get(ctx, name)
	if err != nil || s != nil && s.Kind == session.KindStep && s.Repo != "" && s.Cwd != "" {
		return n, false, err
	}

	item, err := a.Tracker.Get(ctx, n.Item)
	if errors.Is(err, tracker.ErrNoItem) {
		return n, false, nil
	}

	return n, err == nil && item.Kind == tracker.KindIssue, err
}
