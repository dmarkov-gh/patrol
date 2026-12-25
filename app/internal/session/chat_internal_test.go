package session

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"patrol/internal/cmux"
	"patrol/internal/tracker"
)

// taskChatFake is a fake whose cmux opens a workspace, with the settings file the launch reads in place.
func taskChatFake(t *testing.T) *fake {
	t.Helper()

	f := newFake(t)
	f.m.create = func(context.Context, *cmux.NewWorkspace) (string, error) { return "ws:1", nil }
	f.m.surfaces = func(context.Context, string) ([]cmux.Surface, error) { return nil, nil }

	if err := os.MkdirAll(filepath.Join(f.m.paths.Root, ".claude"), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(f.m.paths.Root, ".claude", "settings.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}

	return f
}

// launchLine is the argv line of the launch script of the named session.
func launchLine(t *testing.T, f *fake, name string) string {
	t.Helper()

	b, err := os.ReadFile(filepath.Join(f.m.paths.Run, "launch", name+".zsh"))
	if err != nil {
		t.Fatal(err)
	}

	return string(b)
}

const projectMCP = `{"mcpServers": {
  "jira": {"type": "http", "url": "https://jira.example/mcp", "headersHelper": "echo"},
  "docs": {"type": "stdio", "command": "docs-server"},
  "browser": {"type": "stdio", "command": "cmux"}}}`

func writeMCPJSON(t *testing.T, root string) {
	t.Helper()

	if err := os.WriteFile(filepath.Join(root, ".mcp.json"), []byte(projectMCP), 0o600); err != nil {
		t.Fatal(err)
	}
}

// mcpServers decodes the --mcp-config value of args, nil without one.
func mcpServers(t *testing.T, args []string) map[string]json.RawMessage {
	t.Helper()

	i := slices.Index(args, "--mcp-config")
	if i < 0 {
		return nil
	}

	var doc map[string]map[string]json.RawMessage
	if err := json.Unmarshal([]byte(args[i+1]), &doc); err != nil {
		t.Fatal(err)
	}

	return doc["mcpServers"]
}

func TestMCPArgs(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeMCPJSON(t, root)

	for _, c := range []struct {
		name    string
		servers []string
		browser string
		want    []string // the servers of the --mcp-config, none without one
	}{
		{"nothing listed", nil, "", nil},
		{"listed", []string{"jira"}, "", []string{"jira"}},
		{"browser merged", []string{"docs"}, "step-1", []string{"browser", "docs"}},
		{"browser alone", nil, "step-1", []string{"browser"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			args, err := LaunchMCP(root, &LaunchSpec{Servers: c.servers, Browser: c.browser})
			if err != nil || args[0] != "--strict-mcp-config" {
				t.Fatalf("%v, %v", args, err)
			}

			got := mcpServers(t, args)
			if len(got) != len(c.want) || len(args) != 1+2*min(1, len(c.want)) {
				t.Fatalf("servers %v, want %v", got, c.want)
			}

			for _, name := range c.want {
				if got[name] == nil {
					t.Errorf("no %s in %v", name, got)
				}
			}
		})
	}
}

func TestMCPArgsEntries(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeMCPJSON(t, root)

	args, err := LaunchMCP(root, &LaunchSpec{Servers: []string{"jira"}, Browser: "step-1"})
	if err != nil {
		t.Fatal(err)
	}

	got := mcpServers(t, args)
	if !strings.Contains(string(got["jira"]), `"headersHelper":"echo"`) || !strings.Contains(string(got["browser"]), "--session step-1") {
		t.Errorf("entries %s", got)
	}
}

func TestMCPArgsInBrowserDir(t *testing.T) {
	t.Parallel()

	script := func(args []string) string {
		var entry struct {
			Args []string `json:"args"`
		}
		if err := json.Unmarshal(mcpServers(t, args)["browser"], &entry); err != nil || len(entry.Args) != 2 {
			t.Fatalf("browser entry %v, %v", entry, err)
		}

		return entry.Args[1]
	}

	dir := "/work/it's a dir/shots"

	args, err := LaunchMCP(t.TempDir(), &LaunchSpec{Browser: "step-1", BrowserDir: dir})
	if err != nil {
		t.Fatal(err)
	}

	if got, want := script(args), `cd '/work/it'\''s a dir/shots' && exec cmux browser repl mcp --session step-1`; got != want {
		t.Errorf("script %q, want %q", got, want)
	}

	args, err = LaunchMCP(t.TempDir(), &LaunchSpec{Browser: "step-1"})
	if err != nil {
		t.Fatal(err)
	}

	if got := script(args); !strings.HasPrefix(got, `cd "$TMPDIR" && exec`) {
		t.Errorf("empty dir script %q", got)
	}

	args, err = LaunchMCP(t.TempDir(), &LaunchSpec{Browser: "step-1", BrowserWorkspace: "ws-b"})
	if err != nil {
		t.Fatal(err)
	}

	if got := script(args); !strings.HasSuffix(got, " --workspace ws-b") {
		t.Errorf("workspace script %q", got)
	}
}

func TestMCPArgsRefuses(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeMCPJSON(t, root)

	if _, err := LaunchMCP(root, &LaunchSpec{Servers: []string{"nope"}}); err == nil || !strings.Contains(err.Error(), `"nope"`) {
		t.Errorf("unknown server: %v", err)
	}

	if _, err := LaunchMCP(t.TempDir(), &LaunchSpec{Servers: []string{"jira"}}); err == nil {
		t.Error("a missing .mcp.json passed")
	}
}

func TestAgentBrowser(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	dir := filepath.Join(root, ".claude", "agents")

	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}

	for name, tools := range map[string]string{"seer": "Read, mcp__browser__*, StructuredOutput", "plain": "Read, Bash"} {
		body := "---\nname: " + name + "\ntools: " + tools + "\n---\nbody\n"
		if err := os.WriteFile(filepath.Join(dir, name+".md"), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	for agent, want := range map[string]bool{"seer": true, "plain": false, "absent": false} {
		if got := AgentBrowser(root, agent); got != want {
			t.Errorf("%s: %t, want %t", agent, got, want)
		}
	}
}

func TestResumeRefusesNonChat(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	f := newFake(t)
	launched := false
	f.m.create = func(context.Context, *cmux.NewWorkspace) (string, error) {
		launched = true

		return "", errCmux
	}

	if err := f.m.Put(ctx, &Session{Name: "rollout:svc:env:ref", Kind: KindRollout, Cwd: t.TempDir(), State: StateEnded}); err != nil {
		t.Fatal(err)
	}

	if err := f.m.Resume(ctx, "rollout:svc:env:ref"); !errors.Is(err, ErrStart) {
		t.Fatalf("Resume of a rollout check: error %v, want %v", err, ErrStart)
	}

	if launched {
		t.Error("Resume of a rollout check launched a session")
	}
}

func TestFailedChatsInOneMinuteEnd(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	f := taskChatFake(t)
	f.m.now = func() time.Time { return time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC) }

	n := 0
	f.m.create = func(context.Context, *cmux.NewWorkspace) (string, error) {
		n++

		if n == 1 {
			return "", errCmux
		}

		return "ws:1", nil
	}

	for _, want := range []error{errCmux, ErrStart} {
		if _, err := f.m.NewChat(ctx, ChatPick{}, ""); !errors.Is(err, want) {
			t.Fatalf("launch: %v, want %v", err, want)
		}
	}

	got, err := f.m.List(ctx, `state = ?`, StateEnded)
	if err != nil {
		t.Fatal(err)
	}

	assertChats(t, got, "chat-0102-0304", "chat-0102-0304-2")
}

func TestNewChatExitsAtOnce(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	f := taskChatFake(t)
	f.m.now = func() time.Time { return time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC) }
	f.m.waits.Settle = time.Minute

	const name = "chat-0102-0304"

	pid := fakeClaude(t)
	f.m.create = func(ctx context.Context, _ *cmux.NewWorkspace) (string, error) {
		return "ws:1", f.m.Started(ctx, name, pid)
	}
	// The claude Start saw is gone by the first look after it.
	f.m.alive = func(*Session) bool {
		if err := f.m.Set(ctx, name, map[string]any{colPID: 0}); err != nil {
			t.Error(err)
		}

		return false
	}

	if _, err := f.m.NewChat(ctx, ChatPick{}, "-x"); !errors.Is(err, ErrStart) {
		t.Fatalf("launch: %v, want %v", err, ErrStart)
	}

	got, err := f.m.Get(ctx, name)
	if err != nil || got == nil || got.State != StateEnded {
		t.Fatalf("row %+v, %v", got, err)
	}
}

func assertChats(t *testing.T, got []Session, want ...string) {
	t.Helper()

	names := map[string]bool{}

	for i := range got {
		names[got[i].Name] = true

		if got[i].Kind != KindChat {
			t.Errorf("%s kind %q, want %q", got[i].Name, got[i].Kind, KindChat)
		}
	}

	for _, w := range want {
		if !names[w] {
			t.Errorf("chat %s not listed; got %v", w, names)
		}
	}
}

func TestIsChat(t *testing.T) {
	t.Parallel()

	for name, want := range map[string]bool{
		"chat-1":          true,
		"scratch-1":       false,
		"NOTASK-chat-fix": false,
		"DEMO-1":          false,
	} {
		if got := IsChat(name); got != want {
			t.Errorf("IsChat(%q) = %v, want %v", name, got, want)
		}
	}
}

func TestRetitleChat(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	f := newFake(t)

	if err := f.m.Put(ctx, &Session{Name: "chat-1", Kind: KindChat, State: StateRunning, Cwd: t.TempDir(), Title: "new chat"}); err != nil {
		t.Fatal(err)
	}

	if err := f.m.Retitle(ctx, "chat-1", "research: s"); err != nil {
		t.Fatal(err)
	}

	if err := f.m.Park(ctx, "chat-1"); err != nil {
		t.Fatal(err)
	}

	s, err := f.m.Get(ctx, "chat-1")
	if err != nil || s == nil || s.Title != "research: s" || s.State != StateParked {
		t.Errorf("after park: %+v, %v", s, err)
	}

	if err = f.m.Retitle(ctx, "KEY:repo", "x"); !errors.Is(err, ErrStart) {
		t.Errorf("Retitle of a missing chat: %v", err)
	}
}

func TestRetitleAndParkBesideBridge(t *testing.T) {
	t.Parallel()

	ctx, log := patrolCmux(t)
	f := newFake(t)

	if err := f.m.Put(ctx, &Session{Name: "chat-1", Kind: KindChat, State: StateRunning, Workspace: "P", Surface: "mine"}); err != nil {
		t.Fatal(err)
	}

	if err := f.m.Retitle(ctx, "chat-1", "research: s"); err != nil {
		t.Fatal(err)
	}

	if err := f.m.Park(ctx, "chat-1"); err != nil {
		t.Fatal(err)
	}

	calls, _ := os.ReadFile(log)
	if !slices.Contains(strings.Split(string(calls), "\n"), "rename-tab --workspace P --surface mine research: s") ||
		strings.Contains(string(calls), "--action rename") {
		t.Errorf("calls: %s", calls)
	}

	if s, err := f.m.Get(ctx, "chat-1"); err != nil || s.Title != "research: s" || s.State != StateParked {
		t.Errorf("after park: %+v, %v", s, err)
	}
}

func TestResumeParkedChat(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	f := newFake(t)
	launched := false
	f.m.create = func(context.Context, *cmux.NewWorkspace) (string, error) {
		launched = true

		return "", errCmux
	}

	if err := os.MkdirAll(filepath.Join(f.m.paths.Root, ".claude"), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(f.m.paths.Root, ".claude", "settings.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := f.m.Put(ctx, &Session{Name: "chat-1", Kind: KindChat, State: StateParked, Cwd: t.TempDir()}); err != nil {
		t.Fatal(err)
	}

	if err := f.m.Resume(ctx, "chat-1"); !errors.Is(err, errCmux) {
		t.Fatalf("Resume of a parked chat: error %v, want %v", err, errCmux)
	}

	if !launched {
		t.Error("Resume of a parked chat did not launch")
	}
}

func TestPutHeldByRival(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	f := newFake(t)
	planner := &Session{Name: "K-1", Kind: KindPlanner, Task: "K-1", State: StateRunning, Cwd: t.TempDir()}
	chat := &Session{Name: "chat-K-1", Kind: KindChat, Task: "K-1", State: StateRunning, Cwd: t.TempDir()}

	if err := f.m.Put(ctx, planner); err != nil {
		t.Fatal(err)
	}

	if err := f.m.Put(ctx, chat); !errors.Is(err, ErrHeld) {
		t.Fatalf("a chat beside a running planner: %v, want ErrHeld", err)
	}

	if got, err := f.m.Get(ctx, chat.Name); err != nil || got != nil {
		t.Fatalf("the refused chat left a row: %+v, %v", got, err)
	}

	planner.State = StateEnded
	if err := f.m.Put(ctx, planner); err != nil {
		t.Fatal(err)
	}

	if err := f.m.Put(ctx, chat); err != nil {
		t.Fatalf("a chat beside an ended planner: %v", err)
	}

	planner.State = StateRunning
	if err := f.m.Put(ctx, planner); !errors.Is(err, ErrHeld) {
		t.Fatalf("a planner beside a running chat: %v, want ErrHeld", err)
	}

	if got, err := f.m.Get(ctx, planner.Name); err != nil || got == nil || got.State != StateEnded {
		t.Fatalf("the refused planner changed its row: %+v, %v", got, err)
	}

	// Other tasks' sessions and a chat without a task have no rival.
	other := &Session{Name: "K-2", Kind: KindPlanner, Task: "K-2", State: StateRunning, Cwd: t.TempDir()}
	plain := &Session{Name: "chat-1", Kind: KindChat, State: StateRunning, Cwd: t.TempDir()}

	for _, s := range []*Session{other, plain} {
		if err := f.m.Put(ctx, s); err != nil {
			t.Errorf("%s: %v", s.Name, err)
		}
	}
}

// checkChatMCP: a chat launch is strict and holds a --mcp-config only for a browser or a listed jira server.
func checkChatMCP(t *testing.T, line string, browser, listed bool) {
	t.Helper()

	if !strings.Contains(line, "'--strict-mcp-config'") {
		t.Errorf("no --strict-mcp-config in the launch\n%s", line)
	}

	if has := strings.Contains(line, "'--mcp-config'"); has != (browser || listed) {
		t.Errorf("--mcp-config in the launch: %t, want %t\n%s", has, browser || listed, line)
	}

	if has := strings.Contains(line, `"jira"`); has != listed {
		t.Errorf("jira server in the launch: %t, want %t\n%s", has, listed, line)
	}
}

func TestOpenTaskChatArgs(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		name    string
		browser Browser
		mcp     bool
	}{
		{"default", "", false},
		{"none", BrowserNone, false},
		{"chrome", BrowserChrome, false},
		{"cmux", BrowserCmux, false},
		{"listed", BrowserNone, true},
		{"listed with cmux", BrowserCmux, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			ctx := t.Context()
			f := taskChatFake(t)

			if c.mcp {
				f.m.models = testModels()
				f.m.models.Chat.MCP = []string{"jira"}
				writeMCPJSON(t, f.m.paths.Root)
			}

			err := f.m.OpenTaskChat(ctx, "K-1", "/task-chat K-1", ChatPick{Browser: c.browser})
			if err != nil && !errors.Is(err, ErrStart) {
				t.Fatal(err)
			}

			line := launchLine(t, f, "chat-K-1")
			chrome, repl := c.browser == BrowserChrome, c.browser == BrowserCmux

			if has := strings.Contains(line, "'--chrome'"); has != chrome {
				t.Errorf("--chrome in the launch: %t, want %t\n%s", has, chrome, line)
			}

			checkChatMCP(t, line, repl, c.mcp)

			if has := strings.Contains(line, "mcp__browser__*'"); has == repl {
				t.Errorf("browser tools off in the launch: %t, want %t\n%s", has, !repl, line)
			}

			s, err := f.m.Get(ctx, "chat-K-1")
			if err != nil || s == nil {
				t.Fatalf("row: %+v, %v", s, err)
			}

			if s.Kind != KindChat || s.Task != "K-1" || s.Title != "K-1" || s.Profile != RouteWork ||
				s.Chrome != chrome || s.Browser != repl {
				t.Errorf("row %+v", s)
			}
		})
	}
}

