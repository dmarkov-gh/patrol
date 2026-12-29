package preview

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"patrol/internal/confine"
	"patrol/internal/diskuse"
	pth "patrol/internal/paths"
	"patrol/internal/proc"
)

const holderFields = 3

// PreviewEpochEnv is the environment variable naming the file a preview reads its epoch from.
const PreviewEpochEnv = "PATROL_PREVIEW_EPOCH"

const epochBytes = 16

// stewardRun is the dir of the preview locks, ports and logs, under the run dir.
func stewardRun(work string) string { return filepath.Join(pth.RunOf(work), "steward") }

func previewEpoch(work string) string { return filepath.Join(stewardRun(work), "preview-epoch") }

// NewPreviewEpoch has every preview page clear its localStorage on its next load.
func (s *Host) NewPreviewEpoch() error {
	path := previewEpoch(s.paths.Work)
	if err := os.MkdirAll(filepath.Dir(path), newDirMode); err != nil {
		return fmt.Errorf("preview epoch: %w", err)
	}

	raw := make([]byte, epochBytes)
	if _, err := rand.Read(raw); err != nil {
		return fmt.Errorf("preview epoch: %w", err)
	}

	if err := os.WriteFile(path, []byte(hex.EncodeToString(raw)+"\n"), newFileMode); err != nil {
		return fmt.Errorf("preview epoch: %w", err)
	}

	return nil
}

// ReadPreviewEpoch is the epoch in the file at path, empty when it cannot be read.
func ReadPreviewEpoch(path string) string { return strings.TrimSpace(readFile(path)) }

// withEpoch hands cmd the epoch file through its environment: an older lane binary would refuse an unknown flag.
func (s *Host) withEpoch(cmd *exec.Cmd) {
	path := previewEpoch(s.paths.Work)
	if abs, err := filepath.Abs(path); err == nil {
		path = abs
	}

	cmd.Env = append(cmd.Environ(), PreviewEpochEnv+"="+path)
}

// acquirePreview takes the one preview slot, writing "LANE PID TIME" into the lock file, and polls a held one. A child
// given the returned file in ExtraFiles keeps the slot after the parent dies.
func acquirePreview(ctx context.Context, path, lane string, w io.Writer) (*os.File, func(), error) {
	return acquireWith(ctx, path, lane, w, time.Second, nil)
}

// acquireWith is acquirePreview calling onWait at each poll of a held slot.
func acquireWith(ctx context.Context, path, lane string, w io.Writer, every time.Duration, onWait func()) (*os.File, func(), error) {
	if err := os.MkdirAll(filepath.Dir(path), newDirMode); err != nil {
		return nil, nil, fmt.Errorf("preview lock: %w", err)
	}

	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, newFileMode)
	if err != nil {
		return nil, nil, fmt.Errorf("preview lock: %w", err)
	}

	tick := time.NewTicker(every)
	defer tick.Stop()

	for told := false; ; told = true {
		err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			break
		}

		if !errors.Is(err, syscall.EWOULDBLOCK) {
			_ = f.Close()

			return nil, nil, fmt.Errorf("preview lock: %w", err)
		}

		if !told {
			fmt.Fprintln(w, "preview: waiting for "+holderText(path)+"; scripts/patrol "+stopCommand(path)+" ends it")
		}

		select {
		case <-ctx.Done():
			_ = f.Close()

			return nil, nil, fmt.Errorf("preview lock: %w", context.Cause(ctx))
		case <-tick.C:
			if onWait != nil {
				onWait()
			}
		}
	}

	stampHolder(f, lane)

	return f, func() { _ = f.Close() }, nil
}

func stampHolder(f *os.File, lane string) {
	_ = f.Truncate(0)
	_, _ = fmt.Fprintf(f, "%s %d %s\n", lane, os.Getpid(), time.Now().Format("15:04"))
}

// errDevHeld is a second dev page on the one dev address.
var errDevHeld = errors.New("dev page held")

func devHeld(path string) error {
	return fmt.Errorf("%w by %s; scripts/patrol %s ends it", errDevHeld, holderText(path), stopCommand(path))
}

// tryHold takes the lock at path for lane without waiting; a held one gives errDevHeld naming its holder.
func tryHold(path, lane string) (*os.File, func(), error) {
	if err := os.MkdirAll(filepath.Dir(path), newDirMode); err != nil {
		return nil, nil, fmt.Errorf("dev lock: %w", err)
	}

	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, newFileMode)
	if err != nil {
		return nil, nil, fmt.Errorf("dev lock: %w", err)
	}

	if err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()

		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, nil, devHeld(path)
		}

		return nil, nil, fmt.Errorf("dev lock: %w", err)
	}

	stampHolder(f, lane)

	return f, func() { proc.UnlockClose(f) }, nil
}

