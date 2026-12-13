// Package trackertest is an in-process stand-in for the unix socket of patrol's tracker reads: the sandbox forbids binding one.
package trackertest

import (
	"context"
	"fmt"
	"io/fs"
	"net"
	"sync"
)

type (
	// Net joins a Listen and a Dial by path, through net.Pipe.
	Net struct {
		mu sync.Mutex
		ls map[string]*listener
	}

	listener struct {
		n     *Net
		path  string
		conns chan net.Conn
		done  chan struct{}
		once  sync.Once
	}

	addr string
)

func New() *Net { return &Net{ls: map[string]*listener{}} }

func (a addr) Network() string { return "mem" }
func (a addr) String() string  { return string(a) }

func (n *Net) Listen(_ context.Context, path string) (net.Listener, error) {
	n.mu.Lock()
	defer n.mu.Unlock()

	l := &listener{n: n, path: path, conns: make(chan net.Conn), done: make(chan struct{})}
	n.ls[path] = l

	return l, nil
}

// Dial fails with fs.ErrNotExist when nothing listens at path.
func (n *Net) Dial(ctx context.Context, path string) (net.Conn, error) {
	n.mu.Lock()
	l := n.ls[path]
	n.mu.Unlock()

	if l == nil {
		return nil, fmt.Errorf("dial %s: %w", path, fs.ErrNotExist)
	}

	client, server := net.Pipe()

	select {
	case l.conns <- server:
		return client, nil
	case <-l.done:
	case <-ctx.Done():
	}

	_, _ = client.Close(), server.Close()

	return nil, fmt.Errorf("dial %s: %w", path, net.ErrClosed)
}

func (l *listener) Accept() (net.Conn, error) {
	select {
	case c := <-l.conns:
		return c, nil
	case <-l.done:
		return nil, net.ErrClosed
	}
}

func (l *listener) Close() error {
	l.once.Do(func() {
		close(l.done)

		l.n.mu.Lock()
		if l.n.ls[l.path] == l {
			delete(l.n.ls, l.path)
		}
		l.n.mu.Unlock()
	})

	return nil
}

func (l *listener) Addr() net.Addr { return addr(l.path) }
