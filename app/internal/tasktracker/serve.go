package tasktracker

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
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
	replyMargin    = 5 * time.Second
	defaultTimeout = 30 * time.Second

	refusalKey     = "key"
	refusalNotMine = "not-mine"
)

var errRequest = errors.New("refused request")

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

// Serve answers the reads of Request over w at path until ctx ends.
// Each connection waits up to timeout (30s when zero) plus a margin for the tracker.
func Serve(ctx context.Context, w sock.Wire, path string, c Tracker, timeout time.Duration) error {
	o := sock.Options{Name: "jira", Timeout: cmp.Or(timeout, defaultTimeout) + replyMargin}

	return w.Serve(ctx, path, o, func(ctx context.Context, line []byte) []byte {
		out, _ := json.Marshal(answerLine(ctx, c, line))

		return out
	})
}

func answerLine(ctx context.Context, c Tracker, line []byte) reply {
	if line == nil {
		return reply{Error: fmt.Sprintf("%v: no request line within %d bytes", errRequest, sock.MaxRequest)}
	}

	var r Request
	if json.Unmarshal(line, &r) != nil {
		return reply{Error: fmt.Sprintf("%v: not a JSON request", errRequest)}
	}

	if err := r.check(); err != nil {
		return reply{Error: err.Error()}
	}

	out, err := Answer(ctx, c, r)
	if err != nil {
		return reply{Error: err.Error(), Refusal: refusal(err)}
	}

	return reply{Out: out}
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

// Ask has the patrol serving path over w answer r; sock.ErrNoServer when none listens there.
func Ask(ctx context.Context, w sock.Wire, path string, r Request) (string, error) {
	line, err := json.Marshal(r)
	if err != nil {
		return "", fmt.Errorf("jira socket: %w", err)
	}

	raw, err := w.Ask(ctx, path, line)
	if err != nil {
		return "", fmt.Errorf("jira socket: %w", err)
	}

	var rep reply
	if err = json.Unmarshal(raw, &rep); err != nil {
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
