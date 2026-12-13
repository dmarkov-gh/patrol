package claude

import (
	"bytes"
	"encoding/json"
	"strings"
)

const (
	typeAssistant = "assistant"
	typeResult    = "result"
)

// TokenUsage is what a message or a whole run took; thinking is part of Output.
type TokenUsage struct {
	Input         int `json:"input_tokens"`
	Output        int `json:"output_tokens"`
	CacheCreation int `json:"cache_creation_input_tokens"`
	CacheRead     int `json:"cache_read_input_tokens"`
	Details       struct {
		Thinking int `json:"thinking_tokens"`
	} `json:"output_tokens_details"`
}

// Spent is the tokens stats and budgets count: cache reads are left out.
func (u TokenUsage) Spent() int { return u.Input + u.Output + u.CacheCreation }

// Prompt is the size of a request's prompt, cache reads included.
func (u TokenUsage) Prompt() int { return u.Input + u.CacheCreation + u.CacheRead }

// Record is one line of a stream-json log or a transcript.
//
//nolint:tagliatelle // Claude Code wire format
type Record struct {
	Type      string `json:"type"`
	Subtype   string `json:"subtype"`
	Timestamp string `json:"timestamp"`
	Model     string `json:"model"`
	Version   string `json:"version"`
	ATIS      string `json:"atis"`
	TurnMS    int64  `json:"durationMs"` // a transcript's turn_duration record
	Message   struct {
		ID      string          `json:"id"`
		Model   string          `json:"model"`
		Usage   TokenUsage      `json:"usage"`
		Content json.RawMessage `json:"content"`
	} `json:"message"`
	Result         string          `json:"result"`
	Structured     json.RawMessage `json:"structured_output"`
	IsError        bool            `json:"is_error"`
	TerminalReason string          `json:"terminal_reason"`
	APIErrorStatus int             `json:"api_error_status"`
	Errors         json.RawMessage `json:"errors"`
	DurationMS     int64           `json:"duration_ms"`
	Usage          TokenUsage      `json:"usage"`
	ModelUsage     map[string]struct {
		ContextWindow int `json:"contextWindow"`
	} `json:"modelUsage"`
	Denials []struct {
		Tool string `json:"tool_name"`
	} `json:"permission_denials"`
}

// APIFailed is whether r is a result that ended in an API error.
func (r *Record) APIFailed() bool {
	return r.Type == typeResult && r.IsError && r.TerminalReason == "api_error"
}

// ErrorText is the result text, else the errors joined, raw when they are not strings.
func (r *Record) ErrorText() string {
	if r.Result != "" {
		return r.Result
	}

	var list []string
	if json.Unmarshal(r.Errors, &list) == nil {
		return strings.Join(list, "; ")
	}

	return string(r.Errors)
}

// Spend is the tokens spent by message id; a message's lines repeat its usage, so the last one wins.
type Spend map[string]int

// Add takes r when it is an assistant record with a message id.
func (s Spend) Add(r *Record) {
	if r.Type == typeAssistant && r.Message.ID != "" {
		s[r.Message.ID] = r.Message.Usage.Spent()
	}
}

// Total sums the messages' tokens.
func (s Spend) Total() int {
	n := 0
	for _, v := range s {
		n += v
	}

	return n
}

// ParseLine is the record on line; false when it is none.
func ParseLine(line []byte) (Record, bool) {
	var r Record
	if json.Unmarshal(line, &r) != nil {
		return Record{}, false
	}

	return r, true
}

// LastResult is the last `result` record of a log and its line.
func LastResult(data []byte) (line []byte, r Record, ok bool) {
	for end := len(data); end >= 0; {
		start := bytes.LastIndexByte(data[:end], '\n')
		line = data[start+1 : end]
		end = start

		if !bytes.Contains(line, []byte(`"`+typeResult+`"`)) {
			continue
		}

		if r, ok = ParseLine(line); ok && r.Type == typeResult {
			return line, r, true
		}
	}

	return nil, Record{}, false
}
