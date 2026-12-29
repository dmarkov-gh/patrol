package cmux

import (
	"bufio"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
	"unicode"

	"patrol/internal/proc"
)

type (
	Workspace struct {
		ID          string `json:"id"`
		Ref         string `json:"ref"`
		Title       string `json:"title"`
		Directory   string `json:"current_directory"`
		Description string `json:"description"`
	}

	// NewWorkspace: Command runs as the terminal's initial command.
	NewWorkspace struct {
		Name, Description, Cwd, Command string
		Focus                           bool
	}
)

// ChatsTitle is the title of the workspace a quit patrol leaves to the sessions in it; cmux/patrol.js holds a copy.
const ChatsTitle = "chats"

// Patrol says the workspace is patrol's or one it left to its sessions, which no session owns alone.
func (w *Workspace) Patrol() bool {
	return strings.HasPrefix(w.Description, `{"name":"patrol"`) || w.Title == ChatsTitle
}

var (
	ErrNoWorkspace = errors.New("no such workspace")
	ErrPath        = errors.New("path a shell cd cannot take")
	// ErrNotFound matches an error cmux reported as not_found, such as a closed workspace.
	ErrNotFound = errors.New("cmux: not found")
	// ErrUnavailable matches a call that found no cmux socket.
	ErrUnavailable = errors.New("cmux: unavailable")
	// ErrHungUp matches a CLI call whose process SIGHUP ended.
	ErrHungUp = errors.New("cmux: hung up")
)

const (
	cmuxName = "cmux"

	maxRetryAfter = 2 * time.Second
	createPolls   = 20
	createPollMs  = "100"

	eventsFixedArgs = 3
	eventLineMax    = 1 << 20

	keyAction        = "action"
	keyWorkspaceID   = "workspace_id"
	cmdRightSidebar  = "right-sidebar"
	rightSidebarSet  = "set"
	rightSidebarHide = "hide"
	dockMode         = "dock"
	fileBuffer       = 64 << 10
	keySurfaceID     = "surface_id"
	keyFocus         = "focus"
	keyURL           = "url"
	keyType          = "type"
	flagNoFocus      = "--no-focus"
	flagName         = "--name"
	flagSurface      = "--surface"
	flagFocus        = "--focus"
	surfaceBrowser   = "browser"
	sidebarPatrol    = "patrol"
	keyParams        = "params"
	keyMethod        = "method"
)

var overloadedLine = regexp.MustCompile(`\boverloaded\b.*retry_after_ms=(\d+)`)

// ErrOutsideTemp is a test's refusal to reach a cmux binary or socket outside os.TempDir().
var ErrOutsideTemp = proc.ErrOutsideTemp

// cliEnv is the child's environment; under test the inherited CMUX_* variables are dropped.
func cliEnv() []string {
	env := os.Environ()
	if testing.Testing() {
		env = slices.DeleteFunc(env, func(kv string) bool { return strings.HasPrefix(kv, "CMUX_") })
	}

	return append(env, "CMUX_QUIET=1")
}

// WithBinary makes the cmux CLI calls under ctx run the binary at path instead of `cmux` from PATH.
func WithBinary(ctx context.Context, path string) context.Context {
	return proc.WithBinary(ctx, cmuxName, path)
}

func binary(ctx context.Context) string { return proc.Binary(ctx, cmuxName) }

// guardCLI refuses, under test, a cmux binary that does not lie under os.TempDir().
func guardCLI(ctx context.Context) error {
	if !testing.Testing() {
		return nil
	}

	bin, err := exec.LookPath(binary(ctx))
	if err != nil {
		return nil //nolint:nilerr // exec reports the missing binary itself
	}

	resolved, err := filepath.EvalSymlinks(bin)
	if err != nil {
		resolved = bin
	}

	return proc.GuardTemp(resolved)
}

// guardSocket refuses, under test, a socket path that does not lie under os.TempDir().
func guardSocket(path string) error {
	if !testing.Testing() {
		return nil
	}

	abs, err := filepath.Abs(path)
	if err != nil || path == "" {
		return fmt.Errorf("%w: %q", ErrOutsideTemp, path)
	}

	dir, err := filepath.EvalSymlinks(filepath.Dir(abs))
	if err != nil {
		dir = filepath.Dir(abs)
	}

	return proc.GuardTemp(filepath.Join(dir, filepath.Base(abs)))
}

func withDeadline(ctx context.Context) (context.Context, context.CancelFunc) {
	if _, ok := ctx.Deadline(); ok {
		return ctx, func() {}
	}

	return context.WithTimeout(ctx, From(ctx).limits().CLITimeout)
}

// Limits are the waits and retries of cmux calls; Client.SetLimits replaces them.
type Limits struct {
	// CLITimeout bounds a CLI call whose context has no deadline; SocketTimeout one socket exchange; EventsTimeout a Get of events.
	CLITimeout, SocketTimeout, EventsTimeout time.Duration
	// Retries is how often an overloaded or withdrawn request is sent again.
	Retries int
}

// DefaultLimits are the limits of a process that sets none.
func DefaultLimits() Limits {
	const (
		cli     = 30 * time.Second
		socket  = 10 * time.Second
		events  = 5 * time.Second
		retries = 3
	)

	return Limits{CLITimeout: cli, SocketTimeout: socket, EventsTimeout: events, Retries: retries}
}

