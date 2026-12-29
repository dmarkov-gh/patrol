// Package launch keeps what each claude patrol launched took: tokens, active minutes, model, and whom it called.
package launch

import (
	"bufio"
	"bytes"
	"cmp"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"patrol/internal/claude"
)

// Call is what one callee took: subagent runs with their tokens, or expert calls.
type Call struct {
	Calls  int `json:"calls"`
	Tokens int `json:"tokens,omitempty"`
}

// Tally is one conversation as its transcript and its subagents' transcripts tell it.
type Tally struct {
	Model   string          `json:"model"`
	Tokens  int             `json:"tokens"`
	Minutes int             `json:"minutes"`
	Last    int64           `json:"last"` // unix time of the newest record
	Calls   map[string]Call `json:"calls"`
	Usage   *Usage          `json:"usage,omitempty"`

	requests []claude.TokenUsage // the requests of the main transcript, in order
}

// Usage is what a conversation's requests took apart: thinking is part of Output, Input + CacheCreation + Output are the
// Tokens. First*, CLI, Latch, MainRequests: main only. FirstCacheRead and CacheRead (all requests') are nil when unknown.
type Usage struct {
	Input          int  `json:"input"`
	CacheCreation  int  `json:"cache_creation"`
	CacheRead      *int `json:"cache_read,omitempty"`
	Output         int  `json:"output"`
	Thinking       int  `json:"thinking"`
	Requests       int  `json:"requests"`
	ToolCalls      int  `json:"tool_calls"`
	ResultChars    int  `json:"result_chars"`
	FirstPrompt    int  `json:"first_prompt"`
	FirstCacheRead *int `json:"first_cache_read,omitempty"`
	// FirstCacheCreation is the first request's cache creation, nil when unknown.
	FirstCacheCreation *int   `json:"first_cache_creation,omitempty"`
	MainRequests       int    `json:"main_requests"`
	CLI                string `json:"cli,omitempty"`
	Latch              string `json:"latch,omitempty"`
}

const cacheReadWeight = 0.1

// Weighted is input + cache creation + output + 0.1 x cache read; a launch without usage counts its Tokens.
func (l *Launch) Weighted() int {
	u := l.Usage
	if u == nil {
		return l.Tokens
	}

	read := 0
	if u.CacheRead != nil {
		read = *u.CacheRead
	}

	return u.Input + u.CacheCreation + u.Output + int(math.Round(cacheReadWeight*float64(read)))
}

type content struct {
	Type      string          `json:"type"`
	Name      string          `json:"name"`
	ID        string          `json:"id"`
	ToolUseID string          `json:"tool_use_id"`
	Text      string          `json:"text"`
	Body      json.RawMessage `json:"content"`
	Input     struct {
		Command string `json:"command"`
	} `json:"input"`
}

// askCall is a `patrol ask AGENT` in a Bash call.
var askCall = regexp.MustCompile(`patrol ask (?:-\S+ \S+ )*([a-z][a-z-]*)`)

const (
	lineStart = 1 << 20
	lineMax   = 64 << 20
	msPerSec  = 1000
	idleGap   = 10 * time.Minute // the Bash tool's limit; a longer silence is sleep or a hang
)

