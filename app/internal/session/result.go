package session

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"

	"patrol/internal/launch"
	"patrol/internal/store"
)

// Conversation is a claude conversation a chat can resume: its id, the profile that keeps it and the cwd it ran in.
type Conversation struct {
	ClaudeID, Profile, Cwd string
}

var (
	// ErrNoConversation: the result's conversation was never kept or its transcript is gone.
	ErrNoConversation = errors.New("no conversation to continue")

	errNoClaudeID = errors.New("the session has no conversation id")
)

// KeepReport stores the conversation of s as the one that wrote the report slug, over an earlier one.
func (m *Sessions) KeepReport(ctx context.Context, slug string, s *Session) error {
	if s.ClaudeID == "" {
		return fmt.Errorf("keep report %s: %s: %w", slug, s.Name, errNoClaudeID)
	}

	err := store.Tx(ctx, m.db, func(ctx context.Context, tx *sql.Tx) error {
		_, err := store.Exec(ctx, tx, `INSERT INTO report_chat (slug, claude_id, profile, cwd, at) VALUES (?, ?, ?, ?, ?)
			ON CONFLICT (slug) DO UPDATE SET claude_id = excluded.claude_id, profile = excluded.profile, cwd = excluded.cwd,
				at = excluded.at`, slug, s.ClaudeID, m.profiles.Route(s), s.Cwd, m.now().Unix())

		return err
	})
	if err != nil {
		return fmt.Errorf("keep report %s: %w", slug, err)
	}

	return nil
}

// DropReport forgets the conversation that wrote the report slug.
func (m *Sessions) DropReport(ctx context.Context, slug string) error {
	err := store.Tx(ctx, m.db, func(ctx context.Context, tx *sql.Tx) error {
		_, err := store.Exec(ctx, tx, `DELETE FROM report_chat WHERE slug = ?`, slug)

		return err
	})
	if err != nil {
		return fmt.Errorf("drop report %s: %w", slug, err)
	}

	return nil
}

// ReportConversations are the kept conversations by report slug, those without a transcript left out.
func (m *Sessions) ReportConversations(ctx context.Context) (map[string]Conversation, error) {
	type row struct {
		slug string
		c    Conversation
	}

	rows, err := store.All(ctx, m.db, func(sc store.Scanner) (row, error) {
		var r row

		err := sc.Scan(&r.slug, &r.c.ClaudeID, &r.c.Profile, &r.c.Cwd)

		return r, err
	}, `SELECT slug, claude_id, profile, cwd FROM report_chat`)
	if err != nil {
		return nil, fmt.Errorf("report conversations: %w", err)
	}

	out := map[string]Conversation{}

	for i := range rows {
		if m.HasConversation(&rows[i].c) {
			out[rows[i].slug] = rows[i].c
		}
	}

	return out, nil
}

// ReportConversation is the conversation that wrote the report slug; false when none is kept or its transcript is gone.
func (m *Sessions) ReportConversation(ctx context.Context, slug string) (c Conversation, ok bool, err error) {
	all, err := m.ReportConversations(ctx)
	if err != nil {
		return Conversation{}, false, err
	}

	c, ok = all[slug]

	return c, ok, nil
}

// HasConversation: the transcript of c is on disk, so claude can resume it.
func (m *Sessions) HasConversation(c *Conversation) bool {
	if c.ClaudeID == "" {
		return false
	}

	_, err := os.Stat(m.Transcript(&Session{Kind: KindChat, ClaudeID: c.ClaudeID, Profile: c.Profile, Cwd: c.Cwd}))

	return err == nil
}

// LaunchConversation is the conversation of the launch l; false when its transcript is gone.
func (m *Sessions) LaunchConversation(l *launch.Launch) (c Conversation, ok bool) {
	c = Conversation{ClaudeID: l.ClaudeID, Profile: l.Profile, Cwd: cmp.Or(l.Expected.Cwd, m.paths.Root)}

	ok = m.HasConversation(&c)

	return c, ok
}

// ChatOn is the chat that holds the conversation claudeID, a running one first, then the newest; nil for none.
func (m *Sessions) ChatOn(ctx context.Context, claudeID string) (*Session, error) {
	if claudeID == "" {
		return nil, nil //nolint:nilnil // no chat is not an error
	}

	list, err := m.List(ctx, `kind = ? AND claude_id = ?`, KindChat, claudeID)
	if err != nil || len(list) == 0 {
		return nil, err
	}

	for i := range list {
		if list[i].State == StateRunning {
			return &list[i], nil
		}
	}

	return &list[len(list)-1], nil
}

// ContinueChat opens c in a chat: the running one that holds it is focused, an ended or parked one resumed, else a new
// chat named title resumes it. ErrNoConversation when its transcript is gone.
func (m *Sessions) ContinueChat(ctx context.Context, c *Conversation, title string) error {
	chat, err := m.ChatOn(ctx, c.ClaudeID)
	if err != nil {
		return err
	}

	if chat != nil && chat.State == StateRunning {
		return m.Focus(ctx, chat.Name)
	}

	if !m.HasConversation(c) {
		return fmt.Errorf("%s: %w", title, ErrNoConversation)
	}

	if chat != nil {
		return m.Resume(ctx, chat.Name)
	}

	_, err = m.newChat(ctx, ChatPick{}, &Session{ClaudeID: c.ClaudeID, Profile: c.Profile, Cwd: c.Cwd, Title: title}, "", nil)

	return err
}
