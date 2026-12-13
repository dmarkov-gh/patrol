package flowtest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"patrol/internal/engine"
	"patrol/internal/proc"
	"patrol/internal/session"
)

var errNoAnswer = errors.New("no answer")

// Sessions answers each step at once: act edits the worktree, the answer goes to the log as claude's result line.
type Sessions struct {
	TB        testing.TB
	Answers   map[string]func(st string) (engine.Answer, func())
	Ran       []string
	Prompts   map[string][]string // the prompts each role was given
	Launched  []session.Session
	Argv      [][]string      // the claude argv of each launch
	UseModels *session.Models // what Models answers; nil: session.NewModels
	Live      bool            // every launched step runs on
	stopMu    sync.Mutex
	Stops     []string
	StopErr   error             // what Stop answers
	StopHook  func(name string) // runs in Stop before it answers
	Rows      map[string]*session.Session
	Percent   map[string]int    // context percent per session name
	Logs      map[string]string // the conversation log path per claude id; an id with none has no log
	Chats     []OpenedChat
	Folders   map[string]string // the profile of each folder; any other path is on work
	Probed    []string          // the profile of each Transcript probe
	Host      *proc.Host        // the Host HostCtx hands the engine's calls
	DetachErr error             // fails every launch when set
}

var _ engine.Sessions = (*Sessions)(nil)

// OpenedChat is a review chat the fake opened.
type OpenedChat struct {
	ID                             int64
	Cwd, ClaudeID, Profile, Prompt string
}

func (f *Sessions) FolderProfile(path string) string {
	best, profile := -1, session.RouteWork

	for dir, p := range f.Folders {
		if strings.HasPrefix(path, dir) && len(dir) > best {
			best, profile = len(dir), p
		}
	}

	return profile
}

func (f *Sessions) ContextPercent(s *session.Session, _ string) int { return f.Percent[s.Name] }

func (f *Sessions) Transcript(s *session.Session) string {
	f.Probed = append(f.Probed, s.Profile)

	if p, ok := f.Logs[s.ClaudeID]; ok {
		return p
	}

	return filepath.Join(os.TempDir(), "no-such-log", s.ClaudeID)
}

func (f *Sessions) OpenReviewChat(_ context.Context, id int64, cwd, claudeID, profile, prompt string, _ session.Model) error {
	f.Chats = append(f.Chats, OpenedChat{ID: id, Cwd: cwd, ClaudeID: claudeID, Profile: profile, Prompt: prompt})

	if f.Rows == nil {
		f.Rows = map[string]*session.Session{}
	}

	name := session.ReviewChatName(id)
	f.Rows[name] = &session.Session{Name: name, Kind: session.KindChat, State: session.StateRunning, Cwd: cwd, ClaudeID: claudeID,
		StartedAt: time.Now().Unix()}

	return nil
}

func (f *Sessions) Detached(_ context.Context, s *session.Session, args []string, prompt, log string, _ func()) error {
	if f.DetachErr != nil {
		return f.DetachErr
	}

	role := ""

	for k := range args {
		if args[k] == "--agent" {
			role = args[k+1]
		}
	}

	f.Ran = append(f.Ran, role)
	f.Launched = append(f.Launched, *s)
	f.Argv = append(f.Argv, args)

	if f.Prompts == nil {
		f.Prompts = map[string][]string{}
	}

	f.Prompts[role] = append(f.Prompts[role], prompt)

	answers := f.Answers[role]
	if answers == nil {
		err := fmt.Errorf("%w for %s (%s)", errNoAnswer, role, s.Name)
		f.TB.Errorf("%v", err)

		return err
	}

	a, act := answers(s.Name)
	if act != nil {
		act()
	}

	if f.Live {
		return nil
	}

	out, err := json.Marshal(a)
	if err != nil {
		return fmt.Errorf("answer: %w", err)
	}

	line, err := json.Marshal(resultLine{Type: "result", Output: out})
	if err != nil {
		return fmt.Errorf("result line: %w", err)
	}

	if err := os.WriteFile(log, append(line, '\n'), filePerm); err != nil {
		return fmt.Errorf("step log: %w", err)
	}

	return nil
}

// resultLine is claude's last log line, which carries the step's answer.
type resultLine struct {
	Type   string          `json:"type"`
	Result string          `json:"result"`
	Output json.RawMessage `json:"structured_output"`
}

func (f *Sessions) Get(_ context.Context, name string) (*session.Session, error) {
	if s := f.Rows[name]; s != nil {
		return s, nil
	}

	if f.Live {
		return &session.Session{Name: name, PID: 1, State: session.StateRunning}, nil
	}

	return nil, nil //nolint:nilnil // no session, as Sessions.Get
}

func (f *Sessions) Models() *session.Models {
	if f.UseModels != nil {
		return f.UseModels
	}

	return session.NewModels().WithRoles(Roles())
}

func (f *Sessions) Stop(_ context.Context, name string) error {
	if f.StopHook != nil {
		f.StopHook(name)
	}

	f.stopMu.Lock()
	defer f.stopMu.Unlock()

	f.Stops = append(f.Stops, name)

	return f.StopErr
}
