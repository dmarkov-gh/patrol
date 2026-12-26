package db

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"patrol/internal/proc"
)

const (
	recordExt = ".tunnel"
	socketExt = ".sock"

	loopback = "127.0.0.1"

	awaitEvery = 25 * time.Millisecond
	dialWait   = 10 * time.Second
	socketWait = 2 * time.Second
	killWait   = 2 * time.Second
	tailMax    = 4 << 10
)

var (
	errTunnel = errors.New("tunnel")

	forwarding = regexp.MustCompile(`Forwarding from 127\.0\.0\.1:(\d+) ->`)
)

type (
	// route reaches a target's Postgres; why is the tunnel's last words, "" with none, and done closes when its process
	// ends, nil with no tunnel.
	route struct {
		dial pgconn.DialFunc
		why  func() string
		done <-chan struct{}
	}

	// child is a tunnel process in its own group.
	child struct {
		out, errs tail
		done      chan struct{}
	}

	// record names a child to the next patrol after a kill -9.
	record struct {
		PID   int   `json:"pid"`
		Start int64 `json:"start"`
	}

	// tail keeps the first tailMax bytes written to it.
	tail struct {
		mu  sync.Mutex
		buf []byte
	}
)

func (t *tail) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	t.buf = append(t.buf, p[:min(len(p), tailMax-len(t.buf))]...)

	return len(p), nil
}

func (t *tail) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()

	return string(t.buf)
}

// lastLine is the last non-empty line written.
func (t *tail) lastLine() string {
	lines := strings.Split(strings.TrimSpace(t.String()), "\n")

	return strings.TrimSpace(lines[len(lines)-1])
}

// reach opens the way to t, bounded by ctx, for as long as use runs.
func (s *Server) reach(ctx context.Context, t *Target, a *access, use func(*route) error) error {
	switch {
	case t.Pod != nil:
		return s.reachPod(ctx, t.Pod, use)
	case t.SSH != nil:
		return s.reachSSH(ctx, t.SSH, net.JoinHostPort(a.host, strconv.Itoa(int(a.port))), use)
	}

	d := &net.Dialer{Timeout: dialWait}

	return use(&route{dial: d.DialContext, why: func() string { return "" }})
}

func (s *Server) reachPod(ctx context.Context, p *Pod, use func(*route) error) error {
	cluster, space := "--context="+p.Context, "--namespace="+p.Namespace

	out, err := proc.Output(ctx, "kubectl", cluster, space, "get", "pod", "--selector="+p.Selector, "-o", "name")
	if err != nil {
		return fmt.Errorf("find the pod: %w", err)
	}

	pods := strings.Fields(string(out))
	if len(pods) != 1 {
		return fmt.Errorf("%w: %d pods match %s in %s/%s, want one", errTunnel, len(pods), p.Selector, p.Context, p.Namespace)
	}

	args := []string{cluster, space, "port-forward", "--address=" + loopback, pods[0], ":" + strconv.Itoa(cmp.Or(p.Port, defaultPort))}

	return s.tunnel(ctx, "kubectl", args, func(c *child) error {
		var addr string

		werr := c.await(ctx, func() bool {
			m := forwarding.FindStringSubmatch(c.out.String())
			if m != nil {
				addr = net.JoinHostPort(loopback, m[1])
			}

			return m != nil
		})
		if werr != nil {
			return werr
		}

		d := &net.Dialer{Timeout: dialWait}

		return use(c.route(func(ctx context.Context, _, _ string) (net.Conn, error) { return d.DialContext(ctx, "tcp", addr) }))
	})
}