// Client holds the limits, the failure reporter and the event streams of the cmux calls under a ctx; its zero value
// is ready to use.
type Client struct {
	limitsSet atomic.Pointer[Limits]
	reporter  atomic.Pointer[func(method string, err error)]
	streams   streamRegistry
}

type clientKey struct{}

// With is ctx carrying c; a nil c leaves ctx as is.
func With(ctx context.Context, c *Client) context.Context {
	if c == nil {
		return ctx
	}

	return context.WithValue(ctx, clientKey{}, c)
}

// From is the Client With put in ctx, else a new one with the default limits, no reporter and streams of its own.
func From(ctx context.Context) *Client {
	if c, ok := ctx.Value(clientKey{}).(*Client); ok {
		return c
	}

	return new(Client)
}

// SetLimits has every later cmux call under c use l.
func (c *Client) SetLimits(l Limits) { c.limitsSet.Store(&l) }

// OnFailure has report called once per failed cmux call under c with its method; nil stops it.
func (c *Client) OnFailure(report func(method string, err error)) {
	if report == nil {
		c.reporter.Store(nil)

		return
	}

	c.reporter.Store(&report)
}

// reportFailure skips what is no fault of cmux: not found, a cancelled or expired context, the test guards.
func reportFailure(ctx context.Context, method string, err error) {
	report := From(ctx).reporter.Load()
	if err == nil || report == nil || ctx.Err() != nil {
		return
	}

	for _, quiet := range []error{ErrNotFound, context.Canceled, context.DeadlineExceeded, ErrOutsideTemp, ErrNoWorkspace} {
		if errors.Is(err, quiet) {
			return
		}
	}

	(*report)(method, err)
}

// run is the CLI call, reported under its rpc method, else its verb.
func run(ctx context.Context, args ...string) ([]byte, error) { return runIn(ctx, "", args...) }

// runIn is run with the cmux process's working directory dir.
func runIn(ctx context.Context, dir string, args ...string) ([]byte, error) {
	out, err := runCLIIn(ctx, dir, args...)

	method := args[0]
	if method == "rpc" && len(args) > 1 {
		method = args[1]
	}

	reportFailure(ctx, method, err)

	return out, err
}

// runCLIIn calls the cmux CLI in the working directory dir, the process's own when empty; a request cmux refused as
// overloaded is sent again after the pause it names.
func runCLIIn(ctx context.Context, dir string, args ...string) ([]byte, error) {
	if err := guardCLI(ctx); err != nil {
		return nil, err
	}

	ctx, cancel := withDeadline(ctx)
	defer cancel()

	for attempt := 0; ; attempt++ {
		cmd := exec.CommandContext(ctx, binary(ctx), args...) //nolint:gosec // argv of the cmux binary, no shell reads it

		cmd.Env = cliEnv()
		cmd.Dir = dir
		cmd.WaitDelay = time.Second

		out, err := cmd.Output()
		if err == nil {
			return out, nil
		}

		if ctx.Err() != nil {
			return nil, fmt.Errorf("cmux %s: %w", args[0], ctx.Err())
		}

		var ee *exec.ExitError
		if !errors.As(err, &ee) {
			return nil, fmt.Errorf("cmux %s: %w", args[0], err)
		}

		msg := strings.TrimSpace(string(ee.Stderr))

		if m := overloadedLine.FindStringSubmatch(msg); m != nil && attempt < From(ctx).limits().Retries {
			if pause(ctx, m[1]) {
				continue
			}
		}

		said := cmp.Or(msg, silentFailure(args, out, ee))

		failure := fmt.Errorf("cmux %s: %s", args[0], said)
		if notFoundLine.MatchString(msg) {
			return nil, notFoundError{failure}
		}

		if noSocketLine.MatchString(said) {
			return nil, unavailableError{failure}
		}

		if ws, ok := ee.Sys().(syscall.WaitStatus); ok && ws.Signaled() && ws.Signal() == syscall.SIGHUP {
			return nil, hungUpError{failure}
		}

		return nil, failure
	}
}

// silentFailure is the message of a call that failed with nothing on stderr: `browser repl` prints its error to stdout.
func silentFailure(args []string, stdout []byte, exit *exec.ExitError) string {
	if strings.HasPrefix(strings.Join(args, " "), "browser repl ") {
		if s := replyText(stdout); s != "" {
			return s
		}
	}

	return "no message from cmux, " + exit.String()
}

var notFoundLine = regexp.MustCompile(`\bnot_found\b`)

// notFoundError keeps cmux's message and matches ErrNotFound.
type notFoundError struct{ error }

func (e notFoundError) Unwrap() error { return e.error }

func (notFoundError) Is(target error) bool { return target == ErrNotFound }

var noSocketLine = regexp.MustCompile(`^(Error: )?Socket not found at `)

// unavailableError keeps cmux's message and matches ErrUnavailable.
type unavailableError struct{ error }

func (e unavailableError) Unwrap() error { return e.error }

func (unavailableError) Is(target error) bool { return target == ErrUnavailable }

// hungUpError keeps cmux's message and matches ErrHungUp.
type hungUpError struct{ error }

func (e hungUpError) Unwrap() error { return e.error }

func (hungUpError) Is(target error) bool { return target == ErrHungUp }

// pause sleeps retry_after_ms, capped, and says whether the context outlived it.
func pause(ctx context.Context, ms string) bool {
	n, _ := strconv.Atoi(ms)
	d := min(time.Duration(n)*time.Millisecond, maxRetryAfter)

	select {
	case <-ctx.Done():
		return false
	case <-time.After(d):
		return true
	}
}

