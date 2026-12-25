package session

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"patrol/internal/proc"
	"patrol/internal/roles"
)

// spy is a claude that keeps the argv and the environment it was run with.
type spy struct{ dir string }

func newSpy(t *testing.T) (ctx context.Context, c spy) {
	t.Helper()

	c = spy{t.TempDir()}
	body := "#!/bin/sh\nprintf '%s\\0' \"$@\" > " + quote(filepath.Join(c.dir, "argv")) + "\nenv > " + quote(filepath.Join(c.dir, "env")) + "\n"

	path := filepath.Join(c.dir, "claude")
	if err := os.WriteFile(path, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}

	return proc.WithBinary(t.Context(), "claude", path), c
}

// argv is what the claude got after its own name; the launch must have given it name as its one session.
func (c spy) argv(t *testing.T, name string) []string {
	t.Helper()

	var names []string

	for line := range strings.Lines(readString(t, filepath.Join(c.dir, "env"))) {
		if val, ok := strings.CutPrefix(strings.TrimSpace(line), Env+"="); ok {
			names = append(names, val)
		}
	}

	if !slices.Equal(names, []string{name}) {
		t.Errorf("%s runs as %q", name, names)
	}

	return strings.Split(strings.TrimSuffix(readString(t, filepath.Join(c.dir, "argv")), "\x00"), "\x00")
}

// terminal runs the launch script of name as its cmux tab does.
func (c spy) terminal(t *testing.T, m *Sessions, name string) []string {
	t.Helper()

	env := append(os.Environ(), "PATH="+c.dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	cmd := exec.CommandContext(t.Context(), "sh", filepath.Join(m.paths.Run, "launch", name+".zsh"))
	cmd.Env = env

	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("launch script of %s: %v\n%s", name, err, out)
	}

	return c.argv(t, name)
}

// addedFlags are the flags after base in got, which must open with base past its binary and hold no flag that carries
// a right; settings is the value got's --settings has.
func addedFlags(t *testing.T, base, got []string, prompt string) (flags map[string]string, settings string) {
	t.Helper()

	base = slices.Clone(base[1:])
	at := slices.Index(base, settingsFlag) + 1

	if len(got) < len(base) || got[at-1] != settingsFlag {
		t.Fatalf("argv %q lost flags of %q", got, base)
	}

	settings, base[at] = got[at], got[at]
	if !slices.Equal(got[:len(base)], base) {
		t.Fatalf("argv %q does not open with %q", got, base)
	}

	flags = map[string]string{}
	pair := []string{agentsFlag, "--resume", "--session-id", "--remote-control", appendPromptFlag, appendSubagentPromptFlag}

	for rest := got[len(base):]; len(rest) > 0; {
		switch {
		case slices.Contains(pair, rest[0]) && len(rest) > 1:
			flags[rest[0]], rest = rest[1], rest[2:]
		case rest[0] == "--chrome", rest[0] == "--":
			rest = rest[1:]
		case rest[0] == prompt && len(rest) == 1:
			return flags, settings
		default:
			t.Fatalf("the launch adds %q", rest)
		}
	}

	t.Fatalf("argv %q lacks the prompt", got)

	return nil, ""
}

// decoded is a settings document, given inline or by its file.
func decoded(t *testing.T, value string) map[string]any {
	t.Helper()

	if !strings.HasPrefix(value, "{") {
		value = readString(t, value)
	}

	doc := map[string]any{}
	if err := json.Unmarshal([]byte(value), &doc); err != nil {
		t.Fatal(err)
	}

	return doc
}

