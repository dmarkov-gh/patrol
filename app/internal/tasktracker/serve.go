package tasktracker

import (
	"bufio"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"time"

	"patrol/internal/sock"
)

// The reads a Request may name; nothing else crosses the socket.
const (
	OpMe          = "me"
	OpGet         = "get"
	OpSearch      = "search"
	OpTransitions = "transitions"

	// MaxSearch bounds a search's issue count.
	MaxSearch = 100
)

const (
	maxRequest     = 64 << 10
	maxConns       = 8
	maxBody        = 16 << 20
	replyMargin    = 5 * time.Second
	defaultTimeout = 30 * time.Second

	refusalKey     = "key"
	refusalNotMine = "not-mine"
)

var (
	ErrNoServer = errors.New("no running patrol to read Jira")

	errRequest = errors.New("refused request")
)

type (
	// Request is one read of `patrol jira`.
	Request struct {
		Op  string `json:"op"`
		Key string `json:"key,omitempty"`
		JQL string `json:"jql,omitempty"`
		Max int    `json:"max,omitempty"`
	}

	// reply carries the printed text or the error text; never a credential.
	reply struct {
		Out     string `json:"out"`
		Refusal string `json:"refusal,omitempty"`
		Error   string `json:"error,omitempty"`
	}

	// remoteError is the server's error text, unwrapping to ErrKey or ErrNotMine for those refusals.
	remoteError struct {
		text string
		is   error
	}
)

func (e *remoteError) Error() string { return e.text }

func (e *remoteError) Unwrap() error { return e.is }

// Answer is the text `patrol jira` prints for r.
func Answer(ctx context.Context, c Tracker, r Request) (string, error) {
	if c == nil {
		return "", ErrConfig
	}

	switch r.Op {
	case OpMe:
		s, err := c.Me(ctx)
		if err != nil {
			return "", err
		}

		return s + "\n", nil
	case OpGet:
		return c.Text(ctx, r.Key)
	case OpTransitions:
		return c.Transitions(ctx, r.Key)
	case OpSearch:
		issues, err := c.Search(ctx, r.JQL, r.Max)
		oneLine := strings.NewReplacer("\t", " ", "\n", " ")

		var out strings.Builder

		for n := range issues {
			i := &issues[n]

			fmt.Fprintf(&out, "%s\t%s\t%s\t%s\n", i.Key, i.Status, i.Assignee, oneLine.Replace(i.Summary))
		}

		return out.String(), err
	}

	return "", fmt.Errorf("%w: op %q", errRequest, r.Op)
}

// check refuses what the socket does not serve, before any Jira call.
func (r *Request) check() error {
	switch r.Op {
	case OpMe:
		return nil
	case OpGet, OpTransitions:
		if r.Key == "" {
			return fmt.Errorf("%w: %s needs a key", errRequest, r.Op)
		}

		return nil
	case OpSearch:
		if r.Max < 1 || r.Max > MaxSearch {
			return fmt.Errorf("%w: max %d outside 1..%d", errRequest, r.Max, MaxSearch)
		}

		return nil
	}

	return fmt.Errorf("%w: op %q", errRequest, r.Op)
}

// Wire is how Serve listens and Ask dials; a nil field is the unix socket's own.
type Wire struct {
	Listen func(ctx context.Context, path string) (net.Listener, error)
	Dial   func(ctx context.Context, path string) (net.Conn, error)
}

// Serve is Wire.Serve on a unix socket.
func Serve(ctx context.Context, path string, c Tracker, timeout time.Duration) error {
	return Wire{}.Serve(ctx, path, c, timeout)
}

// Serve answers the reads of Request on a socket at path until ctx ends.
// Each connection waits up to timeout (30s when zero) plus a margin for the tracker.
func (w Wire) Serve(ctx context.Context, path string, c Tracker, timeout time.Duration) error {
	listen := w.Listen
	if listen == nil {
		listen = sock.Listen
	}

	l, err := listen(ctx, path)
	if err != nil {
		return err
	}

	return serve(ctx, l, c, timeout)
}

func serve(ctx context.Context, l net.Listener, c Tracker, timeout time.Duration) error {
	stop := context.AfterFunc(ctx, func() { _ = l.Close() })
	defer stop()

	slots := make(chan struct{}, maxConns)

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

			return fmt.Errorf("jira socket: %w", err)
		}

		wg.Go(func() {
			defer func() { <-slots }()

			serveConn(ctx, conn, c, timeout)
		})
	}
}

// serveConn reads one JSON line and writes one JSON line back.
func serveConn(ctx context.Context, conn net.Conn, c Tracker, timeout time.Duration) {
	defer func() { _ = conn.Close() }()

	wait := cmp.Or(timeout, defaultTimeout) + replyMargin
	_ = conn.SetDeadline(time.Now().Add(wait))

	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()

	var rep reply

	line, err := bufio.NewReader(io.LimitReader(conn, maxRequest)).ReadBytes('\n')

	var r Request

	switch {
	case err != nil:
		rep.Error = fmt.Sprintf("%v: no request line within %d bytes", errRequest, maxRequest)
	case json.Unmarshal(line, &r) != nil:
		rep.Error = fmt.Sprintf("%v: not a JSON request", errRequest)
	default:
		if err = r.check(); err == nil {
			rep.Out, err = Answer(ctx, c, r)
		}

		if err != nil {
			rep = reply{Error: err.Error(), Refusal: refusal(err)}
		}
	}

	_ = json.NewEncoder(conn).Encode(rep) //nolint:errchkjson // a caller gone before the reply reads nothing
}

func refusal(err error) string {
	switch {
	case errors.Is(err, ErrKey):
		return refusalKey
	case errors.Is(err, ErrNotMine):
		return refusalNotMine
	}

	return ""
}

// Ask is Wire.Ask on a unix socket.
func Ask(ctx context.Context, path string, r Request) (string, error) {
	return Wire{}.Ask(ctx, path, r)
}

// Ask has the patrol serving path answer r; ErrNoServer when none listens there.
func (w Wire) Ask(ctx context.Context, path string, r Request) (string, error) {
	dial := w.Dial
	if dial == nil {
		dial = sock.Dial
	}

	conn, err := dial(ctx, path)
	if err != nil {
		return "", fmt.Errorf("%w: %w", ErrNoServer, err)
	}

	defer func() { _ = conn.Close() }()

	if dl, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(dl)
	}

	stop := context.AfterFunc(ctx, func() { _ = conn.SetDeadline(time.Now()) })
	defer stop()

	if err = json.NewEncoder(conn).Encode(r); err != nil {
		return "", fmt.Errorf("jira socket: %w", err)
	}

	var rep reply
	if err = json.NewDecoder(io.LimitReader(conn, maxBody)).Decode(&rep); err != nil {
		return "", fmt.Errorf("jira socket: %w", err)
	}

	if rep.Error == "" {
		return rep.Out, nil
	}

	e := &remoteError{text: rep.Error}

	switch rep.Refusal {
	case refusalKey:
		e.is = ErrKey
	case refusalNotMine:
		e.is = ErrNotMine
	}

	return "", e
}
