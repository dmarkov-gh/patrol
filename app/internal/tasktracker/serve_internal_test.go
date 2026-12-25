package tasktracker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"patrol/internal/sock"
	"patrol/internal/tasktracker/trackertest"
)

var errUnused = errors.New("unused")

// fakeTracker answers the reads of two keys and records every call that reaches it.
type fakeTracker struct {
	mu    sync.Mutex
	calls []string
}

func (f *fakeTracker) Me(context.Context) (string, error) {
	f.note("me")

	return "Me <me@x> me1", nil
}

func (f *fakeTracker) Get(context.Context, string) (*Detail, error) { return nil, errUnused }

func (f *fakeTracker) Text(_ context.Context, key string) (string, error) {
	f.note("text " + key)

	if err := f.refuse(key); err != nil {
		return "", err
	}

	return key + " [Task] To Do — Do it\n", nil
}

func (f *fakeTracker) Search(_ context.Context, query string, limit int) ([]Task, error) {
	f.note(fmt.Sprintf("search %s %d", query, limit))

	return []Task{{Key: "DEMO-1", Status: "To Do", Summary: "tab\there\nline", Assignee: "Me"}}, nil
}

func (f *fakeTracker) Lookup(context.Context, []string) ([]Task, error) { return nil, errUnused }

func (f *fakeTracker) Type(context.Context, string) (name string, epic bool, err error) {
	return "", false, errUnused
}

func (f *fakeTracker) Status(context.Context, string) (string, error) { return "", errUnused }

func (f *fakeTracker) Transition(context.Context, string, string) error { return errUnused }

func (f *fakeTracker) Epic(context.Context, string) (*Epic, error) { return nil, ErrNotEpic }

func (f *fakeTracker) Transitions(_ context.Context, key string) (string, error) {
	f.note("transitions " + key)

	if err := f.refuse(key); err != nil {
		return "", err
	}

	return "11\tStart → In Progress\n", nil
}

func (f *fakeTracker) note(call string) {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.calls = append(f.calls, call)
}

func (f *fakeTracker) seen() []string {
	f.mu.Lock()
	defer f.mu.Unlock()

	return append([]string(nil), f.calls...)
}

func (f *fakeTracker) refuse(key string) error {
	switch key {
	case "OT-1":
		return fmt.Errorf("%w: %s is not a DEMO issue", ErrKey, key)
	case "DEMO-5":
		return fmt.Errorf("%s: not assigned to you: %w", key, ErrNotMine)
	}

	return nil
}

// serveOn serves c until the test ends, over an in-process network: the sandbox forbids binding a unix socket.
func serveOn(t *testing.T, c Tracker) (w sock.Wire, path string) {
	t.Helper()

	n := trackertest.New()
	w = sock.Wire{Listen: n.Listen, Dial: n.Dial}
	path = filepath.Join(t.TempDir(), "s")
	done := make(chan error, 1)

	go func() { done <- Serve(t.Context(), w, path, c, 0) }()

	t.Cleanup(func() {
		if err := <-done; err != nil {
			t.Errorf("Serve: %v", err)
		}
	})

	for range 200 {
		if conn, err := w.Dial(t.Context(), path); err == nil {
			_, _ = io.WriteString(conn, "{}\n")
			_, _ = io.ReadAll(conn)
			_ = conn.Close()

			return w, path
		}

		time.Sleep(10 * time.Millisecond)
	}

	t.Fatal("socket not served")

	return w, ""
}

// rawAsk is the reply's bytes as they cross the socket; the line is written aside, as the server may stop reading it.
func rawAsk(t *testing.T, w sock.Wire, path, line string) []byte {
	t.Helper()

	conn, err := w.Dial(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = conn.Close() }()

	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))

	go func() { _, _ = io.WriteString(conn, line) }()

	b, err := io.ReadAll(conn)
	if err != nil {
		t.Fatal(err)
	}

	return b
}

func reads() []Request {
	return []Request{
		{Op: OpMe}, {Op: OpGet, Key: "DEMO-1"}, {Op: OpSearch, JQL: "status = Done", Max: 5}, {Op: OpTransitions, Key: "DEMO-1"},
	}
}