// BuildPreview builds the lane's page and binary, serving nothing.
func (s *Host) BuildPreview(ctx context.Context, lane string) error {
	_, _, err := s.buildPreview(ctx, lane)

	return err
}

func (s *Host) buildPreview(ctx context.Context, lane string) (wt, bin string, err error) {
	if eerr := s.ensureWorktree(ctx, lane); eerr != nil {
		return "", "", eerr
	}

	if s.DiskStop > 0 {
		if derr := diskuse.Refuse(s.paths.Work, s.DiskStop); derr != nil {
			return "", "", derr
		}
	}

	wt = s.Worktree(lane)
	bin = filepath.Join(wt, "bin", "patrol")

	if rerr := refreshUI(ctx, wt, s.build); rerr != nil {
		return "", "", cutBuild(ctx, rerr)
	}

	// After the bundle, which writes dist; go build follows a link at either.
	if lerr := insideLane(wt, filepath.Join("bin", "patrol"), distDir); lerr != nil {
		return "", "", lerr
	}

	return wt, bin, cutBuild(ctx, s.compileTo(ctx, wt, bin))
}

const fixtureBinName = "patrol-preview"

// FixtureBin is the binary of root that holds the preview's fixtures.
func FixtureBin(root string) string { return filepath.Join(root, "bin", fixtureBinName) }

// baseBinName stays within the 15 characters Linux `ps comm=` keeps.
const baseBinName = "patrol-base"

// BaseBin is the binary of root with the fixtures that serves main's page of a lane's base.
func BaseBin(root string) string { return filepath.Join(root, "bin", baseBinName) }

// FixtureBuildArgs are go's arguments building the patrol of appDir with the preview's fixtures to bin.
func FixtureBuildArgs(appDir, bin string) []string {
	return []string{"build", "-C", appDir, "-tags=preview", "-o", bin, "./cmd/patrol"}
}

// cutBuild adds to a failed build's err why its done ctx cut it.
func cutBuild(ctx context.Context, err error) error {
	if err == nil || ctx.Err() == nil {
		return err
	}

	return fmt.Errorf("preview build: %w: %w", context.Cause(ctx), err)
}

func previewLock(work string) string { return filepath.Join(stewardRun(work), "preview.lock") }

func besideLock(work string) string { return filepath.Join(stewardRun(work), "preview-beside.lock") }

// besideDumpLock is the slot of main's page on a dump.
func besideDumpLock(work string) string {
	return filepath.Join(stewardRun(work), "preview-beside-dump.lock")
}

// devLock is the one dev address's slot, held by the lane whose vite serves it.
func devLock(work string) string { return filepath.Join(stewardRun(work), "preview-dev.lock") }

// laneLock is a lane's own slot; the prefix keeps a lane named beside off preview-beside.lock.
func laneLock(work, lane string) string {
	return filepath.Join(stewardRun(work), laneLockPrefix+lane+".lock")
}

const laneLockPrefix = "preview-lane-"

// RunningLanePage is the address of the lane's running preview: the dev page when the lane holds the dev slot, else its
// own port; empty when none runs. A dump preview and the live page do not count.
func (s *Host) RunningLanePage(lane string) string {
	work := s.paths.Work

	if holder, _ := readHolder(devLock(work)); holder == lane && s.devAddr != "" && previewHeld(devLock(work)) {
		return devURL(s.devAddr)
	}

	if !previewHeld(laneLock(work, lane)) {
		return ""
	}

	addr, err := lanePage(s, lane)
	if err != nil {
		return ""
	}

	return "http://" + addr + "/patrol"
}

func laneLog(work, lane string) string {
	return filepath.Join(stewardRun(work), "preview-"+lane+".log")
}

// dumpLock is the slot of a lane's dump preview; its name stays outside the lane lock and log globs.
func dumpLock(work, lane string) string {
	return filepath.Join(stewardRun(work), dumpLockPrefix+lane+".lock")
}

const dumpLockPrefix = "dump-lane-"

func dumpLog(work, lane string) string {
	return filepath.Join(stewardRun(work), "dump-"+lane+".log")
}

// baseLock is the slot of main's page of a lane's base; its names stay outside the other lock and log globs.
func baseLock(work, lane string) string {
	return filepath.Join(stewardRun(work), baseLockPrefix+lane+".lock")
}

const baseLockPrefix = "base-lane-"

func baseLog(work, lane string) string { return filepath.Join(stewardRun(work), "base-"+lane+".log") }

// baseCommit names the commit the lane's base page serves.
func baseCommit(work, lane string) string {
	return filepath.Join(stewardRun(work), "base-"+lane+".commit")
}

