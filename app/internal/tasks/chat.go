package tasks

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"patrol/internal/bus"
	"patrol/internal/session"
	"patrol/internal/tracker"
)

// ErrChatOpen refuses what the task's open research chat holds; the page shows it as the reason.
var ErrChatOpen = fmt.Errorf("%w: the research chat", tracker.ErrState)

// errChatOpen is ErrChatOpen naming the task.
func errChatOpen(key string) error {
	return fmt.Errorf("%w of %s is open and holds the task: close it first", ErrChatOpen, key)
}

// ChatOpen: the task's research chat runs, which holds the task. The sweep ends a row whose claude died, which ends the hold.
func (t *Tasks) ChatOpen(ctx context.Context, key string) (bool, error) {
	if t.sessions == nil {
		return false, nil
	}

	s, err := t.sessions.Get(ctx, session.TaskChatName(key))
	if err != nil {
		return false, err
	}

	return s != nil && s.Kind == session.KindChat && s.Task == key && s.State == session.StateRunning, nil
}

// ChatLock is the refusal every entry into the task takes while its research chat is open, else nil.
func (t *Tasks) ChatLock(ctx context.Context, key string) error {
	open, err := t.ChatOpen(ctx, key)
	if err != nil {
		return err
	}

	if open {
		return errChatOpen(key)
	}

	return nil
}

// chatBlocker is why the task must stay while its research chat is open.
func (t *Tasks) chatBlocker(ctx context.Context, key string) ([]string, error) {
	open, err := t.ChatOpen(ctx, key)
	if err != nil || !open {
		return nil, err
	}

	return []string{"the research chat is open: close it"}, nil
}

// OpenChat opens the task's research chat on pick. It refuses while the task's planner runs, a run waiting for an answer
// included: the user stops the planner first.
func (t *Tasks) OpenChat(ctx context.Context, key string, pick session.ChatPick) error {
	if err := t.hqStopped(ctx, key); err != nil {
		return err
	}

	if err := t.ensureTask(ctx, key); err != nil {
		return err
	}

	if err := t.ensureCardDir(key); err != nil {
		return err
	}

	err := t.sessions.OpenTaskChat(ctx, key, "/task-chat "+key, pick)
	if errors.Is(err, session.ErrHeld) {
		return errPlannerRuns(key, " started meanwhile")
	}

	if err != nil {
		return err
	}

	t.takeInProgress(ctx, key)

	return t.Log(ctx, key, KindSession, "research chat opened")
}

// hqStopped refuses while the task's planner runs.
func (t *Tasks) hqStopped(ctx context.Context, key string) error {
	planner, err := t.sessions.Get(ctx, key)
	if err != nil || planner == nil || planner.Kind != session.KindPlanner || planner.State != session.StateRunning {
		return err
	}

	return errPlannerRuns(key, " is running")
}

func errPlannerRuns(key, state string) error {
	return fmt.Errorf("%w: planner of %s%s: stop the planner first, then open the research chat", tracker.ErrState, key, state)
}

// ChatDone hands the chat's result to the task: it commits the card and sends the text to the planner as a delivery
// of the task, which patrol's next redeliver pass starts; ChatDone itself starts nothing.
func (t *Tasks) ChatDone(ctx context.Context, key, text string) error {
	text = strings.TrimSpace(text)

	if err := t.CommitCard(ctx, key, "Update "+key+" card"); err != nil {
		return err
	}

	_, err := t.sessions.SayRow(ctx, &bus.Row{Recipient: key, Sender: session.TaskChatName(key),
		Kind: bus.KindMessage, Task: key, Blocks: bus.TextBlocks(text), Expects: bus.ExpectsAnswer})

	return err
}

// ChatResult: the task's research chat handed in a result at or after since.
func (t *Tasks) ChatResult(ctx context.Context, key string, since int64) (bool, error) {
	handed, err := bus.SentSince(ctx, t.db, key, session.TaskChatName(key), bus.KindMessage, since)
	if err != nil {
		return false, fmt.Errorf("chat result %s: %w", key, err)
	}

	return handed, nil
}

// chatClosed journals that the task's chat ended, as who, and commits the card it edited.
func (t *Tasks) chatClosed(ctx context.Context, s *session.Session, who, how string) error {
	handed, err := t.ChatResult(ctx, s.Task, s.StartedAt)
	if err != nil {
		return err
	}

	text := "research chat " + how
	if !handed {
		text += ": closed without a result"
	}

	return errors.Join(t.CommitCard(ctx, s.Task, "Update "+s.Task+" card"), t.LogAs(ctx, s.Task, KindSession, who, text))
}
