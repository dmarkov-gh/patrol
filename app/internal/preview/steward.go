// Package preview builds the UI, keeps lane worktrees and ports, runs preview servers and reads the debriefs
// purged tasks leave.
package preview

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"patrol/internal/bus"
	"patrol/internal/confine"
	"patrol/internal/leader"
	"patrol/internal/logs"
	"patrol/internal/nodemodules"
	"patrol/internal/paths"
	"patrol/internal/proc"
	"patrol/internal/session"
)

const (
	flagQuiet   = "-q"
	flagMessage = "-m"
	gitCommit   = "commit"
	flagClean   = "-fdq"
	gitClean    = "clean"
	distDir     = "app/internal/web/dist"
)

const (
	mainBranch  = "main"
	argsEnd     = "--"
	gitAdd      = "add"
	gitReset    = "reset"
	gitCheckout = "checkout"
	headRef     = "HEAD"
)

// Name is the steward's session row and its workspace title.
const Name = "steward"

type (
	Host struct {
		build    func(ctx context.Context, ui string) error
		paths    *paths.Paths
		db       *sql.DB
		sessions *session.Sessions
		now      func() time.Time
		// pageAddr is patrol's page, devAddr the lane vite's; at moves a port, as web.Offset.
		pageAddr, devAddr string
		at                func(addr string, n int) string
		readyWait         time.Duration // zero: defaultReadyWait
		// readyExpiry makes the channel that ends a ready wait; nil: time.After; tests set it.
		readyExpiry func(wait time.Duration) <-chan time.Time
		life        time.Duration // zero: previewLife
		// exe replaces the running binary and compile the lane's Go build; tests set them.
		exe     string
		compile func(ctx context.Context, wt, bin string) error
		// DiskStop is the free share in percent below which a preview build is refused; 0: no gate.
		DiskStop int
		// npmCIFailed holds each ui dir's last npm ci failure, guarded by npmCIMu.
		npmCIMu     sync.Mutex
		npmCIFailed map[string]npmCIFailure
		// ps reads one field of a process; nil: psField.
		ps func(ctx context.Context, pid int, field string) string
		// group reads a live page's processes; nil: proc.GroupCommands.
		group    groupReader
		livePoll time.Duration // zero: defaultLivePoll
		// wrap replaces the sandbox of the lanes' commands; tests set it.
		wrap func(cmd *exec.Cmd, run *confine.Run) error
		// log takes the stop and exit lines; nil writes os.Stderr.
		log *logs.Logger
	}

	// Status is what the sidebar shows and what patrol hands the steward.
	Status struct {
		Open    int `json:"open"` // new and open
		New     int `json:"new"`
		Working int `json:"working"`
		Asking  int `json:"asking"`
		// AskingIDs are the issues counted in Asking, by id.
		AskingIDs []int64 `json:"asking_ids,omitempty"`
		Debriefs  int     `json:"debriefs"`
		Steps     int     `json:"steps,omitempty"`   // issue steps running now
		Held      []int64 `json:"held,omitempty"`    // issues the runner handed to the steward, set by patrol
		Paused    bool    `json:"paused,omitempty"`  // the intake is off: no new issue is taken, no step of one in work starts
		Running   bool    `json:"running,omitempty"` // a steward run is open
		Queued    int     `json:"queued,omitempty"`  // messages no steward run took yet
		Last      string  `json:"last,omitempty"`    // the last ended run's report, else its result
	}
)

var ErrNoModules = errors.New("ui has no node_modules")

func New(p *paths.Paths, db *sql.DB, s *session.Sessions) *Host {
	h := &Host{paths: p, db: db, sessions: s, now: time.Now}
	h.build = h.buildUI

	return h
}

// LaneName is what a lane may be called.
var LaneName = regexp.MustCompile(`^[a-z][a-z0-9-]{0,15}$`)

const (
	newDirMode  = 0o755
	newFileMode = 0o644
)

func checkLane(lane string) error {
	if !LaneName.MatchString(lane) {
		return fmt.Errorf("lane %q: lowercase letters, digits and dashes, at most 16", lane)
	}

	return nil
}

