package preview

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"patrol/internal/confine"
	"patrol/internal/diskuse"
	"patrol/internal/proc"
	"patrol/internal/supervise"
)

// A lane's live page is vite on the page port plus LivePagePort+n, n the lane's port offset, over its own fixture
// binary on LiveBinaryPort+n.
const (
	LivePagePort   = PageViewPort + 1
	LiveBinaryPort = LivePagePort + LanePreviewPorts
)

const (
	devOriginEnv   = "PATROL_DEV_ORIGIN"
	liveBinName    = "patrol-live"
	liveServes     = "live page: " // before the URL in the log of a live page once it serves
	liveLockPrefix = "live-lane-"
	liveLogPrefix  = "live-"
	liveLogHead    = 64 << 10
	liveReadyWait  = time.Minute

	defaultLivePoll = time.Second
)

var (
	errLiveHost  = errors.New("live page: not a loopback address")
	errLiveEnded = errors.New("live page ended")
)

type groupReader func(ctx context.Context, pgid int) ([]proc.GroupProc, error)

func liveLock(work, lane string) string {
	return filepath.Join(stewardRun(work), liveLockPrefix+lane+".lock")
}

func liveLog(work, lane string) string {
	return filepath.Join(stewardRun(work), liveLogPrefix+lane+".log")
}

// LivePageAddr is where the lane's live page and its fixture binary listen: literal loopback hosts, whatever host
// patrol's page has.
func (s *Host) LivePageAddr(lane string) (page, binary string, err error) {
	at := func(host string, base int) (string, error) {
		addr, aerr := lanePageAt(s, lane, base)
		if aerr != nil {
			return "", aerr
		}

		_, port, aerr := net.SplitHostPort(addr)
		if aerr != nil {
			return "", fmt.Errorf("live page address: %w", aerr)
		}

		return net.JoinHostPort(host, port), nil
	}

	if page, err = at("::1", LivePagePort); err != nil {
		return "", "", err
	}

	binary, err = at("127.0.0.1", LiveBinaryPort)

	return page, binary, err
}

// LiveURL is the fixed URL of the lane's live page, up or not.
func (s *Host) LiveURL(lane string) (string, error) {
	page, _, err := s.LivePageAddr(lane)
	if err != nil {
		return "", err
	}

	return devURL(page), nil
}

// LivePage is the URL of the lane's live page while it serves under its supervisor; empty otherwise.
func (s *Host) LivePage(lane string) string {
	path := liveLock(s.paths.Work, lane)
	if !previewHeld(path) {
		return ""
	}

	// The page's processes hold the lock past a killed supervisor.
	if _, pid := readHolder(path); pid <= 0 || errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) {
		return ""
	}

	page, _, err := s.LivePageAddr(lane)
	if err != nil || !strings.Contains(readHead(liveLog(s.paths.Work, lane)), liveServes+devURL(page)) {
		return ""
	}

	return devURL(page)
}

func readHead(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()

	b, _ := io.ReadAll(io.LimitReader(f, liveLogHead))

	return string(b)
}

// StartLivePage starts the lane's live page detached, ending one that does not serve, and returns its URL once it
// serves; a done ctx ends the start. It leaves signals alone, so patrol run may call it.
func (s *Host) StartLivePage(ctx context.Context, lane string) (string, error) {
	if err := s.ensureWorktree(ctx, lane); err != nil {
		return "", err
	}

	if url := s.LivePage(lane); url != "" {
		return url, nil
	}

	if err := s.StopLivePage(ctx, lane); err != nil {
		return "", err
	}

	if s.DiskStop > 0 {
		if err := diskuse.Refuse(s.paths.Work, s.DiskStop); err != nil {
			return "", err
		}
	}

	page, _, err := s.LivePageAddr(lane)
	if err != nil {
		return "", err
	}

	cmd, err := s.selfCmd(ctx, "steward", "-l", lane, "preview", "--live")
	if err != nil {
		return "", err
	}

	logPath := liveLog(s.paths.Work, lane)
	if err := startDetached(cmd, logPath); err != nil {
		return "", err
	}

	forget := func() { takeHolder(liveLock(s.paths.Work, lane)) }

	if err := awaitURL(ctx, cmd, logPath, liveServes+devURL(page), 0, nil, forget); err != nil {
		return "", err
	}

	return devURL(page), nil
}

// StopLivePage ends the lane's live page, one whose supervisor was killed too; none is no error.
func (s *Host) StopLivePage(ctx context.Context, lane string) error {
	return stopLive(ctx, s.paths.Work, lane, s.group)
}