// laneFiles are the logs and locks of the lane's preview, dump preview, base page and live page.
func laneFiles(work, lane string) []string {
	return []string{laneLog(work, lane), laneLock(work, lane), dumpLog(work, lane), dumpLock(work, lane),
		baseLog(work, lane), baseLock(work, lane), baseCommit(work, lane), liveLog(work, lane), liveLock(work, lane)}
}

// laneHeld says whether a running preview, dump preview, base page or live page holds a slot of the lane.
func laneHeld(work, lane string) bool {
	return slices.ContainsFunc([]string{laneLock(work, lane), dumpLock(work, lane), baseLock(work, lane), liveLock(work, lane)},
		previewHeld)
}

// RemoveLaneFiles stops the lane's preview and live page, if any, and removes their logs and locks; a held lock stays.
func RemoveLaneFiles(ctx context.Context, work, lane string) error {
	_ = stopLive(ctx, work, lane, nil)
	_ = endPreview(ctx, work, lane)

	return removeLaneFiles(work, lane)
}

func removeLaneFiles(work, lane string) error {
	if laneHeld(work, lane) {
		return nil
	}

	var errs []error

	for _, f := range laneFiles(work, lane) {
		if err := os.Remove(f); err != nil && !errors.Is(err, os.ErrNotExist) {
			errs = append(errs, fmt.Errorf("remove %s: %w", filepath.Base(f), err))
		}
	}

	for _, dir := range []string{SweepDir(work, lane), laneTmp(work, lane)} {
		if err := os.RemoveAll(dir); err != nil {
			errs = append(errs, fmt.Errorf("remove %s: %w", dir, err))
		}
	}

	return errors.Join(errs...)
}

// SweepDir holds the lane's preview-diff.txt and shot pairs of the sweep before its design step.
func SweepDir(work, lane string) string { return filepath.Join(work, "issues", "sweeps", lane) }

// SweepRun is one command of a sweep: its output, stderr included, its failure and how long it took.
type SweepRun struct {
	Out  []byte
	Err  error
	Took time.Duration
}

// Sweep runs `diff` and `shift` of previewCmd side by side in root, diff also shooting the page lines of the JSON pairs
// into SweepDir; each output comes back on a failed exit too, as both exit 1 on a change.
func Sweep(ctx context.Context, root, work, lane string, previewCmd []string, before, after, pairs string) (diff, shift SweepRun) {
	var wg sync.WaitGroup

	wg.Go(func() {
		diff = runSweep(ctx, root, previewCmd, "diff", "--layout", "--pairs", pairs, "--out", SweepDir(work, lane), before, after)
	})

	shift = runSweep(ctx, root, previewCmd, "shift", after)

	wg.Wait()

	return diff, shift
}

// sweepStopGrace is how long a stopped sweep command has to close its browser pages.
const sweepStopGrace = 15 * time.Second

func runSweep(ctx context.Context, root string, previewCmd []string, args ...string) SweepRun {
	cmd := exec.CommandContext(ctx, previewCmd[0], slices.Concat(previewCmd[1:], args)...)
	cmd.Dir = root
	cmd.WaitDelay = sweepStopGrace + time.Second
	proc.OwnGroupWithin(cmd, sweepStopGrace)

	start := time.Now()
	out, err := cmd.CombinedOutput()
	run := SweepRun{Out: out, Took: time.Since(start)}

	if err != nil {
		run.Err = fmt.Errorf("%s: %w", args[0], err)
	}

	return run
}

// orphanLaneNames are the lanes with a preview, dump preview, base page or live page log or lock and no worktree dir.
func orphanLaneNames(work string) []string {
	dir := stewardRun(work)
	lanes := map[string]bool{}

	for _, prefix := range []string{laneLockPrefix, dumpLockPrefix, baseLockPrefix, liveLockPrefix} {
		locks, _ := filepath.Glob(filepath.Join(dir, prefix+"*.lock"))
		for _, f := range locks {
			lanes[strings.TrimSuffix(strings.TrimPrefix(filepath.Base(f), prefix), ".lock")] = true
		}
	}

	logs, _ := filepath.Glob(filepath.Join(dir, "preview-*.log"))
	for _, f := range logs {
		lane := strings.TrimSuffix(strings.TrimPrefix(filepath.Base(f), "preview-"), ".log")
		if lane != "beside" && lane != "beside-dump" {
			lanes[lane] = true
		}
	}

	for _, prefix := range []string{"dump-", "base-", liveLogPrefix} {
		logs, _ := filepath.Glob(filepath.Join(dir, prefix+"*.log"))
		for _, f := range logs {
			lanes[strings.TrimSuffix(strings.TrimPrefix(filepath.Base(f), prefix), ".log")] = true
		}
	}

	var orphans []string

	for lane := range lanes {
		if _, err := os.Stat(filepath.Join(work, "issues", "lanes", lane)); err != nil {
			orphans = append(orphans, lane)
		}
	}

	slices.Sort(orphans)

	return orphans
}