// Worktree is where the steward edits patrol in a lane; _work's own git ignores it.
func (s *Host) Worktree(lane string) string {
	return filepath.Join(s.paths.Work, "issues", "lanes", lane)
}

// ErrLane is a lane directory that is not its worktree.
var ErrLane = errors.New("lane")

// Status counts the issues by state and unread debriefs.
func (s *Host) Status(ctx context.Context) (Status, error) {
	var st Status

	err := s.db.QueryRowContext(ctx, `SELECT coalesce(sum(state IN ('new', 'groomed', 'waiting')), 0), coalesce(sum(state = 'new'), 0),
		coalesce(sum(state = 'working'), 0), coalesce(sum(state = 'asking'), 0) FROM item WHERE kind = 'issue'`).
		Scan(&st.Open, &st.New, &st.Working, &st.Asking)
	if err == nil {
		st.AskingIDs, err = askingIDs(ctx, s.db)
	}

	if err == nil {
		err = s.db.QueryRowContext(ctx, `SELECT count(*) FROM debrief WHERE done_at = 0`).Scan(&st.Debriefs)
	}

	if err == nil {
		err = s.db.QueryRowContext(ctx, `SELECT count(*) FROM item_step WHERE ended = 0`).Scan(&st.Steps)
	}

	if err == nil {
		err = s.db.QueryRowContext(ctx, `SELECT coalesce(sum(ended = 0), 0) > 0, `+bus.QueuedTo()+`,
			coalesce((SELECT coalesce(nullif(json_extract(output, '$.report'), ''), result) FROM area_run
			WHERE area = ? AND ended > 0 ORDER BY id DESC LIMIT 1), '') FROM area_run WHERE area = ?`,
			Name, Name, Name).Scan(&st.Running, &st.Queued, &st.Last)
	}

	if err != nil {
		return st, fmt.Errorf("steward status: %w", err)
	}

	st.Paused = !(&leader.Intake{DB: s.db, Now: s.now}).On(ctx, leader.Steward)

	return st, nil
}