func TestNewChatMCP(t *testing.T) {
	t.Parallel()

	f := taskChatFake(t)
	f.m.models = testModels()
	f.m.models.Chat.MCP = []string{"jira"}
	writeMCPJSON(t, f.m.paths.Root)

	name, err := f.m.NewChat(t.Context(), ChatPick{}, "")
	if err != nil && !errors.Is(err, ErrStart) {
		t.Fatal(err)
	}

	checkChatMCP(t, launchLine(t, f, name), false, true)
}

func TestChatPickArgs(t *testing.T) {
	t.Parallel()

	pick := tracker.Tier{Model: "opus", Effort: "high"}

	for _, c := range []struct {
		name    string
		task    bool
		pick    ChatPick
		model   string
		chrome  bool
		browser bool
	}{
		{"new default", false, ChatPick{}, "sonnet", false, true},
		{"new none", false, ChatPick{Browser: BrowserNone}, "sonnet", false, false},
		{"new chrome", false, ChatPick{Browser: BrowserChrome}, "sonnet", true, false},
		{"new picked", false, ChatPick{Tier: pick}, "opus", false, true},
		{"task picked", true, ChatPick{Tier: pick}, "opus", false, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			f := taskChatFake(t)

			var (
				name string
				err  error
			)

			if c.task {
				name, err = "chat-K-1", f.m.OpenTaskChat(t.Context(), "K-1", "", c.pick)
			} else {
				name, err = f.m.NewChat(t.Context(), c.pick, "")
			}

			if err != nil && !errors.Is(err, ErrStart) {
				t.Fatal(err)
			}

			line := launchLine(t, f, name)

			if !strings.Contains(line, "'--model' '"+c.model+"'") {
				t.Errorf("model %s not in the launch\n%s", c.model, line)
			}

			if c.model == "opus" && !strings.Contains(line, "'--effort' 'high'") {
				t.Errorf("effort high not in the launch\n%s", line)
			}

			if has := strings.Contains(line, "'--chrome'"); has != c.chrome {
				t.Errorf("--chrome in the launch: %t, want %t\n%s", has, c.chrome, line)
			}

			if has := strings.Contains(line, "mcp__browser__*'"); has == c.browser {
				t.Errorf("browser tools off in the launch: %t, want %t\n%s", has, !c.browser, line)
			}
		})
	}

	f := taskChatFake(t)
	if err := f.m.OpenTaskChat(t.Context(), "K-1", "", ChatPick{Tier: tracker.Tier{Model: "gpt"}}); !errors.Is(err, ErrModels) {
		t.Errorf("a model off the ladder: %v, want ErrModels", err)
	}

	if _, err := ParseBrowser("firefox"); !errors.Is(err, ErrStart) {
		t.Errorf("ParseBrowser(firefox): %v", err)
	}
}