// OrphanLaneFiles lists the preview logs and locks of the lanes without a worktree dir, removing nothing.
func OrphanLaneFiles(work string) []string {
	var files []string

	for _, lane := range orphanLaneNames(work) {
		for _, f := range laneFiles(work, lane) {
			if _, err := os.Stat(f); err == nil {
				files = append(files, f)
			}
		}
	}

	return files
}

// SweepLaneFiles removes the preview log and lock of every lane without a worktree dir and returns how many lanes it
// cleared; it stops no preview.
func SweepLaneFiles(_ context.Context, work string) (int, error) {
	var errs []error

	n := 0

	for _, lane := range orphanLaneNames(work) {
		if err := removeLaneFiles(work, lane); err != nil {
			errs = append(errs, err)

			continue
		}

		if !laneHeld(work, lane) {
			n++
		}
	}

	return n, errors.Join(errs...)
}

func stopCommand(path string) string {
	base := filepath.Base(path)

	switch {
	case base == filepath.Base(besideLock("")):
		return "preview stop --beside"
	case base == filepath.Base(besideDumpLock("")):
		return "preview stop --beside-dump"
	case strings.HasPrefix(base, laneLockPrefix):
		return "steward -l " + strings.TrimSuffix(strings.TrimPrefix(base, laneLockPrefix), ".lock") + " preview stop"
	case strings.HasPrefix(base, dumpLockPrefix):
		return "steward -l " + strings.TrimSuffix(strings.TrimPrefix(base, dumpLockPrefix), ".lock") + " preview stop"
	case strings.HasPrefix(base, baseLockPrefix):
		return "steward -l " + strings.TrimSuffix(strings.TrimPrefix(base, baseLockPrefix), ".lock") + " preview stop"
	case strings.HasPrefix(base, liveLockPrefix):
		return "steward -l " + strings.TrimSuffix(strings.TrimPrefix(base, liveLockPrefix), ".lock") + " preview stop --live"
	case base == filepath.Base(devLock("")):
		if lane, _ := readHolder(path); LaneName.MatchString(lane) {
			return "steward -l " + lane + " preview stop"
		}
	}

	return "preview stop"
}

// lanePorts is the preview ports file, "LANE OFFSET" lines; a lane keeps its offset from LanePreviewPort.
func lanePorts(work string) string { return filepath.Join(stewardRun(work), "preview-ports") }

var errNoLanePort = errors.New("all lane preview ports are taken")

// lanePort returns the lane's port offset, giving it the lowest free one first.
func lanePort(work, lane string) (int, error) {
	path := lanePorts(work)

	if err := os.MkdirAll(filepath.Dir(path), newDirMode); err != nil {
		return 0, fmt.Errorf("preview ports: %w", err)
	}

	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, newFileMode)
	if err != nil {
		return 0, fmt.Errorf("preview ports: %w", err)
	}
	defer proc.UnlockClose(f)

	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		return 0, fmt.Errorf("preview ports: %w", err)
	}

	live := func(l string) bool {
		_, err := os.Stat(filepath.Join(work, "issues", "lanes", l, ".git"))

		return err == nil
	}

	if err := rewritePorts(f, live); err != nil {
		return 0, err
	}

	used, found := portsTaken(readFile(path), lane)
	if found >= 0 {
		return found, nil
	}

	n := slices.Index(used, false)
	if n < 0 {
		return 0, fmt.Errorf("%w: every lane in %s has a worktree", errNoLanePort, path)
	}

	if _, err := f.Seek(0, io.SeekEnd); err != nil {
		return 0, fmt.Errorf("preview ports: %w", err)
	}

	if _, err := fmt.Fprintf(f, "%s %d\n", lane, n); err != nil {
		return 0, fmt.Errorf("preview ports: %w", err)
	}

	return n, nil
}

// ReleaseLanePort frees the lane's line in the preview ports file; a missing file or line is no error.
func ReleaseLanePort(work, lane string) error {
	f, err := os.OpenFile(lanePorts(work), os.O_RDWR, newFileMode)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}

	if err != nil {
		return fmt.Errorf("preview ports: %w", err)
	}

	defer proc.UnlockClose(f)

	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		return fmt.Errorf("preview ports: %w", err)
	}

	return rewritePorts(f, func(l string) bool { return l != lane })
}

// rewritePorts keeps the lines of the locked ports file f whose lane keep accepts, and drops the rest.
func rewritePorts(f *os.File, keep func(lane string) bool) error {
	b, err := io.ReadAll(io.NewSectionReader(f, 0, math.MaxInt64))
	if err != nil {
		return fmt.Errorf("preview ports: %w", err)
	}

	var out strings.Builder

	for line := range strings.SplitSeq(string(b), "\n") {
		fs := strings.Fields(line)
		if len(fs) == 2 && keep(fs[0]) {
			out.WriteString(strings.Join(fs, " "))
			out.WriteByte('\n')
		}
	}

	if out.Len() == len(b) {
		return nil
	}

	if err = f.Truncate(0); err != nil {
		return fmt.Errorf("preview ports: %w", err)
	}

	if _, err = f.WriteAt([]byte(out.String()), 0); err != nil {
		return fmt.Errorf("preview ports: %w", err)
	}

	return nil
}