// Read tallies the transcript at path and the subagents' beside it; a missing transcript is the zero Tally.
func Read(path string) Tally {
	t := Tally{Calls: map[string]Call{}}

	main := readOne(path)
	t.Model, t.Tokens, t.Minutes, t.Last = main.model(), main.tokens(), main.minutes(), main.last
	t.requests = main.requests()
	u := main.usage()
	u.MainRequests = u.Requests
	u.FirstPrompt, u.CLI, u.Latch = 0, main.cli, main.latch

	if len(t.requests) > 0 {
		first := t.requests[0]
		u.FirstPrompt, u.FirstCacheRead = first.Prompt(), &first.CacheRead
		u.FirstCacheCreation = &first.CacheCreation
	}

	// A stream log's result line totals the run; its assistant lines may hold partial usage.
	if r := main.result; r != nil {
		t.Tokens, t.Minutes = r.Usage.Spent(), roundMinutes(r.DurationMS)
		u.Input, u.CacheCreation, u.Output = r.Usage.Input, r.Usage.CacheCreation, r.Usage.Output
		u.CacheRead = &r.Usage.CacheRead
		u.Thinking = cmp.Or(r.Usage.Details.Thinking, u.Thinking)
	}

	for name, n := range main.asks {
		t.Calls["ask:"+name] = Call{Calls: n}
	}

	subs, _ := filepath.Glob(filepath.Join(strings.TrimSuffix(path, ".jsonl"), "subagents", "*.jsonl"))
	for _, f := range subs {
		s := readOne(f)
		kind := agentType(strings.TrimSuffix(f, ".jsonl") + ".meta.json")

		c := t.Calls[kind]
		c.Calls++
		c.Tokens += s.tokens()
		t.Calls[kind] = c
		t.Tokens += s.tokens()
		t.Last = max(t.Last, s.last)

		su := s.usage()
		u.Input += su.Input
		u.CacheCreation += su.CacheCreation
		*u.CacheRead += *su.CacheRead
		u.Output += su.Output
		u.Thinking += su.Thinking
		u.Requests += su.Requests
		u.ToolCalls += su.ToolCalls
		u.ResultChars += su.ResultChars
	}

	t.Usage = &u

	return t
}

func agentType(meta string) string {
	var m struct {
		AgentType string `json:"agentType"` //nolint:tagliatelle // Claude Code subagent meta format
	}

	if b, err := os.ReadFile(meta); err == nil && json.Unmarshal(b, &m) == nil && m.AgentType != "" {
		return m.AgentType
	}

	return "subagent"
}

type one struct {
	byID      claude.Spend
	parts     map[string]claude.TokenUsage
	order     []string // message ids of the requests, in order
	uses      map[string]bool
	results   map[string]bool
	chars     int
	cli       string
	latch     string
	idModel   map[string]string
	asks      map[string]int
	turns     int64 // ms of turn_duration records
	turnStart int64 // unix time of the first user record after the last turn_duration
	active    int64 // ms of gaps between records up to idleGap, api_error retries left out
	prev      int64 // unix time of the previous stamped record
	last      int64
	toolSeen  map[string]bool
	result    *claude.Record // the last result line, which only a stream log has
}

func readOne(path string) *one {
	o := &one{byID: claude.Spend{}, parts: map[string]claude.TokenUsage{}, uses: map[string]bool{}, results: map[string]bool{},
		idModel: map[string]string{}, asks: map[string]int{}, toolSeen: map[string]bool{}}

	f, err := os.Open(path)
	if err != nil {
		return o
	}
	defer f.Close()

	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, lineStart), lineMax)

	for sc.Scan() {
		if r, ok := claude.ParseLine(sc.Bytes()); ok {
			o.take(&r, sc.Bytes())
		}
	}

	return o
}

// stamp is the record's unix time, 0 when it has none, and moves last and active.
func (o *one) stamp(r *claude.Record) int64 {
	at, err := time.Parse(time.RFC3339Nano, r.Timestamp)
	if err != nil {
		return 0
	}

	gap := time.Duration(at.Unix()-o.prev) * time.Second
	if o.prev > 0 && gap > 0 && gap <= idleGap && r.Subtype != "api_error" {
		o.active += gap.Milliseconds()
	}

	o.prev = at.Unix()
	o.last = max(o.last, at.Unix())

	return at.Unix()
}

const (
	typeUser    = "user"
	typeToolUse = "tool_use"
)

func (o *one) take(r *claude.Record, line []byte) {
	stamp := o.stamp(r)

	if r.Version != "" {
		o.cli = r.Version
	}

	switch {
	case r.Type == "atis-latch":
		o.latch = cmp.Or(r.ATIS, o.latch)
	case r.Type == typeUser && bytes.Contains(line, []byte("tool_result")):
		o.takeResults(r)
		o.takeTurn(stamp)
	case r.Type == typeUser:
		o.takeTurn(stamp)
	case r.Type == "system" && r.Subtype == "turn_duration":
		o.turns += r.TurnMS
		o.turnStart = 0
	case r.Type == "assistant" && r.Message.ID != "":
		o.takeAssistant(r, line)
	case r.Type == "result":
		last := *r
		o.result = &last
	}
}