func TestServeAnswersReads(t *testing.T) {
	t.Parallel()

	c := &fakeTracker{}
	w, path := serveOn(t, c)

	for _, r := range reads() {
		want, err := Answer(t.Context(), c, r)
		if err != nil || want == "" {
			t.Fatalf("Answer %+v = %q, %v", r, want, err)
		}

		if got, err := Ask(t.Context(), w, path, r); err != nil || got != want {
			t.Errorf("Ask %+v = %q, %v; want %q", r, got, err, want)
		}
	}

	if got, _ := Answer(t.Context(), c, Request{Op: OpSearch, Max: 5}); got != "DEMO-1\tTo Do\tMe\ttab here line\n" {
		t.Errorf("search line = %q", got)
	}
}

func TestServeRefusals(t *testing.T) {
	t.Parallel()

	c := &fakeTracker{}
	w, path := serveOn(t, c)

	for key, want := range map[string]error{"OT-1": ErrKey, "DEMO-5": ErrNotMine} {
		for _, op := range []string{OpGet, OpTransitions} {
			r := Request{Op: op, Key: key}
			_, direct := Answer(t.Context(), c, r)

			_, err := Ask(t.Context(), w, path, r)
			if !errors.Is(err, want) || direct == nil || err.Error() != direct.Error() {
				t.Errorf("%s %s: %v, want %v as %v", op, key, err, want, direct)
			}
		}
	}
}

func TestServeRefusesOtherOps(t *testing.T) {
	t.Parallel()

	c := &fakeTracker{}
	w, path := serveOn(t, c)

	for _, line := range []string{
		`{"op":"transition","key":"DEMO-1","jql":"Finished"}` + "\n",
		`{"op":"rm"}` + "\n",
		`{"op":"get"}` + "\n",
		`{"op":"search","max":0}` + "\n",
		`{"op":"search","max":101}` + "\n",
		"not json\n",
		`{"op":"me","jql":"` + strings.Repeat("x", sock.MaxRequest) + `"}` + "\n",
	} {
		var rep reply
		if err := json.Unmarshal(rawAsk(t, w, path, line), &rep); err != nil || rep.Error == "" || rep.Out != "" {
			t.Errorf("%.40s: %+v, %v", line, rep, err)
		}
	}

	if got := c.seen(); len(got) != 0 {
		t.Errorf("the tracker saw %v", got)
	}
}

// staleSocketPath is a path holding a stale file, in a short temp dir: macOS caps a socket path at 104 bytes.
func staleSocketPath(t *testing.T) string {
	t.Helper()

	root, err := os.MkdirTemp("", "js") //nolint:usetesting // t.TempDir can pass the socket path cap
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = os.RemoveAll(root) })

	path := filepath.Join(root, "state", "s")
	if err = os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}

	if err = os.WriteFile(path, []byte("stale"), 0o600); err != nil {
		t.Fatal(err)
	}

	return path
}

func TestServeUnixSocket(t *testing.T) {
	t.Parallel()

	path := staleSocketPath(t)

	l, err := sock.Listen(t.Context(), path)
	if errors.Is(err, os.ErrPermission) {
		t.Skip("the sandbox forbids binding a unix socket:", err)
	}

	if err != nil {
		t.Fatal(err)
	}

	if fi, serr := os.Stat(path); serr != nil || fi.Mode().Perm() != 0o600 || fi.Mode().Type() != os.ModeSocket {
		t.Fatalf("socket %v, %v", fi, serr)
	}

	done := make(chan error, 1)

	w := sock.Wire{Listen: func(context.Context, string) (net.Listener, error) { return l, nil }}

	go func() { done <- Serve(t.Context(), w, path, &fakeTracker{}, 0) }()

	t.Cleanup(func() {
		if serr := <-done; serr != nil {
			t.Errorf("serve: %v", serr)
		}
	})

	conn, err := sock.Dial(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = conn.Close() }()

	_, _ = io.WriteString(conn, `{"op":"me"}`+"\n")

	var rep reply
	if err = json.NewDecoder(conn).Decode(&rep); err != nil || rep.Out != "Me <me@x> me1\n" {
		t.Errorf("reply %+v, %v", rep, err)
	}
}

func TestAskNoServer(t *testing.T) {
	t.Parallel()

	_, err := Ask(t.Context(), sock.Wire{}, filepath.Join(t.TempDir(), "none"), Request{Op: OpMe})
	if !errors.Is(err, sock.ErrNoServer) {
		t.Fatalf("Ask = %v, want ErrNoServer", err)
	}
}