func stopLive(ctx context.Context, work, lane string, group groupReader) error {
	if err := checkLane(lane); err != nil {
		return err
	}

	path := liveLock(work, lane)
	if !previewHeld(path) {
		takeHolder(path)

		return nil
	}

	if group == nil {
		group = proc.GroupCommands
	}

	_, pid := readHolder(path)
	if pid <= 0 {
		return fmt.Errorf("%w: live page of %s: lock names no pid", errNoStop, lane)
	}

	members, err := group(ctx, pid)
	if err != nil {
		return fmt.Errorf("%w: live page of %s: %w", errNoStop, lane, err)
	}

	// The lock file is writable by agents.
	mine := func(p proc.GroupProc) bool {
		return strings.Contains(p.Command, " steward -l "+lane+" preview --live") ||
			strings.Contains(p.Command, filepath.Join("issues", "lanes", lane)+string(filepath.Separator))
	}
	if !slices.ContainsFunc(members, mine) {
		return fmt.Errorf("%w: live page of %s: group %d is not it", errNoStop, lane, pid)
	}

	for _, sig := range []syscall.Signal{syscall.SIGTERM, syscall.SIGKILL} {
		_ = syscall.Kill(-pid, sig)

		freed, err := awaitFree(ctx, path)
		if err != nil {
			return err
		}

		if freed {
			takeHolder(path)

			return nil
		}
	}

	return fmt.Errorf("%w: live page of %s: still held after SIGKILL", errNoStop, lane)
}

// awaitFree waits up to twice killGrace for the lock at path.
func awaitFree(ctx context.Context, path string) (bool, error) {
	deadline := time.NewTimer(2 * killGrace) //nolint:mnd // the supervisor gives its children one killGrace
	defer deadline.Stop()

	tick := time.NewTicker(stopPoll)
	defer tick.Stop()

	for previewHeld(path) {
		select {
		case <-ctx.Done():
			return false, fmt.Errorf("stop live page: %w", context.Cause(ctx))
		case <-deadline.C:
			return false, nil
		case <-tick.C:
		}
	}

	return true, nil
}

// ServeLive runs the lane's live page in the foreground until SIGTERM, swapping its binary when the lane's Go changes.
func (s *Host) ServeLive(ctx context.Context, lane string) error {
	if err := s.ensureWorktree(ctx, lane); err != nil {
		return err
	}

	page, binary, err := s.LivePageAddr(lane)
	if err != nil {
		return err
	}

	ctx, cancel := stopOnSignal(ctx, s.log)
	defer cancel()

	return s.serveLive(ctx, lane, page, binary)
}

func (s *Host) serveLive(ctx context.Context, lane, page, binary string) error {
	for _, addr := range []string{page, binary} {
		if host, _, err := net.SplitHostPort(addr); err != nil || !net.ParseIP(host).IsLoopback() {
			return fmt.Errorf("%w: %s", errLiveHost, addr)
		}
	}

	lock, _, err := tryHold(liveLock(s.paths.Work, lane), lane)
	if err != nil {
		return err
	}
	// A child that outlives this process keeps the slot, so the lock is not released, only closed.
	defer lock.Close()

	wt := s.Worktree(lane)

	err = devReady(ctx, wt, page)
	if err != nil {
		return err
	}

	mark := sourceMark(wt)

	err = s.buildLive(ctx, wt)
	if err != nil {
		return err
	}

	serve, err := s.startBinary(ctx, wt, binary, page, lock)
	if err != nil {
		return err
	}
	defer func() { serve.stop() }()

	vite, err := s.startVite(ctx, wt, binary, page, lock)
	if err != nil {
		return err
	}
	defer vite.stop()

	fmt.Println(liveServes + devURL(page)) //nolint:forbidigo // the log line StartLivePage waits for

	tick := time.NewTicker(cmp.Or(s.livePoll, defaultLivePoll))
	defer tick.Stop()

	for seen := mark; ; {
		select {
		case <-ctx.Done():
			return nil
		case <-serve.done:
			return serve.ended()
		case <-vite.done:
			return vite.ended()
		case <-tick.C:
		}

		now := sourceMark(wt)
		if now == mark || now != seen {
			seen = now

			continue
		}

		mark = now

		if err := s.buildLive(ctx, wt); err != nil {
			fmt.Fprintln(os.Stderr, "live page: the build failed, the old binary serves:", err)

			continue
		}

		serve.stop()

		next, err := s.startBinary(ctx, wt, binary, page, lock)
		if err != nil {
			return err
		}

		serve = next
	}
}

// buildLive compiles the lane's fixture binary beside the one that serves; startBinary moves it in place.
func (s *Host) buildLive(ctx context.Context, wt string) error {
	bin := filepath.Join("bin", liveBinName)
	if err := insideLane(wt, bin, bin+".new", distDir); err != nil {
		return err
	}

	return cutBuild(ctx, s.compileTo(ctx, wt, filepath.Join(wt, bin+".new")))
}