// RPC calls a socket method with params as JSON and decodes the reply into out when not nil.
func RPC(ctx context.Context, method string, params, out any) error {
	data, err := json.Marshal(params)
	if err != nil {
		return fmt.Errorf("cmux %s: %w", method, err)
	}

	reply, err := run(ctx, "rpc", method, string(data))
	if err != nil || out == nil {
		return err
	}

	err = json.Unmarshal(reply, out)
	if err != nil {
		return fmt.Errorf("cmux %s: %w", method, err)
	}

	return nil
}

// CurrentWorkspace is the id of the workspace on screen (`system.identify`, which the cmux CLI's `identify` prints).
func CurrentWorkspace(ctx context.Context) (string, error) {
	var reply struct {
		Focused struct {
			Workspace string `json:"workspace_id"`
		} `json:"focused"`
	}

	err := RPC(ctx, "system.identify", map[string]any{}, &reply)
	if err != nil {
		return "", err
	}

	if reply.Focused.Workspace == "" {
		return "", fmt.Errorf("cmux system.identify: %w", ErrNoWorkspace)
	}

	return reply.Focused.Workspace, nil
}

// OwnWorkspace is the id of the workspace the caller's process started in, "" outside cmux.
func OwnWorkspace() string { return os.Getenv("CMUX_WORKSPACE_ID") }

// SetDescription describes the caller's own workspace over the socket: the cmux CLI drops a third of requests over 4 KB.
func SetDescription(ctx context.Context, description string) error {
	ws := OwnWorkspace()
	if ws == "" {
		return ErrNoWorkspace
	}

	return call(ctx, "workspace.action", map[string]string{keyWorkspaceID: ws, keyAction: "set-description", "description": description})
}

// call sends one socket request and reports a failure under its method, except a socket deadline
// (os.ErrDeadlineExceeded), which is the caller's to judge.
func call(ctx context.Context, method string, params any) error {
	err := callSocket(ctx, method, params)
	if !errors.Is(err, os.ErrDeadlineExceeded) {
		reportFailure(ctx, method, err)
	}

	return err
}

// callSocket sends the request; a reply cmux marks retryable (overloaded, or a hop withdrawn before it ran) is sent again.
func callSocket(ctx context.Context, method string, params any) error {
	req, err := json.Marshal(map[string]any{fieldID: "patrol", keyMethod: method, keyParams: params})
	if err != nil {
		return fmt.Errorf("cmux %s: %w", method, err)
	}

	for attempt := 0; ; attempt++ {
		reply, err := exchange(ctx, append(req, '\n'))
		if err != nil {
			return fmt.Errorf("cmux %s: %w", method, err)
		}

		if reply.OK {
			return nil
		}

		if reply.Error.Data.Retryable && attempt < From(ctx).limits().Retries && pause(ctx, strconv.Itoa(reply.Error.Data.RetryAfterMS)) {
			continue
		}

		failure := fmt.Errorf("cmux %s: %s", method, reply.Error.Message)
		if reply.Error.Code == "not_found" {
			return notFoundError{failure}
		}

		return failure
	}
}

type reply struct {
	OK    bool `json:"ok"`
	Error struct {
		Code    string `json:"code"`
		Message string `json:"message"`
		Data    struct {
			Retryable    bool `json:"retryable"`
			RetryAfterMS int  `json:"retry_after_ms"`
		} `json:"data"`
	} `json:"error"`
}

func exchange(ctx context.Context, req []byte) (*reply, error) {
	socket := os.Getenv("CMUX_SOCKET_PATH")

	err := guardSocket(socket)
	if err != nil {
		return nil, err
	}

	var d net.Dialer

	conn, err := d.DialContext(ctx, "unix", socket)
	if err != nil {
		return nil, fmt.Errorf("dial cmux: %w", err)
	}
	defer func() { _ = conn.Close() }()

	_ = conn.SetDeadline(time.Now().Add(From(ctx).limits().SocketTimeout))

	_, err = conn.Write(req)
	if err != nil {
		return nil, fmt.Errorf("write request: %w", err)
	}

	line, err := bufio.NewReader(conn).ReadBytes('\n')
	if err != nil {
		return nil, fmt.Errorf("read reply: %w", err)
	}

	var r reply

	err = json.Unmarshal(line, &r)
	if err != nil {
		return nil, fmt.Errorf("decode reply: %w", err)
	}

	return &r, nil
}

func Rename(ctx context.Context, workspace, title string) error {
	_, err := run(ctx, "workspace-action", "--workspace", workspace, "--action", "rename", "--title", title)

	return err
}

func RenameTab(ctx context.Context, workspace, surface, title string) error {
	_, err := run(ctx, "rename-tab", "--workspace", workspace, flagSurface, surface, title)

	return err
}

// Notify shows a banner; workspace may be empty.
func Notify(ctx context.Context, title, subtitle, body, workspace string) error {
	args := []string{"notify", "--title", title}
	if subtitle != "" {
		args = append(args, "--subtitle", subtitle)
	}

	args = append(args, "--body", body)
	if workspace != "" {
		args = append(args, "--workspace", workspace)
	}

	_, err := run(ctx, args...)

	return err
}

func AgentMessage(ctx context.Context, target, text string) error {
	return AgentMessageFrom(ctx, target, "patrol", text)
}

func AgentMessageFrom(ctx context.Context, target, from, text string) error {
	_, err := run(ctx, "agent", "message", target, "--from", from, stripControl(text))

	return err
}

