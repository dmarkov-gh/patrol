package cli

import (
	"cmp"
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
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"

	"patrol/internal/app"
	"patrol/internal/checkprofile"
	"patrol/internal/devkube"
	"patrol/internal/issueflow"
	"patrol/internal/proc"
	"patrol/internal/session"
	"patrol/internal/tracker"
)

// ChecksProfile is `patrol checks profile`.
type ChecksProfile struct {
	Package  string `arg:"" help:"one Go package path under app/, such as ./internal/cli"`
	Base     string `help:"the commit of main to compare with; default main's head in the plan step, the merge-base of your worktree and main in the code step"`
	Mode     string `enum:"serial,parallel,both" default:"both" help:"serial, parallel or both"`
	Parallel int    `help:"the -test.parallel of the parallel mode, 1 or more; 0 or left out is the GOMAXPROCS of the run"`
	Procs    int    `help:"the GOMAXPROCS of the test binary in every mode, 1 or more, replacing the one you inherit; 0 or left out is the inherited one, else the cores"`
	Git      bool   `help:"count the git processes by test and first argument, and over the package by calling patrol function and argv shape, with no edit of the code; a test is named by its temp dir, so a call elsewhere is (other)"`
	Runs     int    `default:"1" help:"runs per side, 1 to 10, alternating base and HEAD: prints each run's wall and the medians, and a table cut to the 20 most changed tests, those on one side only and the failed"`
}

const (
	modeBoth       = "both"
	maxProfileRuns = 10
)

var profileBaseRe = regexp.MustCompile(`^[0-9a-f]{7,40}$`)

func profilePkg(p string) error {
	if strings.Contains(p, "...") {
		return fmt.Errorf("%w: package %q must name one package", errUsage, p)
	}

	return testoverlapPkg(p)
}

// Run compares the package's test times between the base commit and main's head (plan step) or the worktree (code step).
func (c *ChecksProfile) Run(k *Ctx) error {
	a, err := k.App()
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(k.Context, syscall.SIGTERM)
	defer stop()

	opts, err := c.options(ctx, a, k.caller())
	if err != nil {
		return laneExit(err)
	}

	if terr := k.useHostEnv(ctx); terr != nil {
		return terr
	}

	sess := k.caller().session
	n, _ := tracker.ParseStepSession(sess)
	lb := longBuilds{dir: filepath.Join(a.Paths.Work, "shared", "make"), start: startLongBuild, wait: a.Gate.LongWait(),
		poll: makeLongPoll}

	return profileLong(ctx, lb, sess, c, issueflow.LaneDir(a.Paths.Work, n.Item), &opts)
}

// storedOptions is checkprofile.Options as a build record keeps them.
type storedOptions struct {
	Repo     string              `json:"repo"`
	Base     string              `json:"base"`
	Head     string              `json:"head"`
	Lane     string              `json:"lane"`
	Pkg      string              `json:"pkg"`
	Modes    []checkprofile.Mode `json:"modes"`
	OneSide  bool                `json:"one_side"`
	Runs     int                 `json:"runs"`
	Parallel int                 `json:"parallel"`
	Procs    int                 `json:"procs"`
	Git      bool                `json:"git"`
}

// measureLimit is how long one detached measurement may run.
const measureLimit = 2 * time.Hour

const profileKeyTarget = "checks profile"

// profileLong runs the measurement of o detached, or joins the one running, and waits up to lb.wait.
func profileLong(ctx context.Context, lb longBuilds, sess string, c *ChecksProfile, lane string,
	o *checkprofile.Options) error {
	data, err := json.Marshal(storedOptions(*o))
	if err != nil {
		return fmt.Errorf("profile options: %w", err)
	}

	key, err := profileKey(ctx, sess, c, o.Lane, data)
	if err != nil {
		return exitError{err, 2}
	}

	n, _ := tracker.ParseStepSession(sess)

	return lb.run(ctx, &devkube.LongBuild{Key: key, Worktree: lane, Target: o.Pkg, Profile: data, Item: n.Item,
		Limit: measureLimit}, sess)
}

// profileKey names a code step's run by lane's tree and the resolved options. With no lane (the plan step) it names it
// by session and requested flags, so a rerun joins its run after main has moved and no lane file is read.
func profileKey(ctx context.Context, sess string, c *ChecksProfile, lane string, options []byte) (string, error) {
	if lane != "" {
		return longKey(ctx, lane, profileKeyTarget, []string{string(options)}, nil)
	}

	sum := sha256.Sum256(fmt.Appendf(nil, "%s\x00%s\x00%#v", profileKeyTarget, sess, *c))

	return hex.EncodeToString(sum[:]), nil
}

// profileJob is the detached profile run of b, written to w.
func profileJob(ctx context.Context, b *devkube.LongBuild, lr *longRun, items itemGetter, w io.Writer,
	run func(context.Context, checkprofile.Options, io.Writer) error) error {
	var stored storedOptions
	if err := json.Unmarshal(b.Profile, &stored); err != nil {
		return exitError{fmt.Errorf("profile options: %w", err), 2}
	}

	return measureJob(ctx, b, lr, items, checkprofile.ErrFailed, func(ctx context.Context) error {
		return run(ctx, checkprofile.Options(stored), w)
	})
}

