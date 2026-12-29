package session

import (
	"context"
	"log/slog"
	"slices"

	"patrol/internal/claude"
	"patrol/internal/launch"
)

// noteLaunch records the conversation s runs now with args, its output in log if any; a launch never fails on it.
func (m *Sessions) noteLaunch(ctx context.Context, s *Session, args []string, log string) {
	profile := m.profiles.Route(s)
	l := &launch.Launch{Session: s.Name, Kind: string(s.Kind), Task: s.Task, ClaudeID: s.ClaudeID, Profile: profile,
		Transcript: m.Transcript(s), Model: flagOf(args, claude.FlagModel), Effort: flagOf(args, claude.FlagEffort)}
	l.Expected = launch.Facts{Cwd: s.Cwd, Agent: flagOf(args, claude.FlagAgent), Model: l.Model, Effort: l.Effort,
		Mode: flagOf(args, claude.FlagPermissionMode)}

	if log != "" && !claude.Persists(args) {
		l.Transcript, l.Log = log, true
	}

	if err := m.launches.Note(ctx, l); err != nil {
		slog.Warn("launch not recorded", "session", s.Name, "err", err)
	}
}

// SetConversation stores the conversation id the session named name runs now, and notes a new one as a launch.
func (m *Sessions) SetConversation(ctx context.Context, name string, s *Session, id string) error {
	if err := m.Set(ctx, name, map[string]any{"claude_id": id}); err != nil {
		return err
	}

	if id == "" || id == s.ClaudeID {
		return nil
	}

	s.ClaudeID = id

	return m.NoteConversation(ctx, s)
}

// NoteConversation records the conversation a clear or resume started in s, at the model and effort of its last one;
// it expects nothing, since a /model may precede it.
func (m *Sessions) NoteConversation(ctx context.Context, s *Session) error {
	profile := m.profiles.Route(s)
	l := &launch.Launch{Session: s.Name, Kind: string(s.Kind), Task: s.Task, ClaudeID: s.ClaudeID, Profile: profile,
		Transcript: m.Transcript(s)}

	prev, ok, err := m.launches.Latest(ctx, s.Name)
	if err != nil {
		return err
	}

	if ok {
		l.Model, l.Effort = prev.Model, prev.Effort
	} else {
		mdl := m.Models().AgentProfileOf(s.Name).Model
		l.Model, l.Effort = mdl.Model, mdl.Effort
	}

	return m.launches.Note(ctx, l)
}

// Launches reads and collects what each launch took.
func (m *Sessions) Launches() *launch.Store { return m.launches }

// CollectLaunches rereads the transcripts of the launches still open; one stays open while its session runs it.
func (m *Sessions) CollectLaunches(ctx context.Context) error {
	list, err := m.List(ctx, `state = ?`, StateRunning)
	if err != nil {
		return err
	}

	running := map[string]string{}

	for i := range list {
		if list[i].Alive() {
			running[list[i].Name] = list[i].ClaudeID
		}
	}

	return m.launches.Collect(ctx, func(name, claudeID string) bool { return running[name] == claudeID })
}

func flagOf(args []string, flag string) string {
	if i := slices.Index(args, flag); i >= 0 && i+1 < len(args) {
		return args[i+1]
	}

	return ""
}
