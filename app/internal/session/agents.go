package session

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

const (
	blockToolUse = "tool_use"
	shellDesc    = "shell"
)

// Agent is a subagent a session's claude is running.
type Agent struct {
	ID    string
	Desc  string
	Model string
	Type  string
	// Parent is the ID of the subagent that started this one; empty for one the session started.
	Parent string
	Since  time.Time

	// finished is set on an agent Claude Code marks finished; it counts only while a descendant runs.
	finished bool
}

// Agents are the running subagents of s's current conversation, oldest first; one whose parent is gone is gone too,
// and a finished one stays only while a descendant runs.
func (m *Sessions) Agents(s *Session, shells []BgShell) []Agent {
	dir := filepath.Join(strings.TrimSuffix(m.Transcript(s), ".jsonl"), "subagents")
	metas, _ := filepath.Glob(filepath.Join(dir, "agent-*.meta.json"))
	logs, _ := filepath.Glob(filepath.Join(dir, "agent-*.jsonl"))

	killed := map[string]time.Time{}

	for _, path := range append([]string{m.Transcript(s)}, logs...) {
		for id, at := range m.killedAgents(path) {
			if at.After(killed[id]) {
				killed[id] = at
			}
		}
	}

	owners := map[string]bool{}
	for _, sh := range shells {
		owners[sh.Agent] = true
	}

	// A parent idles while its nested agent runs, so a live descendant spares its stale ancestors.
	for {
		var out []Agent

		for _, path := range metas {
			if a, ok := m.agent(path, owners); ok && !m.wasKilled(path, a.ID, killed) {
				out = append(out, a)
			}
		}

		out = withLiveDescendants(out)

		if !spareParents(out, owners) {
			return withParents(out)
		}
	}
}

// withLiveDescendants drops the finished agents that have no unfinished descendant in agents.
func withLiveDescendants(agents []Agent) []Agent {
	byID := map[string]Agent{}
	for _, a := range agents {
		byID[a.ID] = a
	}

	live := map[string]bool{}

	for _, a := range agents {
		if a.finished {
			continue
		}

		for id := a.ID; id != "" && !live[id]; id = byID[id].Parent {
			live[id] = true
		}
	}

	return slices.DeleteFunc(agents, func(a Agent) bool { return !live[a.ID] })
}

// spareParents marks the parents of agents as owners and reports whether any was new.
func spareParents(agents []Agent, owners map[string]bool) bool {
	grew := false

	for _, a := range agents {
		if a.Parent != "" && !owners[a.Parent] {
			owners[a.Parent] = true
			grew = true
		}
	}

	return grew
}

// withParents drops every agent whose parent is not in agents, down the nesting.
func withParents(agents []Agent) []Agent {
	for {
		ids := map[string]bool{}
		for _, a := range agents {
			ids[a.ID] = true
		}

		kept := slices.DeleteFunc(slices.Clone(agents), func(a Agent) bool { return a.Parent != "" && !ids[a.Parent] })
		if len(kept) == len(agents) {
			return kept
		}

		agents = kept
	}
}

// LiveShells are the shells of shells that the session or one of agents owns.
func LiveShells(shells []BgShell, agents []Agent) []BgShell {
	return slices.DeleteFunc(slices.Clone(shells), func(sh BgShell) bool {
		return sh.Agent != "" && !slices.ContainsFunc(agents, func(a Agent) bool { return a.ID == sh.Agent })
	})
}

// wasKilled is whether a notification in killed reports the agent stopped after its log's last write.
func (m *Sessions) wasKilled(path, id string, killed map[string]time.Time) bool {
	at, ok := killed[strings.TrimPrefix(id, "agent-")]
	if !ok {
		return false
	}

	log, err := os.Stat(strings.TrimSuffix(path, ".meta.json") + ".jsonl")

	return err == nil && !log.ModTime().After(at)
}