func (o *one) takeAssistant(r *claude.Record, line []byte) {
	o.byID.Add(r)

	if _, seen := o.parts[r.Message.ID]; !seen {
		o.order = append(o.order, r.Message.ID)
	}

	o.parts[r.Message.ID] = r.Message.Usage
	o.takeUses(r)

	if r.Message.Model != "" {
		o.idModel[r.Message.ID] = r.Message.Model
	}

	o.takeAsks(r, line)
}

func (o *one) takeTurn(stamp int64) {
	if o.turnStart == 0 {
		o.turnStart = stamp
	}
}

// takeUses counts each tool_use block once; a message's lines repeat its content.
func (o *one) takeUses(r *claude.Record) {
	var parts []content
	if json.Unmarshal(r.Message.Content, &parts) != nil {
		return
	}

	for _, p := range parts {
		if p.Type == typeToolUse && p.ID != "" {
			o.uses[p.ID] = true
		}
	}
}

// takeResults counts the text runes of each tool_result once: a string, or the text blocks of a list.
func (o *one) takeResults(r *claude.Record) {
	var parts []content
	if json.Unmarshal(r.Message.Content, &parts) != nil {
		return
	}

	for _, p := range parts {
		if p.Type != "tool_result" || o.results[p.ToolUseID] {
			continue
		}

		o.results[p.ToolUseID] = true

		var text string
		if json.Unmarshal(p.Body, &text) == nil {
			o.chars += utf8.RuneCountInString(text)

			continue
		}

		var blocks []content
		if json.Unmarshal(p.Body, &blocks) == nil {
			for _, b := range blocks {
				if b.Type == "text" {
					o.chars += utf8.RuneCountInString(b.Text)
				}
			}
		}
	}
}

// usage sums the transcript's requests, the last line of a message winning.
func (o *one) usage() Usage {
	var u Usage

	cacheRead := 0

	for _, p := range o.parts {
		u.Input += p.Input
		u.CacheCreation += p.CacheCreation
		cacheRead += p.CacheRead
		u.Output += p.Output
		u.Thinking += p.Details.Thinking
	}

	u.CacheRead = &cacheRead
	u.Requests = len(o.requests())
	u.ToolCalls = len(o.uses)
	u.ResultChars = o.chars

	return u
}

// requests are the usages of the requests that took tokens.
func (o *one) requests() []claude.TokenUsage {
	out := make([]claude.TokenUsage, 0, len(o.order))

	for _, id := range o.order {
		p := o.parts[id]
		if p.Prompt()+p.Output > 0 {
			out = append(out, p)
		}
	}

	return out
}

// takeAsks counts each `patrol ask` Bash call once; a message's lines repeat its content.
func (o *one) takeAsks(r *claude.Record, line []byte) {
	if !bytes.Contains(line, []byte("patrol ask ")) {
		return
	}

	var parts []content
	if json.Unmarshal(r.Message.Content, &parts) != nil {
		return
	}

	for i, p := range parts {
		key := r.Message.ID + "/" + strconv.Itoa(i)
		if p.Type != typeToolUse || p.Name != "Bash" || o.toolSeen[key] {
			continue
		}

		if m := askCall.FindStringSubmatch(p.Input.Command); m != nil {
			o.toolSeen[key] = true
			o.asks[m[1]]++
		}
	}
}

func (o *one) tokens() int { return o.byID.Total() }

// model is the one that spent the most tokens.
func (o *one) model() string {
	by := map[string]int{}
	for id, m := range o.idModel {
		by[m] += o.byID[id]
	}

	best := ""
	for m, n := range by {
		if best == "" || n > by[best] || n == by[best] && m < best {
			best = m
		}
	}

	return best
}

// minutes are the turns' (the open one to the newest record) when the transcript has them, else the active time.
func (o *one) minutes() int {
	ms := o.turns
	if ms > 0 && o.turnStart > 0 {
		ms += max(0, o.last-o.turnStart) * msPerSec
	}

	if ms == 0 {
		ms = o.active
	}

	return roundMinutes(ms)
}

func roundMinutes(ms int64) int {
	return int((time.Duration(ms) * time.Millisecond).Round(time.Minute) / time.Minute)
}