func (s *Server) reachSSH(ctx context.Context, h *SSH, to string, use func(*route) error) error {
	path := filepath.Join(s.dir, strconv.FormatInt(s.next.Add(1), 10)+socketExt)
	defer func() { _ = os.Remove(path) }()

	args := []string{"-N", "-T", "-n", "-S", "none", "-oBatchMode=yes", "-oConnectTimeout=10", "-oExitOnForwardFailure=yes",
		"-oControlMaster=no", "-oStreamLocalBindMask=0177", "-L", path + ":" + to, "--", h.Bastion}

	return s.tunnel(ctx, "ssh", args, func(c *child) error {
		err := c.await(ctx, func() bool {
			_, serr := os.Stat(path)

			return serr == nil
		})
		if err != nil {
			return err
		}

		return use(c.route(func(ctx context.Context, _, _ string) (net.Conn, error) { return dialSocket(ctx, path) }))
	})
}

// dialSocket retries while the socket is bound but not yet listened on.
func dialSocket(ctx context.Context, path string) (net.Conn, error) {
	ctx, cancel := context.WithTimeout(ctx, socketWait)
	defer cancel()

	var d net.Dialer

	for {
		conn, err := d.DialContext(ctx, "unix", path)
		if err == nil {
			return conn, nil
		}

		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("%w: %w", errTunnel, err)
		case <-time.After(awaitEvery):
		}
	}
}

// tunnel runs name in its own group, recorded, while use runs; ctx's end does not stop it.
func (s *Server) tunnel(ctx context.Context, name string, args []string, use func(*child) error) error {
	run, cancel := context.WithCancel(context.WithoutCancel(ctx))
	c := &child{done: make(chan struct{})}
	file := filepath.Join(s.dir, strconv.FormatInt(s.next.Add(1), 10)+recordExt)

	var wg sync.WaitGroup

	wg.Go(func() {
		defer close(c.done)

		_ = proc.GroupWatched(run, &c.out, &c.errs, func(pid int) { writeRecord(file, pid) }, name, args...)
	})

	defer func() {
		cancel()
		wg.Wait()

		_ = os.Remove(file)
	}()

	return use(c)
}

func writeRecord(file string, pid int) {
	start, err := proc.StartTime(pid)
	if err != nil {
		return
	}

	b, err := json.Marshal(record{PID: pid, Start: start})
	if err == nil {
		_ = os.WriteFile(file, b, 0o600)
	}
}

func (c *child) route(dial pgconn.DialFunc) *route {
	return &route{dial: dial, why: c.errs.lastLine, done: c.done}
}

// await returns once ready holds, or fails when the child exits or ctx ends first.
func (c *child) await(ctx context.Context, ready func() bool) error {
	for !ready() {
		select {
		case <-c.done:
			return fmt.Errorf("%w ended: %s", errTunnel, cmp.Or(c.errs.lastLine(), "it said nothing"))
		case <-ctx.Done():
			return fmt.Errorf("%w did not open: %w", errTunnel, ctx.Err())
		case <-time.After(awaitEvery):
		}
	}

	return nil
}

// clearTunnels kills the tunnels a killed patrol left in the dir and removes their files.
func (s *Server) clearTunnels() error {
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return fmt.Errorf("db dir: %w", err)
	}

	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return fmt.Errorf("db dir: %w", err)
	}

	var errs []error

	for _, e := range entries {
		path := filepath.Join(s.dir, e.Name())

		switch filepath.Ext(e.Name()) {
		case recordExt:
			killRecorded(path)
		case socketExt:
		default:
			continue
		}

		if err = os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			errs = append(errs, fmt.Errorf("db dir: %w", err))
		}
	}

	return errors.Join(errs...)
}

// killRecorded kills the group of the process the file names, unless its pid went to another process since.
func killRecorded(file string) {
	var r record

	b, err := os.ReadFile(file)
	if err != nil || json.Unmarshal(b, &r) != nil || r.PID <= 1 {
		return
	}

	lives := func() bool {
		start, serr := proc.StartTime(r.PID)

		return serr == nil && start == r.Start
	}

	if !lives() {
		return
	}

	_ = syscall.Kill(-r.PID, syscall.SIGKILL)

	for end := time.Now().Add(killWait); lives() && time.Now().Before(end); {
		time.Sleep(awaitEvery)
	}
}