func TestLaunchCarriesItsRights(t *testing.T) {
	t.Setenv(Env, "item:9:coder:9")

	const (
		prompt = "go"
		rights = `{"claudeMdExcludes":["/old"],"permissions":{"deny":["Edit(//x)"]},"sandbox":{"enabled":true}}`
	)

	base := []string{"claude", "--agent", "coder", settingsFlag, rights, "--strict-mcp-config", "--mcp-config", `{"mcpServers":{"it's":{}}}`}

	background := func(ctx context.Context, m *Sessions, s *Session, args []string) {
		exited := make(chan struct{}, 1)

		err := m.Detached(ctx, s, args, prompt, filepath.Join(t.TempDir(), "log"), func() { exited <- struct{}{} })
		if err != nil {
			t.Fatal(err)
		}

		waitExit(t, exited)
	}

	for name, launch := range map[string]func(ctx context.Context, f *fake, c spy, s *Session) []string{
		"terminal": func(ctx context.Context, f *fake, c spy, s *Session) []string {
			s.Remote = true
			if err := f.m.Start(ctx, s, &Launch{Args: base}, prompt); !errors.Is(err, ErrStart) {
				t.Fatal(err)
			}

			return c.terminal(t, f.m, s.Name)
		},
		"followed": func(ctx context.Context, f *fake, c spy, s *Session) []string {
			if err := f.m.ExecTo(ctx, s, base, prompt, io.Discard); err != nil {
				t.Fatal(err)
			}

			return c.argv(t, s.Name)
		},
		"detached": func(ctx context.Context, f *fake, c spy, s *Session) []string {
			background(ctx, f.m, s, base)

			return c.argv(t, s.Name)
		},
	} {
		f := taskChatFake(t)
		writeText(t, filepath.Join(f.m.paths.Root, ".claude", "agents", "sage.md"), "---\nname: sage\ndescription: d\n---\nThink.\n")

		ctx, c := newSpy(t)
		got := launch(ctx, f, c, &Session{Name: "chat-x", Kind: KindChat, Cwd: f.m.paths.Root, Chrome: true})

		if flags, settings := addedFlags(t, base, got, prompt); settings != rights || flags[appendPromptFlag] != "" {
			t.Errorf("%s: settings %s, flags %v", name, settings, flags)
		}
	}

	shared := filepath.Join(t.TempDir(), "worker.json")
	writeText(t, shared, rights)

	for _, value := range []string{rights, shared} {
		f := newFake(t)
		config, cwd := t.TempDir(), t.TempDir()
		f.m.profiles = &Profiles{Dirs: dirs(RoutePatrol, config, RouteWork, config)}

		putFiles(t, cwd, map[string]string{claudeMd: "checkout body\n"})

		ctx, c := newSpy(t)
		args := slices.Clone(base)
		args[slices.Index(args, settingsFlag)+1] = value

		background(ctx, f.m, &Session{Name: "item:6:coder:3", Kind: KindStep, Item: itemIssue, Cwd: cwd}, args)

		flags, settings := addedFlags(t, args, c.argv(t, "item:6:coder:3"), prompt)
		if flags[appendPromptFlag] == "" || flags[appendPromptFlag] != flags[appendSubagentPromptFlag] {
			t.Errorf("a step's flags %v lack its instructions", flags)
		}

		want, have := decoded(t, value), decoded(t, settings)
		if excluded, _ := have[excludesKey].([]any); !slices.Contains(excluded, any(filepath.Join(cwd, claudeMd))) {
			t.Errorf("a step's settings %s exclude no instruction file", settings)
		}

		for _, doc := range []map[string]any{want, have} {
			maps.DeleteFunc(doc, func(key string, _ any) bool { return key == excludesKey })
		}

		if !reflect.DeepEqual(have, want) {
			t.Errorf("a step's settings %v, want %v", have, want)
		}
	}
}

func TestChatCarriesItsRights(t *testing.T) {
	t.Setenv(Env, "item:9:coder:9")

	const headless = "a hand-in"

	for what, c := range map[string]struct {
		role, name string
		open       func(ctx context.Context, m *Sessions, mdl Model) error
	}{
		"a new chat": {roles.Chat, "chat-0102-0304", func(ctx context.Context, m *Sessions, _ Model) error {
			_, err := m.NewChat(ctx, ChatPick{Browser: BrowserNone}, "hi")

			return err
		}},
		"a research chat": {roles.ResearchChat, "chat-K-1", func(ctx context.Context, m *Sessions, _ Model) error {
			return m.OpenTaskChat(ctx, "K-1", "hi", ChatPick{Browser: BrowserNone})
		}},
		"an agent chat": {"renovator", "chat-agent-renovator", func(ctx context.Context, m *Sessions, mdl Model) error {
			return m.OpenAgentChat(ctx, "renovator", "hi", "", ChatScope{}, mdl, false)
		}},
		"a review chat": {roles.ReviewChat, "chat-review-5", func(ctx context.Context, m *Sessions, mdl Model) error {
			return m.OpenReviewChat(ctx, 5, m.paths.Root, "", "", "hi", mdl)
		}},
		headless: {roles.ResearchChat, "chat-K-1", func(ctx context.Context, m *Sessions, _ Model) error {
			return m.HandIn(ctx, "chat-K-1", io.Discard)
		}},
	} {
		f := taskChatFake(t)
		f.m.transcripts, f.m.models = t.TempDir(), testModels()
		f.m.models.Chat.MCP = []string{"jira"}
		f.m.now = func() time.Time { return time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC) }
		writeMCPJSON(t, f.m.paths.Root)

		if what == headless {
			f.put(t, Session{Name: c.name, Kind: KindChat, Task: "K-1", ClaudeID: "cid", Cwd: f.m.paths.Root, HandIn: HandInRun}, false, false)
		}

		mdl := f.m.Models().Chat

		// The settings name the files that stand, so they are read before the launch writes its own.
		r, err := f.m.Resolve(&LaunchSpec{Role: c.role, Kind: roles.Session, Name: c.name, Servers: mdl.MCP})
		if err != nil {
			t.Fatal(err)
		}

		ctx, spy := newSpy(t)
		if err = c.open(ctx, f.m, mdl); err != nil && !errors.Is(err, ErrStart) {
			t.Fatal(err)
		}

		var got []string

		if what == headless {
			got = spy.argv(t, c.name)
		} else {
			got = spy.terminal(t, f.m, c.name)
		}

		for _, want := range [][]string{{settingsFlag, r.Settings}, r.MCP} {
			if k := slices.Index(got, want[0]); k < 0 || k+len(want) > len(got) || !slices.Equal(got[k:k+len(want)], want) {
				t.Errorf("%s: its argv holds no %s as resolved", what, want[0])
			}
		}

		if len(r.MCP) < len([]string{"--strict-mcp-config", "--mcp-config", "the servers"}) {
			t.Errorf("%s: MCP flags %q name no server", what, r.MCP)
		}
	}
}
