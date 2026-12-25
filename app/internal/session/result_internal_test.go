package session

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"patrol/internal/cmux"
)

// writeLog puts the transcript of c on disk.
func writeLog(t *testing.T, m *Sessions, c *Conversation) {
	t.Helper()

	log := m.Transcript(&Session{Kind: KindChat, ClaudeID: c.ClaudeID, Profile: c.Profile, Cwd: c.Cwd})
	if err := os.MkdirAll(filepath.Dir(log), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(log, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestContinueChat(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name    string
		row     *Session
		log     bool
		focused string // the workspace it shows
		resumed string // the session that resumes the conversation, "new" for a chat of its own
		err     error
	}{
		{name: "running chat", row: &Session{Name: "chat-a", Kind: KindChat, State: StateRunning, Workspace: "ws:a", Surface: "s1"}, log: true,
			focused: "ws:a"},
		{name: "parked chat", row: &Session{Name: "chat-a", Kind: KindChat, State: StateParked}, log: true, resumed: "chat-a"},
		{name: "ended check", row: &Session{Name: "rollout:x:prod:v1", Kind: KindRollout, State: StateEnded}, log: true, resumed: "new"},
		{name: "no transcript", row: &Session{Name: "chat-a", Kind: KindChat, State: StateParked}, err: ErrNoConversation},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			f := taskChatFake(t)
			f.m.transcripts = t.TempDir()

			var shown string

			f.m.show = func(_ context.Context, ws string) ([]cmux.Surface, error) {
				shown = ws

				return nil, nil
			}
			f.m.focusTab = func(context.Context, string, string) error { return nil }

			c := &Conversation{ClaudeID: "conv-9", Cwd: f.m.paths.Root}
			tc.row.ClaudeID, tc.row.Cwd = c.ClaudeID, c.Cwd

			if err := f.m.Put(t.Context(), tc.row); err != nil {
				t.Fatal(err)
			}

			if tc.log {
				writeLog(t, f.m, c)
			}

			err := f.m.ContinueChat(t.Context(), c, "deep: keeper #1")
			if !errors.Is(err, tc.err) && !errors.Is(err, ErrStart) || tc.err == nil && err != nil && !errors.Is(err, ErrStart) {
				t.Fatalf("error %v, want %v", err, tc.err)
			}

			if shown != tc.focused {
				t.Errorf("focused %q, want %q", shown, tc.focused)
			}

			wantResumed(t, f, tc.row.Name, tc.resumed)
		})
	}
}

// wantResumed expects the one launch script to resume conv-9 in the session want: "new" is any but row, "" none.
func wantResumed(t *testing.T, f *fake, row, want string) {
	t.Helper()

	scripts, err := filepath.Glob(filepath.Join(f.m.paths.Run, "launch", "*.zsh"))
	if err != nil {
		t.Fatal(err)
	}

	if want == "" {
		if len(scripts) != 0 {
			t.Errorf("launched %v", scripts)
		}

		return
	}

	if len(scripts) != 1 {
		t.Fatalf("launch scripts %v, want one", scripts)
	}

	name := strings.TrimSuffix(filepath.Base(scripts[0]), ".zsh")
	if (want == "new") == (name == row) {
		t.Errorf("launched %s, want %s", name, want)
	}

	if line := launchLine(t, f, name); !strings.Contains(line, "'--resume' 'conv-9'") {
		t.Errorf("the launch does not resume conv-9:\n%s", line)
	}
}

func TestReportConversations(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	f := newFake(t)
	f.m.transcripts = t.TempDir()

	keep := func(id string) Conversation {
		t.Helper()

		s := &Session{Name: "chat-" + id, Kind: KindChat, ClaudeID: id, Cwd: f.m.paths.Root}
		if err := f.m.KeepReport(ctx, "queue-lag", s); err != nil {
			t.Fatal(err)
		}

		return Conversation{ClaudeID: id, Profile: f.m.profiles.Route(s), Cwd: s.Cwd}
	}

	if err := f.m.KeepReport(ctx, "queue-lag", &Session{Name: "chat-x"}); err == nil {
		t.Error("a session without a conversation is kept")
	}

	keep("conv-1")
	second := keep("conv-2")

	if _, ok, err := f.m.ReportConversation(ctx, "queue-lag"); err != nil || ok {
		t.Errorf("a conversation without a transcript: %v, %v", ok, err)
	}

	writeLog(t, f.m, &second)

	if got, ok, err := f.m.ReportConversation(ctx, "queue-lag"); err != nil || !ok || got != second {
		t.Errorf("kept %+v %v %v, want %+v", got, ok, err, second)
	}
}
