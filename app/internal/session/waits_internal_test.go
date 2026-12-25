package session

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestConfigureSetsTheWaitsAndNewTakesTheDefaults(t *testing.T) {
	t.Parallel()

	m := New(nil, nil)
	d := DefaultConfig()

	if m.waits.Start != d.StartWait || m.waits.Stop != d.StopWait || m.CloseDelay() != d.ChatCloseDelay || m.HandInWait() != d.HandInWait ||
		m.waits.AgentFresh != d.AgentFresh || m.waits.ClearAttempts != d.ClearAttempts {
		t.Fatalf("a new manager waits %+v, want the defaults %+v", m.waits, d)
	}

	c := DefaultConfig()
	c.StartWait, c.StopWait, c.ChatCloseDelay, c.HandInWait, c.AgentFresh, c.ClearAttempts = time.Second, 2*time.Second, 3*time.Second,
		4*time.Second, 5*time.Second, 6
	m.Configure(c)

	want := Waits{Start: time.Second, Stop: 2 * time.Second, CloseDelay: 3 * time.Second, HandIn: 4 * time.Second,
		AgentFresh: 5 * time.Second, Settle: startSettle, ClearAttempts: 6}
	if m.waits != want || m.CloseDelay() != 3*time.Second || m.HandInWait() != 4*time.Second {
		t.Errorf("waits %+v, want %+v", m.waits, want)
	}
}

func TestValidateRefusesAZeroWait(t *testing.T) {
	t.Parallel()

	for name, zero := range map[string]func(*Config){
		"start_wait": func(c *Config) { c.StartWait = 0 }, "stop_wait": func(c *Config) { c.StopWait = 0 },
		"chat_close_delay": func(c *Config) { c.ChatCloseDelay = 0 }, "hand_in_wait": func(c *Config) { c.HandInWait = 0 },
		"agent_fresh": func(c *Config) { c.AgentFresh = 0 }, "clear_attempts": func(c *Config) { c.ClearAttempts = 0 },
	} {
		c := DefaultConfig()
		zero(c)

		if err := c.Validate(); err == nil || !strings.Contains(err.Error(), name) {
			t.Errorf("%s 0: %v, want an error naming it", name, err)
		}
	}
}

func TestAgentFreshIsConfigured(t *testing.T) {
	t.Parallel()

	f := newFake(t)
	f.m.transcripts = t.TempDir()
	s := Session{Name: "steward", Cwd: "/x", ClaudeID: "id"}
	dir := filepath.Join(strings.TrimSuffix(f.m.Transcript(&s), ".jsonl"), "subagents")

	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}

	putAgent(t, dir, "agent-half", `{"description":"half an hour"}`, 30*time.Minute)

	for fresh, want := range map[time.Duration]int{time.Hour: 1, 10 * time.Minute: 0} {
		f.m.waits.AgentFresh = fresh

		if got := len(f.m.Agents(&s, nil)); got != want {
			t.Errorf("agent_fresh %v: %d agents, want %d", fresh, got, want)
		}
	}
}

func TestClearAttemptsIsConfigured(t *testing.T) {
	t.Parallel()

	f, typed, mu, l := clearFixture(t)
	ctx := t.Context()
	f.m.waits.ClearAttempts = 1

	done := make(chan bool)

	go func() {
		ok, err := f.m.Clear(ctx, "KEY", l)
		if err != nil {
			t.Error(err)
		}

		done <- ok
	}()

	waitTyped(t, typed, mu, 1)

	// An idle session that did not clear is retyped to, unless the one attempt is spent.
	if err := f.m.Set(ctx, "KEY", map[string]any{"idle_at": 200}); err != nil {
		t.Fatal(err)
	}

	if <-done {
		t.Error("cleared with the only attempt spent")
	}

	mu.Lock()
	defer mu.Unlock()

	if len(*typed) != 1 {
		t.Errorf("typed %v, want one /clear for clear_attempts 1", *typed)
	}
}