// askingIDs are the issues waiting for the user, by id.
func askingIDs(ctx context.Context, db *sql.DB) ([]int64, error) {
	rows, err := db.QueryContext(ctx, `SELECT id FROM item WHERE kind = 'issue' AND state = 'asking' ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("asking issues: %w", err)
	}
	defer rows.Close()

	var ids []int64

	for rows.Next() {
		var id int64
		if err = rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("asking issues: %w", err)
		}

		ids = append(ids, id)
	}

	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("asking issues: %w", err)
	}

	return ids, nil
}

// RefreshUI builds the checkout's page when it is stale; dist is not in git.
func (s *Host) RefreshUI(ctx context.Context, root string) error {
	return refreshUI(ctx, root, s.build)
}

// refreshUI rebuilds the ui when its sources are newer than the built bundle.
func refreshUI(ctx context.Context, wt string, build func(context.Context, string) error) error {
	if !uiStale(wt) {
		return nil
	}

	if err := build(ctx, filepath.Join(wt, "ui")); err != nil {
		return fmt.Errorf("ui build: %w", err)
	}

	return nil
}

// uiStale reports whether the dist index is missing or older than any ui source or package file.
func uiStale(wt string) bool {
	if _, err := os.Stat(filepath.Join(wt, "ui", "package.json")); err != nil {
		return false
	}

	info, err := os.Stat(filepath.Join(wt, distDir, "index.html"))
	if err != nil {
		return true
	}

	built := info.ModTime()
	ui := filepath.Join(wt, "ui")
	stale := false

	for _, f := range []string{"index.html", "package.json", "package-lock.json", localPagesFile} {
		if fi, serr := os.Stat(filepath.Join(ui, f)); serr == nil && fi.ModTime().After(built) {
			stale = true
		}
	}

	trees, _ := filepath.Glob(filepath.Join(wt, "local", "features", "*", "ui"))

	return stale || slices.ContainsFunc(append([]string{filepath.Join(ui, "src")}, trees...), func(tree string) bool {
		return newerUnder(tree, built)
	})
}

// newerUnder reports whether a file under tree is newer than built.
func newerUnder(tree string, built time.Time) bool {
	newer := false

	_ = filepath.WalkDir(tree, func(_ string, d os.DirEntry, werr error) error {
		if werr != nil || d.IsDir() {
			return nil //nolint:nilerr // best effort
		}

		if fi, ierr := d.Info(); ierr == nil && fi.ModTime().After(built) {
			newer = true

			return filepath.SkipAll
		}

		return nil
	})

	return newer
}

const (
	// localPagesFile, written by localgen beside ui/package.json, names the local pages the bundle imports.
	localPagesFile = "local-pages.json"
	localPagesOff  = "local-pages-off.json"
	localPagesSkip = "PATROL_LOCAL_PAGES_SKIP"
	whyBytes       = 1500
)

// bundleFn runs the page bundle without the local pages in skip and returns its combined output.
type bundleFn func(ctx context.Context, ui string, skip []string) (output string, err error)

// listedPages are the names in ui/local-pages.json; a missing or broken file lists none.
func listedPages(ui string) []string {
	data, err := os.ReadFile(filepath.Join(ui, localPagesFile))
	if err != nil {
		return nil
	}

	var names []string
	if json.Unmarshal(data, &names) != nil {
		return nil
	}

	return names
}

// tail is the end of a build's output, cut to whyBytes behind "…".
func tail(out string) string {
	text := strings.TrimSpace(out)
	if len(text) > whyBytes {
		text = "…" + strings.ToValidUTF8(text[len(text)-whyBytes:], "")
	}

	return text
}

const npmCIPause = time.Minute

type npmCIFailure struct {
	at  time.Time
	err error
}

// ModulesStale reports whether node_modules lacks vite or predates the lock, which a new dependency moves.
func ModulesStale(ui string) bool {
	if _, err := os.Stat(filepath.Join(ui, "node_modules", ".bin", "vite")); err != nil {
		return true
	}

	lock, lerr := os.Stat(filepath.Join(ui, "package-lock.json"))
	installed, ierr := os.Stat(filepath.Join(ui, "node_modules", ".package-lock.json"))

	return lerr == nil && (ierr != nil || lock.ModTime().After(installed.ModTime()))
}

// SetLog sends the preview's stop and exit lines to l.
func (s *Host) SetLog(l *logs.Logger) { s.log = l }

// SetPreviewTimes sets how long a hand-started preview serves and how long a started one may take to serve; zero keeps the default.
func (s *Host) SetPreviewTimes(life, readyWait time.Duration) {
	s.life, s.readyWait = life, readyWait
}

// SetPages sets patrol's page address, the lane vite's and the port mover, fixed so an opened tab survives restarts.
func (s *Host) SetPages(page, dev string, at func(addr string, n int) string) {
	s.pageAddr, s.devAddr, s.at = page, dev, at
}

// LanePage is the address of the lane's own preview port.
func (s *Host) LanePage(lane string) (string, error) { return lanePage(s, lane) }

// lanePage is the address of the lane's own preview port.
func lanePage(s *Host, lane string) (string, error) { return lanePageAt(s, lane, LanePreviewPort) }

// lanePageAt is the address base plus the lane's port offset beside the page.
func lanePageAt(s *Host, lane string, base int) (string, error) {
	if s.at == nil {
		return "", errNoPage
	}

	off, err := lanePort(s.paths.Work, lane)
	if err != nil {
		return "", err
	}

	return s.at(s.pageAddr, base+off), nil
}

func devURL(addr string) string { return "http://" + addr + "/patrol/" }

// Preview runs the lane's fixture page from its last ui build; dev adds vite with HMR on the dev address.
func (s *Host) Preview(ctx context.Context, lane string, dev bool) error {
	if !dev {
		sctx, cancel := stopOnSignal(ctx, s.log)
		defer cancel()

		if _, err := s.StartPreview(sctx, lane); !errors.Is(err, errPreviewStopped) {
			return err
		}

		return nil
	}

	return s.previewDev(ctx, lane)
}

// stopOnSignal has SIGTERM cancel the returned context and ignores SIGHUP; why it stopped is a line to w.
func stopOnSignal(ctx context.Context, w io.Writer) (context.Context, context.CancelFunc) {
	signal.Ignore(syscall.SIGHUP)

	sigs := make(chan os.Signal, 1)
	signal.Notify(sigs, syscall.SIGTERM)

	parent := ctx
	ctx, cancel := context.WithCancel(ctx)

	go reportStop(ctx, parent, sigs, cancel, w)

	return ctx, func() { signal.Stop(sigs); cancel() }
}

// StartPreview serves the lane's page detached for the preview life and returns its URL; it leaves signals alone.
func (s *Host) StartPreview(ctx context.Context, lane string) (string, error) {
	return s.startPreview(ctx, lane, s.life)
}

// StartStepPreview is StartPreview serving until stopped, for a step of patrol run.
func (s *Host) StartStepPreview(ctx context.Context, lane string) (string, error) {
	return s.startPreview(ctx, lane, forever)
}

// StartDumpPreview serves the lane's page on the dump file until stopped, beside the fixture page on its own port and
// slot, and returns its URL; it leaves signals alone, so patrol run may call it. A dump the lane's build cannot read
// gives ErrDumpUnfit and no ended preview.
func (s *Host) StartDumpPreview(ctx context.Context, lane, dump string) (string, error) {
	wt, bin, err := s.buildPreview(ctx, lane)
	if err != nil {
		return "", err
	}

	addr, err := lanePageAt(s, lane, DumpPreviewPort)
	if err != nil {
		return "", err
	}

	lock, release, err := s.lockSlot(ctx, lane, dumpLock(s.paths.Work, lane))
	if release == nil {
		if err == nil {
			err = errPreviewStopped
		}

		return "", err
	}
	defer release()

	cmds := previewCmds(ctx, bin, wt, lock, false, forever, addr, s.devAddr, dump)
	logPath := dumpLog(s.paths.Work, lane)

	if err = s.confineServe(cmds[0], wt, addr); err != nil {
		return "", refused(logPath, err)
	}

	s.withEpoch(cmds[0])

	keyed, err := keyDump(cmds[0], "http://"+addr+"/patrol")
	if err != nil {
		return "", err
	}

	err = s.detachPreview(ctx, cmds[0], lock, lane, addr, logPath)
	if err != nil {
		if why := endReason(logPath); strings.Contains(why, DumpUnfit) {
			takeHolder(dumpLock(s.paths.Work, lane))

			return "", fmt.Errorf("%w: %s; see %s", ErrDumpUnfit, why, logPath)
		}
	}

	return keyed, err
}

// PreviewKeyEnv is the environment variable that hands a dump page its one-time key.
const (
	PreviewKeyEnv   = "PATROL_PREVIEW_KEY"
	previewKeyBytes = 16
)

// keyDump gives cmd a new one-time key through its environment, never its argv, and returns url with the key.
func keyDump(cmd *exec.Cmd, url string) (string, error) {
	raw := make([]byte, previewKeyBytes)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("preview key: %w", err)
	}

	key := hex.EncodeToString(raw)
	cmd.Env = append(cmd.Environ(), PreviewKeyEnv+"="+key)

	return url + "?k=" + key, nil
}

// StartDevPreview returns the lane's live page while up, else serves its fixture page with vite detached on the dev
// address; a held one gives errDevHeld. It leaves signals alone, so patrol run may call it.
func (s *Host) StartDevPreview(ctx context.Context, lane string) (string, error) {
	if url := s.LivePage(lane); url != "" {
		return url, nil
	}

	if err := s.StopLivePage(ctx, lane); err != nil {
		return "", err
	}

	devPath := devLock(s.paths.Work)
	if previewHeld(devPath) {
		return "", devHeld(devPath)
	}

	if _, _, err := s.buildPreview(ctx, lane); err != nil {
		return "", err
	}

	cmd, err := s.selfCmd(ctx, "steward", "-l", lane, "preview", "--dev")
	if err != nil {
		return "", err
	}

	logPath := laneLog(s.paths.Work, lane)
	if err := startDetached(cmd, logPath); err != nil {
		return "", err
	}

	url := devURL(s.devAddr)

	forget := func() { takeHolder(laneLock(s.paths.Work, lane)) }
	wait := cmp.Or(s.readyWait, defaultReadyWait)

	if err := awaitURL(ctx, cmd, logPath, url, wait, s.readyExpired(wait), forget); err != nil {
		return "", err
	}

	return url, nil
}

// PreviewClockEnv is the environment variable holding the unix time a preview's fixtures count from.
const PreviewClockEnv = "PATROL_PREVIEW_CLOCK"

func withClock(cmd *exec.Cmd, clock string) {
	cmd.Env = append(cmd.Environ(), PreviewClockEnv+"="+clock)
}

// BasePreview is the address of the lane's running base page when it serves rev; empty otherwise.
func (s *Host) BasePreview(lane, rev string) string {
	if got, _ := s.baseState(lane); got != rev {
		return ""
	}

	addr, err := lanePageAt(s, lane, BasePreviewPort)
	if err != nil {
		return ""
	}

	return "http://" + addr + "/patrol"
}

// StartBasePreview serves bin, built from rev, on the lane's base port until stopped, replacing the lane's earlier one,
// and returns its URL; it leaves signals alone.
func (s *Host) StartBasePreview(ctx context.Context, lane, rev, bin string) (string, error) {
	work := s.paths.Work

	addr, err := lanePageAt(s, lane, BasePreviewPort)
	if err != nil {
		return "", err
	}

	lock, release, err := s.lockSlot(ctx, lane, baseLock(work, lane))
	if release == nil {
		if err == nil {
			err = errPreviewStopped
		}

		return "", err
	}
	defer release()

	_ = os.Remove(baseCommit(work, lane))

	cmds := previewCmds(ctx, bin, s.Worktree(lane), lock, false, forever, addr, s.devAddr, "")
	s.withEpoch(cmds[0])

	clock := strconv.FormatInt(s.now().Unix(), 10)
	withClock(cmds[0], clock)

	if err := s.detachPreview(ctx, cmds[0], lock, lane, addr, baseLog(work, lane)); err != nil {
		return "", err
	}

	if err := os.WriteFile(baseCommit(work, lane), []byte(rev+" "+clock+"\n"), newFileMode); err != nil {
		return "", fmt.Errorf("base page commit: %w", err)
	}

	return "http://" + addr + "/patrol", nil
}

// InstallCmd is `npm ci` of ui, scripts off, with the host's npm cache, confined for a lane.
func (s *Host) InstallCmd(ctx context.Context, ui string) (*exec.Cmd, error) {
	caches, err := proc.HostCacheVars(proc.BuildCaches)
	if err != nil {
		return nil, err
	}

	// Flags win over ui's .npmrc, which could name a program of its own as git.
	cmd := exec.CommandContext(ctx, proc.Binary(ctx, "npm"), "ci", "--ignore-scripts", noGit, noGitProgram, "--prefix", ui)

	cmd.Env = append(os.Environ(), caches...)

	if tree := s.treeOf(ui); tree != "" {
		if err := s.confineInstall(cmd, tree, caches); err != nil {
			return nil, err
		}
	}

	return cmd, nil
}

func (s *Host) startPreview(ctx context.Context, lane string, life time.Duration) (string, error) {
	wt, bin, err := s.buildPreview(ctx, lane)
	if err != nil {
		return "", err
	}

	addr, err := lanePage(s, lane)
	if err != nil {
		return "", err
	}

	lock, release, err := s.lockPreview(ctx, lane)
	if release == nil {
		if err == nil {
			err = errPreviewStopped
		}

		return "", err
	}
	defer release()

	cmds := previewCmds(ctx, bin, wt, lock, false, life, addr, s.devAddr, "")
	if err = s.confineServe(cmds[0], wt, addr); err != nil {
		return "", refused(laneLog(s.paths.Work, lane), err)
	}

	s.withEpoch(cmds[0])

	if _, clock := s.baseState(lane); clock != "" {
		withClock(cmds[0], clock)
	}

	return "http://" + addr + "/patrol", s.detachPreview(ctx, cmds[0], lock, lane, addr, laneLog(s.paths.Work, lane))
}

// baseState is the commit and clock of the lane's running base page, empty when none runs.
func (s *Host) baseState(lane string) (rev, clock string) {
	work := s.paths.Work
	if !previewHeld(baseLock(work, lane)) {
		return "", ""
	}

	rev, clock, _ = strings.Cut(strings.TrimSpace(readFile(baseCommit(work, lane))), " ")

	return rev, clock
}

// previewDev runs the lane's page and vite in the foreground, holding the lane's slot and the dev address.
func (s *Host) previewDev(ctx context.Context, lane string) error {
	wt, bin, err := s.buildPreview(ctx, lane)
	if err != nil {
		return err
	}

	addr, err := lanePage(s, lane)
	if err != nil {
		return err
	}

	ctx, cancel := stopOnSignal(ctx, s.log)
	defer cancel()

	lock, release, err := s.lockPreview(ctx, lane)
	if release == nil {
		return err
	}
	defer release()

	_, devRelease, err := tryHold(devLock(s.paths.Work), lane)
	if err != nil {
		return err
	}
	defer devRelease()

	if err := devReady(ctx, wt, s.devAddr); err != nil {
		return err
	}

	cmds := previewCmds(ctx, bin, wt, lock, true, s.life, addr, s.devAddr, "")
	if err := s.confineServe(cmds[0], wt, addr); err != nil {
		return err
	}

	for _, vite := range cmds[1:] {
		if err := s.confineVite(vite, wt, s.devAddr, addr); err != nil {
			return err
		}
	}

	errs := make(chan error, len(cmds))

	if err := startPreviews(ctx, s.log, cmds, cancel, errs, lock, lane); err != nil {
		return err
	}

	fmt.Println("dev page: " + devURL(s.devAddr)) //nolint:forbidigo // printed to patrol's terminal

	var first error

	for range cmds {
		if err := <-errs; first == nil {
			first = err
		}
	}

	return first
}

var errPreviewStopped = errors.New("preview stopped before it started")

// startPreviews runs cmds and names the first, the served binary, as the lock's holder.
func startPreviews(ctx context.Context, w io.Writer, cmds []*exec.Cmd, cancel context.CancelFunc, errs chan<- error, lock *os.File,
	lane string) error {
	for i, cmd := range cmds {
		if err := runPreview(ctx, w, cmd, cancel, errs); err != nil {
			return err
		}

		if i == 0 {
			setHolder(lock, lane, cmd.Process.Pid)
		}
	}

	return nil
}

// reportStop cancels the preview on SIGTERM and says why it stopped.
func reportStop(ctx, parent context.Context, sigs <-chan os.Signal, cancel context.CancelFunc, w io.Writer) {
	select {
	case sig := <-sigs:
		fmt.Fprintln(w, "preview: stopped by", sig)
		cancel()
	case <-ctx.Done():
		if parent.Err() != nil {
			fmt.Fprintln(w, "preview: stopped:", context.Cause(parent))
		}
	}
}

// selfCmd runs patrol itself at the root, past ctx's end.
func (s *Host) selfCmd(ctx context.Context, args ...string) (*exec.Cmd, error) {
	exe := s.exe
	if exe == "" {
		var err error
		if exe, err = os.Executable(); err != nil {
			return nil, fmt.Errorf("patrol's binary: %w", err)
		}
	}

	cmd := exec.CommandContext(context.WithoutCancel(ctx), exe, args...)
	cmd.Dir = s.paths.Root

	return cmd, nil
}

// devReady checks that vite is installed and its port is free.
func devReady(ctx context.Context, wt, devAddr string) error {
	if _, err := os.Stat(filepath.Join(wt, "ui", "node_modules", ".bin", "vite")); err != nil {
		return fmt.Errorf("dev page: run npm --prefix %s ci first", filepath.Join(wt, "ui"))
	}

	ln, err := (&net.ListenConfig{}).Listen(ctx, "tcp", devAddr)
	if err != nil {
		return fmt.Errorf("dev page: %s is taken: %w", devAddr, err)
	}

	_ = ln.Close()

	return nil
}

// forever is the life of a preview that serves until stopped.
const forever time.Duration = -1

// previewCmds hands lock to the served binary, so the slot lasts as long as it does; a dump serves instead of the fixtures.
func previewCmds(ctx context.Context, bin, wt string, lock *os.File, dev bool, life time.Duration,
	previewAddr, devAddr, dump string) []*exec.Cmd {
	// An empty config: an older build refuses the site's newer keys, and any -c inside a session.
	args := []string{"-c", os.DevNull, "preview"}
	if dev || life == forever {
		args = append(args, "--keep")
	} else {
		args = append(args, "--for", cmp.Or(life, previewLife).String())
	}

	if dump != "" {
		args = append(args, "--dump", dump)
	}

	args = append(args, previewAddr)

	var serve *exec.Cmd
	if dev {
		serve = exec.CommandContext(ctx, bin, args...)
	} else {
		serve = exec.CommandContext(context.WithoutCancel(ctx), bin, args...)
	}

	serve.Env = append(os.Environ(), session.Env+"=")
	serve.ExtraFiles = []*os.File{lock}
	cmds := []*exec.Cmd{serve}

	if host, port, err := net.SplitHostPort(devAddr); dev && err == nil {
		vite := exec.CommandContext(ctx, proc.Binary(ctx, "npm"), "--prefix", filepath.Join(wt, "ui"), "run", "dev", argsEnd,
			"--host", host, "--port", port, "--strictPort")

		caches, cerr := proc.HostCacheVars(proc.BuildCaches)
		if cerr != nil {
			// A set Err fails Start.
			vite.Err = cerr
		}

		vite.Env = append(append(os.Environ(), urlEnv+"=http://"+previewAddr), caches...)
		cmds = append(cmds, vite)
	}

	return cmds
}

// runPreview starts cmd in its own process group; its exit cancels the preview and sends its error, nil once cancelled.
func runPreview(ctx context.Context, w io.Writer, cmd *exec.Cmd, cancel context.CancelFunc, errs chan<- error) error {
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM) }
	cmd.WaitDelay = time.Second
	name := confine.Name(cmd)
	proc.UtilityCmd(cmd)

	if err := cmd.Start(); err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}

	go func() {
		err := cmd.Wait()

		if ctx.Err() == nil {
			exit := "status 0"
			if err != nil {
				exit = err.Error()
			}

			fmt.Fprintf(w, "preview: %s exited: %s\n", name, exit)
		}

		if err != nil && ctx.Err() == nil {
			err = fmt.Errorf("%s: %w", name, err)
		} else {
			err = nil
		}

		cancel()

		errs <- err
	}()

	return nil
}

// ensureWorktree refuses a lane whose worktree the runner has not made.
func (s *Host) ensureWorktree(_ context.Context, lane string) error {
	if err := checkLane(lane); err != nil {
		return err
	}

	if _, err := os.Stat(filepath.Join(s.Worktree(lane), ".git")); err != nil {
		return fmt.Errorf("%w: lane %s has no worktree", ErrLane, lane)
	}

	return nil
}

func (s *Host) buildUI(ctx context.Context, ui string) error {
	return s.buildUIWith(ctx, ui, s.npmBundle)
}

// buildUIWith bundles the page; a failure with local pages listed is retried once without the ones its output names,
// or all of them, and the dropped pages' why goes to dist/local-pages-off.json.
func (s *Host) buildUIWith(ctx context.Context, ui string, run bundleFn) error {
	// Staleness is judged under the lock: a half-made clone looks fresh.
	if err := nodemodules.Ensure(ctx, ui, ModulesStale, nil, s.npmCI); err != nil {
		return err
	}

	out, err := run(ctx, ui, nil)
	if err == nil {
		return nil
	}

	listed := listedPages(ui)
	if len(listed) == 0 {
		return fmt.Errorf("bundle: %w: %s", err, tail(out))
	}

	skip := slices.DeleteFunc(slices.Clone(listed), func(name string) bool {
		return !strings.Contains(out, "local/features/"+name+"/")
	})
	if len(skip) == 0 {
		skip = listed
	}

	if rout, rerr := run(ctx, ui, skip); rerr != nil {
		return fmt.Errorf("bundle: %w: %s", rerr, tail(rout))
	}

	why := tail(out)
	off := make(map[string]string, len(skip))

	for _, name := range skip {
		off[name] = why
	}

	data, err := json.Marshal(off)
	if err != nil {
		return fmt.Errorf("bundle: %w", err)
	}

	// The bundle that just ran wrote dist and may have left a link there.
	if tree := s.treeOf(ui); tree != "" {
		if err = insideLane(tree, filepath.Join(distDir, localPagesOff)); err != nil {
			return fmt.Errorf("bundle: %w", err)
		}
	}

	if err = os.WriteFile(filepath.Join(filepath.Dir(ui), distDir, localPagesOff), data, newFileMode); err != nil {
		return fmt.Errorf("bundle: %w", err)
	}

	return nil
}

// npmBundle runs `npm run bundle`, confined for a lane, its output going both to stderr and back to the caller.
func (s *Host) npmBundle(ctx context.Context, ui string, skip []string) (string, error) {
	var buf bytes.Buffer

	// One writer for both streams: exec then copies them in one goroutine.
	w := io.MultiWriter(&buf, os.Stderr)

	caches, err := proc.HostCacheVars(proc.BuildCaches)
	if err != nil {
		return "", fmt.Errorf("npm run bundle: %w", err)
	}

	err = proc.RunHeld(ctx, func(ctx context.Context) *exec.Cmd {
		cmd := exec.CommandContext(ctx, proc.Binary(ctx, "npm"), "--prefix", ui, "run", "bundle")

		cmd.Env = append(append(os.Environ(), noColor+"=1", localPagesSkip+"="+strings.Join(skip, ",")), caches...)
		cmd.Stdout, cmd.Stderr = w, w

		if tree := s.treeOf(ui); tree != "" {
			if werr := s.confineBundle(cmd, tree); werr != nil {
				// A set Err fails Start.
				cmd.Err = werr
			}
		}

		return cmd
	})
	if err != nil {
		return buf.String(), proc.Report(ctx, fmt.Errorf("npm run bundle: %w", err))
	}

	return buf.String(), nil
}

// npmCI installs ui's locked dependencies, scripts off, with the host build caches. After a failure it returns the
// same error without running npm until npmCIPause has passed.
func (s *Host) npmCI(ctx context.Context, ui string) error {
	s.npmCIMu.Lock()
	defer s.npmCIMu.Unlock()

	if last, ok := s.npmCIFailed[ui]; ok && s.now().Sub(last.at) < npmCIPause {
		return last.err
	}

	var buf bytes.Buffer

	w := io.MultiWriter(&buf, os.Stderr)

	cmd, err := s.InstallCmd(ctx, ui)
	if err == nil {
		cmd.Stdout, cmd.Stderr = w, w
		err = proc.RunWatched(ctx, "npm", cmd, func(int) {})
	}

	if err != nil {
		err = fmt.Errorf("%w: npm ci: %w: %s", ErrNoModules, err, tail(buf.String()))

		if s.npmCIFailed == nil {
			s.npmCIFailed = map[string]npmCIFailure{}
		}

		s.npmCIFailed[ui] = npmCIFailure{at: s.now(), err: err}

		return err
	}

	delete(s.npmCIFailed, ui)

	return nil
}