// agent reads the subagent of a meta file; false when it is idle and owns no shell.
func (m *Sessions) agent(path string, owners map[string]bool) (Agent, bool) {
	id := strings.TrimSuffix(filepath.Base(path), ".meta.json")

	log, err := os.Stat(strings.TrimSuffix(path, ".meta.json") + ".jsonl")
	if err != nil || m.now().Sub(log.ModTime()) > m.waits.AgentFresh && !owners[id] {
		return Agent{}, false
	}

	info, err := os.Stat(path)
	if err != nil {
		return Agent{}, false
	}

	b, err := os.ReadFile(path)
	if err != nil {
		return Agent{}, false
	}

	//nolint:tagliatelle // Claude Code agent meta wire format
	var meta struct {
		Description string `json:"description"`
		Model       string `json:"model"`
		AgentType   string `json:"agentType"`
		Finished    bool   `json:"finished"`
		ParentID    string `json:"parentAgentId"`
	}

	if json.Unmarshal(b, &meta) != nil {
		return Agent{}, false
	}

	a := Agent{ID: id, Desc: meta.Description, Model: meta.Model, Type: meta.AgentType, Since: info.ModTime(), finished: meta.Finished}
	if meta.ParentID != "" {
		a.Parent = "agent-" + meta.ParentID
	}

	return a, true
}

// BgShell is a background shell a session's claude, or one of its subagents, started and has not seen end.
type BgShell struct {
	ID    string
	Desc  string
	Cmd   string // the first line of the Bash command, at most cmdRunes runes
	Agent string // the owning subagent's ID; empty when the session itself started it
	Since time.Time
}

// AgentRun is a subagent of a session's current conversation, running or not.
type AgentRun struct {
	ID, Desc, Model, Type string

	Since     time.Time
	Finished  bool
	Completed bool // finished and reported complete, not killed or failed
	Ended     time.Time
	Tokens    int64
	Duration  time.Duration
}

type (
	shellStart struct {
		id, desc, cmd string
		at            time.Time
	}

	pendingUse struct {
		desc, cmd string
		pos       int64
	}

	// shellScan is one transcript read up to off, the end of its last complete line.
	shellScan struct {
		size    int64
		mod     time.Time
		used    time.Time
		off     int64
		starts  []shellStart
		ended   []string
		killed  map[string]time.Time  // task id -> when its notification reported it killed or failed
		usage   map[string]agentUsage // task id -> the <usage> of its completed notification
		pending map[string]pendingUse // Bash tool_use id -> description, until its result names a shell
	}
)

const (
	// shellWindow is how far past a Bash tool_use its result is still matched; older ones are forgotten.
	shellWindow = 1 << 20
	cmdRunes    = 200
	// shellIdle is how long a transcript's cached scan survives unused.
	shellIdle = time.Hour
)

var taskID = regexp.MustCompile(`<task-id>([^<]+)</task-id>`)

// Shells are the background shells s's current conversation and its subagents have started and not ended, oldest
// first. A shell dies with its claude, leaving no end record, so a session that is not alive has none.
func (m *Sessions) Shells(s *Session) []BgShell {
	if !m.alive(s) {
		return nil
	}

	conv := m.Transcript(s)
	subs, _ := filepath.Glob(filepath.Join(strings.TrimSuffix(conv, ".jsonl"), "subagents", "agent-*.jsonl"))

	type owned struct {
		agent  string
		starts []shellStart
	}

	var scans []owned

	ended := map[string]bool{}

	for _, path := range append([]string{conv}, subs...) {
		agent := ""
		if path != conv {
			agent = strings.TrimSuffix(filepath.Base(path), ".jsonl")
		}

		starts, ends, ok := m.shellScan(path)
		if !ok {
			continue
		}

		scans = append(scans, owned{agent, starts})

		for _, id := range ends {
			ended[id] = true
		}
	}

	var out []BgShell

	for _, o := range scans {
		for _, st := range o.starts {
			if !ended[st.id] {
				out = append(out, BgShell{ID: st.id, Desc: st.desc, Cmd: st.cmd, Agent: o.agent, Since: st.at})
			}
		}
	}

	slices.SortStableFunc(out, func(a, b BgShell) int { return a.Since.Compare(b.Since) })

	return out
}