// portsTaken marks the offsets in the ports file text and returns the lane's own, -1 when it has none.
func portsTaken(text, lane string) (used []bool, found int) {
	used, found = make([]bool, LanePreviewPorts), -1

	for line := range strings.SplitSeq(text, "\n") {
		fs := strings.Fields(line)
		if len(fs) != 2 { //nolint:mnd // LANE OFFSET
			continue
		}

		n, err := strconv.Atoi(fs[1])
		if err != nil || n < 0 || n >= LanePreviewPorts {
			continue
		}

		if fs[0] == lane {
			found = n
		}

		used[n] = true
	}

	return used, found
}

// lockPreview waits for the lane's slot; no release and no error means the preview was stopped meanwhile.
func (s *Host) lockPreview(ctx context.Context, lane string) (*os.File, func(), error) {
	path := laneLock(s.paths.Work, lane)

	if err := stopLane(ctx, s.paths.Work, lane, s.ps, os.Stderr); err != nil {
		return nil, nil, err
	}

	again := func() { _ = stopLane(ctx, s.paths.Work, lane, s.ps, os.Stderr) }

	f, release, err := acquireWith(ctx, path, lane, os.Stderr, time.Second, again)
	if release == nil && ctx.Err() != nil {
		err = nil
	}

	return f, release, err
}

// lockSlot waits for the lane's dump or base slot at path like lockPreview, stopping its earlier holder first.
func (s *Host) lockSlot(ctx context.Context, lane, path string) (*os.File, func(), error) {
	again := func() { _ = stopAt(ctx, path, stopOpts{lane: lane, ps: s.ps}, os.Stderr) }

	again()

	f, release, err := acquireWith(ctx, path, lane, os.Stderr, time.Second, again)
	if release == nil && ctx.Err() != nil {
		err = nil
	}

	return f, release, err
}

// Lane previews take the page port plus LanePreviewPort+n, n below LanePreviewPorts; the dump previews follow them,
// and the base pages follow the main dump page, one past the last dump preview.
const (
	LanePreviewPort  = 4
	LanePreviewPorts = 16
	DumpPreviewPort  = LanePreviewPort + LanePreviewPorts
	BasePreviewPort  = DumpPreviewPort + LanePreviewPorts + 1
)

var errNoPage = errors.New("preview: patrol serves no page to place a port beside")

const (
	previewLife      = 15 * time.Minute
	defaultReadyWait = 20 * time.Second // below the runner's one-minute item budget
	readyPoll        = 50 * time.Millisecond
)

// stopLane ends the lane's preview, its dump preview and its dev page, silently when it holds none.
func stopLane(ctx context.Context, work, lane string, ps func(context.Context, int, string) string, w io.Writer) error {
	for _, path := range []string{laneLock(work, lane), dumpLock(work, lane), devLock(work)} {
		if err := stopAt(ctx, path, stopOpts{lane: lane, ps: ps}, w); err != nil {
			return err
		}
	}

	return nil
}

// StopLane ends the lane's preview, its dump preview, its base page and its dev page, and says when it has no preview.
func (s *Host) StopLane(ctx context.Context, lane string, w io.Writer) error {
	if err := checkLane(lane); err != nil {
		return err
	}

	err := stopAt(ctx, laneLock(s.paths.Work, lane), stopOpts{none: "lane " + lane + " holds no preview", ps: s.ps}, w)
	if err != nil {
		return err
	}

	for _, path := range []string{dumpLock(s.paths.Work, lane), baseLock(s.paths.Work, lane)} {
		if err := stopAt(ctx, path, stopOpts{lane: lane, ps: s.ps}, w); err != nil {
			return err
		}
	}

	return stopAt(ctx, devLock(s.paths.Work), stopOpts{lane: lane, ps: s.ps}, w)
}

// startDetached starts cmd in its own session, logging to logPath.
func startDetached(cmd *exec.Cmd, logPath string) error {
	if err := os.MkdirAll(filepath.Dir(logPath), newDirMode); err != nil {
		return fmt.Errorf("preview log: %w", err)
	}

	logf, err := os.Create(logPath)
	if err != nil {
		return fmt.Errorf("preview log: %w", err)
	}

	cmd.Stdout, cmd.Stderr = logf, logf
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	name := confine.Name(cmd)
	proc.UtilityCmd(cmd)

	err = cmd.Start()
	_ = logf.Close()

	if err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}

	return nil
}

