package session

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"patrol/internal/claude"
)

const (
	transcriptTail = 256 << 10
	recSystem      = "system"
	// interruptGrace keeps a turn end that the Stop hook may still be recording out of Interrupted.
	interruptGrace = time.Minute
)

func transcriptDir() string {
	home, _ := os.UserHomeDir()

	return filepath.Join(home, ".claude", "projects")
}

// TranscriptPath is claude's conversation log of s: its cwd with every other character as '-', then its id.
func (s *Session) TranscriptPath(dir string) string {
	slug := strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' {
			return r
		}

		return '-'
	}, s.Cwd)

	return filepath.Join(dir, slug, s.ClaudeID+".jsonl")
}

// Transcript is the path of s's current conversation log.
func (m *Sessions) Transcript(s *Session) string {
	if dir := m.configDir(s); dir != "" {
		return s.TranscriptPath(filepath.Join(dir, "projects"))
	}

	return s.TranscriptPath(m.transcripts)
}

// TranscriptDirs are the dirs claude keeps conversation logs in, one per distinct profile config dir.
func (m *Sessions) TranscriptDirs() []string {
	var out []string

	for _, name := range m.profiles.Names() {
		dir := m.transcripts
		if d := m.profiles.Dir(name); d != "" {
			dir = filepath.Join(d, "projects")
		}

		if !slices.Contains(out, dir) {
			out = append(out, dir)
		}
	}

	return out
}

// interruptedAt is when the last turn of the transcript at path ended without its Stop hook, as an Esc ends one: a
// turn_duration record with no stop_hook_summary before it. Zero while a turn is open or the last one ran its hooks.
func interruptedAt(path string) time.Time {
	data := tail(path)
	if data == nil {
		return time.Time{}
	}

	return turnEnd(data)
}

// remoteClosedCode marks claude's record of a Remote Control chat ended or archived from another device or app.
const remoteClosedCode = "(code 4090)"

// RemoteClosed is whether the Claude app ended or archived s's chat since it started and no Remote Control connection
// followed.
func (m *Sessions) RemoteClosed(s *Session) bool {
	// The whole file: a long turn after the disconnect would push the record out of a tail.
	data, err := os.ReadFile(m.Transcript(s))
	if err != nil || !bytes.Contains(data, []byte(remoteClosedCode)) {
		return false
	}

	for _, line := range slices.Backward(bytes.Split(data, []byte("\n"))) {
		rec, ok := claude.ParseLine(line)
		if !ok || rec.Type != recSystem {
			continue
		}

		closed := rec.Subtype == "informational" && bytes.Contains(rec.Content, []byte(remoteClosedCode))
		if !closed && rec.Subtype != "bridge_status" {
			continue
		}

		at, err := time.Parse(time.RFC3339Nano, rec.Timestamp)

		return closed && err == nil && at.Unix() >= s.StartedAt
	}

	return false
}

// tail is the last transcriptTail bytes of the file at path, nil when it cannot be read.
func tail(path string) []byte {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()

	st, err := f.Stat()
	if err != nil {
		return nil
	}

	off := max(st.Size()-transcriptTail, 0)
	data := make([]byte, st.Size()-off)

	if _, err = f.ReadAt(data, off); err != nil {
		return nil
	}

	return data
}

const (
	// defaultContextWindow is the window ContextPercent assumes when the run log names none.
	defaultContextWindow = 200_000
	percent              = 100
	recAssistant         = "assistant"
)

// ContextPercent is how full s's conversation is: the input tokens of its last assistant record over the largest
// contextWindow on the result line of the log at log. A missing transcript gives 0.
func (m *Sessions) ContextPercent(s *Session, log string) int {
	data := tail(m.Transcript(s))
	if data == nil {
		return 0
	}

	return min(percent, lastUsage(data)*percent/contextWindow(log))
}

// lastUsage is the input tokens of the last assistant record in data that reports any.
func lastUsage(data []byte) int {
	for _, line := range slices.Backward(bytes.Split(data, []byte("\n"))) {
		rec, ok := claude.ParseLine(line)
		if !ok || rec.Type != recAssistant {
			continue
		}

		if n := rec.Message.Usage.Prompt(); n > 0 {
			return n
		}
	}

	return 0
}

func contextWindow(log string) int {
	data, err := os.ReadFile(log)
	if err != nil {
		return defaultContextWindow
	}

	window := 0

	for line := range bytes.SplitSeq(data, []byte("\n")) {
		rec, ok := claude.ParseLine(line)
		if !ok || rec.Type != "result" {
			continue
		}

		for _, u := range rec.ModelUsage {
			window = max(window, u.ContextWindow)
		}
	}

	if window <= 0 {
		return defaultContextWindow
	}

	return window
}

// turnEnd reads interruptedAt's answer from the transcript's tail.
func turnEnd(data []byte) time.Time {
	var ended time.Time

	lines := bytes.Split(data, []byte("\n"))
	for _, line := range slices.Backward(lines) {
		rec, ok := claude.ParseLine(line)
		if !ok {
			continue
		}

		switch {
		case rec.Type == "user" || rec.Type == recAssistant:
			return ended
		case rec.Type != recSystem:
		case rec.Subtype == "stop_hook_summary":
			return time.Time{}
		case rec.Subtype == "turn_duration" && ended.IsZero():
			ended, _ = time.Parse(time.RFC3339Nano, rec.Timestamp)
		}
	}

	return time.Time{}
}

// Interrupted records the turn end of each running session patrol holds busy whose transcript says an interrupt ended it,
// and returns them as they were.
func (m *Sessions) Interrupted(ctx context.Context) ([]Session, error) {
	list, err := m.List(ctx, `state = ? AND workspace != '' AND busy_at >= idle_at`, StateRunning)
	if err != nil {
		return nil, err
	}

	var out []Session

	for _, s := range list { //nolint:gocritic // copy is intended
		at := interruptedAt(m.Transcript(&s))
		if at.IsZero() || at.UnixMilli() < s.BusyAt || m.now().Sub(at) < interruptGrace {
			continue
		}

		if err := m.TurnEnded(ctx, &s); err != nil {
			return out, err
		}

		out = append(out, s)
	}

	return out, nil
}
