package session

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"patrol/internal/launch"
)

func TestDrifts(t *testing.T) {
	t.Parallel()

	dir, other := t.TempDir(), t.TempDir()
	link := filepath.Join(t.TempDir(), "link")

	if err := os.Symlink(dir, link); err != nil {
		t.Fatal(err)
	}

	want := launch.Facts{Cwd: dir, Agent: "coder", Model: "opus", Effort: "high", Mode: "auto"}

	for name, c := range map[string]struct {
		want, got launch.Facts
		drift     []Drift
	}{
		"equal":            {want, want, nil},
		"missing field":    {want, launch.Facts{Cwd: dir}, nil},
		"alias":            {want, launch.Facts{Model: "claude-opus-5-5[1m]"}, nil},
		"full id wanted":   {launch.Facts{Model: "claude-opus-5-5"}, launch.Facts{Model: "opus"}, nil},
		"other model":      {want, launch.Facts{Model: "claude-sonnet-5-5"}, []Drift{{"model", "opus", "claude-sonnet-5-5"}}},
		"symlinked cwd":    {want, launch.Facts{Cwd: link + "/"}, nil},
		"other cwd":        {want, launch.Facts{Cwd: other}, []Drift{{"cwd", dir, other}}},
		"expected empty":   {launch.Facts{}, launch.Facts{Agent: "lead", Mode: "default"}, nil},
		"other mode":       {want, launch.Facts{Mode: "default"}, []Drift{{"permission_mode", "auto", "default"}}},
		"other agent":      {want, launch.Facts{Agent: "lead"}, []Drift{{"agent_type", "coder", "lead"}}},
		"other effort":     {want, launch.Facts{Effort: "low"}, []Drift{{"effort", "high", "low"}}},
		"two fields wrong": {want, launch.Facts{Model: "haiku", Mode: "plan"}, []Drift{{"model", "opus", "haiku"}, {"permission_mode", "auto", "plan"}}},
	} {
		if got := Drifts(&c.want, &c.got); !slices.Equal(got, c.drift) {
			t.Errorf("%s: drifts %+v, want %+v", name, got, c.drift)
		}
	}
}

func TestAuditStart(t *testing.T) {
	t.Parallel()

	launched := []string{"claude", "-p", "--agent", "coder", "--model", "opus", "--effort", "high", "--permission-mode", "auto"}

	for name, c := range map[string]struct {
		source  string
		noted   bool
		resume  []string // a later launch of the same conversation
		chat    bool     // a later conversation NoteConversation records
		twice   bool     // a second start reports got again
		got     launch.Facts
		drifts  int
		reports bool
	}{
		"startup same facts twice": {source: startStartup, noted: true, twice: true,
			got: launch.Facts{Mode: "default", Model: "claude-opus-5-5"}, reports: true},
		"resume after NoteConversation": {source: startResume, noted: true, chat: true,
			got: launch.Facts{Mode: "default", Model: "claude-sonnet-5-5"}, reports: true},
		"clear":            {source: "clear", noted: true, got: launch.Facts{Model: "haiku"}},
		"compact":          {source: "compact", noted: true, got: launch.Facts{Model: "haiku"}},
		"resume new model": {source: startResume, noted: true, resume: []string{"claude", "--model", "sonnet"}, got: launch.Facts{Model: "claude-sonnet-5-5"}, reports: true},
		"startup other mode": {source: startStartup, noted: true, got: launch.Facts{Mode: "default", Model: "claude-opus-5-5"},
			drifts: 1, reports: true},
		"no launch row": {source: startStartup, got: launch.Facts{Mode: "default"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			m := newSessions(t)
			ctx := t.Context()
			s := &Session{Name: "item:1:coder:1", Kind: KindStep, Cwd: t.TempDir(), ClaudeID: "c1"}

			if c.noted {
				noteConversations(t, m, s, launched, c.resume, c.chat)
			}

			if c.twice {
				if _, err := m.AuditStart(ctx, s, c.source, &c.got); err != nil {
					t.Fatal(err)
				}
			}

			drifts, err := m.AuditStart(ctx, s, c.source, &c.got)
			if err != nil || len(drifts) != c.drifts {
				t.Fatalf("drifts %+v, %v; want %d", drifts, err, c.drifts)
			}

			l, _, err := m.Launches().Of(ctx, s.Name, s.ClaudeID)
			if err != nil {
				t.Fatal(err)
			}

			if stored := l.Reported == c.got; stored != c.reports {
				t.Errorf("reported %+v, stored %t, want %t", l.Reported, stored, c.reports)
			}
		})
	}
}

// noteConversations notes s launched on argv, then resumed on resume (nil: not), then, with chat, a new conversation.
func noteConversations(t *testing.T, m *Sessions, s *Session, argv, resume []string, chat bool) {
	t.Helper()

	ctx := t.Context()
	m.noteLaunch(ctx, s, argv, "")

	if resume != nil {
		m.noteLaunch(ctx, s, resume, "")
	}

	if chat {
		s.ClaudeID = "c2"
		if err := m.NoteConversation(ctx, s); err != nil {
			t.Fatal(err)
		}
	}
}