// detachPreview starts cmd in its own session, logging to logPath, and returns once addr serves the page.
func (s *Host) detachPreview(ctx context.Context, cmd *exec.Cmd, lock *os.File, lane, addr, logPath string) error {
	if err := startDetached(cmd, logPath); err != nil {
		return err
	}

	setHolder(lock, lane, cmd.Process.Pid)

	url := "http://" + addr + "/patrol"

	forget := func() { _ = lock.Truncate(0) }
	wait := cmp.Or(s.readyWait, defaultReadyWait)

	if err := awaitURL(ctx, cmd, logPath, url, wait, s.readyExpired(wait), forget); err != nil {
		// A bare Close leaves the slot held by any copy of the fd, as in a child forked meanwhile.
		_ = syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)

		return err
	}

	fmt.Println(url) //nolint:forbidigo // printed to patrol's terminal

	return nil
}

const killGrace = 2 * time.Second

func (s *Host) readyExpired(wait time.Duration) <-chan time.Time {
	if s.readyExpiry != nil {
		return s.readyExpiry(wait)
	}

	return time.After(wait)
}

// awaitURL waits until the started cmd logs url; a cmd that exits ends it, as does a cancelled ctx or expired, which
// ends the wait; the last two stop cmd and then call killed.
func awaitURL(ctx context.Context, cmd *exec.Cmd, logPath, url string, wait time.Duration, expired <-chan time.Time, killed func()) error {
	exited := make(chan error, 1)

	go func() { exited <- cmd.Wait() }()

	tick := time.NewTicker(readyPoll)
	defer tick.Stop()

	for !strings.Contains(readFile(logPath), url) {
		select {
		case err := <-exited:
			if err == nil {
				return fmt.Errorf("preview exited 0 before serving; see %s%s", logPath, exitTail(logPath))
			}

			return fmt.Errorf("preview exited: %w; see %s%s", err, logPath, exitTail(logPath))
		case <-ctx.Done():
			endDetached(cmd, exited)
			killed()

			return fmt.Errorf("preview: %w", context.Cause(ctx))
		case <-expired:
			endDetached(cmd, exited)
			killed()

			return fmt.Errorf("preview not serving after %s; see %s", wait, logPath)
		case <-tick.C:
		}
	}

	return nil
}