// stripControl drops control runes except newline and tab, which cmux rejects as invalid_params.
func stripControl(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && r != '\n' && r != '\t' {
			return -1
		}

		return r
	}, s)
}

// Type types text into the workspace's terminal (surface may be empty) and presses Enter.
func Type(ctx context.Context, workspace, surface, text string) error {
	at := []string{flagWorkspace, workspace}
	if surface != "" {
		at = append(at, flagSurface, surface)
	}

	_, err := run(ctx, append(append([]string{"send"}, at...), text)...)
	if err != nil {
		return err
	}

	_, err = run(ctx, append(append([]string{"send-key"}, at...), "Enter")...)

	return err
}

func CloseWorkspace(ctx context.Context, workspace string) error {
	_, err := run(ctx, "workspace", "close", "--workspace", workspace, "--force")

	return err
}

func Select(ctx context.Context, workspace string) error {
	return RPC(ctx, "workspace.select", map[string]any{keyWorkspaceID: workspace}, nil)
}

// FocusSurface focuses the tab surface of workspace.
func FocusSurface(ctx context.Context, workspace, surface string) error {
	return RPC(ctx, "surface.focus", map[string]any{keyWorkspaceID: workspace, keySurfaceID: surface}, nil)
}

// RightSidebar shows the patrol sidebar ("patrol") or the Dock (dockMode) in the right sidebar, keeping the focus; the socket
// has no method for it.
func RightSidebar(ctx context.Context, mode string) error {
	args := []string{cmdRightSidebar, rightSidebarSet, dockMode, flagNoFocus}
	if mode == sidebarPatrol {
		args = []string{cmdRightSidebar, rightSidebarSet, "custom", sidebarPatrol, flagNoFocus}
	}

	_, err := run(ctx, args...)

	return err
}

// HideRightSidebar hides the right sidebar.
func HideRightSidebar(ctx context.Context) error {
	_, err := run(ctx, cmdRightSidebar, rightSidebarHide)

	return err
}

// ReloadSidebar has cmux reload the patrol sidebar from its installed copy.
func ReloadSidebar(ctx context.Context) error {
	_, err := run(ctx, "sidebar", "reload", sidebarPatrol)

	return err
}

// DockShown reports whether the right sidebar is visible and showing the Dock.
func DockShown(ctx context.Context) (bool, error) {
	out, err := run(ctx, cmdRightSidebar, "mode")
	if err != nil {
		return false, err
	}

	var m struct {
		Visible bool   `json:"visible"`
		Mode    string `json:"mode"`
	}

	if err := json.Unmarshal(out, &m); err != nil {
		return false, fmt.Errorf("right-sidebar mode: %w", err)
	}

	return m.Visible && m.Mode == dockMode, nil
}

// Create opens a workspace and returns its id, which unlike its ref survives a cmux restart.
func Create(ctx context.Context, w *NewWorkspace) (string, error) {
	args := []string{"new-workspace"}

	for _, kv := range [][2]string{
		{flagName, w.Name}, {"--description", w.Description}, {"--cwd", w.Cwd}, {"--command", w.Command},
	} {
		if kv[1] != "" {
			args = append(args, kv[0], kv[1])
		}
	}

	if w.Focus {
		args = append(args, flagFocus, "true")
	}

	out, err := run(ctx, args...)
	if err != nil {
		return "", err
	}

	ref := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(string(out)), "OK "))

	// cmux may not list a workspace right after creating it.
	for try := 0; ; try++ {
		ws, err := Find(ctx, ref)
		if err == nil {
			return ws.ID, nil
		}

		if try == createPolls || !errors.Is(err, ErrNoWorkspace) || !pause(ctx, createPollMs) {
			return "", err
		}
	}
}

// MainPane is the pane of the first tab that is not a browser, else "" and the first browser tab, which a terminal
// or file must not join.
func MainPane(tabs []Surface) (pane, browser string) {
	tabs = slices.Clone(tabs)
	slices.SortFunc(tabs, func(a, b Surface) int { return a.Index - b.Index })

	for _, t := range tabs {
		if t.Type != surfaceBrowser {
			return t.Pane, ""
		}

		if browser == "" {
			browser = t.ID
		}
	}

	return "", browser
}

// Surface is a tab of a workspace; Type is terminal, browser or a file viewer such as markdown.
type Surface struct {
	ID    string `json:"id"`
	Pane  string `json:"pane_id"`
	Index int    `json:"index"`
	Type  string `json:"type"`
	Title string `json:"title"`
	Cwd   string `json:"requested_working_directory"`
	Dock  string `json:"dock_scope"`
	URL   string `json:"url"`
}

// browserTitle is the workspace the agents' preview pages open in.
const browserTitle = "patrol browser"

// BrowserWorkspace is the id of the `patrol browser` workspace, created without focus when there is none.
func BrowserWorkspace(ctx context.Context) (string, error) { return Named(ctx, browserTitle) }

// Named is the id of the workspace titled so, created without focus when there is none.
func Named(ctx context.Context, title string) (string, error) {
	all, err := Workspaces(ctx)
	if err != nil {
		return "", err
	}

	for _, w := range all {
		if w.Title == title {
			return w.ID, nil
		}
	}

	return Create(ctx, &NewWorkspace{Name: title})
}

type workspaceKey struct{}

// InWorkspace has the browser REPL calls under ctx open their pages in workspace; an empty one changes nothing.
func InWorkspace(ctx context.Context, workspace string) context.Context {
	if workspace == "" {
		return ctx
	}

	return context.WithValue(ctx, workspaceKey{}, workspace)
}

