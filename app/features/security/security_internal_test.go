package security

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"patrol/internal/checks"
	"patrol/internal/config"
	"patrol/internal/paths"
	"patrol/internal/proposal"
	"patrol/internal/store/storetest"
	"patrol/sdk"
)

// fakeHost records what the module tells the task's owner.
type fakeHost struct {
	mu     sync.Mutex
	told   []string
	checks int // CheckConfigFile calls
}

func (h *fakeHost) CheckConfigFile(context.Context) error {
	h.mu.Lock()
	defer h.mu.Unlock()

	h.checks++

	return nil
}

func (h *fakeHost) Store(string) *sdk.Store {
	return nil
}
func (h *fakeHost) CheckRegistry() *checks.Registry               { return nil }
func (h *fakeHost) Ready(string) bool                             { return true }
func (h *fakeHost) Failf(context.Context, string, string, ...any) {}
func (h *fakeHost) Dismiss(string)                                {}
func (h *fakeHost) Push(...string)                                {}
func (h *fakeHost) RunNow(...string)                              {}

func (h *fakeHost) ApplyChecks(context.Context, time.Time) error { return nil }

func (h *fakeHost) TellOwner(_ context.Context, pr *proposal.Proposal, text string) error {
	h.mu.Lock()
	defer h.mu.Unlock()

	h.told = append(h.told, pr.Task+": "+text)

	return nil
}

func (h *fakeHost) said() []string {
	h.mu.Lock()
	defer h.mu.Unlock()

	return append([]string(nil), h.told...)
}

// rig is the module over a store in a temp dir, and the dir a plain proposal targets.
func rig(t *testing.T) (s *Security, h *fakeHost, root string) {
	t.Helper()

	dir := t.TempDir()

	db, err := storetest.Open(t, &paths.Paths{Root: dir, DB: filepath.Join(dir, "patrol.db")})
	if err != nil {
		t.Fatal(err)
	}

	root = filepath.Join(dir, "home")
	if err = os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}

	h = &fakeHost{}
	s = New(h, Deps{Proposals: proposal.New(db),
		Hooks: func(*proposal.Proposal) proposal.Hooks { return proposal.Hooks{Check: proposal.CheckJSON} }})

	return s, h, root
}

// command runs the module's command name.
func command(t *testing.T, s *Security, name, arg string) error {
	t.Helper()

	for _, c := range s.Module().Commands {
		if c.Name == name {
			quit, err := c.Run(t.Context(), arg)
			if quit {
				t.Errorf("%s quits", name)
			}

			return err
		}
	}

	t.Fatalf("the module has no command %s", name)

	return nil
}

func propose(t *testing.T, s *Security, root string) *proposal.Proposal {
	t.Helper()

	pr, err := s.d.Proposals.Add(t.Context(), &proposal.Draft{Task: "A-1", Author: "A-1", Target: proposal.Plain, Root: root,
		Path: "settings.json", Why: "allow it", Data: []byte(`{"a":1}`)})
	if err != nil {
		t.Fatal(err)
	}

	return pr
}

// The page's Apply of a landed issue's config.yml the installed build refuses keeps the consent and says so.
func TestApplyBeforeTheReloadFromThePage(t *testing.T) {
	t.Parallel()

	s, h, root := rig(t)
	ctx := t.Context()
	s.d.Hooks = func(*proposal.Proposal) proposal.Hooks {
		return proposal.Hooks{Running: func(context.Context, *proposal.Proposal, []byte) error { return config.ErrRefused }}
	}

	pr, err := s.d.Proposals.Add(ctx, &proposal.Draft{Issue: 7, Author: "coder", Target: proposal.Plain, Root: root,
		Path: proposal.ConfigFile, Why: "key", Data: []byte("a: 1\n")})
	if err = errors.Join(err, s.d.Proposals.Landed(ctx, 7, "abc"), command(t, s, CmdApplyProposal, "1 -")); err != nil {
		t.Fatal(err)
	}

	got, err := s.d.Proposals.Get(ctx, pr.ID)
	if told := h.said(); err != nil || !got.Consented() || h.checks != 0 || len(told) != 1 || !strings.Contains(told[0], "agreed") {
		t.Errorf("proposal %+v, %v, told %v, %d config checks; want the consent alone", got, err, told, h.checks)
	}
}

func TestApplyProposalFromThePage(t *testing.T) {
	t.Parallel()

	s, h, root := rig(t)
	pr := propose(t, s, root)

	if err := command(t, s, CmdApplyProposal, "1 -"); err != nil {
		t.Fatal(err)
	}

	b, _ := os.ReadFile(filepath.Join(root, "settings.json"))
	if told := h.said(); string(b) != `{"a":1}` || len(told) != 1 || h.checks != 1 {
		t.Fatalf("file %q, told %v, %d config checks", b, told, h.checks)
	}

	got, _ := s.d.Proposals.Get(t.Context(), pr.ID)
	if err := command(t, s, CmdDropProposal, "1"); got.State != proposal.Applied || !errors.Is(err, proposal.ErrDecided) {
		t.Fatalf("state %s, reject after apply: %v", got.State, err)
	}
}

func TestApplyProposalRefusesABadArg(t *testing.T) {
	t.Parallel()

	s, _, _ := rig(t)

	for _, bad := range []string{"", "x -", "1"} {
		if err := s.apply(t.Context(), bad); !errors.Is(err, errArg) {
			t.Errorf("%q: %v", bad, err)
		}
	}

	if err := New(&fakeHost{}, Deps{}).reject(t.Context(), "1"); !errors.Is(err, errArg) {
		t.Errorf("no store: %v", err)
	}
}

func TestRejectProposalTellsTheOwner(t *testing.T) {
	t.Parallel()

	s, h, root := rig(t)
	pr := propose(t, s, root)

	if err := command(t, s, CmdDropProposal, "1"); err != nil {
		t.Fatal(err)
	}

	got, _ := s.d.Proposals.Get(t.Context(), pr.ID)
	if told := h.said(); got.State != proposal.Rejected || len(told) != 1 {
		t.Fatalf("state %s, told %v", got.State, told)
	}

	if _, err := os.Stat(filepath.Join(root, "settings.json")); !os.IsNotExist(err) {
		t.Errorf("a rejected proposal wrote the file: %v", err)
	}
}
