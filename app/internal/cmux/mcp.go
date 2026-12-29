package cmux

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"patrol/internal/supervise"
)

const (
	// mcpIdle is under the ~30 s without a call after which the socket of `browser repl mcp` dies.
	mcpIdle = 20 * time.Second
	// mcpBound bounds the wait for a probe's reply, for a new server's handshake, and for a server to exit.
	mcpBound = 10 * time.Second
	// mcpProbes is how many probes one wake sends while they fail.
	mcpProbes = 3

	mcpToolsCall   = "tools/call"
	mcpCancelled   = "notifications/cancelled"
	mcpInitialize  = "initialize"
	mcpInitialized = "notifications/initialized"
	mcpProbeID     = "patrol-wake-"
	mcpResetID     = "patrol-reset"
	// mcpLost is what cmux answers a server whose workspace was closed, before the workspace's id.
	mcpLost = "Workspace not found: "
)

// mcpServer is one running MCP server; kill and wait are nil where no process is behind the pipes.
type mcpServer struct {
	in   io.WriteCloser
	out  io.Reader
	kill func()
	wait func() error
}

// mcpProxy relays newline-delimited JSON-RPC between an MCP client and server, wakes an idle server with an empty
// eval of its own before the client's tools/call, and replaces a server whose workspace was closed.
type mcpProxy struct {
	clientIn  io.Reader
	clientOut io.Writer
	serverIn  io.WriteCloser
	serverOut io.Reader
	kill      func()
	wait      func() error

	// restart starts a server in the browser workspace of now; nil for a server started without a workspace.
	restart   func(ctx context.Context) (workspace string, server *mcpServer, err error)
	workspace string

	now         func() time.Time
	idle, bound time.Duration

	// writes orders the lines sent to the server and is held while the server is replaced.
	writes sync.Mutex

	mu           sync.Mutex
	pending      map[string]bool
	replied      time.Time
	probes       int
	woken        chan<- bool
	hello, ready []byte
	left         bool
}

type mcpMessage struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params struct {
		RequestID json.RawMessage `json:"requestId"` //nolint:tagliatelle // MCP's wire name
	} `json:"params"`
	Error  json.RawMessage `json:"error"`
	Result struct {
		IsError bool `json:"isError"` //nolint:tagliatelle // MCP's wire name
	} `json:"result"`
}

func (m *mcpMessage) failed() bool { return m.Error != nil || m.Result.IsError }

// ProxyMCP runs `cmux browser repl mcp` on the session, in workspace when set, between in and out until either side
// ends. A closed workspace gets a new server in the current browser workspace. No client request is sent twice.
func ProxyMCP(ctx context.Context, in io.Reader, out io.Writer, session, workspace string) error {
	if err := guardCLI(ctx); err != nil {
		return err
	}

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	srv, err := startMCP(ctx, session, workspace)
	if err != nil {
		return err
	}

	p := &mcpProxy{clientIn: in, clientOut: out, serverIn: srv.in, serverOut: srv.out, kill: srv.kill, wait: srv.wait,
		workspace: workspace, now: time.Now, idle: mcpIdle, bound: mcpBound}

	if workspace != "" {
		p.restart = func(ctx context.Context) (string, *mcpServer, error) {
			id, lerr := BrowserWorkspace(ctx)
			if lerr != nil {
				return "", nil, lerr
			}

			s, serr := startMCP(ctx, session, id)

			return id, s, serr
		}
	}

	exited, err := p.relay(ctx)
	last := p.current()

	if !exited {
		last.kill()

		_ = last.wait()

		return err
	}

	if werr := last.wait(); werr != nil && ctx.Err() == nil {
		return errors.Join(err, fmt.Errorf("cmux mcp: %w", werr))
	}

	return err
}

func startMCP(ctx context.Context, session, workspace string) (*mcpServer, error) {
	ctx, cancel := context.WithCancel(ctx)

	cmd := replServer(ctx, session, workspace)
	cmd.Stderr = os.Stderr

	stdin, err := cmd.StdinPipe()
	if err != nil {
		cancel()

		return nil, fmt.Errorf("cmux mcp: %w", err)
	}

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		cancel()

		return nil, fmt.Errorf("cmux mcp: %w", err)
	}

	if err = cmd.Start(); err != nil {
		cancel()

		return nil, fmt.Errorf("cmux mcp: %w", err)
	}

	return &mcpServer{in: stdin, out: stdout, kill: cancel, wait: cmd.Wait}, nil
}

