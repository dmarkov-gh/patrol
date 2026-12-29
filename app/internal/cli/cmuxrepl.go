package cli

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"time"

	"patrol/internal/cmux"
	"patrol/internal/gate"
	"patrol/internal/issueflow"
	"patrol/internal/session"
	"patrol/internal/tracker"
	"patrol/internal/web"
)

const (
	replTimeoutMax = 600 * time.Second
	replTokenBytes = 8
)

// CmuxRepl is `cmux repl`.
type CmuxRepl struct {
	Guide CmuxReplGuide `cmd:"" help:"prints the text of cmux browser repl guide, the REPL's globals and its defaults: --timeout 120000 ms, --max-output 25000"`
	URL   CmuxReplURL   `cmd:"" name:"url" help:"for an issue's coder step: prints the URL of the issue's live page, else ADDR of the lane's preview page, to pass to make preview-lane, and that page's URL"`
	Eval  CmuxReplEval  `cmd:"" help:"for an issue's coder step: runs CODE or the lane file -f FILE in a new browser REPL session that reaches only the page url prints; the gate judges the code first"`
}

// CmuxReplGuide is `cmux repl guide`.
type CmuxReplGuide struct{}

// Run prints the guide.
func (c *CmuxReplGuide) Run(k *Ctx) error {
	out, err := cmux.ReplGuide(k.Context)
	if err != nil {
		return err
	}

	fmt.Print(out)

	return nil
}

// CmuxReplURL is `cmux repl url`.
type CmuxReplURL struct{}

// Run prints the lane's preview address and URL.
func (c *CmuxReplURL) Run(k *Ctx) error {
	lane, err := replLane(k)
	if err != nil {
		return err
	}

	fmt.Print(lane.where())

	return nil
}

// CmuxReplEval is `cmux repl eval`.
type CmuxReplEval struct {
	Code      string `arg:"" optional:"" help:"the code, one quoted argument; for more than a line use -f"`
	File      string `short:"f" help:"a file inside the lane worktree holding the code"`
	Timeout   int    `help:"the eval's time in ms, at most 600000" default:"120000"`
	MaxOutput int    `help:"the characters the eval prints" default:"25000"`
}

// replLaneInfo is the coder step's lane: its directory and the address of its live page, whose URL is live, or without
// one of its preview page.
type replLaneInfo struct{ dir, addr, live string }

func (l *replLaneInfo) where() string {
	if l.live != "" {
		return l.live + "\n"
	}

	return fmt.Sprintf("ADDR=%s\nhttp://%s/patrol\n", l.addr, l.addr)
}

// replLane resolves the lane of the issue coder step the call runs in; any other session is refused.
func replLane(k *Ctx) (replLaneInfo, error) {
	name := os.Getenv(session.Env)

	n, ok := tracker.ParseStepSession(name)
	if !ok || n.Role != tracker.RoleCoder {
		return replLaneInfo{}, exitError{fmt.Errorf("cmux repl url and eval are for an issue's coder step, not %q", name), exitUsage}
	}

	a, err := k.App()
	if err != nil {
		return replLaneInfo{}, err
	}

	dir := issueflow.LaneDir(a.Paths.Work, n.Item)
	if _, err = os.Stat(filepath.Join(dir, ".git")); err != nil {
		return replLaneInfo{}, exitError{fmt.Errorf("%s has no lane worktree", name), exitUsage}
	}

	a.Previews.SetPages(a.Web.Addr(), web.Offset(a.Web.Addr(), web.DevPort), web.Offset)

	lane := issueflow.Lane(n.Item)

	if live, uerr := url.Parse(a.Previews.LivePage(lane)); uerr == nil && live.Host != "" {
		return replLaneInfo{dir: dir, addr: live.Host, live: live.String()}, nil
	}

	addr, err := a.Previews.LanePage(lane)
	if err != nil {
		return replLaneInfo{}, err
	}

	return replLaneInfo{dir: dir, addr: addr}, nil
}