// endDetached has cmd stop with SIGTERM, which a dev page passes to its children, else kills its group after killGrace.
func endDetached(cmd *exec.Cmd, exited <-chan error) {
	_ = syscall.Kill(cmd.Process.Pid, syscall.SIGTERM)

	select {
	case err := <-exited:
		_ = err
	case <-time.After(killGrace):
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
}

// HoldPreview takes the preview slot for holder, waiting for a held one; release frees it.
func HoldPreview(ctx context.Context, work, holder string, w io.Writer) (release func(), err error) {
	return holdAt(ctx, previewLock(work), holder, w)
}

// HoldBeside takes the --beside slot like HoldPreview.
func HoldBeside(ctx context.Context, work, holder string, w io.Writer) (release func(), err error) {
	return holdAt(ctx, besideLock(work), holder, w)
}

// HoldBesideDump takes the slot of main's page on a dump like HoldPreview.
func HoldBesideDump(ctx context.Context, work, holder string, w io.Writer) (release func(), err error) {
	return holdAt(ctx, besideDumpLock(work), holder, w)
}

func holdAt(ctx context.Context, path, holder string, w io.Writer) (release func(), err error) {
	_, release, err = acquirePreview(ctx, path, holder, w)

	return release, err
}

// setHolder rewrites the holder line of the lock f to name pid.
func setHolder(f *os.File, holder string, pid int) {
	_ = f.Truncate(0)
	_, _ = fmt.Fprintf(io.NewOffsetWriter(f, 0), "%s %d %s\n", holder, pid, time.Now().Format("15:04"))
}

const (
	stopWait = 10 * time.Second
	stopPoll = 50 * time.Millisecond
)

var errNoStop = errors.New("preview did not stop")

// StopPreview ends the preview holding the slot: SIGTERM to the pid the lock names, then a wait for the lock.
func StopPreview(ctx context.Context, work string, w io.Writer) error {
	return stopAt(ctx, previewLock(work), stopOpts{none: "no preview on the preview port"}, w)
}

// StopBeside ends the preview holding the --beside slot.
func StopBeside(ctx context.Context, work string, w io.Writer) error {
	return stopBeside(ctx, work, nil, w)
}

func stopBeside(ctx context.Context, work string, ps func(context.Context, int, string) string, w io.Writer) error {
	return stopAt(ctx, besideLock(work), stopOpts{none: "no preview on the beside port", ps: ps}, w)
}

// StopBesideDump ends the preview holding the slot of main's page on a dump.
func StopBesideDump(ctx context.Context, work string, w io.Writer) error {
	return stopBesideDump(ctx, work, nil, w)
}

func stopBesideDump(ctx context.Context, work string, ps func(context.Context, int, string) string, w io.Writer) error {
	return stopAt(ctx, besideDumpLock(work), stopOpts{none: "no preview on the beside dump port", ps: ps}, w)
}

var errBesideExited = errors.New("beside preview exited")

var besideURL = regexp.MustCompile(`http://\S+/patrol`)

// StartBeside returns main's page URL, reusing the running preview unless main's commit moved or bin was rebuilt.
func (s *Host) StartBeside(ctx context.Context, bin string) (string, error) {
	dir := stewardRun(s.paths.Work)
	logPath := besideLog(s.paths.Work)
	commitPath := filepath.Join(dir, "preview-beside.commit")

	head, err := proc.Git(ctx, s.paths.Root, "rev-parse", "HEAD")
	if err != nil {
		return "", err
	}

	info, err := os.Stat(bin)
	if err != nil {
		return "", fmt.Errorf("preview binary: %w", err)
	}

	served := head + " " + strconv.FormatInt(info.ModTime().UnixNano(), 10)

	if previewHeld(besideLock(s.paths.Work)) {
		url := besideURL.FindString(readFile(logPath))
		if url != "" && strings.TrimSpace(readFile(commitPath)) == served {
			return url, nil
		}

		if serr := stopBeside(ctx, s.paths.Work, s.ps, io.Discard); serr != nil {
			return "", serr
		}
	}

	_ = os.Remove(commitPath)

	url, err := s.runBeside(ctx, bin, besideLock(s.paths.Work), logPath, nil, "preview", "--beside", "--keep")
	if err == nil {
		_ = os.WriteFile(commitPath, []byte(served+"\n"), newFileMode)
	}

	return url, err
}

// StartBesideDump returns the keyed URL of main's page on the dump; a held one is stopped first, never reused.
func (s *Host) StartBesideDump(ctx context.Context, bin, dump string) (string, error) {
	if previewHeld(besideDumpLock(s.paths.Work)) {
		if err := stopBesideDump(ctx, s.paths.Work, s.ps, io.Discard); err != nil {
			return "", err
		}
	}

	logPath := filepath.Join(stewardRun(s.paths.Work), "preview-beside-dump.log")

	var query string

	keyed := func(cmd *exec.Cmd) (err error) {
		query, err = keyDump(cmd, "")

		return err
	}

	url, err := s.runBeside(ctx, bin, besideDumpLock(s.paths.Work), logPath, keyed,
		"preview", "--beside", "--dump", dump, "--keep")
	if err != nil {
		return "", err
	}

	return url + query, nil
}

// runBeside starts bin detached on the slot at lock and returns the URL it logs; prepare, if any, sets up the command.
func (s *Host) runBeside(
	ctx context.Context, bin, lock, logPath string, prepare func(*exec.Cmd) error, args ...string,
) (string, error) {
	if err := os.MkdirAll(filepath.Dir(logPath), newDirMode); err != nil {
		return "", fmt.Errorf("preview log: %w", err)
	}

	logf, err := os.Create(logPath)
	if err != nil {
		return "", fmt.Errorf("preview log: %w", err)
	}

	cmd := exec.CommandContext(context.WithoutCancel(ctx), bin, args...)
	cmd.Stdout, cmd.Stderr = logf, logf
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	s.withEpoch(cmd)
	proc.UtilityCmd(cmd)

	if prepare != nil {
		if err = prepare(cmd); err != nil {
			_ = logf.Close()

			return "", err
		}
	}

	err = cmd.Start()
	_ = logf.Close()

	if err != nil {
		return "", fmt.Errorf("%s: %w", filepath.Base(bin), err)
	}

	exited := make(chan error, 1)

	go func() { exited <- cmd.Wait() }()

	wait := cmp.Or(s.readyWait, defaultReadyWait)

	deadline := time.NewTimer(wait)
	defer deadline.Stop()

	tick := time.NewTicker(readyPoll)
	defer tick.Stop()

	kill := func() {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)

		err := <-exited
		_ = err

		takeHolder(lock)
	}

	for {
		if url := besideURL.FindString(readFile(logPath)); url != "" {
			return url, nil
		}

		select {
		case err := <-exited:
			return "", fmt.Errorf("%w; see %s%s", errors.Join(errBesideExited, err), logPath, exitTail(logPath))
		case <-ctx.Done():
			kill()

			return "", fmt.Errorf("beside preview: %w", context.Cause(ctx))
		case <-deadline.C:
			kill()

			return "", fmt.Errorf("beside preview not serving after %s; see %s", wait, logPath)
		case <-tick.C:
		}
	}
}

