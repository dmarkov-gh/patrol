// Package rollouts keeps the deploys patrol checks after they run, apart from the task cards they outlive.
package rollouts

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"
)

const eventResult = "result"

const pollEvery = 300 * time.Millisecond

// Stopper ends a session by name.
type Stopper interface {
	Stop(ctx context.Context, name string) error
}

// Stop ends the running check of a deploy and its session.
func Stop(ctx context.Context, r *Repository, sessions Stopper, id int64) error {
	return withSession(ctx, r, sessions, id, func() error { return r.Stop(ctx, id, time.Now()) })
}

// Cancel takes a deploy off the schedule and ends the session of a check it runs.
func Cancel(ctx context.Context, r *Repository, sessions Stopper, id int64) error {
	return withSession(ctx, r, sessions, id, func() error { return r.Cancel(ctx, id, time.Now()) })
}

// Delete forgets a deploy and ends the session of a check it runs.
func Delete(ctx context.Context, r *Repository, sessions Stopper, id int64) error {
	return withSession(ctx, r, sessions, id, func() error { return r.Delete(ctx, id) })
}

// withSession records the change first, so patrol does not take the ended session for a failed attempt.
func withSession(ctx context.Context, r *Repository, sessions Stopper, id int64, change func() error) error {
	o, err := r.Get(ctx, id)
	if err != nil {
		return err
	}

	if err = change(); err != nil || o.Started() == nil {
		return err
	}

	return sessions.Stop(ctx, o.Session())
}

// LogPath is where a check's headless claude writes its stream-json.
func LogPath(run string, id int64, name string) string {
	return filepath.Join(run, "rollout", fmt.Sprintf("%d-%s.jsonl", id, name))
}

const maxLine = 160

// Tail prints log readably as it grows and returns once the check's result arrives or alive says it ended.
func Tail(ctx context.Context, w io.Writer, log string, alive func() bool) error {
	f, err := os.Open(log)
	if err != nil {
		return fmt.Errorf("open %s: %w", log, err)
	}

	defer f.Close()

	var (
		r    = bufio.NewReader(f)
		rest string
	)

	for {
		line, err := r.ReadString('\n')
		rest += line

		if err == nil {
			text, done := Render(rest)
			rest = ""

			if text != "" {
				fmt.Fprintln(w, text)
			}

			if done {
				return nil
			}

			continue
		}

		if !alive() {
			if text, _ := Render(rest); text != "" {
				fmt.Fprintln(w, text)
			}

			return nil
		}

		select {
		case <-ctx.Done():
			return fmt.Errorf("tail rollout: %w", ctx.Err())
		case <-time.After(pollEvery):
		}
	}
}

type (
	event struct {
		Type    string  `json:"type"`
		Result  string  `json:"result"`
		IsError bool    `json:"is_error"`
		Cost    float64 `json:"total_cost_usd"`
		Message struct {
			Content []block `json:"content"`
		} `json:"message"`
	}

	block struct {
		Type  string                     `json:"type"`
		Text  string                     `json:"text"`
		Name  string                     `json:"name"`
		Input map[string]json.RawMessage `json:"input"`
	}
)

// Render turns one stream-json line into readable text and says whether it is the final result.
// A line that is not an event is returned as it is, less control characters.
func Render(line string) (string, bool) {
	text, done := render(line)

	return printable(text), done
}

// printable drops control characters, which logs a check quotes could use to drive the terminal.
func printable(s string) string {
	return strings.Map(func(r rune) rune {
		if r != '\n' && r != '\t' && unicode.IsControl(r) {
			return -1
		}

		return r
	}, s)
}

func render(line string) (string, bool) {
	line = strings.TrimSpace(line)

	var e event
	if line == "" || json.Unmarshal([]byte(line), &e) != nil {
		return line, false
	}

	switch e.Type {
	case eventResult:
		head := "result"
		if e.IsError {
			head = "error"
		}

		return fmt.Sprintf("%s ($%.2f): %s", head, e.Cost, strings.TrimSpace(e.Result)), true
	case "assistant":
		var out []string

		for _, b := range e.Message.Content {
			switch b.Type {
			case "text":
				if t := strings.TrimSpace(b.Text); t != "" {
					out = append(out, t)
				}
			case "tool_use":
				out = append(out, "> "+b.Name+toolArg(b.Input))
			}
		}

		return strings.Join(out, "\n"), false
	}

	return "", false
}

func toolArg(in map[string]json.RawMessage) string {
	for _, k := range []string{"command", "file_path", "path", "pattern", "url", "skill", "description"} {
		var s string
		if json.Unmarshal(in[k], &s) != nil || s == "" {
			continue
		}

		s = strings.Join(strings.Fields(s), " ")
		if r := []rune(s); len(r) > maxLine {
			s = string(r[:maxLine]) + "…"
		}

		return " " + s
	}

	return ""
}
