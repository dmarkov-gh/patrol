package sock

import (
	"bufio"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"time"
)

const (
	// MaxRequest bounds the request line.
	MaxRequest = 64 << 10

	maxConns = 8
	maxReply = 16 << 20
)

// ErrNoServer is Ask with nothing listening at the path.
var ErrNoServer = errors.New("no running patrol")

type (
	// Wire is how Serve listens and Ask dials; a nil field is the unix socket's own.
	Wire struct {
		Listen func(ctx context.Context, path string) (net.Listener, error)
		Dial   func(ctx context.Context, path string) (net.Conn, error)
	}

	// Options are one server's name in errors, its bound on a whole exchange and on the connections served at once, 0 for 8.
	Options struct {
		Name    string
		Timeout time.Duration
		Conns   int
	}

	// Handler answers one request line; line is nil when no whole line came within MaxRequest. Its ctx ends when the
	// caller leaves.
	Handler func(ctx context.Context, line []byte) []byte
)

// Serve answers one line per connection on a socket at path until ctx ends.
func (w Wire) Serve(ctx context.Context, path string, o Options, handle Handler) error {
	listen := w.Listen
	if listen == nil {
		listen = Listen
	}

	l, err := listen(ctx, path)
	if err != nil {
		return err
	}

	stop := context.AfterFunc(ctx, func() { _ = l.Close() })
	defer stop()

	slots := make(chan struct{}, cmp.Or(o.Conns, maxConns))

	var wg sync.WaitGroup
	defer wg.Wait()

	for {
		select {
		case slots <- struct{}{}:
		case <-ctx.Done():
			return nil
		}

		conn, err := l.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}

			return fmt.Errorf("%s socket: %w", o.Name, err)
		}

		wg.Go(func() {
			defer func() { <-slots }()

			serveConn(ctx, conn, o.Timeout, handle)
		})
	}
}

func serveConn(ctx context.Context, conn net.Conn, timeout time.Duration, handle Handler) {
	ctx, cancel := context.WithTimeout(ctx, timeout)

	var wg sync.WaitGroup

	defer wg.Wait()
	defer cancel()
	defer func() { _ = conn.Close() }()

	_ = conn.SetDeadline(time.Now().Add(timeout))

	line, err := bufio.NewReader(io.LimitReader(conn, MaxRequest)).ReadBytes('\n')
	if err != nil {
		line = nil
	} else {
		wg.Go(func() {
			_, _ = io.Copy(io.Discard, conn)

			cancel()
		})
	}

	_, _ = conn.Write(append(handle(ctx, line), '\n'))
}

// Ask sends line to the patrol serving path and returns its reply; ErrNoServer when none listens there. It holds the
// connection open until the reply, as closing it cancels the request.
func (w Wire) Ask(ctx context.Context, path string, line []byte) ([]byte, error) {
	dial := w.Dial
	if dial == nil {
		dial = Dial
	}

	conn, err := dial(ctx, path)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrNoServer, err)
	}

	defer func() { _ = conn.Close() }()

	if dl, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(dl)
	}

	stop := context.AfterFunc(ctx, func() { _ = conn.SetDeadline(time.Now()) })
	defer stop()

	if _, err = conn.Write(append(line, '\n')); err != nil {
		return nil, fmt.Errorf("send the request: %w", err)
	}

	reply, err := bufio.NewReader(io.LimitReader(conn, maxReply)).ReadBytes('\n')
	if err != nil {
		return nil, fmt.Errorf("read the reply: %w", err)
	}

	return reply, nil
}