// Run judges the code, locks a new session to the lane's page and runs it there.
func (c *CmuxReplEval) Run(k *Ctx) error {
	lane, err := replLane(k)
	if err != nil {
		return err
	}

	a, err := k.App()
	if err != nil {
		return err
	}

	code, err := c.code(lane.dir)
	if err != nil {
		return exitError{err, exitUsage}
	}

	timeout := time.Duration(c.Timeout) * time.Millisecond
	if timeout <= 0 || timeout > replTimeoutMax || c.MaxOutput <= 0 {
		return exitError{fmt.Errorf("%w: --timeout is 1 to 600000 and --max-output above 0", errUsage), exitUsage}
	}

	hosts, ports, err := appRemoteGate(a)
	if err != nil {
		return err
	}

	e := &laneEval{Code: code, Addr: lane.addr, WebPorts: append(pagePorts(a.Web.Addr()), ports...), WebHosts: hosts,
		Timeout: timeout, MaxOutput: c.MaxOutput}

	out, err := e.run(k.Context)
	fmt.Print(out)

	return err
}

// code is the argument, or the file inside dir with its links followed.
func (c *CmuxReplEval) code(dir string) (string, error) {
	if (c.Code == "") == (c.File == "") {
		return "", fmt.Errorf("%w: give the code or -f FILE", errUsage)
	}

	if c.File == "" {
		return c.Code, nil
	}

	path := c.File
	if !filepath.IsAbs(path) {
		path = filepath.Join(dir, path)
	}

	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", fmt.Errorf("-f %s: %w", c.File, err)
	}

	if rel, rerr := filepath.Rel(resolvePath(dir), resolved); rerr != nil || !filepath.IsLocal(rel) {
		return "", fmt.Errorf("%w: -f %s is outside the lane worktree", errUsage, c.File)
	}

	b, err := os.ReadFile(resolved)
	if err != nil {
		return "", fmt.Errorf("-f %s: %w", c.File, err)
	}

	return string(b), nil
}

// inBrowserWorkspace has the browser REPL calls under ctx use the `patrol browser` workspace, else the caller's own.
func inBrowserWorkspace(ctx context.Context) context.Context {
	id, _ := cmux.BrowserWorkspace(ctx) // cmux reports the failure

	return cmux.InWorkspace(ctx, id)
}

// laneEval is one eval on a lane's preview page.
type laneEval struct {
	Code, Addr string
	WebPorts   []int
	WebHosts   []string
	Timeout    time.Duration
	MaxOutput  int
}

// run has the gate judge the code before any cmux call, then runs it in a new session, in a new empty working
// directory, locked to the preview's origin; a failed lock stops it before the code. The session is reset at the end.
func (e *laneEval) run(ctx context.Context) (string, error) {
	if gate.ReachesHost(e.Code, e.WebHosts) {
		return "", exitError{errors.New(gate.WebMsg), exitUsage}
	}

	if d := gate.JudgeLaneBrowser(e.Code, e.WebPorts, e.Addr); d.Verdict == gate.Deny {
		return "", exitError{fmt.Errorf("%s", d.Reason), exitUsage}
	}

	dir, err := os.MkdirTemp("", "patrol-repl-")
	if err != nil {
		return "", fmt.Errorf("repl dir: %w", err)
	}

	defer func() { _ = os.RemoveAll(dir) }()

	token := make([]byte, replTokenBytes)
	if _, err = rand.Read(token); err != nil {
		return "", fmt.Errorf("repl session name: %w", err)
	}

	name := "lane-" + hex.EncodeToString(token)

	defer func() { _ = cmux.ReplReset(context.WithoutCancel(ctx), name) }()

	ctx = inBrowserWorkspace(ctx)

	if err = cmux.LockOrigin(ctx, name, dir, "http://"+e.Addr); err != nil {
		return "", fmt.Errorf("lock the repl to the lane page: %w", err)
	}

	ctx, cancel := context.WithTimeout(ctx, e.Timeout+time.Minute)
	defer cancel()

	return cmux.ReplEval(ctx, &cmux.Repl{Session: name, Code: e.Code, Dir: dir, Timeout: e.Timeout, MaxOutput: e.MaxOutput})
}
