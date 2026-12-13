package session

import (
	"bytes"
	"context"
	"errors"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// handInFake is a fake with the chat name's row running, its claude gone, and hand_in set to how.
func handInFake(t *testing.T, name, task, how string) *fake {
	t.Helper()

	f := taskChatFake(t)
	f.put(t, Session{Name: name, Kind: KindChat, Task: task, ClaudeID: "cid", Cwd: f.m.paths.Root, HandIn: how}, false, false)

	return f
}

func TestHandInResumesChatHeadless(t *testing.T) {
	t.Parallel()

	f := handInFake(t, "chat-agent-renovator", "", HandInRun)
	f.m.transcripts = t.TempDir()

	log := f.m.Transcript(&Session{ClaudeID: "cid", Cwd: f.m.paths.Root})

	if err := os.MkdirAll(filepath.Dir(log), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(log, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	var (
		args      []string
		prompt    string
		during    State
		workspace string
		id        string
	)

	f.m.HandInSchema = func(_ context.Context, agent string) string { return `{"agent":"` + agent + `"}` }
	f.m.runHandIn = func(ctx context.Context, s *Session, a []string, p string, out io.Writer) error {
		args, prompt, workspace, id = a, p, s.Workspace, s.ClaudeID
		cur, _ := f.m.Get(ctx, s.Name)
		during = cur.State

		return f.m.ExecTo(ctx, s, []string{"sh", "-c", "echo answered", "sh"}, p, out)
	}

	var out bytes.Buffer

	if err := f.m.HandIn(t.Context(), "chat-agent-renovator", &out); err != nil {
		t.Fatal(err)
	}

	if args[0] != "claude" || args[1] != "-p" || !slices.Contains(args, "--permission-mode") || prompt != handInAgentText ||
		!slices.Contains(args, `{"agent":"renovator"}`) || out.String() != "answered\n" {
		t.Errorf("argv %q, prompt %q, output %q", args, prompt, out.String())
	}

	if during != StateRunning || workspace != "" || id != "cid" {
		t.Errorf("during the run the row is %s, workspace %q, conversation %q", during, workspace, id)
	}

	if s, _ := f.m.Get(t.Context(), "chat-agent-renovator"); s.State != StateEnded {
		t.Errorf("after the run the row is %s", s.State)
	}
}

func TestHandInSkipsStoppedRow(t *testing.T) {
	t.Parallel()

	for name, how := range map[string]string{"chat-agent-renovator": HandInSkip, "chat-K-1": ""} {
		f := handInFake(t, name, "", how)
		f.m.runHandIn = func(context.Context, *Session, []string, string, io.Writer) error {
			t.Error("a hand-in ran")

			return nil
		}

		if err := f.m.HandIn(t.Context(), name, io.Discard); !errors.Is(err, ErrNoHandIn) {
			t.Errorf("%s with hand_in %q: %v, want ErrNoHandIn", name, how, err)
		}
	}

	f := handInFake(t, "chat-agent-renovator", "", HandInRun)
	if err := f.m.Stop(t.Context(), "chat-agent-renovator"); err != nil {
		t.Fatal(err)
	}

	if err := f.m.HandIn(t.Context(), "chat-agent-renovator", io.Discard); !errors.Is(err, ErrNoHandIn) {
		t.Errorf("a stopped row: %v, want ErrNoHandIn", err)
	}
}

func TestHandInArgsByChatKind(t *testing.T) {
	t.Parallel()

	f := taskChatFake(t)
	f.m.HandInSchema = func(context.Context, string) string { return `{"type":"object"}` }

	// The research chat's settings deny the whole agents dir, an agent chat's only the other agents' folders.
	for name, wholeDir := range map[string]bool{"chat-agent-designer": false, "chat-K-1": true} {
		args, schema, err := f.m.handInArgs(t.Context(), &Session{Name: name, Kind: KindChat})
		if err != nil {
			t.Fatal(err)
		}

		line := strings.Join(args, " ")

		if (schema != "") == wholeDir || slices.Contains(args, "--json-schema") == wholeDir {
			t.Errorf("%s: an answer schema on the agent chat only: %s", name, line)
		}

		if strings.Contains(line, " --agent designer ") != !wholeDir || strings.Contains(line, "--agent") != !wholeDir {
			t.Errorf("%s: --agent of its agent only on the agent chat: %s", name, line)
		}

		if args[1] != "-p" || strings.Contains(line, "browser repl") || !strings.Contains(line, " -n "+name+" ") {
			t.Errorf("%s: argv is not a headless chat without a browser", name)
		}

		if strings.Contains(line, "_work/team/**)") != wholeDir {
			t.Errorf("%s: wrong role settings, whole agents dir denied: %t", name, !wholeDir)
		}
	}
}

func TestHandInArgsMCP(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		name, chat string
		designer   []string
		want       []string
	}{
		{"research chat", "chat-K-1", nil, []string{"jira"}},
		{"agent chat", "chat-agent-designer", nil, nil},
		{"agent chat with mcp", "chat-agent-designer", []string{"docs"}, []string{"docs"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			f := taskChatFake(t)
			f.m.models = testModels()
			f.m.models.Chat.MCP = []string{"jira"}

			a := f.m.models.Agents["designer"]
			a.MCP = c.designer
			f.m.models.Agents["designer"] = a
			writeMCPJSON(t, f.m.paths.Root)

			args, _, err := f.m.handInArgs(t.Context(), &Session{Name: c.chat, Kind: KindChat})
			if err != nil {
				t.Fatal(err)
			}

			if !slices.Contains(args, "--strict-mcp-config") {
				t.Errorf("no --strict-mcp-config in %v", args)
			}

			got := slices.Sorted(maps.Keys(mcpServers(t, args)))
			if !slices.Equal(got, c.want) {
				t.Errorf("mcp servers %v, want %v", got, c.want)
			}
		})
	}
}

func TestStartResetsHandIn(t *testing.T) {
	t.Parallel()

	f := taskChatFake(t)
	ctx := t.Context()

	s := &Session{Name: "chat-K-1", Kind: KindChat, Task: "K-1", State: StateEnded, HandIn: HandInRun}
	if err := f.m.Put(ctx, s); err != nil {
		t.Fatal(err)
	}

	if got, _ := f.m.Get(ctx, "chat-K-1"); got.HandIn != HandInRun {
		t.Fatalf("hand_in %q after Put", got.HandIn)
	}

	if err := f.m.SkipHandIn(ctx, "chat-K-1"); err != nil {
		t.Fatal(err)
	}

	if got, _ := f.m.Get(ctx, "chat-K-1"); got.HandIn != HandInSkip {
		t.Errorf("hand_in %q after SkipHandIn", got.HandIn)
	}

	f.m.transcripts = t.TempDir()

	if err := f.m.OpenTaskChat(ctx, "K-1", "", ChatPick{}); err != nil && !errors.Is(err, ErrStart) {
		t.Fatal(err)
	}

	if got, _ := f.m.Get(ctx, "chat-K-1"); got.HandIn != "" {
		t.Errorf("hand_in %q after Start", got.HandIn)
	}
}

func TestStartHandInMarksRow(t *testing.T) {
	t.Parallel()

	f := handInFake(t, "chat-K-1", "K-1", "")

	var gotName, gotHow string

	f.m.SetHandInStarter(func(name, how string) error {
		gotName, gotHow = name, how

		return nil
	})

	if err := f.m.StartHandIn(t.Context(), "chat-K-1", "exited"); err != nil {
		t.Fatal(err)
	}

	s, _ := f.m.Get(t.Context(), "chat-K-1")
	if gotName != "chat-K-1" || gotHow != "exited" || s.HandIn != HandInRun || s.State != StateRunning || s.StartedAt <= 1 {
		t.Errorf("started %q %q, row %+v", gotName, gotHow, s)
	}
}