func TestOpenTaskChatResumes(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	f := taskChatFake(t)
	f.m.transcripts = t.TempDir()
	prev := &Session{Name: "chat-K-1", Kind: KindChat, Task: "K-1", State: StateEnded, Cwd: f.m.paths.Root, ClaudeID: "conv-9"}

	if err := f.m.Put(ctx, prev); err != nil {
		t.Fatal(err)
	}

	log := f.m.Transcript(prev)
	if err := os.MkdirAll(filepath.Dir(log), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(log, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := f.m.OpenTaskChat(ctx, "K-1", "/task-chat K-1", ChatPick{}); err != nil && !errors.Is(err, ErrStart) {
		t.Fatal(err)
	}

	if line := launchLine(t, f, "chat-K-1"); !strings.Contains(line, "'--resume' 'conv-9'") {
		t.Errorf("a reopen does not resume conv-9:\n%s", line)
	}
}

func TestViewsPage(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		name          string
		kind          Kind
		state         State
		browser, want bool
	}{
		{"chat-agent-designer", KindChat, StateRunning, true, true},
		{"chat-agent-renovator", KindChat, StateRunning, true, true},
		{"chat-agent-designer", KindChat, StateRunning, false, false},
		{"chat-agent-designer", KindChat, StateEnded, true, false},
		{"chat-agent-coder", KindChat, StateRunning, true, false},
		{"chat-agent-unknown", KindChat, StateRunning, true, false},
		{"chat-1107-2120", KindChat, StateRunning, true, false},
		{"chat-DEMO-1", KindChat, StateRunning, true, false},
		{"item:5:designer:2", KindStep, StateRunning, true, false},
	} {
		s := Session{Name: c.name, Kind: c.kind, State: c.state, Browser: c.browser}
		if got := s.ViewsPage(); got != c.want {
			t.Errorf("%+v: views the page %v", c, got)
		}
	}
}

func TestAgentChatName(t *testing.T) {
	t.Parallel()

	if got := AgentChatName("renovator"); got != "chat-agent-renovator" {
		t.Errorf("AgentChatName = %q", got)
	}

	for name, want := range map[string]string{"chat-agent-renovator": "renovator", "chat-agent-": "", "chat-K-1": "", "chat-0102-1504": "",
		"renovator": ""} {
		if got, ok := AgentChatOf(name); got != want || ok != (want != "") {
			t.Errorf("AgentChatOf(%q) = %q, %t", name, got, ok)
		}
	}
}

// openedAgentChat is a fake with the first open of the chat with the renovator done.
func openedAgentChat(t *testing.T, dir string) *fake {
	t.Helper()

	f := taskChatFake(t)
	f.m.transcripts = t.TempDir()

	if err := f.m.OpenAgentChat(t.Context(), "renovator", "/agent-chat renovator", dir, ChatScope{}, f.m.Models().Chat, false); err != nil && !errors.Is(err, ErrStart) {
		t.Fatal(err)
	}

	return f
}

func TestOpenAgentChatSketch(t *testing.T) {
	t.Parallel()

	f := taskChatFake(t)
	f.m.transcripts = t.TempDir()

	root := f.m.paths.Root
	ui := filepath.Join(root, "_work", "issues", "lanes", "s5", "ui")

	for _, d := range []string{ui, filepath.Join(root, "_work", "team", "designer"), filepath.Join(root, "docs")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	if err := f.m.OpenAgentChat(t.Context(), "designer", "/agent-chat designer", "", ChatScope{UI: ui}, f.m.Models().Chat, false); err != nil &&
		!errors.Is(err, ErrStart) {
		t.Fatal(err)
	}

	line := launchLine(t, f, "chat-agent-designer")
	if !strings.Contains(line, filepath.Join(root, "docs")) || strings.Contains(line, "Edit(//"+ui+"/**)") {
		t.Errorf("a sketch chat's launch does not keep its writes to the sketch's ui dir:\n%s", line)
	}
}

func TestOpenAgentChatWorktree(t *testing.T) {
	t.Parallel()

	f := taskChatFake(t)
	f.m.transcripts = t.TempDir()

	root := f.m.paths.Root
	tree := filepath.Join(root, "_work", "issues", "lanes", "s6")

	for _, d := range []string{filepath.Join(tree, "app"), filepath.Join(root, "_work", "team", "coder"), filepath.Join(root, "docs")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	if err := f.m.OpenAgentChat(t.Context(), "coder", "/agent-chat coder", "", ChatScope{Tree: tree}, f.m.Models().Chat, false); err != nil &&
		!errors.Is(err, ErrStart) {
		t.Fatal(err)
	}

	line := launchLine(t, f, "chat-agent-coder")
	if !strings.Contains(line, filepath.Join(root, "docs")) || strings.Contains(line, "Edit(/"+tree+"/**)") ||
		!strings.Contains(line, "Edit(/"+filepath.Join(tree, ".mcp.json")+")") {
		t.Errorf("a worktree chat's launch does not keep its writes to its worktree:\n%s", line)
	}

	if !strings.Contains(line, "mcp__browser__") {
		t.Errorf("a worktree chat without a browser keeps the browser tools:\n%s", line)
	}
}

func TestOpenAgentChatRepos(t *testing.T) {
	t.Parallel()

	f := taskChatFake(t)
	f.m.transcripts, f.m.paths.Repos = t.TempDir(), t.TempDir()
	f.m.profiles = &Profiles{Root: f.m.paths.Root, Repos: f.m.paths.Repos}

	tree := filepath.Join(f.m.paths.Repos, "x", ".claude", "worktrees", "c-1")
	for _, d := range []string{filepath.Join(tree, "app"), filepath.Join(f.m.paths.Repos, "other")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	if err := f.m.OpenAgentChat(t.Context(), "coder", "/agent-chat coder", "", ChatScope{Trees: []string{tree}}, f.m.Models().Chat, true); err != nil &&
		!errors.Is(err, ErrStart) {
		t.Fatal(err)
	}

	line := launchLine(t, f, "chat-agent-coder")

	for p, want := range map[string]bool{f.m.paths.Repos: false, tree: false, filepath.Join(f.m.paths.Repos, "other"): true,
		filepath.Join(tree, ".git"): true} {
		if strings.Contains(line, "Edit(/"+p+"/**)") != want {
			t.Errorf("a repos chat's launch locks %s: %t, want %t:\n%s", p, !want, want, line)
		}
	}

	s, err := f.m.Get(t.Context(), "chat-agent-coder")
	if err != nil || s == nil || s.Profile != RouteWork {
		t.Errorf("a repos chat runs on %+v, %v; want the work profile", s, err)
	}
}

func TestOpenAgentChatReposFolderProfile(t *testing.T) {
	t.Parallel()

	f := taskChatFake(t)
	f.m.transcripts, f.m.paths.Repos = t.TempDir(), t.TempDir()

	tree := filepath.Join(f.m.paths.Repos, "x", ".claude", "worktrees", "c-1")
	if err := os.MkdirAll(tree, 0o755); err != nil {
		t.Fatal(err)
	}

	f.m.profiles = &Profiles{Root: f.m.paths.Root, Repos: f.m.paths.Repos, Folders: []Folder{{Path: f.m.paths.Repos, Profile: RoutePatrol}}}

	if err := f.m.OpenAgentChat(t.Context(), "coder", "/agent-chat coder", "", ChatScope{Trees: []string{tree}}, f.m.Models().Chat, true); err != nil &&
		!errors.Is(err, ErrStart) {
		t.Fatal(err)
	}

	s, err := f.m.Get(t.Context(), "chat-agent-coder")
	if err != nil || s == nil || s.Profile != RoutePatrol {
		t.Errorf("a repos chat runs on %+v, %v; want the profile of its tree's folder, patrol", s, err)
	}
}

func TestOpenAgentChatRow(t *testing.T) {
	t.Parallel()

	f := openedAgentChat(t, "")

	s, err := f.m.Get(t.Context(), "chat-agent-renovator")
	if err != nil || s == nil {
		t.Fatalf("row: %+v, %v", s, err)
	}

	if s.Kind != KindChat || s.Task != "" || s.Title != "renovator" || s.Cwd != f.m.paths.Root || s.Profile != RoutePatrol {
		t.Errorf("row %+v", s)
	}
}

func TestOpenAgentChatLaunch(t *testing.T) {
	t.Parallel()

	line := launchLine(t, openedAgentChat(t, ""), "chat-agent-renovator")

	for _, off := range []string{"'--chrome'", "'--resume'", "cmux browser repl"} {
		if strings.Contains(line, off) {
			t.Errorf("a first open launches with %s:\n%s", off, line)
		}
	}

	if !strings.Contains(line, "'--agent' 'renovator'") {
		t.Errorf("the chat does not launch as its agent:\n%s", line)
	}

	if !strings.Contains(line, "_work/team/keeper") || strings.Contains(line, "_work/team/renovator") {
		t.Errorf("the lock does not lift the renovator's folder alone:\n%s", line)
	}

	if !strings.Contains(line, "mcp__browser__*'") {
		t.Errorf("browser tools stay on in the launch:\n%s", line)
	}
}

func TestOpenAgentChatBrowser(t *testing.T) {
	t.Parallel()

	f := openedAgentChat(t, "/work/team/renovator/runs/chat-7")
	line := launchLine(t, f, "chat-agent-renovator")

	if !strings.Contains(line, `cd '\''/work/team/renovator/runs/chat-7'\''`) || !strings.Contains(line, "exec cmux browser repl mcp") {
		t.Errorf("the browser server does not start in the run dir:\n%s", line)
	}

	if strings.Contains(line, "mcp__browser__*") {
		t.Errorf("browser tools are dropped in the launch:\n%s", line)
	}

	if s, err := f.m.Get(t.Context(), "chat-agent-renovator"); err != nil || s == nil || !s.Browser {
		t.Errorf("row without Browser: %+v, %v", s, err)
	}
}

func TestOpenAgentChatResumes(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	f := taskChatFake(t)
	f.m.transcripts = t.TempDir()

	prev := &Session{Name: "chat-agent-renovator", Kind: KindChat, State: StateEnded, Cwd: f.m.paths.Root, ClaudeID: "conv-3", Profile: RouteWork}
	if err := f.m.Put(ctx, prev); err != nil {
		t.Fatal(err)
	}

	log := f.m.Transcript(prev)
	if err := os.MkdirAll(filepath.Dir(log), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(log, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := f.m.OpenAgentChat(ctx, "renovator", "/agent-chat renovator", "", ChatScope{}, f.m.Models().Chat, false); err != nil && !errors.Is(err, ErrStart) {
		t.Fatal(err)
	}

	if line := launchLine(t, f, "chat-agent-renovator"); !strings.Contains(line, "'--resume' 'conv-3'") {
		t.Errorf("a reopen does not resume conv-3:\n%s", line)
	}

	if s, err := f.m.Get(ctx, "chat-agent-renovator"); err != nil || s == nil || s.Profile != RouteWork {
		t.Errorf("the reopened row lost its profile: %+v, %v", s, err)
	}
}

func TestOpenAgentChatPastContextSave(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	f := taskChatFake(t)
	f.m.transcripts = t.TempDir()

	prev := &Session{Name: "chat-agent-renovator", Kind: KindChat, State: StateEnded, Cwd: f.m.paths.Root, ClaudeID: "conv-3", Profile: RouteWork}
	if err := f.m.Put(ctx, prev); err != nil {
		t.Fatal(err)
	}

	log := f.m.Transcript(prev)
	if err := os.MkdirAll(filepath.Dir(log), 0o755); err != nil {
		t.Fatal(err)
	}

	full := `{"type":"assistant","message":{"usage":{"input_tokens":130000}}}` + "\n"
	if err := os.WriteFile(log, []byte(full), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := f.m.OpenAgentChat(ctx, "renovator", "/agent-chat renovator", "", ChatScope{}, f.m.Models().Chat, false); err != nil && !errors.Is(err, ErrStart) {
		t.Fatal(err)
	}

	if line := launchLine(t, f, "chat-agent-renovator"); strings.Contains(line, "--resume") {
		t.Errorf("a full conversation is resumed:\n%s", line)
	}

	if s, err := f.m.Get(ctx, "chat-agent-renovator"); err != nil || s == nil || s.ClaudeID == "conv-3" {
		t.Errorf("the new row kept conv-3: %+v, %v", s, err)
	}
}

func TestOpenAgentChatFresh(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	f := taskChatFake(t)
	f.m.transcripts = t.TempDir()

	prev := &Session{Name: "chat-agent-renovator", Kind: KindChat, State: StateEnded, Cwd: f.m.paths.Root, ClaudeID: "conv-3", Profile: RouteWork}
	if err := f.m.Put(ctx, prev); err != nil {
		t.Fatal(err)
	}

	log := f.m.Transcript(prev)
	if err := os.MkdirAll(filepath.Dir(log), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(log, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := f.m.OpenAgentChat(ctx, "renovator", "/agent-chat renovator", "", ChatScope{}, f.m.Models().Chat, true); err != nil && !errors.Is(err, ErrStart) {
		t.Fatal(err)
	}

	if line := launchLine(t, f, "chat-agent-renovator"); strings.Contains(line, "conv-3") {
		t.Errorf("a fresh open resumes conv-3:\n%s", line)
	}

	if s, err := f.m.Get(ctx, "chat-agent-renovator"); err != nil || s == nil || s.ClaudeID == "conv-3" {
		t.Errorf("the fresh row kept conv-3: %+v, %v", s, err)
	}
}

func TestAgentChatRefusesParkResume(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	f := taskChatFake(t)

	if err := f.m.Put(ctx, &Session{Name: "chat-agent-renovator", Kind: KindChat, State: StateEnded, Cwd: t.TempDir()}); err != nil {
		t.Fatal(err)
	}

	for what, fn := range map[string]func() error{
		"Park":    func() error { return f.m.Park(ctx, "chat-agent-renovator") },
		"Resume":  func() error { return f.m.Resume(ctx, "chat-agent-renovator") },
		"Retitle": func() error { return f.m.Retitle(ctx, "chat-agent-renovator", "x") },
	} {
		if err := fn(); !errors.Is(err, ErrStart) {
			t.Errorf("%s of an agent chat: %v, want ErrStart", what, err)
		}
	}

	if s, err := f.m.Get(ctx, "chat-agent-renovator"); err != nil || s == nil || s.State != StateEnded || s.Title != "" {
		t.Errorf("the refused chat changed: %+v, %v", s, err)
	}
}

func TestReviewChatName(t *testing.T) {
	t.Parallel()

	if got := ReviewChatName(12); got != "chat-review-12" {
		t.Errorf("ReviewChatName = %q", got)
	}

	if id, ok := ReviewChatOf("chat-review-12"); !ok || id != 12 {
		t.Errorf("ReviewChatOf = %d, %t", id, ok)
	}

	for _, name := range []string{"chat-agent-x", "chat-K-1", "chat-review-", "chat-review-x", "chat-review-0", "review-12", "chat-0102-1504"} {
		if id, ok := ReviewChatOf(name); ok {
			t.Errorf("ReviewChatOf(%q) = %d, want no review chat", name, id)
		}
	}
}

// writeText writes text to path, its dirs made.
func writeText(t *testing.T, path, text string) {
	t.Helper()

	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

// openedReviewChat is a fake with review 5's chat opened in wt, resuming conv-9.
func openedReviewChat(t *testing.T) (f *fake, wt string) {
	t.Helper()

	f = taskChatFake(t)
	f.m.transcripts = t.TempDir()

	writeText(t, filepath.Join(f.m.paths.Root, ".claude", "agents", "reviewer.md"), "---\nname: reviewer\n---\nReview.\n")
	writeText(t, filepath.Join(f.m.paths.Root, ".claude", "agents", "coder.md"), "---\nname: coder\n---\nCode.\n")

	wt = t.TempDir()
	writeText(t, f.m.Transcript(&Session{Name: "chat-review-5", Kind: KindChat, Cwd: wt, ClaudeID: "conv-9", Profile: RouteWork}), "{}\n")

	if err := f.m.OpenReviewChat(t.Context(), 5, wt, "conv-9", RouteWork, "the findings", f.m.Models().Chat); err != nil && !errors.Is(err, ErrStart) {
		t.Fatal(err)
	}

	return f, wt
}

func TestOpenReviewChatRow(t *testing.T) {
	t.Parallel()

	f, wt := openedReviewChat(t)

	s, err := f.m.Get(t.Context(), "chat-review-5")
	if err != nil || s == nil {
		t.Fatalf("row: %+v, %v", s, err)
	}

	if s.Kind != KindChat || s.Cwd != wt || s.Profile != RouteWork || s.Title != "review #5" || s.ClaudeID != "conv-9" {
		t.Errorf("row %+v", s)
	}
}

func TestOpenReviewChatLaunch(t *testing.T) {
	t.Parallel()

	f, _ := openedReviewChat(t)
	line := launchLine(t, f, "chat-review-5")

	for _, want := range []string{"'--agent' 'reviewer'", "'--resume' 'conv-9'", "--agents", `"reviewer":`} {
		if !strings.Contains(line, want) {
			t.Errorf("launch lacks %s:\n%s", want, line)
		}
	}

	if strings.Contains(line, `"coder":`) {
		t.Errorf("launch carries an unlisted agent:\n%s", line)
	}
}

func TestReviewChatRefusesParkResume(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	f := taskChatFake(t)

	if err := f.m.Put(ctx, &Session{Name: "chat-review-5", Kind: KindChat, State: StateEnded, Cwd: t.TempDir()}); err != nil {
		t.Fatal(err)
	}

	for what, fn := range map[string]func() error{
		"Park":    func() error { return f.m.Park(ctx, "chat-review-5") },
		"Resume":  func() error { return f.m.Resume(ctx, "chat-review-5") },
		"Retitle": func() error { return f.m.Retitle(ctx, "chat-review-5", "x") },
	} {
		if err := fn(); !errors.Is(err, ErrStart) {
			t.Errorf("%s of a review chat: %v, want ErrStart", what, err)
		}
	}
}

func TestOpenTaskChatRefusedByRunningHQ(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	f := taskChatFake(t)
	opened := false
	f.m.create = func(context.Context, *cmux.NewWorkspace) (string, error) {
		opened = true

		return "ws:1", nil
	}

	if err := f.m.Put(ctx, &Session{Name: "K-1", Kind: KindPlanner, Task: "K-1", State: StateRunning, Cwd: t.TempDir()}); err != nil {
		t.Fatal(err)
	}

	if err := f.m.OpenTaskChat(ctx, "K-1", "", ChatPick{}); !errors.Is(err, ErrHeld) {
		t.Fatalf("open beside a running planner: %v, want ErrHeld", err)
	}

	if opened {
		t.Error("a workspace opened for the refused chat")
	}
}

func TestTaskChatRefusesParkResumeRetitle(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	f := taskChatFake(t)

	if err := f.m.Put(ctx, &Session{Name: "chat-K-1", Kind: KindChat, Task: "K-1", State: StateEnded, Cwd: t.TempDir()}); err != nil {
		t.Fatal(err)
	}

	if err := f.m.Put(ctx, &Session{Name: "chat-1", Kind: KindChat, State: StateRunning, Cwd: t.TempDir()}); err != nil {
		t.Fatal(err)
	}

	for what, fn := range map[string]func() error{
		"Park":   func() error { return f.m.Park(ctx, "chat-K-1") },
		"Resume": func() error { return f.m.Resume(ctx, "chat-K-1") },
		"Retitle": func() error {
			return f.m.Retitle(ctx, "chat-K-1", "research: x")
		},
	} {
		if err := fn(); !errors.Is(err, ErrStart) {
			t.Errorf("%s of a task's chat: %v, want ErrStart", what, err)
		}
	}

	if s, err := f.m.Get(ctx, "chat-K-1"); err != nil || s == nil || s.State != StateEnded || s.Title != "" {
		t.Errorf("the refused chat changed: %+v, %v", s, err)
	}

	if err := f.m.Retitle(ctx, "chat-1", "research: x"); err != nil {
		t.Errorf("Retitle of a chat without a task: %v", err)
	}
}

func TestStopRunKeepsRowAndNewerRun(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	f := newFake(t)
	chat := &Session{Name: "chat-K-1", Kind: KindChat, Task: "K-1", State: StateRunning, Cwd: t.TempDir(), StartedAt: 100}

	if err := f.m.Put(ctx, chat); err != nil {
		t.Fatal(err)
	}

	if err := f.m.StopRun(ctx, "chat-K-1", 99); err != nil {
		t.Fatal(err)
	}

	if s, _ := f.m.Get(ctx, "chat-K-1"); s == nil || s.State != StateRunning {
		t.Fatalf("a newer run was stopped: %+v", s)
	}

	if err := f.m.StopRun(ctx, "chat-K-1", 100); err != nil {
		t.Fatal(err)
	}

	if s, _ := f.m.Get(ctx, "chat-K-1"); s == nil || s.State != StateEnded {
		t.Fatalf("the run was not stopped: %+v", s)
	}
}

func TestStartFromPhone(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	f := taskChatFake(t)
	f.m.waits.Start = 0 // no claude reports, so every start ends in ErrStart

	start := func(ctx context.Context, name string, kind Kind) string {
		t.Helper()

		s := &Session{Name: name, Kind: kind, Cwd: f.m.paths.Root}
		if err := f.m.Start(ctx, s, &Launch{Args: []string{"claude"}}, "hi"); !errors.Is(err, ErrStart) {
			t.Fatal(err)
		}

		return launchLine(t, f, name)
	}

	line := start(FromPhone(ctx), "chat-1", KindChat)
	if flag, prompt := strings.Index(line, "--remote-control"), strings.Index(line, "hi"); flag < 0 || prompt < flag ||
		!strings.Contains(line[flag:], "chat-1") {
		t.Errorf("a phone start: %s", line)
	}

	if err := f.m.SetBridge(ctx, "chat-1", "session_1"); err != nil {
		t.Fatal(err)
	}

	if s, err := f.m.Get(ctx, "chat-1"); err != nil || !s.Remote || s.Bridge != "session_1" {
		t.Fatalf("remote row %+v, %v", s, err)
	}

	if line := start(ctx, "chat-1", KindChat); strings.Contains(line, "--remote-control") {
		t.Errorf("a Mac start: %s", line)
	}

	if s, err := f.m.Get(ctx, "chat-1"); err != nil || s.Remote || s.Bridge != "" {
		t.Errorf("a Mac start left %+v, %v", s, err)
	}

	if line := start(FromPhone(ctx), "step-1", KindStep); strings.Contains(line, "--remote-control") {
		t.Errorf("a step: %s", line)
	}
}

func (f *fake) said(name string) int {
	f.mu.Lock()
	defer f.mu.Unlock()

	return strings.Count(strings.Join(f.events, "\n"), "say "+name)
}

func TestAskToCloseSelfClosed(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	f := newFake(t)
	f.put(t, Session{Name: "chat-K-1", Kind: KindChat, Task: "K-1"}, true, false)

	var text string

	f.m.message = func(ctx context.Context, _, _, body string) error {
		text = body

		return f.m.Ended(ctx, "chat-K-1")
	}

	start := time.Now()

	closed, err := f.m.AskToClose(ctx, "chat-K-1", time.Minute)
	if err != nil || !closed {
		t.Fatalf("AskToClose = %t, %v, want true", closed, err)
	}

	if time.Since(start) > 10*time.Second {
		t.Error("AskToClose waited out the time")
	}

	if !strings.Contains(text, "/chat-done") {
		t.Errorf("message %q lacks /chat-done", text)
	}
}

func TestAskToCloseTimeout(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	f := newFake(t)
	f.put(t, Session{Name: "chat-K-1", Kind: KindChat, Task: "K-1"}, true, false)

	closed, err := f.m.AskToClose(ctx, "chat-K-1", 30*time.Millisecond)
	if err != nil || closed {
		t.Fatalf("AskToClose = %t, %v, want false", closed, err)
	}

	if n := f.said("chat-K-1"); n != 1 {
		t.Errorf("%d messages sent, want 1", n)
	}
}

func TestAskToCloseDeadOrNoWorkspace(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	f := newFake(t)
	f.put(t, Session{Name: "chat-dead", Kind: KindChat}, false, false)
	f.put(t, Session{Name: "chat-nows", Kind: KindChat}, true, false)
	f.put(t, Session{Name: "chat-ended", Kind: KindChat}, true, false)

	if err := f.m.Set(ctx, "chat-nows", map[string]any{colWorkspace: ""}); err != nil {
		t.Fatal(err)
	}

	if err := f.m.Set(ctx, "chat-ended", map[string]any{colState: StateEnded}); err != nil {
		t.Fatal(err)
	}

	for _, name := range []string{"chat-dead", "chat-nows", "chat-ended", "chat-missing"} {
		closed, err := f.m.AskToClose(ctx, name, time.Minute)
		if err != nil || closed {
			t.Errorf("%s: AskToClose = %t, %v, want false", name, closed, err)
		}

		if n := f.said(name); n != 0 {
			t.Errorf("%s: %d messages sent, want none", name, n)
		}
	}
}

func TestAskToCloseMessageFails(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	f := newFake(t)
	f.put(t, Session{Name: "chat-K-1", Kind: KindChat, Task: "K-1"}, true, false)
	f.deaf["chat-K-1"] = true

	closed, err := f.m.AskToClose(ctx, "chat-K-1", time.Minute)
	if err != nil || closed {
		t.Fatalf("AskToClose = %t, %v, want false", closed, err)
	}

	if s, _ := f.m.Get(ctx, "chat-K-1"); s == nil || s.State != StateRunning {
		t.Errorf("the row changed: %+v", s)
	}
}

func TestAskToCloseRestarted(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	f := newFake(t)
	f.put(t, Session{Name: "chat-K-1", Kind: KindChat, Task: "K-1"}, true, false)

	f.m.message = func(ctx context.Context, _, _, _ string) error {
		return f.m.Set(ctx, "chat-K-1", map[string]any{"started_at": 99})
	}

	closed, err := f.m.AskToClose(ctx, "chat-K-1", time.Minute)
	if err != nil || !closed {
		t.Fatalf("AskToClose = %t, %v, want true", closed, err)
	}
}