// shellScan returns the starts and ends in the transcript at path. A grown file is read from where the last read
// stopped; an unchanged one is not read.
func (m *Sessions) shellScan(path string) (starts []shellStart, ended []string, ok bool) {
	st, err := os.Stat(path)
	if err != nil {
		return nil, nil, false
	}

	m.shellMu.Lock()
	defer m.shellMu.Unlock()

	now := m.now()
	c := m.shellScans[path]

	if c != nil && c.size == st.Size() && c.mod.Equal(st.ModTime()) {
		c.used = now

		return c.starts, c.ended, true
	}

	if m.shellScans == nil {
		m.shellScans = map[string]*shellScan{}
	}

	m.evictScans(now)

	if c == nil || st.Size() < c.size {
		c = &shellScan{}
	}

	if err := c.read(path); err != nil {
		delete(m.shellScans, path)

		return nil, nil, false
	}

	c.size, c.mod, c.used = st.Size(), st.ModTime(), now
	m.shellScans[path] = c

	return c.starts, c.ended, true
}

// evictScans drops the cached scans unused for shellIdle; the caller holds shellMu.
func (m *Sessions) evictScans(now time.Time) {
	for p, e := range m.shellScans {
		if now.Sub(e.used) > shellIdle {
			delete(m.shellScans, p)
		}
	}
}

// read consumes the complete lines of the file from c.off; a trailing partial line waits for the next read.
func (c *shellScan) read(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("open transcript: %w", err)
	}
	defer f.Close()

	if _, err := f.Seek(c.off, io.SeekStart); err != nil {
		return fmt.Errorf("seek transcript: %w", err)
	}

	if c.pending == nil {
		c.pending = map[string]pendingUse{}
	}

	r := bufio.NewReader(f)

	for {
		line, err := r.ReadBytes('\n')
		if err != nil {
			if errors.Is(err, io.EOF) {
				break
			}

			return fmt.Errorf("read transcript: %w", err)
		}

		c.off += int64(len(line))
		c.line(line)
	}

	for id, u := range c.pending {
		if c.off-u.pos > shellWindow {
			delete(c.pending, id)
		}
	}

	return nil
}

func (c *shellScan) line(b []byte) {
	c.ends(b)

	hasStart := bytes.Contains(b, []byte(`"backgroundTaskId"`))
	if !hasStart && (!bytes.Contains(b, []byte(`"tool_use"`)) || !bytes.Contains(b, []byte(`"Bash"`))) {
		return
	}

	var rec toolRecord

	if json.Unmarshal(b, &rec) != nil {
		return
	}

	var blocks []toolBlock

	if json.Unmarshal(rec.Message.Content, &blocks) != nil {
		return
	}

	c.uses(blocks)

	if hasStart {
		c.started(&rec, blocks)
	}
}

type (
	//nolint:tagliatelle // Claude Code transcript wire format
	toolRecord struct {
		Timestamp string `json:"timestamp"`
		Message   struct {
			Content json.RawMessage `json:"content"`
		} `json:"message"`
		Result json.RawMessage `json:"toolUseResult"`
	}

	toolBlock struct {
		Type      string `json:"type"`
		ID        string `json:"id"`
		Name      string `json:"name"`
		ToolUseID string `json:"tool_use_id"`
		Input     struct {
			Description string `json:"description"`
			Command     string `json:"command"`
		} `json:"input"`
	}
)

// ends notes the shells a line reports finished or stopped.
func (c *shellScan) ends(b []byte) {
	if bytes.Contains(b, []byte("<task-id>")) && bytes.Contains(b, []byte("<status>")) {
		for _, m := range taskID.FindAllSubmatch(b, -1) {
			c.ended = append(c.ended, string(m[1]))
		}

		c.noteKilled(b)
		c.noteUsage(b)
	}

	if bytes.Contains(b, []byte(`"toolUseResult"`)) && bytes.Contains(b, []byte(`"task_id"`)) {
		c.noteStop(b)
	}
}

// noteStop notes the task a TaskStop result stopped, as ended and killed.
func (c *shellScan) noteStop(b []byte) {
	//nolint:tagliatelle // Claude Code transcript wire format
	var stop struct {
		Result struct {
			TaskID  string `json:"task_id"`
			Message string `json:"message"`
		} `json:"toolUseResult"`
	}

	if json.Unmarshal(b, &stop) != nil || stop.Result.TaskID == "" || !strings.HasPrefix(stop.Result.Message, "Successfully stopped") {
		return
	}

	c.ended = append(c.ended, stop.Result.TaskID)

	var rec toolRecord

	if json.Unmarshal(b, &rec) != nil {
		return
	}

	if at, err := time.Parse(time.RFC3339Nano, rec.Timestamp); err == nil {
		c.markKilled(at, stop.Result.TaskID)
	}
}