// readHolder returns the lane and pid the lock file names; pid is 0 when it names none.
func readHolder(path string) (lane string, pid int) {
	f := strings.Fields(readFile(path))
	if len(f) != holderFields {
		return "", 0
	}

	pid, _ = strconv.Atoi(f[1])

	return f[0], pid
}

type stopOpts struct {
	none, lane string
	// ps reads one field of a process; nil: psField.
	ps func(ctx context.Context, pid int, field string) string
}

// stopAt stops the holder of path, printing o.none when there is none; with o.lane set, a holder of another lane is left.
func stopAt(ctx context.Context, path string, o stopOpts, w io.Writer) error {
	lane := o.lane

	if !previewHeld(path) {
		if o.none != "" {
			fmt.Fprintln(w, o.none)
		}

		return nil
	}

	who := holderText(path)

	holder, pid := readHolder(path)
	if lane != "" && holder != lane {
		return nil
	}

	if err := termPreview(ctx, o, who, pid); err != nil {
		return err
	}

	deadline := time.NewTimer(stopWait)
	defer deadline.Stop()

	tick := time.NewTicker(stopPoll)
	defer tick.Stop()

	for previewHeld(path) {
		select {
		case <-ctx.Done():
			return fmt.Errorf("stop preview: %w", context.Cause(ctx))
		case <-deadline.C:
			return fmt.Errorf("%w: %s: still held after %s", errNoStop, who, stopWait)
		case <-tick.C:
		}
	}

	takeHolder(path)
	fmt.Fprintln(w, "stopped "+who)

	return nil
}

func termPreview(ctx context.Context, o stopOpts, who string, pid int) error {
	if pid <= 0 {
		return fmt.Errorf("%w: %s: lock names no pid", errNoStop, who)
	}

	if !isPreview(ctx, o, pid) {
		return fmt.Errorf("%w: %s: pid %d is not a patrol preview", errNoStop, who, pid)
	}

	if err := syscall.Kill(pid, syscall.SIGTERM); err != nil {
		return fmt.Errorf("%w: %s: SIGTERM pid %d: %w", errNoStop, who, pid, err)
	}

	return nil
}

// isPreview says whether pid is this binary, patrol or its fixture binary run as a preview; the lock file is writable
// by agents.
func isPreview(ctx context.Context, o stopOpts, pid int) bool {
	self, err := os.Executable()
	if err != nil {
		return false
	}

	ps := o.ps
	if ps == nil {
		ps = psField
	}

	names := []string{filepath.Base(self), "patrol", fixtureBinName, baseBinName, landedBinName}

	return slices.Contains(names, filepath.Base(ps(ctx, pid, "comm="))) &&
		slices.Contains(strings.Fields(ps(ctx, pid, "args=")), "preview")
}

func psField(ctx context.Context, pid int, field string) string {
	out, err := exec.CommandContext(ctx, "ps", "-p", strconv.Itoa(pid), "-o", field).Output()
	if err != nil {
		return ""
	}

	return strings.TrimSpace(string(out))
}

// LivePreviews are the holders of the held preview locks under work, by pid; a live page's is `live LANE`.
func LivePreviews(work string) map[int]string {
	paths := []string{previewLock(work), besideLock(work), besideDumpLock(work), devLock(work),
		landedLock(work, LandedAfter), landedLock(work, LandedBefore)}

	for _, pattern := range []string{laneLock(work, "*"), dumpLock(work, "*"), baseLock(work, "*"), liveLock(work, "*")} {
		found, _ := filepath.Glob(pattern)
		paths = append(paths, found...)
	}

	out := map[int]string{}

	for _, path := range paths {
		if !previewHeld(path) {
			continue
		}

		if holder, pid := readHolder(path); pid > 0 {
			if strings.HasPrefix(filepath.Base(path), liveLockPrefix) {
				holder = "live " + holder
			}

			out[pid] = holder
		}
	}

	return out
}

// previewHeld says whether a process holds the lock; a missing or stale file is free.
func previewHeld(path string) bool {
	// The probe takes the lock itself; a fork meanwhile would inherit the fd and keep the lock until its exec.
	syscall.ForkLock.RLock()
	defer syscall.ForkLock.RUnlock()

	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer func() { _ = f.Close() }()

	err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)

	return errors.Is(err, syscall.EWOULDBLOCK)
}

func readFile(path string) string {
	b, _ := os.ReadFile(path)

	return string(b)
}

func holderText(path string) string {
	f := strings.Fields(readFile(path))
	if len(f) != holderFields {
		return "another preview"
	}

	if f[0] == mainHolder {
		return fmt.Sprintf("main (pid %s, since %s)", f[1], f[2])
	}

	return fmt.Sprintf("lane %s (pid %s, since %s)", f[0], f[1], f[2])
}
