package session

import (
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestAgents(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	f.m.transcripts = t.TempDir()
	s := Session{Name: "steward", Cwd: "/x", ClaudeID: "id"}

	if got := f.m.Agents(&s, nil); len(got) != 0 {
		t.Fatalf("no dir: %v", got)
	}

	dir := filepath.Join(filepath.Dir(f.m.Transcript(&s)), "id", "subagents")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}

	put := func(name, meta string, age time.Duration) { putAgent(t, dir, name, meta, age) }

	put("agent-a", `{"description":"code it","model":"sonnet","agentType":"general-purpose"}`, time.Minute)
	put("agent-b", `{"description":"done","model":"opus","finished":true}`, time.Minute)
	put("agent-c", `{"description":"crashed","model":"opus"}`, time.Hour)

	if err := os.WriteFile(filepath.Join(dir, "agent-d.meta.json"), []byte(`{"description":"no log"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	got := f.m.Agents(&s, nil)
	if len(got) != 1 {
		t.Fatalf("agents %+v", got)
	}

	if a := got[0]; a.ID != "agent-a" || a.Desc != "code it" || a.Model != "sonnet" || a.Type != "general-purpose" || a.Since.IsZero() {
		t.Fatalf("agents %+v", got)
	}
}

func TestAgentsKilled(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	f.m.transcripts = t.TempDir()
	s := Session{Name: "steward", Cwd: "/x", ClaudeID: "id"}
	conv := f.m.Transcript(&s)
	dir := filepath.Join(strings.TrimSuffix(conv, ".jsonl"), "subagents")

	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}

	note := func(id, status string, at time.Time) string {
		return `{"timestamp":"` + at.UTC().Format(time.RFC3339Nano) + `","message":{"content":"<task-notification>\n<task-id>` +
			id + `</task-id>\n<status>` + status + `</status>\n</task-notification>"}}`
	}

	now := time.Now()
	writeLines(t, conv, note("k1", "killed", now), note("k2", "killed", now.Add(-time.Hour)), note("k3", "completed", now))
	putAgent(t, dir, "agent-k1", `{"description":"killed"}`, time.Minute)
	putAgent(t, dir, "agent-k2", `{"description":"resumed"}`, time.Minute)
	putAgent(t, dir, "agent-k3", `{"description":"completed"}`, time.Minute)
	putAgent(t, dir, "agent-k4", `{"description":"done","finished":true}`, time.Minute)

	got := f.m.Agents(&s, nil)
	if len(got) != 2 || got[0].Desc != "resumed" && got[1].Desc != "resumed" {
		t.Fatalf("agents %+v", got)
	}

	for _, a := range got {
		if a.ID == "agent-k1" || a.ID == "agent-k4" {
			t.Fatalf("agents %+v", got)
		}
	}
}

func TestAgentsStopped(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	f.m.transcripts = t.TempDir()
	s := Session{Name: "steward", Cwd: "/x", ClaudeID: "id"}
	conv := f.m.Transcript(&s)
	dir := filepath.Join(strings.TrimSuffix(conv, ".jsonl"), "subagents")

	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}

	stop := func(id string, at time.Time) string {
		return `{"type":"user","timestamp":"` + at.UTC().Format(time.RFC3339Nano) + `","message":{"content":[{"tool_use_id":"k","type":"tool_result","content":"x"}]},` +
			`"toolUseResult":{"message":"Successfully stopped task: ` + id + `","task_id":"` + id + `","task_type":"local_agent"}}`
	}

	now := time.Now()
	writeLines(t, conv, stop("s1", now.Add(-30*time.Second)), stop("s2", now.Add(-30*time.Second)))
	putAgent(t, dir, "agent-s1", `{"description":"stopped"}`, time.Minute)
	putAgent(t, dir, "agent-s2", `{"description":"written after the stop"}`, 10*time.Second)
	putAgent(t, dir, "agent-pl", `{"description":"#7 pipeline","agentType":"pipeline"}`, time.Second)
	putAgent(t, dir, "agent-n1", `{"description":"stopped by the pipeline","parentAgentId":"pl"}`, time.Minute)
	putAgent(t, dir, "agent-n2", `{"description":"nested and running","parentAgentId":"pl"}`, time.Second)
	putAgent(t, dir, "agent-fin", `{"description":"#8 pipeline","finished":true}`, time.Second)
	putAgent(t, dir, "agent-n3", `{"description":"child of a finished parent","parentAgentId":"fin"}`, time.Second)
	putAgent(t, dir, "agent-f3", `{"description":"#9 pipeline","finished":true}`, time.Second)
	putAgent(t, dir, "agent-f3m", `{"description":"finished middle","finished":true,"parentAgentId":"f3"}`, time.Second)
	putAgent(t, dir, "agent-f3g", `{"description":"running grandchild","parentAgentId":"f3m"}`, time.Second)
	putAgent(t, dir, "agent-n4", `{"description":"parent missing","parentAgentId":"nobody"}`, time.Second)

	plog := filepath.Join(dir, "agent-pl.jsonl")
	writeLines(t, plog, stop("n1", now.Add(-30*time.Second)))

	if err := os.Chtimes(plog, now, now); err != nil {
		t.Fatal(err)
	}

	putAgent(t, dir, "agent-fs", `{"description":"finished with a shell only","finished":true}`, time.Second)

	shells := []BgShell{{ID: "sh", Agent: "agent-fs"}}
	got := map[string]string{}

	agents := f.m.Agents(&s, shells)
	for _, a := range agents {
		got[a.ID] = a.Parent
	}

	if live := LiveShells(shells, agents); len(live) != 0 {
		t.Fatalf("shell of a finished agent: %+v", live)
	}

	want := map[string]string{
		"agent-s2": "", "agent-pl": "", "agent-n2": "agent-pl", "agent-fin": "", "agent-n3": "agent-fin",
		"agent-f3": "", "agent-f3m": "agent-f3", "agent-f3g": "agent-f3m",
	}
	if !maps.Equal(got, want) {
		t.Fatalf("agents %v, want %v", got, want)
	}
}

func TestAgentsStaleParent(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	f.m.transcripts = t.TempDir()
	s := Session{Name: "steward", Cwd: "/x", ClaudeID: "id"}
	dir := filepath.Join(strings.TrimSuffix(f.m.Transcript(&s), ".jsonl"), "subagents")

	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}

	putAgent(t, dir, "agent-pl", `{"description":"#7 pipeline"}`, time.Hour)
	putAgent(t, dir, "agent-c", `{"description":"coder","parentAgentId":"pl"}`, time.Second)
	putAgent(t, dir, "agent-old", `{"description":"idle"}`, time.Hour)

	got := map[string]string{}
	for _, a := range f.m.Agents(&s, nil) {
		got[a.ID] = a.Parent
	}

	if want := (map[string]string{"agent-pl": "", "agent-c": "agent-pl"}); !maps.Equal(got, want) {
		t.Fatalf("agents %v, want %v", got, want)
	}
}

func TestLiveShells(t *testing.T) {
	t.Parallel()

	shells := []BgShell{{ID: "own"}, {ID: "live", Agent: "agent-a"}, {ID: "dead", Agent: "agent-b"}}
	got := LiveShells(shells, []Agent{{ID: "agent-a"}})

	if len(got) != 2 || got[0].ID != "own" || got[1].ID != "live" {
		t.Fatalf("shells %+v", got)
	}
}

func putAgent(t *testing.T, dir, name, meta string, age time.Duration) {
	t.Helper()

	for file, text := range map[string]string{name + ".meta.json": meta, name + ".jsonl": "{}"} {
		p := filepath.Join(dir, file)
		if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}

		at := time.Now().Add(-age)
		if err := os.Chtimes(p, at, at); err != nil {
			t.Fatal(err)
		}
	}
}

