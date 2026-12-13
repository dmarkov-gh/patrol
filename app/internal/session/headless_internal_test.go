package session

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"
)

// fakeDetacher writes log at launch and exits at once unless hang; Stop ends a hanging call.
type fakeDetacher struct {
	log     string
	hang    bool
	err     error
	got     Session
	stopped []string
	onExit  func()
	started bool
}

func (f *fakeDetacher) Detached(_ context.Context, s *Session, _ []string, _, log string, onExit func()) error {
	f.got, f.onExit, f.started = *s, onExit, true

	if f.err != nil {
		return f.err
	}

	if err := os.WriteFile(log, []byte(f.log), 0o600); err != nil {
		return err
	}

	if !f.hang {
		go onExit()
	}

	return nil
}

func (f *fakeDetacher) Stop(_ context.Context, name string) error {
	f.stopped = append(f.stopped, name)
	go f.onExit()

	return nil
}

func logLine(v any) string {
	b, _ := json.Marshal(v) //nolint:errchkjson // test literal

	return string(b) + "\n"
}

func messageLine(id string, in, out int) string {
	return logLine(map[string]any{"type": "assistant", "message": map[string]any{"id": id,
		"usage": map[string]int{"input_tokens": in, "output_tokens": out}}})
}

func TestRunHeadless(t *testing.T) {
	t.Parallel()

	head := logLine(map[string]any{"type": "system", "subtype": "init", "model": "fable"}) +
		messageLine("m1", 100, 10) + messageLine("m1", 100, 10) + messageLine("m2", 50, 5)
	result := logLine(map[string]any{"type": "result", "usage": map[string]int{"input_tokens": 300, "output_tokens": 2000}})
	errLaunch := errors.New("no launch")

	for name, c := range map[string]struct {
		f       fakeDetacher
		tokens  int
		end     string
		spent   int
		result  bool
		stopped int
		err     error
	}{
		"own exit over the cap": {f: fakeDetacher{log: head + result}, tokens: 1000, spent: 2300, result: true},
		"summed messages":       {f: fakeDetacher{log: head}, spent: 165},
		"timeout":               {f: fakeDetacher{log: head, hang: true}, tokens: 1000, end: EndTimeout, spent: 165, stopped: 1},
		"token cap":             {f: fakeDetacher{log: head, hang: true}, tokens: 100, end: EndTokens, spent: 165, stopped: 1},
		"launch error":          {f: fakeDetacher{err: errLaunch}, end: EndLaunch, err: errLaunch},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			log := filepath.Join(t.TempDir(), "logs", "a.jsonl")

			synctest.Test(t, func(t *testing.T) {
				f, early := c.f, false
				s := &Session{Name: "ask:sage:1", Caller: "item:3:architect:9", Profile: RoutePatrol}

				out, err := RunHeadless(t.Context(), &f, s, nil, "p", log,
					Bounds{Timeout: time.Minute, Poll: time.Second, Tokens: c.tokens},
					func() error {
						early = !f.started

						return nil
					})
				if !errors.Is(err, c.err) || out.End != c.end || out.Tokens != c.spent || (out.Result != nil) != c.result ||
					len(f.stopped) != c.stopped {
					t.Errorf("%+v %v stopped %v", out, err, f.stopped)
				}

				if c.err == nil && out.Model != "fable" {
					t.Errorf("model %q", out.Model)
				}

				if !early || f.got.Caller != s.Caller || f.got.Profile != s.Profile {
					t.Errorf("opened first %v, session %+v", early, f.got)
				}
			})
		})
	}
}
