package patrol

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"patrol/internal/config"
	"patrol/internal/paths"
)

var errFakeRefusal = errors.New("exit 1")

// configWatch drives CheckConfigFile with a fake check that refuses with msg while msg is set.
type configWatch struct {
	t     *testing.T
	p     *Patrol
	path  string
	msg   string
	calls int
}

func newConfigWatch(t *testing.T) (w *configWatch, errs func() int) {
	t.Helper()

	p, events := sidebarErrorPatrol(t)
	p.paths = &paths.Paths{Root: t.TempDir()}
	w = &configWatch{t: t, p: p, path: config.File(p.paths.Root)}
	p.configCheck = func(context.Context) (string, error) {
		w.calls++

		if w.msg == "" {
			return "", nil
		}

		return w.msg, errFakeRefusal
	}

	return w, func() int { return len(events()) }
}

func (w *configWatch) edit(body string, at time.Time) {
	w.t.Helper()

	if err := os.MkdirAll(filepath.Dir(w.path), 0o755); err != nil {
		w.t.Fatal(err)
	}

	if err := os.WriteFile(w.path, []byte(body), 0o600); err != nil {
		w.t.Fatal(err)
	}

	if err := os.Chtimes(w.path, at, at); err != nil {
		w.t.Fatal(err)
	}
}

func (w *configWatch) run() {
	w.t.Helper()

	if err := w.p.CheckConfigFile(w.t.Context()); err != nil {
		w.t.Fatal(err)
	}
}

func (w *configWatch) wantProblem(sub string, calls int) {
	w.t.Helper()

	pr := callProblem(w.p, failConfig)
	if (sub == "") != (pr == nil) || (pr != nil && !strings.Contains(pr.Text, sub)) || w.calls != calls {
		w.t.Fatalf("problem %v, calls %d; want %q, %d", pr, w.calls, sub, calls)
	}
}

func TestCheckConfigFile(t *testing.T) {
	t.Parallel()

	w, errs := newConfigWatch(t)
	now := time.Now().Truncate(time.Second)

	w.run()
	w.wantProblem("", 0) // no file: nothing is checked

	w.msg = "needs cycle"

	w.edit("a", now)
	w.run()
	w.run() // unchanged: no check
	w.wantProblem("needs cycle", 1)

	if n := errs(); n != 1 {
		t.Fatalf("%d patrol.error, want 1", n)
	}

	w.msg = "other refusal"

	w.edit("ab", now.Add(time.Minute))
	w.run()
	w.wantProblem("other refusal", 2)

	w.msg = ""

	w.edit("abc", now.Add(2*time.Minute))
	w.run()
	w.wantProblem("", 3)
}