// replArgs start a browser REPL call on the session, in workspace, else in the one of ctx.
func replArgs(ctx context.Context, session, workspace string, more ...string) []string {
	args := []string{"browser", "repl", "--session", session}

	if workspace == "" {
		workspace, _ = ctx.Value(workspaceKey{}).(string)
	}

	if workspace != "" {
		args = append(args, "--workspace", workspace)
	}

	return append(args, more...)
}

// replServer is the unstarted `browser repl mcp` of the session, in workspace when set.
func replServer(ctx context.Context, session, workspace string) *exec.Cmd {
	const afterRepl = 2

	args := slices.Insert(replArgs(ctx, session, workspace), afterRepl, "mcp")

	cmd := exec.CommandContext(ctx, binary(ctx), args...)

	cmd.Env = cliEnv()
	cmd.WaitDelay = time.Second

	return cmd
}

// Surfaces leaves out the Dock's tab, which every workspace lists but whose pane none of them owns.
func Surfaces(ctx context.Context, workspace string) ([]Surface, error) {
	all, err := surfaceList(ctx, workspace)

	return slices.DeleteFunc(all, func(s Surface) bool { return s.Dock != "" }), err
}

// LockPage has the browser REPL session, in the workspace when given, refuse the host:port patterns for good; a lock
// already holding a pattern leaves it alone.
func LockPage(ctx context.Context, session, workspace string, patterns []string) error {
	args := replArgs(ctx, session, workspace)

	out, err := run(ctx, append(args, "--eval", "JSON.stringify(await session.prohibitedDomains())")...)
	if err != nil {
		return err
	}

	missing := slices.DeleteFunc(slices.Clone(patterns), func(p string) bool { return holdsPattern(string(out), p) })
	if len(missing) == 0 {
		return nil
	}

	quoted, err := json.Marshal(missing)
	if err != nil {
		return fmt.Errorf("encode lock pattern: %w", err)
	}

	_, err = run(ctx, append(args, "--eval", "await session.prohibitedDomains("+string(quoted)+", {lock: true})")...)

	return err
}

// Repl is one eval of a browser REPL session: Timeout bounds the eval, MaxOutput the characters it prints; Dir is the
// working directory of the cmux process, where the REPL's fs and screenshots land, the process's own when empty.
type Repl struct {
	Session, Code, Dir string
	Timeout            time.Duration
	MaxOutput          int
}

// ReplEval runs r and returns its stdout as printed.
func ReplEval(ctx context.Context, r *Repl) (string, error) {
	args := replArgs(ctx, r.Session, "", "--timeout", strconv.FormatInt(r.Timeout.Milliseconds(), 10),
		"--max-output", strconv.Itoa(r.MaxOutput), "--eval", r.Code)

	out, err := runIn(ctx, r.Dir, args...)

	return string(out), err
}

// ReplGuide is the text of `cmux browser repl guide`.
func ReplGuide(ctx context.Context) (string, error) {
	out, err := run(ctx, "browser", "repl", "guide")

	return string(out), err
}

// ReplReset ends the browser REPL session.
func ReplReset(ctx context.Context, session string) error {
	_, err := run(ctx, "browser", "repl", "reset", session)

	return err
}

// LockOrigin has the browser REPL session reach only origin, for good: one locked allowedDomains also closes every
// other address, patrol's own page among them. The session must be new.
func LockOrigin(ctx context.Context, session, dir, origin string) error {
	scheme, addr, _ := strings.Cut(origin, "://")

	host, port, err := net.SplitHostPort(addr)
	if err != nil || host == "" || port == "" {
		return fmt.Errorf("lock origin %q has no host or port", origin)
	}

	// cmux reads no port after a bracketed host, so an IPv6 host goes without brackets.
	quoted, err := json.Marshal([]string{scheme + "://" + host + ":" + port})
	if err != nil {
		return fmt.Errorf("encode lock origin: %w", err)
	}

	_, err = runIn(ctx, dir, replArgs(ctx, session, "", "--eval", "await session.allowedDomains("+string(quoted)+", {lock: true})")...)

	return err
}

// holdsPattern is whether out lists pattern and not a longer origin that starts with it, such as a longer port.
func holdsPattern(out, pattern string) bool {
	for rest := out; ; {
		i := strings.Index(rest, pattern)
		if i < 0 {
			return false
		}

		rest = rest[i+len(pattern):]
		if rest == "" || rest[0] < '0' || rest[0] > '9' {
			return true
		}
	}
}

func surfaceList(ctx context.Context, workspace string) ([]Surface, error) {
	var out struct {
		Surfaces []Surface `json:"surfaces"`
	}

	err := RPC(ctx, "surface.list", map[string]any{keyWorkspaceID: workspace}, &out)

	return out.Surfaces, err
}

// DockHasPage reports whether a Dock browser tab of workspace shows page.
func DockHasPage(ctx context.Context, workspace, page string) (bool, error) {
	all, err := dockSurfaces(ctx, workspace)

	return HasDockPage(all, page), err
}

// dockSurfaces lists the workspace's surfaces with the address of each Dock browser tab filled in.
func dockSurfaces(ctx context.Context, workspace string) ([]Surface, error) {
	all, err := surfaceList(ctx, workspace)
	if err != nil {
		return nil, err
	}

	for i := range all {
		if all[i].Dock == "" || all[i].Type != surfaceBrowser || all[i].URL != "" {
			continue
		}

		out, err := run(ctx, "browser", all[i].ID, "url")
		if err != nil {
			continue
		}

		all[i].URL = strings.TrimSpace(string(out))
	}

	return all, nil
}