// measureJob runs the detached measurement of b, cancelled by SIGTERM, its limit or a halt; failed is its exit 1.
func measureJob(ctx context.Context, b *devkube.LongBuild, lr *longRun, items itemGetter, failed error,
	run func(context.Context) error) error {
	lr.halt = func() string { return longHalt(ctx, items, b) }

	sig, stop := signal.NotifyContext(ctx, syscall.SIGTERM)
	defer stop()

	runCtx, cancel := context.WithCancelCause(sig)

	var watch sync.WaitGroup

	watch.Go(func() {
		tick := time.NewTicker(cmp.Or(lr.every, makeLongBeat))
		defer tick.Stop()

		for {
			select {
			case <-runCtx.Done():
				return
			case <-tick.C:
				if cause := lr.stopCause(""); cause != nil {
					cancel(cause)

					return
				}
			}
		}
	})

	err := run(runCtx)
	cause := context.Cause(runCtx)

	cancel(nil)
	watch.Wait()

	switch {
	case err == nil:
		return nil
	case cause != nil:
		return exitError{fmt.Errorf("%s: %w", b.Name(), cause), 2}
	case errors.Is(err, failed):
		return exitError{err, 1}
	}

	return err
}

func (c *ChecksProfile) options(ctx context.Context, a *app.App, who caller) (checkprofile.Options, error) {
	var o checkprofile.Options

	lane, role, err := profileStepDir(ctx, a, who)
	if err != nil {
		return o, err
	}

	if perr := profilePkg(c.Package); perr != nil {
		return o, perr
	}

	if c.Runs < 1 || c.Runs > maxProfileRuns {
		return o, fmt.Errorf("%w: --runs is 1 to %d", errUsage, maxProfileRuns)
	}

	if c.Parallel < 0 || c.Procs < 0 {
		return o, fmt.Errorf("%w: --parallel and --procs are 1 or more, or 0 for the default", errUsage)
	}

	if role == tracker.RoleArchitect {
		o, err = c.mainOptions(ctx, a.Paths.Root)
	} else {
		o, err = c.laneOptions(ctx, a.Paths.Root, lane)
	}

	o.Repo, o.Pkg, o.Runs, o.Parallel, o.Procs, o.Git = a.Paths.Root, c.Package, c.Runs, c.Parallel, c.Procs, c.Git
	o.Modes = []checkprofile.Mode{checkprofile.Serial, checkprofile.Parallel}

	if c.Mode != modeBoth {
		o.Modes = []checkprofile.Mode{checkprofile.Mode(c.Mode)}
	}

	return o, err
}

const mainRef = "refs/heads/main"

// mainOptions measures main's commit and never touches the worktree: the plan step must not run its files.
func (c *ChecksProfile) mainOptions(ctx context.Context, root string) (o checkprofile.Options, err error) {
	if o.Head, err = proc.Git(ctx, root, "rev-parse", "--verify", mainRef+"^{commit}"); err != nil {
		return o, err
	}

	o.Base, err = profileBase(ctx, root, cmp.Or(c.Base, o.Head))
	o.OneSide = o.Base == o.Head

	return o, err
}

func (c *ChecksProfile) laneOptions(ctx context.Context, root, lane string) (o checkprofile.Options, err error) {
	// A repointed .git would have the calls below run another gitdir's config.
	if cerr := proc.CheckCommonDir(ctx, lane, filepath.Join(root, ".git")); cerr != nil {
		return o, cerr
	}

	mergeBase, err := proc.Git(ctx, lane, "merge-base", mainRef, "HEAD")
	if err != nil {
		return o, err
	}

	if o.Base, err = profileBase(ctx, root, cmp.Or(c.Base, mergeBase)); err != nil {
		return o, err
	}

	changed, err := laneChanged(ctx, lane, mergeBase)
	o.Lane, o.OneSide = lane, o.Base == mergeBase && !changed

	return o, err
}

// profileBase resolves sha, which must be a commit SHA in the history of the root's main.
func profileBase(ctx context.Context, root, sha string) (string, error) {
	if !profileBaseRe.MatchString(sha) {
		return "", fmt.Errorf("%w: --base %q must be a commit SHA", errUsage, sha)
	}

	base, err := proc.Git(ctx, root, "rev-parse", "--verify", sha+"^{commit}")
	if err != nil || !strings.HasPrefix(base, sha) {
		return "", fmt.Errorf("%w: --base %s is no commit SHA", errUsage, sha)
	}

	if _, err = proc.Git(ctx, root, "merge-base", "--is-ancestor", base, mainRef); err != nil {
		return "", fmt.Errorf("%w: --base %s is not in main's history", errUsage, sha)
	}

	return base, nil
}

// laneChanged: the worktree's files differ from base, untracked ones included.
func laneChanged(ctx context.Context, lane, base string) (bool, error) {
	tracked, err := proc.Git(ctx, lane, "diff", "--name-only", base, "--")
	if err != nil {
		return false, err
	}

	untracked, err := proc.Git(ctx, lane, "ls-files", "--others", "--exclude-standard")
	if err != nil {
		return false, err
	}

	return tracked != "" || untracked != "", nil
}

// profileStepDir is the worktree and role of an issue's plan or code step; any other caller is a usage error.
func profileStepDir(ctx context.Context, a *app.App, who caller) (lane, role string, err error) {
	errOnly := fmt.Errorf("%w: only an issue's plan or code step runs this", errUsage)

	name := who.session

	n, ok := profileStep(name)
	if !ok {
		return "", "", errOnly
	}

	s, err := a.Sessions.Get(ctx, name)
	if err != nil {
		return "", "", err
	}

	if s != nil && s.Kind == session.KindStep && s.Repo != "" && s.Cwd != "" {
		return "", "", errOnly
	}

	lane = issueflow.LaneDir(a.Paths.Work, n.Item)
	if fi, serr := os.Stat(lane); serr != nil || !fi.IsDir() {
		return "", "", errOnly
	}

	return lane, n.Role, nil
}

func profileStep(name string) (tracker.StepName, bool) {
	n, ok := tracker.ParseStepSession(name)

	return n, ok && (n.Role == tracker.RoleArchitect || n.Role == tracker.RoleCoder)
}