// wantShell asserts got is the one shell id with desc, started by agent.
func wantShell(t *testing.T, what string, got []BgShell, id, desc, agent string) {
	t.Helper()

	if len(got) != 1 || got[0].ID != id || got[0].Desc != desc || got[0].Agent != agent || got[0].Since.IsZero() {
		t.Fatalf("%s: %+v", what, got)
	}
}

func noShells(t *testing.T, what string, got []BgShell) {
	t.Helper()

	if len(got) != 0 {
		t.Fatalf("%s: %+v", what, got)
	}
}

func writeLines(t *testing.T, path string, lines ...string) {
	t.Helper()

	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func appendText(t *testing.T, path, text string) {
	t.Helper()

	fh, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := fh.WriteString(text); err != nil {
		t.Fatal(err)
	}

	if err := fh.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestShells(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	f.m.transcripts = t.TempDir()
	s := Session{Name: "steward", Cwd: "/x", ClaudeID: "id"}
	conv := f.m.Transcript(&s)
	dir := filepath.Join(filepath.Dir(conv), "id", "subagents")

	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}

	use := func(id, desc string) string {
		return `{"type":"assistant","message":{"content":[{"type":"tool_use","id":"` + id + `","name":"Bash","input":{"command":"sleep 1","description":"` + desc + `"}}]}}`
	}
	start := func(use, task, at string) string {
		return `{"type":"user","timestamp":"` + at + `","message":{"content":[{"tool_use_id":"` + use + `","type":"tool_result","content":"ok"}]},"toolUseResult":{"backgroundTaskId":"` + task + `"}}`
	}
	end := `{"type":"queue-operation","operation":"enqueue","content":"<task-notification>\n<task-id>s1</task-id>\n<status>completed</status>\n</task-notification>"}`

	write := func(path string, lines ...string) { writeLines(t, path, lines...) }

	write(conv, use("u1", "done one"), start("u1", "s1", "2026-01-01T10:00:00Z"), end)
	write(filepath.Join(dir, "agent-b.jsonl"), use("u2", "watch it"), start("u2", "s2", "2026-01-01T10:05:00Z"))
	write(filepath.Join(dir, "agent-b.meta.json"), `{"description":"work"}`)

	f.m.alive = func(*Session) bool { return false }

	if got := f.m.Shells(&s); len(got) != 0 {
		t.Fatalf("not alive: %v", got)
	}

	f.m.alive = func(*Session) bool { return true }

	got := f.m.Shells(&s)
	wantShell(t, "shells", got, "s2", "watch it", "agent-b")

	if again := f.m.Shells(&s); len(again) != 1 {
		t.Fatalf("cached %+v", again)
	}

	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(filepath.Join(dir, "agent-b.jsonl"), old, old); err != nil {
		t.Fatal(err)
	}

	if a := f.m.Agents(&s, got); len(a) != 1 || a[0].ID != "agent-b" {
		t.Fatalf("agents %+v", a)
	}

	if a := f.m.Agents(&s, nil); len(a) != 0 {
		t.Fatalf("agents without shells %+v", a)
	}

	write(conv, use("u1", "done one"), start("u1", "s1", "2026-01-01T10:00:00Z"), end, strings.ReplaceAll(end, "s1", "s2"))

	if got := f.m.Shells(&s); len(got) != 0 {
		t.Fatalf("ended in the main log: %+v", got)
	}

	write(conv, strings.ReplaceAll(end, "s1", "s2"), start("unseen", "s3", "2026-01-01T10:10:00Z"))

	wantShell(t, "start without a pending use", f.m.Shells(&s), "s3", "shell", "")
}

func TestShellsIncremental(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	f.m.transcripts = t.TempDir()
	f.m.alive = func(*Session) bool { return true }
	s := Session{Name: "steward", Cwd: "/x", ClaudeID: "id"}
	conv := f.m.Transcript(&s)

	if err := os.MkdirAll(filepath.Dir(conv), 0o750); err != nil {
		t.Fatal(err)
	}

	use := `{"type":"assistant","message":{"content":[{"type":"tool_use","id":"u1","name":"Bash","input":{"command":"secret --token"}}]}}` + "\n"
	start := `{"type":"user","timestamp":"2026-01-01T10:00:00Z","message":{"content":[{"tool_use_id":"u1","type":"tool_result","content":"ok"}]},"toolUseResult":{"backgroundTaskId":"s1"}}` + "\n"
	end := `{"type":"queue-operation","content":"<task-notification>\n<task-id>s1</task-id>\n<status>completed</status>\n</task-notification>"}` + "\n"

	appendTo := func(text string) { appendText(t, conv, text) }

	appendTo(use)

	noShells(t, "use only", f.m.Shells(&s))

	// The start line arrives split across two appends.
	appendTo(start[:40])

	noShells(t, "partial start", f.m.Shells(&s))

	appendTo(start[40:])

	wantShell(t, "after start", f.m.Shells(&s), "s1", "shell", "")

	if cmd := f.m.Shells(&s)[0].Cmd; cmd != "secret --token" {
		t.Fatalf("cmd %q", cmd)
	}

	if sc := f.m.shellScans[conv]; sc.off != int64(len(use)+len(start)) || len(sc.pending) != 0 {
		t.Fatalf("cache %+v", sc)
	}

	appendTo(end)

	noShells(t, "after end", f.m.Shells(&s))

	if err := os.WriteFile(conv, []byte(use), 0o600); err != nil {
		t.Fatal(err)
	}

	if got := f.m.Shells(&s); len(got) != 0 || f.m.shellScans[conv].off != int64(len(use)) {
		t.Fatalf("shrunk file: %+v", got)
	}

	f.m.shellScans[conv].used = time.Now().Add(-2 * shellIdle)
	f.m.shellScans["/gone"] = &shellScan{used: time.Now().Add(-2 * shellIdle)}

	appendTo(start)

	if got := f.m.Shells(&s); len(got) != 1 {
		t.Fatalf("rescan: %+v", got)
	}

	if _, ok := f.m.shellScans["/gone"]; ok {
		t.Fatal("idle entry kept")
	}
}

func TestShellsTaskStop(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	f.m.transcripts = t.TempDir()
	f.m.alive = func(*Session) bool { return true }
	s := Session{Name: "steward", Cwd: "/x", ClaudeID: "id"}
	conv := f.m.Transcript(&s)

	if err := os.MkdirAll(filepath.Dir(conv), 0o750); err != nil {
		t.Fatal(err)
	}

	start := func(use, task string) string {
		return `{"type":"user","timestamp":"2026-01-01T10:00:00Z","message":{"content":[{"tool_use_id":"` + use + `","type":"tool_result","content":"ok"}]},"toolUseResult":{"backgroundTaskId":"` + task + `"}}` + "\n"
	}
	stop := func(msg, task string) string {
		return `{"type":"user","message":{"content":[{"tool_use_id":"k","type":"tool_result","content":"x"}]},"toolUseResult":{"message":"` + msg + `","task_id":"` + task + `","task_type":"local_bash","command":"c"}}` + "\n"
	}

	body := start("u1", "s1") + start("u2", "s2") + stop("Failed to stop task: s1", "s1") + stop("Successfully stopped task: s2 (c)", "s2")
	if err := os.WriteFile(conv, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}

	got := f.m.Shells(&s)
	if len(got) != 1 || got[0].ID != "s1" {
		t.Fatalf("shells %+v", got)
	}
}