func (s *Host) compileTo(ctx context.Context, wt, bin string) error {
	if s.compile != nil {
		return s.compile(ctx, wt, bin)
	}

	return proc.Go(ctx, FixtureBuildArgs(filepath.Join(wt, "app"), bin)...)
}

func (s *Host) startBinary(ctx context.Context, wt, binary, page string, lock *os.File) (*liveChild, error) {
	bin := filepath.Join(wt, "bin", liveBinName)
	if err := os.Rename(bin+".new", bin); err != nil {
		return nil, fmt.Errorf("live page: %w", err)
	}

	cmd := previewCmds(ctx, bin, wt, lock, false, forever, binary, page, "")[0]
	if err := s.confineServe(cmd, wt, binary); err != nil {
		return nil, err
	}

	s.withEpoch(cmd)

	return startLive(ctx, cmd, "http://"+binary+"/patrol")
}

func (s *Host) startVite(ctx context.Context, wt, binary, page string, lock *os.File) (*liveChild, error) {
	cmd := previewCmds(context.WithoutCancel(ctx), "", wt, lock, true, forever, binary, page, "")[1]
	cmd.ExtraFiles = []*os.File{lock}
	cmd.Env = append(cmd.Env, devOriginEnv+"=http://"+page)

	if err := s.confineVite(cmd, wt, page, binary); err != nil {
		return nil, err
	}

	return startLive(ctx, cmd, devURL(page))
}

// liveChild is a process of a live page in its supervisor's group, so StopLivePage reaches it without the supervisor.
type liveChild struct {
	name string
	pid  int
	done chan struct{}
	err  error // read after done
}

// startLive starts cmd and returns once url answers.
func startLive(ctx context.Context, cmd *exec.Cmd, url string) (*liveChild, error) {
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	c := &liveChild{name: confine.Name(cmd), done: make(chan struct{})}
	proc.UtilityCmd(cmd)

	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("%s: %w", c.name, err)
	}

	c.pid = cmd.Process.Pid

	var cli *supervise.Node // nil: the live page's supervisor is a CLI process no reload drains

	cli.Go("live-page-child", supervise.Loop, func() {
		c.err = cmd.Wait()
		close(c.done)
	})

	if err := c.awaitHTTP(ctx, url); err != nil {
		c.stop()

		return nil, err
	}

	return c, nil
}

func (c *liveChild) awaitHTTP(ctx context.Context, url string) error {
	ctx, cancel := context.WithTimeout(ctx, liveReadyWait)
	defer cancel()

	tick := time.NewTicker(readyPoll)
	defer tick.Stop()

	for {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, http.NoBody)
		if err != nil {
			return fmt.Errorf("live page: %w", err)
		}

		if res, err := http.DefaultTransport.RoundTrip(req); err == nil {
			_ = res.Body.Close()

			return nil
		}

		select {
		case <-c.done:
			return c.ended()
		case <-ctx.Done():
			return fmt.Errorf("live page: %s does not serve: %w", c.name, context.Cause(ctx))
		case <-tick.C:
		}
	}
}

func (c *liveChild) ended() error {
	if c.err == nil {
		return fmt.Errorf("%w: %s exited 0", errLiveEnded, c.name)
	}

	return fmt.Errorf("%w: %s: %w", errLiveEnded, c.name, c.err)
}

// stop ends the process with those under it: npm does not pass a signal on to vite.
func (c *liveChild) stop() {
	for _, sig := range []syscall.Signal{syscall.SIGTERM, syscall.SIGKILL} {
		select {
		case <-c.done:
			return
		default:
		}

		for _, pid := range append(proc.Descendants(c.pid), c.pid) {
			_ = syscall.Kill(pid, sig)
		}

		select {
		case <-c.done:
			return
		case <-time.After(killGrace):
		}
	}
}

// sourceMark changes with any file of the lane's app/ a build takes in.
func sourceMark(wt string) string {
	app, dist := filepath.Join(wt, "app"), filepath.Join(wt, distDir)

	var b strings.Builder

	_ = filepath.WalkDir(app, func(path string, d fs.DirEntry, werr error) error {
		if werr != nil {
			return nil //nolint:nilerr // a file removed meanwhile
		}

		if d.IsDir() {
			if path == dist || d.Name() == "testdata" {
				return filepath.SkipDir
			}

			return nil
		}

		if info, err := d.Info(); err == nil && !strings.HasSuffix(path, "_test.go") {
			fmt.Fprintf(&b, "%s %d %d\n", path, info.Size(), info.ModTime().UnixNano())
		}

		return nil
	})

	return b.String()
}