// relay returns once the server's output ends, which exited says, or the client or ctx does; it never waits for a read
// of the client.
func (p *mcpProxy) relay(ctx context.Context) (exited bool, err error) {
	p.pending = map[string]bool{}
	p.replied = p.wall()

	var serverErr, clientErr error

	served, sent := make(chan struct{}), make(chan struct{})

	var cli *supervise.Node // nil: `cmux mcp` is a CLI process no reload drains

	cli.Go("mcp server", supervise.Cut, func() {
		defer close(served)

		serverErr = p.fromServer(ctx)
	})

	cli.Go("mcp client", supervise.Cut, func() {
		defer close(sent)

		clientErr = p.fromClient(ctx, served)
	})

	select {
	case <-served:
		return true, serverErr
	case <-ctx.Done():
		p.hangUp()

		return false, nil
	case <-sent:
	}

	p.hangUp()

	select {
	case <-served:
		return true, errors.Join(clientErr, serverErr)
	case <-ctx.Done():
	case <-time.After(p.bound):
	}

	return false, clientErr
}

// hangUp closes the server's input, after which no new server takes its place.
func (p *mcpProxy) hangUp() {
	p.mu.Lock()
	p.left = true
	in := p.serverIn
	p.mu.Unlock()

	_ = in.Close()
}

func (p *mcpProxy) current() mcpServer {
	p.mu.Lock()
	defer p.mu.Unlock()

	return mcpServer{in: p.serverIn, out: p.serverOut, kill: p.kill, wait: p.wait}
}

// wall drops the monotonic reading, which may stop while the Mac sleeps.
func (p *mcpProxy) wall() time.Time { return p.now().Round(0) }

func (p *mcpProxy) fromClient(ctx context.Context, served <-chan struct{}) error {
	r := bufio.NewReader(p.clientIn)

	for {
		line, err := r.ReadBytes('\n')
		if len(line) > 0 {
			if serr := p.send(ctx, served, line); serr != nil {
				return serr
			}
		}

		if errors.Is(err, io.EOF) {
			return nil
		}

		if err != nil {
			return fmt.Errorf("cmux mcp: read client: %w", err)
		}
	}
}

// send forwards a client line as it is, after a probe when it is a tools/call on an idle server.
func (p *mcpProxy) send(ctx context.Context, served <-chan struct{}, line []byte) error {
	var m mcpMessage

	_ = json.Unmarshal(line, &m) // an unread line is the server's to refuse

	call := m.Method == mcpToolsCall && m.ID != nil
	if call {
		if err := p.wake(ctx, served); err != nil {
			return err
		}
	}

	p.writes.Lock()
	defer p.writes.Unlock()

	p.mu.Lock()

	switch {
	case call:
		p.pending[string(m.ID)] = true
	case m.Method == mcpCancelled:
		delete(p.pending, string(m.Params.RequestID))
	case m.Method == mcpInitialize:
		p.hello = line
	case m.Method == mcpInitialized:
		p.ready = line
	}

	p.mu.Unlock()

	return p.write(line)
}

// write needs p.writes held.
func (p *mcpProxy) write(line []byte) error {
	if _, err := p.serverIn.Write(line); err != nil {
		return fmt.Errorf("cmux mcp: write server: %w", err)
	}

	return nil
}

// wake probes a server with no call pending and no reply for idle: on a dead socket a call or two fail unrun before
// one works.
func (p *mcpProxy) wake(ctx context.Context, served <-chan struct{}) error {
	p.mu.Lock()
	awake := len(p.pending) > 0 || p.wall().Sub(p.replied) <= p.idle
	p.mu.Unlock()

	if awake {
		return nil
	}

	late := time.After(p.bound)

	for range mcpProbes {
		woken, err := p.probe()
		if err != nil {
			return err
		}

		select {
		case ok := <-woken:
			if ok {
				return nil
			}
		case <-served:
			return nil
		case <-ctx.Done():
			return nil
		case <-late:
			return nil
		}
	}

	return nil
}

// probe sends an empty eval; woken gets whether its reply is no error.
func (p *mcpProxy) probe() (woken <-chan bool, err error) {
	reply := make(chan bool, 1)

	p.mu.Lock()
	p.probes++
	id := mcpProbeID + strconv.Itoa(p.probes)
	p.woken = reply
	p.mu.Unlock()

	line, err := toolCall(id, "eval", map[string]string{"code": "0"})
	if err != nil {
		return nil, err
	}

	p.writes.Lock()
	defer p.writes.Unlock()

	return reply, p.write(line)
}

func toolCall(id, tool string, args map[string]string) ([]byte, error) {
	line, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0", fieldID: id, keyMethod: mcpToolsCall,
		keyParams: map[string]any{"name": tool, "arguments": args},
	})
	if err != nil {
		return nil, fmt.Errorf("cmux mcp: encode %s: %w", tool, err)
	}

	return append(line, '\n'), nil
}

