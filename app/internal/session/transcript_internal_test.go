package session

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeTranscript(t *testing.T, f *fake, s *Session, lines ...string) {
	t.Helper()

	path := s.TranscriptPath(f.m.transcripts)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestInterrupted(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	f.m.transcripts = t.TempDir()
	ctx := t.Context()

	stamp := func(ago time.Duration) string { return time.Now().Add(-ago).UTC().Format(time.RFC3339Nano) }
	ended := func(ago time.Duration) string {
		return `{"type":"system","subtype":"turn_duration","timestamp":"` + stamp(ago) + `"}`
	}

	const (
		tool    = `{"type":"assistant","timestamp":"x","message":{"content":[{"type":"tool_use"}]}}`
		cut     = `{"type":"user","message":{"content":[{"type":"text","text":"[Request interrupted by user for tool use]"}]}}`
		hooked  = `{"type":"system","subtype":"stop_hook_summary"}`
		trailer = `{"type":"cost-state","totalCostUSD":1}`
	)

	cases := []struct {
		name  string
		lines []string
		want  bool
	}{
		{"open", []string{tool}, false},
		{"hooked", []string{tool, hooked, ended(5 * time.Minute), trailer}, false},
		{"cut", []string{tool, cut, ended(5 * time.Minute), trailer}, true},
		{"fresh", []string{tool, cut, ended(10 * time.Second)}, false},
	}

	for i, c := range cases {
		s := Session{Name: c.name, Kind: KindPlanner, Task: c.name, Cwd: "/tmp/a.b/" + c.name, ClaudeID: "id" + string(rune('a'+i))}
		f.put(t, s, true, true)
		writeTranscript(t, f, &s, c.lines...)
	}

	got, err := f.m.Interrupted(ctx)
	if err != nil {
		t.Fatal(err)
	}

	if len(got) != 1 || got[0].Name != "cut" {
		t.Fatalf("interrupted: %+v", got)
	}

	if s, _ := f.m.Get(ctx, "cut"); s.Busy() {
		t.Error("cut still busy")
	}

	if got, _ = f.m.Interrupted(ctx); len(got) != 0 {
		t.Errorf("reported twice: %+v", got)
	}

	// A prompt after the recorded end opens a new turn.
	_ = f.m.TurnStarted(ctx, "cut")

	if got, _ = f.m.Interrupted(ctx); len(got) != 0 {
		t.Errorf("an end before the prompt counted: %+v", got)
	}

	if p := (&Session{Cwd: "/Users/me/code/x.y", ClaudeID: "id"}).TranscriptPath("/p"); p != "/p/-Users-me-code-x-y/id.jsonl" {
		t.Errorf("path %s", p)
	}
}

func TestRemoteClosed(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	config := t.TempDir()
	f.m.profiles = &Profiles{Dirs: map[string]Profile{"work": {ConfigDir: config}}}

	const started = 1_700_000_000

	rec := func(kind, subtype, content string, at int64) string {
		return `{"type":"` + kind + `","subtype":"` + subtype + `","content":"` + content +
			`","timestamp":"` + time.Unix(at, 0).UTC().Format(time.RFC3339Nano) + `"}`
	}
	closed := rec("system", "informational", "disconnected (code 4090)", started+10)
	later := `{"type":"assistant","message":{"content":"` + strings.Repeat("x", transcriptTail) + `"}}`

	cases := []struct {
		name  string
		lines []string
		want  bool
	}{
		{"closed", []string{closed}, true},
		{"far back", []string{closed, later}, true},
		{"reconnected", []string{closed, rec("system", "bridge_status", "active", started+20)}, false},
		{"before the start", []string{rec("system", "informational", "disconnected (code 4090)", started-10)}, false},
		{"quoted", []string{rec("user", "", "(code 4090)", started+10)}, false},
	}

	for _, c := range cases {
		s := Session{Name: c.name, Kind: KindChat, Profile: "work", Cwd: "/tmp/" + c.name, ClaudeID: "id", StartedAt: started}
		path := s.TranscriptPath(filepath.Join(config, "projects"))

		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}

		if err := os.WriteFile(path, []byte(strings.Join(c.lines, "\n")+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}

		if got := f.m.RemoteClosed(&s); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

func TestContextPercent(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	f.m.transcripts = t.TempDir()

	const (
		used  = `{"type":"assistant","message":{"usage":{"input_tokens":10,"cache_read_input_tokens":100000,"cache_creation_input_tokens":49990}}}`
		empty = `{"type":"assistant","message":{"usage":{"input_tokens":0,"cache_read_input_tokens":0,"cache_creation_input_tokens":0}}}`
		tool  = `{"type":"user","message":{"content":"x"}}`
		wide  = `{"type":"result","modelUsage":{"a":{"contextWindow":200000},"b":{"contextWindow":1000000}}}`
	)

	s := Session{Name: "KEY", Kind: KindPlanner, Task: "KEY", Cwd: "/tmp/a.b/key", ClaudeID: "id1"}
	writeTranscript(t, f, &s, used, tool, empty)

	log := filepath.Join(t.TempDir(), "call.jsonl")
	if err := os.WriteFile(log, []byte(`{"type":"system"}`+"\n"+wide+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	if got := f.m.ContextPercent(&s, log); got != 15 {
		t.Errorf("with the logged window: %d, want 15", got)
	}

	if got := f.m.ContextPercent(&s, filepath.Join(t.TempDir(), "none")); got != 75 {
		t.Errorf("without a log: %d, want 75", got)
	}

	if got := f.m.ContextPercent(&Session{Cwd: "/tmp/a.b/key", ClaudeID: "gone"}, log); got != 0 {
		t.Errorf("without a transcript: %d, want 0", got)
	}
}
