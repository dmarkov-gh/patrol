package tracker

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"patrol/internal/store"
)

// MRText is the commit subject, which titles the MR, and the MR description; an empty one is unchanged unless
// NoDescription clears the description.
type MRText struct {
	Subject, Description string
	NoDescription        bool
}

// MREdit is a sent MR text the user changed.
type MREdit struct {
	Task, Repo  string
	Agent, Sent MRText
}

// unreadMREdits is the sent and changed pairs not marked read, oldest sent first, at most the bound number.
const unreadMREdits = `FROM mr_text WHERE sent = 1 AND read_at = 0
	AND (subject != agent_subject OR description != agent_description) ORDER BY sent_at, step LIMIT ?`

// UnreadMREdits is at most n of the user's edits of sent MR texts no deep pass has read.
func (s *Store) UnreadMREdits(ctx context.Context, n int) ([]MREdit, error) {
	out, err := store.All(ctx, s.db, func(r store.Scanner) (MREdit, error) {
		var e MREdit

		err := r.Scan(&e.Task, &e.Repo, &e.Agent.Subject, &e.Agent.Description, &e.Sent.Subject, &e.Sent.Description)

		return e, err
	}, `SELECT task, repo, agent_subject, agent_description, subject, description `+unreadMREdits, n)
	if err != nil {
		return nil, fmt.Errorf("unread MR edits: %w", err)
	}

	return out, nil
}

// ReadMREdits marks read those of the first n unread edits that were sent by before.
func (s *Store) ReadMREdits(ctx context.Context, before int64, n int) error {
	return s.change(ctx, func(t *txn) error {
		_, err := t.ExecContext(ctx, `UPDATE mr_text SET read_at = ?
			WHERE step IN (SELECT step `+unreadMREdits+`) AND sent_at <= ?`, t.at, n, before)
		if err != nil {
			return fmt.Errorf("read MR edits: %w", err)
		}

		return nil
	})
}

// EditMRText writes the user's texts into the draft outputs of the item: the subject into step draft, the description
// into step desc. The agent's texts stay in mr_text.
func (s *Store) EditMRText(ctx context.Context, item, draft, desc int64, edit MRText) error {
	return s.change(ctx, func(t *txn) error {
		cur, err := t.mrText(ctx, draft, desc)
		if err != nil {
			return err
		}

		next := MRText{Subject: cmp.Or(edit.Subject, cur.Subject), Description: cmp.Or(edit.Description, cur.Description)}
		if edit.NoDescription {
			next.Description = ""
		}

		if _, err := t.saveMRText(ctx, item, draft, cur, next, false); err != nil {
			return err
		}

		return errors.Join(t.setDraftText(ctx, draft, "$.subject", edit.Subject, false),
			t.setDraftText(ctx, desc, "$.description", edit.Description, edit.NoDescription))
	})
}

// RecordSentMRText records the draft outputs' texts as sent, keeping the agent's texts an edit recorded; edited says
// the sent subject differs from the agent's.
func (s *Store) RecordSentMRText(ctx context.Context, item, draft, desc int64) (bool, error) {
	var edited bool

	err := s.change(ctx, func(t *txn) error {
		cur, err := t.mrText(ctx, draft, desc)
		if err != nil {
			return err
		}

		edited, err = t.saveMRText(ctx, item, draft, cur, cur, true)

		return err
	})

	return edited, err
}

// mrText is the subject of step draft and the description of step desc.
func (t *txn) mrText(ctx context.Context, draft, desc int64) (MRText, error) {
	var out MRText

	for _, id := range []int64{draft, desc} {
		var (
			raw  string
			step Output
		)

		if err := t.QueryRowContext(ctx, `SELECT output FROM item_step WHERE id = ?`, id).Scan(&raw); err != nil {
			return out, fmt.Errorf("MR texts of step %d: %w", id, err)
		}

		if err := json.Unmarshal([]byte(raw), &step); err != nil {
			return out, fmt.Errorf("MR texts of step %d: %w", id, err)
		}

		if id == draft {
			out.Subject = step.Subject
		}

		if id == desc {
			out.Description = step.Description
		}
	}

	return out, nil
}

func (t *txn) saveMRText(ctx context.Context, item, draft int64, agent, text MRText, sent bool) (edited bool, err error) {
	var sentAt int64
	if sent {
		sentAt = t.at
	}

	err = t.QueryRowContext(ctx, `INSERT INTO mr_text
		(step, item, task, repo, agent_subject, agent_description, subject, description, sent, sent_at)
		SELECT ?, id, task, repo, ?, ?, ?, ?, ?, ? FROM item WHERE id = ?
		ON CONFLICT (step) DO UPDATE SET subject = excluded.subject, description = excluded.description,
		sent = max(sent, excluded.sent), sent_at = CASE WHEN excluded.sent THEN excluded.sent_at ELSE sent_at END,
		read_at = CASE WHEN subject = excluded.subject AND description = excluded.description THEN read_at ELSE 0 END
		RETURNING subject != agent_subject`,
		draft, agent.Subject, agent.Description, text.Subject, text.Description, sent, sentAt, item).Scan(&edited)
	if err != nil {
		return false, fmt.Errorf("MR texts of %d: %w", item, err)
	}

	return edited, nil
}

// setDraftText leaves the draft's text for an empty v unless wipe.
func (t *txn) setDraftText(ctx context.Context, step int64, path, v string, wipe bool) error {
	if wipe {
		v = ""
	} else if v == "" {
		return nil
	}

	if _, err := t.ExecContext(ctx, `UPDATE item_step SET output = json_set(output, ?, ?) WHERE id = ?`, path, v, step); err != nil {
		return fmt.Errorf("MR texts of step %d: %w", step, err)
	}

	return nil
}