func (p *mcpProxy) fromServer(ctx context.Context) error {
	r := bufio.NewReader(p.serverOut)

	for {
		line, err := r.ReadBytes('\n')

		var next *bufio.Reader

		if len(line) > 0 {
			probe, lost := p.received(line)
			if lost {
				next = p.follow(ctx)
			}

			if !probe {
				if _, werr := p.clientOut.Write(line); werr != nil {
					return fmt.Errorf("cmux mcp: write client: %w", werr)
				}
			}
		}

		if next != nil {
			r = next

			continue
		}

		if errors.Is(err, io.EOF) {
			return nil
		}

		if err != nil {
			return fmt.Errorf("cmux mcp: read server: %w", err)
		}
	}
}

// received notes a reply. probe says it answers a probe, which the client never sees; lost says it fails a client's
// call because the server's workspace is closed.
func (p *mcpProxy) received(line []byte) (probe, lost bool) {
	var m mcpMessage
	if json.Unmarshal(line, &m) != nil || m.ID == nil || m.Method != "" {
		return false, false
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	var id string
	if json.Unmarshal(m.ID, &id) == nil && strings.HasPrefix(id, mcpProbeID) {
		if id == mcpProbeID+strconv.Itoa(p.probes) && p.woken != nil {
			p.woken <- !m.failed()

			p.woken = nil
		}

		return true, false
	}

	if !p.pending[string(m.ID)] {
		return false, false
	}

	delete(p.pending, string(m.ID))
	p.replied = p.wall()

	return false, p.restart != nil && m.failed() && bytes.Contains(line, []byte(mcpLost+p.workspace))
}

// follow returns the output of a new server in the current browser workspace; nil keeps the old one. Its `reset` drops
// the page lock, so it waits while a call is pending, which the hook locked the session for.
func (p *mcpProxy) follow(ctx context.Context) *bufio.Reader {
	p.writes.Lock()
	defer p.writes.Unlock()

	p.mu.Lock()
	busy, hello, ready := p.left || len(p.pending) > 0, p.hello, p.ready
	p.mu.Unlock()

	if busy {
		return nil
	}

	workspace, srv, err := p.restart(ctx)
	if err != nil {
		fmt.Fprintln(os.Stderr, "cmux mcp:", err)

		return nil
	}

	r := bufio.NewReader(srv.out)

	var late *time.Timer
	if srv.kill != nil {
		late = time.AfterFunc(p.bound, srv.kill)
	}

	err = handshake(srv.in, r, hello, ready)

	if late != nil {
		late.Stop()
	}

	if err != nil {
		fmt.Fprintln(os.Stderr, "cmux mcp: new server:", err)
		p.retire(*srv)

		return nil
	}

	old := p.current()

	p.mu.Lock()
	left := p.left

	if !left {
		p.serverIn, p.serverOut, p.kill, p.wait, p.workspace = srv.in, srv.out, srv.kill, srv.wait, workspace
	}
	p.mu.Unlock()

	if left {
		p.retire(*srv)

		return nil
	}

	p.retire(old)

	return r
}

// handshake replays the client's opening lines on a new server and resets the session, which rebinds it to the
// server's workspace; the replies go nowhere.
func handshake(in io.Writer, out *bufio.Reader, hello, ready []byte) error {
	reset, err := toolCall(mcpResetID, "reset", map[string]string{})
	if err != nil {
		return err
	}

	for _, line := range [][]byte{hello, ready, reset} {
		if len(line) == 0 {
			continue
		}

		if _, err = in.Write(line); err != nil {
			return fmt.Errorf("write: %w", err)
		}

		var sent mcpMessage
		if err = json.Unmarshal(line, &sent); err != nil {
			return fmt.Errorf("sent line: %w", err)
		}

		if sent.ID == nil {
			continue
		}

		if err := awaitReply(out, sent.ID); err != nil {
			return err
		}
	}

	return nil
}

func awaitReply(out *bufio.Reader, id json.RawMessage) error {
	for {
		line, err := out.ReadBytes('\n')
		if err != nil {
			return fmt.Errorf("read: %w", err)
		}

		var m mcpMessage
		if json.Unmarshal(line, &m) != nil || m.Method != "" || !bytes.Equal(m.ID, id) {
			continue
		}

		if m.failed() {
			return fmt.Errorf("refused: %s", bytes.TrimSpace(line))
		}

		return nil
	}
}

// retire ends a server nothing waits on.
func (p *mcpProxy) retire(s mcpServer) {
	_ = s.in.Close()

	if s.wait == nil {
		return
	}

	late := time.AfterFunc(p.bound, s.kill)
	defer late.Stop()

	_ = s.wait()
}