func (c *shellScan) markKilled(at time.Time, ids ...string) {
	if c.killed == nil {
		c.killed = map[string]time.Time{}
	}

	for _, id := range ids {
		c.killed[id] = at
	}
}

type agentUsage struct {
	tokens   int64
	duration time.Duration
}

var (
	subTokens   = regexp.MustCompile(`<subagent_tokens>(\d+)</subagent_tokens>`)
	subDuration = regexp.MustCompile(`<duration_ms>(\d+)</duration_ms>`)
)

// noteUsage keeps the usage of each completed notification in the line.
func (c *shellScan) noteUsage(b []byte) {
	for chunk := range bytes.SplitSeq(b, []byte("</task-notification>")) {
		id := taskID.FindSubmatch(chunk)
		tok := subTokens.FindSubmatch(chunk)

		if id == nil || tok == nil || !bytes.Contains(chunk, []byte("<status>completed</status>")) {
			continue
		}

		var u agentUsage

		_, _ = fmt.Sscan(string(tok[1]), &u.tokens)

		if d := subDuration.FindSubmatch(chunk); d != nil {
			var ms int64

			_, _ = fmt.Sscan(string(d[1]), &ms)
			u.duration = time.Duration(ms) * time.Millisecond
		}

		if c.usage == nil {
			c.usage = map[string]agentUsage{}
		}

		c.usage[string(id[1])] = u
	}
}

func (c *shellScan) noteKilled(b []byte) {
	if !bytes.Contains(b, []byte("<status>killed</status>")) && !bytes.Contains(b, []byte("<status>failed</status>")) {
		return
	}

	var rec toolRecord

	if json.Unmarshal(b, &rec) != nil {
		return
	}

	at, err := time.Parse(time.RFC3339Nano, rec.Timestamp)
	if err != nil {
		return
	}

	for _, m := range taskID.FindAllSubmatch(b, -1) {
		c.markKilled(at, string(m[1]))
	}
}

// killedAgents are the task ids the transcript at path reports killed, failed or stopped, with the report's time.
func (m *Sessions) killedAgents(path string) map[string]time.Time {
	if _, _, ok := m.shellScan(path); !ok {
		return nil
	}

	m.shellMu.Lock()
	defer m.shellMu.Unlock()

	if c := m.shellScans[path]; c != nil {
		return maps.Clone(c.killed)
	}

	return nil
}

// uses keeps each Bash tool_use's description until its result names a shell.
func (c *shellScan) uses(blocks []toolBlock) {
	for _, bl := range blocks {
		if bl.Type == blockToolUse && bl.Name == "Bash" {
			desc := bl.Input.Description
			if desc == "" {
				desc = shellDesc
			}

			c.pending[bl.ID] = pendingUse{desc, firstLine(bl.Input.Command), c.off}
		}
	}
}

// started notes the shell a tool result started, described by its tool_use.
func (c *shellScan) started(rec *toolRecord, blocks []toolBlock) {
	//nolint:tagliatelle // Claude Code transcript wire format
	var res struct {
		ID string `json:"backgroundTaskId"`
	}

	if json.Unmarshal(rec.Result, &res) != nil || res.ID == "" {
		return
	}

	at, _ := time.Parse(time.RFC3339Nano, rec.Timestamp)

	for _, bl := range blocks {
		if bl.Type != "tool_result" {
			continue
		}

		desc, cmd := shellDesc, ""
		if u, ok := c.pending[bl.ToolUseID]; ok {
			desc, cmd = u.desc, u.cmd

			delete(c.pending, bl.ToolUseID)
		}

		c.starts = append(c.starts, shellStart{id: res.ID, desc: desc, cmd: cmd, at: at})
	}
}

// firstLine is the first line of s, cut to cmdRunes runes.
func firstLine(s string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(s), "\n")
	if r := []rune(line); len(r) > cmdRunes {
		return string(r[:cmdRunes])
	}

	return line
}