// EnsureDockPage opens page in a new Dock browser tab, without focus, unless a Dock tab already shows it, and returns
// that tab's id, empty when cmux does not list the new one.
func EnsureDockPage(ctx context.Context, workspace, page, url string) (string, error) {
	before, err := dockSurfaces(ctx, workspace)
	if err != nil {
		return "", err
	}

	if i := dockPageIndex(before, page); i >= 0 {
		return before[i].ID, nil
	}

	_, err = run(ctx, "new-surface", "--type", surfaceBrowser, "--placement", dockMode, "--workspace", workspace,
		"--url", url, flagFocus, "false")
	if err != nil {
		return "", err
	}

	after, err := surfaceList(ctx, workspace)

	return newBrowser(before, after, true), err
}

// FocusDockTab focuses the Dock tab surface, which cmux takes without a workspace.
func FocusDockTab(ctx context.Context, surface string) error {
	return RPC(ctx, "surface.focus", map[string]any{keySurfaceID: surface}, nil)
}

// newBrowser is the id of the browser surface of after that before lacks, in the Dock or out of it, else empty.
func newBrowser(before, after []Surface, dock bool) string {
	for _, s := range after {
		if s.Type == surfaceBrowser && (s.Dock != "") == dock &&
			!slices.ContainsFunc(before, func(b Surface) bool { return b.ID == s.ID }) {
			return s.ID
		}
	}

	return ""
}

// RekeyDock navigates the workspace's Dock browser tabs whose URL is under page to key(URL).
func RekeyDock(ctx context.Context, w io.Writer, workspace, page string, key func(string) string) error {
	all, err := surfaceList(ctx, workspace)
	if err != nil {
		return err
	}

	for i := range all {
		if all[i].Dock != "" && all[i].Type == surfaceBrowser {
			rekeyTab(ctx, w, workspace, &all[i], []string{page}, key, map[string]bool{})
		}
	}

	return nil
}

// HasDockPage reports whether a Dock surface of tabs shows page or a route of it.
func HasDockPage(tabs []Surface, page string) bool {
	return dockPageIndex(tabs, page) >= 0
}

func dockPageIndex(tabs []Surface, page string) int {
	return slices.IndexFunc(tabs, func(s Surface) bool { return s.Dock != "" && underURL(s.URL, page) })
}

// underURL reports whether u is base or a path, query or fragment of it.
func underURL(u, base string) bool {
	return u == base || strings.HasPrefix(u, base) && strings.ContainsAny(u[len(base):len(base)+1], "/?#")
}

// BrowseOpening focuses the workspace's tab on url, moving it to url's fragment, else opens one on open in its
// browser-only pane, else in its main pane.
func BrowseOpening(ctx context.Context, workspace, url, open string) error {
	return browse(ctx, workspace, url, open)
}

func browse(ctx context.Context, workspace, url, open string) error {
	page, frag, _ := strings.Cut(url, "#")

	id, at, err := tabOn(ctx, workspace, page)
	if err != nil {
		return err
	}

	if id != "" {
		return showTab(ctx, workspace, id, url, frag != "" && at != url)
	}

	return openTab(ctx, workspace, open)
}

// Rekey navigates every browser tab whose URL is under one of bases to key(URL); a Dock tab once, by surface id alone.
func Rekey(ctx context.Context, w io.Writer, bases []string, key func(string) string) error {
	spaces, err := Workspaces(ctx)
	if err != nil {
		return err
	}

	docks := map[string]bool{}

	for i := range spaces {
		all, lerr := surfaceList(ctx, spaces[i].ID)
		if lerr != nil {
			fmt.Fprintln(w, "patrol: rekey workspace", spaces[i].ID+":", lerr)

			continue
		}

		for j := range all {
			if all[j].Type == surfaceBrowser && !docks[all[j].ID] {
				rekeyTab(ctx, w, spaces[i].ID, &all[j], bases, key, docks)
			}
		}
	}

	return nil
}

func rekeyTab(ctx context.Context, w io.Writer, workspace string, s *Surface, bases []string, key func(string) string,
	docks map[string]bool) {
	if s.Dock != "" {
		docks[s.ID] = true
	}

	at := s.URL
	if at == "" {
		out, err := run(ctx, "browser", s.ID, "url")
		if err != nil {
			if s.Dock != "" {
				fmt.Fprintln(w, "patrol: rekey tab", s.ID+":", err)
			}

			return
		}

		at = strings.TrimSpace(string(out))
	}

	if !slices.ContainsFunc(bases, func(b string) bool { return underURL(at, b) }) {
		return
	}

	params := map[string]any{keyWorkspaceID: workspace, keySurfaceID: s.ID, keyURL: key(at)}
	if s.Dock != "" {
		params = map[string]any{keySurfaceID: s.ID, keyURL: key(at)}
	}

	if err := navigate(ctx, params); err != nil {
		fmt.Fprintln(w, "patrol: rekey tab", s.ID+":", err)
	}
}

// navigate is `browser.navigate`, sent once more after a transient failure and reported only if it still fails.
func navigate(ctx context.Context, params map[string]any) error {
	const method = "browser.navigate"

	data, err := json.Marshal(params)
	if err != nil {
		return fmt.Errorf("cmux %s: %w", method, err)
	}

	_, err = runCLIIn(ctx, "", "rpc", method, string(data))
	if err != nil && transientNavigation.MatchString(err.Error()) {
		_, err = runCLIIn(ctx, "", "rpc", method, string(data))
	}

	reportFailure(ctx, method, err)

	return err
}

var transientNavigation = regexp.MustCompile(`Command timed out|navigation_cancelled`)

func showTab(ctx context.Context, workspace, id, url string, move bool) error {
	if move {
		err := navigate(ctx, map[string]any{keyWorkspaceID: workspace, keySurfaceID: id, keyURL: url})
		if err != nil {
			return err
		}
	}

	return RPC(ctx, "surface.focus", map[string]any{keyWorkspaceID: workspace, keySurfaceID: id}, nil)
}

func openTab(ctx context.Context, workspace, url string) error {
	tabs, err := Surfaces(ctx, workspace)
	if err != nil {
		return err
	}

	mixed := map[string]bool{}
	for _, t := range tabs {
		mixed[t.Pane] = mixed[t.Pane] || t.Type != surfaceBrowser
	}

	params := map[string]any{keyType: surfaceBrowser, keyURL: url, keyWorkspaceID: workspace, keyFocus: true}
	if pane, _ := MainPane(tabs); pane != "" {
		params["pane_id"] = pane
	}

	for pane, m := range mixed {
		if !m {
			params["pane_id"] = pane

			break
		}
	}

	err = RPC(ctx, "surface.create", params, nil)
	if err != nil {
		return err
	}

	// surface.create's focus does not hand the new page the keyboard, and cmux may not list the tab right away.
	for try := 0; ; try++ {
		after, err := Surfaces(ctx, workspace)
		if err != nil {
			return err
		}

		if id := newBrowser(tabs, after, false); id != "" {
			return FocusSurface(ctx, workspace, id)
		}

		if try == createPolls || !pause(ctx, createPollMs) {
			reportFailure(ctx, "surface.focus", errTabUnlisted)

			return nil
		}
	}
}

var errTabUnlisted = errors.New("cmux does not list the new tab")

// tabOn is the id and address of the workspace's browser tab on url or below it, else empty.
func tabOn(ctx context.Context, workspace, url string) (id, at string, err error) {
	var list struct {
		Tabs []struct {
			ID  string `json:"id"`
			URL string `json:"url"`
		} `json:"tabs"`
	}

	err = RPC(ctx, "browser.tab.list", map[string]any{keyWorkspaceID: workspace}, &list)
	if err != nil {
		return "", "", err
	}

	for _, t := range list.Tabs {
		if underURL(t.URL, url) {
			return t.ID, t.URL, nil
		}
	}

	return "", "", nil
}

// TabID is the surface id of the workspace's browser tab on url or below it, empty when none.
func TabID(ctx context.Context, workspace, url string) (string, error) {
	id, _, err := tabOn(ctx, workspace, url)

	return id, err
}

// CloseTab closes the workspace's browser tab on url or below it; no tab is no error.
func CloseTab(ctx context.Context, workspace, url string) error {
	id, _, err := tabOn(ctx, workspace, url)
	if err != nil || id == "" {
		return err
	}

	return RPC(ctx, "surface.close", map[string]any{keyWorkspaceID: workspace, keySurfaceID: id}, nil)
}

func SurfaceClose(ctx context.Context, surface string) error {
	return RPC(ctx, "surface.close", map[string]any{keySurfaceID: surface}, nil)
}

func OpenFile(ctx context.Context, workspace, path string) error {
	tabs, err := Surfaces(ctx, workspace)
	if err != nil {
		return err
	}

	params := map[string]any{"path": path, keyWorkspaceID: workspace, keyFocus: true}
	if pane, _ := MainPane(tabs); pane != "" {
		params["pane_id"] = pane
	}

	return RPC(ctx, "file.open", params, nil)
}

func Workspaces(ctx context.Context) ([]Workspace, error) {
	out, err := run(ctx, "--json", "workspace", "list")
	if err != nil {
		return nil, err
	}

	var raw any

	err = json.Unmarshal(out, &raw)
	if err != nil {
		return nil, fmt.Errorf("cmux workspace list: %w", err)
	}

	var found []Workspace

	collect(raw, &found)

	// cmux always has the caller's own workspace: an empty list is a reply we failed to read, not an empty cmux.
	if len(found) == 0 {
		return nil, fmt.Errorf("cmux workspace list: no workspaces in %d bytes", len(out))
	}

	return found, nil
}

// Find looks a workspace up by id or ref.
func Find(ctx context.Context, idOrRef string) (*Workspace, error) {
	ws, err := Workspaces(ctx)
	if err != nil {
		return nil, err
	}

	for _, w := range ws {
		if w.ID == idOrRef || w.Ref == idOrRef {
			return &w, nil
		}
	}

	return nil, fmt.Errorf("%w: %s", ErrNoWorkspace, idOrRef)
}

// collect walks the listing the way jq's `..` does: workspaces sit at varying depths under groups.
func collect(v any, out *[]Workspace) {
	switch t := v.(type) {
	case map[string]any:
		if id, ok := t["id"].(string); ok {
			w := Workspace{ID: id}
			w.Ref, _ = t["ref"].(string)
			w.Title, _ = t["title"].(string)
			w.Directory, _ = t["current_directory"].(string)
			w.Description, _ = t["description"].(string)
			*out = append(*out, w)
		}

		for _, c := range t {
			collect(c, out)
		}
	case []any:
		for _, c := range t {
			collect(c, out)
		}
	}
}

// Events follows cmux's event stream, calling fn with each event's name and workspace, until the stream ends or ctx is
// done.
func Events(ctx context.Context, names []string, fn func(name, workspace string)) error {
	args := make([]string, 0, eventsFixedArgs+2*len(names))
	args = append(args, "events", "--no-ack", "--no-heartbeat")

	for _, n := range names {
		args = append(args, flagName, n)
	}

	err := guardCLI(ctx)
	if err != nil {
		return err
	}

	sctx, done := openStream(ctx)
	defer done()

	cmd := exec.CommandContext(sctx, binary(ctx), args...)

	cmd.Env = cliEnv()
	proc.OwnGroup(cmd)
	cmd.WaitDelay = time.Second

	var stderr strings.Builder

	cmd.Stderr = &stderr

	out, err := cmd.StdoutPipe()
	if err != nil {
		return fmt.Errorf("cmux events: %w", err)
	}

	err = cmd.Start()
	if err != nil {
		return fmt.Errorf("cmux events: %w", err)
	}

	err = errors.Join(scanEvents(out, fn), cmd.Wait())

	if errors.Is(context.Cause(sctx), errStreamEnded) {
		return nil
	}

	if err != nil && ctx.Err() == nil {
		return fmt.Errorf("cmux events: %s (%w)", strings.TrimSpace(stderr.String()), err)
	}

	err = ctx.Err()
	if err != nil {
		return fmt.Errorf("cmux events: %w", err)
	}

	return nil
}

// endStreamsWait bounds Client.EndStreams' wait for the killed streams.
const endStreamsWait = 3 * time.Second

var errStreamEnded = errors.New("patrol ended the event stream")

// streamRegistry holds the running event streams: the cancel of each, by the channel closed once its command returned.
type streamRegistry struct {
	mu   sync.Mutex
	open map[chan struct{}]context.CancelCauseFunc
}

// openStream registers a stream on ctx's Client to run under sctx; done follows its command's return.
func openStream(ctx context.Context) (sctx context.Context, done func()) {
	sctx, cancel := context.WithCancelCause(ctx)
	closed := make(chan struct{})
	streams := &From(ctx).streams

	streams.mu.Lock()
	defer streams.mu.Unlock()

	if streams.open == nil {
		streams.open = map[chan struct{}]context.CancelCauseFunc{}
	}

	streams.open[closed] = cancel

	return sctx, func() {
		streams.mu.Lock()
		delete(streams.open, closed)
		streams.mu.Unlock()

		cancel(nil)
		close(closed)
	}
}

// EndStreams kills the event streams running under c, whose Events return nil, and waits a bounded time for them:
// their own process groups outlive an exec.
func (c *Client) EndStreams() {
	c.streams.mu.Lock()
	ending := maps.Clone(c.streams.open)
	c.streams.mu.Unlock()

	for _, cancel := range ending {
		cancel(errStreamEnded)
	}

	deadline := time.After(endStreamsWait)

	for closed := range ending {
		select {
		case <-closed:
		case <-deadline:
			return
		}
	}
}

func (c *Client) limits() Limits {
	if l := c.limitsSet.Load(); l != nil {
		return *l
	}

	return DefaultLimits()
}

func scanEvents(r io.Reader, fn func(name, workspace string)) error {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, fileBuffer), eventLineMax)

	for sc.Scan() {
		var ev struct {
			Type      string `json:"type"`
			Name      string `json:"name"`
			Workspace string `json:"workspace_id"`
		}

		if json.Unmarshal(sc.Bytes(), &ev) == nil && ev.Type == "event" {
			fn(ev.Name, ev.Workspace)
		}
	}

	if err := sc.Err(); err != nil {
		return fmt.Errorf("read events: %w", err)
	}

	return nil
}

// QueuedMessage is an agent message cmux has not delivered yet; ID is the message's own id, else its recipient and place in the queue.
type QueuedMessage struct {
	ID, Workspace, Surface string
}

// Queued lists the agent messages cmux has not delivered yet.
func Queued(ctx context.Context) ([]QueuedMessage, error) {
	out, err := run(ctx, "agent", "inbox", "--state", "queued", "--json")
	if err != nil {
		return nil, err
	}

	var reply struct {
		Messages []json.RawMessage `json:"messages"`
	}

	if err = json.Unmarshal(out, &reply); err != nil {
		return nil, fmt.Errorf("cmux inbox: %w", err)
	}

	list := make([]QueuedMessage, 0, len(reply.Messages))
	seen := map[string]int{}

	// The reply is newest first, so counting from the end gives a message an index that stays while newer ones arrive.
	for _, raw := range slices.Backward(reply.Messages) {
		var m struct {
			ID        string `json:"id"`
			MessageID string `json:"message_id"`
			Workspace string `json:"recipient_workspace_id"`
			Surface   string `json:"recipient_surface_id"`
		}

		if err = json.Unmarshal(raw, &m); err != nil {
			return nil, fmt.Errorf("cmux inbox: %w", err)
		}

		to := m.Workspace + "/" + m.Surface
		seen[to]++

		id := cmp.Or(m.ID, m.MessageID, fmt.Sprintf("%s#%d", to, seen[to]))
		list = append(list, QueuedMessage{ID: id, Workspace: m.Workspace, Surface: m.Surface})
	}

	return list, nil
}
