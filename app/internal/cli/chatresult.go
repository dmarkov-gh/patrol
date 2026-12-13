package cli

import (
	"context"
	"errors"
	"regexp"
	"strings"

	"patrol/internal/agents"
	"patrol/internal/app"
	"patrol/internal/area"
	"patrol/internal/contract"
	"patrol/internal/journal"
	"patrol/internal/session"
)

// kindChatResult is the journal kind of a chat's result.
const kindChatResult = "chat.result"

var questionMark = regexp.MustCompile(`(?m)^Question:[ \t]*`)

// splitChatQuestion cuts the trailing `Question:` section off a chat's result; a marker with no result before it or
// no question after it is no question.
func splitChatQuestion(text string) (result, question string) {
	text = strings.TrimSpace(text)

	marks := questionMark.FindAllStringIndex(text, -1)
	if len(marks) == 0 {
		return text, ""
	}

	last := marks[len(marks)-1]

	result, question = strings.TrimSpace(text[:last[0]]), strings.TrimSpace(text[last[1]:])
	if result == "" || question == "" {
		return text, ""
	}

	return result, question
}

var nextRunMark = regexp.MustCompile(`(?m)^Next run:[ \t]*`)

// nextRunOf is the text after the last `Next run:` marker of a chat's result; empty when there is none.
func nextRunOf(result string) string {
	marks := nextRunMark.FindAllStringIndex(result, -1)
	if len(marks) == 0 {
		return ""
	}

	return strings.TrimSpace(result[marks[len(marks)-1][1]:])
}

// sendChatNextRun sends the result's `Next run:` text to the agent as a message from the chat, which starts its run.
func sendChatNextRun(ctx context.Context, runs *area.Runs, s *session.Session, agent, text string) error {
	if text == "" {
		return nil
	}

	_, err := runs.SayAnswer(ctx, agent, s.Name, text)

	return err
}

// checkChatQuestion refuses a question from a chat with neither the area role nor an item to put it on, and one with a
// command outside a block; it runs before the result is written, so a rerun of `chat done` keeps it once.
func checkChatQuestion(agent string, run *area.Run, question string) error {
	if question == "" {
		return nil
	}

	if err := contract.CheckQuestion(question); err != nil {
		return exitError{err, exitUsage}
	}

	if agents.Of(agent).Area != nil || run.Item != 0 {
		return nil
	}

	msg := "a chat without an area role or an issue has nobody to take the answer: end the result without a Question: section"

	return exitError{errors.New(msg), exitUsage}
}

// resultEvent is the chat.result event of the chat session s, about run.
func resultEvent(s *session.Session, actor string, run *area.Run, text string) journal.Event {
	return journal.Event{Kind: kindChatResult, Actor: actor, Session: s.Name, Text: text,
		Payload: journal.JSON(struct {
			Run int64 `json:"run"`
		}{run.ID})}
}

// recordChatResult journals the result as a chat.result event of the agent, then of every item and task the chat's
// session recorded events on since the run started, and of the run's own item.
func recordChatResult(ctx context.Context, a *app.App, s *session.Session, agent string, run *area.Run, text string) error {
	events, err := journal.List(ctx, a.DB, &journal.Query{Session: s.Name})
	if err != nil {
		return err
	}

	items, taskKeys := map[int64]bool{}, map[string]bool{}
	if run.Item != 0 {
		items[run.Item] = true
	}

	for i := range events {
		e := &events[i]
		if e.At < run.Started || e.Kind == kindChatResult {
			continue
		}

		if e.Item != 0 {
			items[e.Item] = true
		}

		if e.Task != "" {
			taskKeys[e.Task] = true
		}
	}

	out := []journal.Event{resultEvent(s, agent, run, text)}

	for id := range items {
		ev := resultEvent(s, agent, run, text)
		ev.Item = id
		out = append(out, ev)
	}

	for key := range taskKeys {
		ev := resultEvent(s, agent, run, text)
		ev.Task = key
		out = append(out, ev)
	}

	return recordAll(ctx, a, out)
}

// recordAgentChatResult journals the result once, on the run's item when it has one; the entries of what the
// executor carried out are its own.
func recordAgentChatResult(ctx context.Context, a *app.App, s *session.Session, agent string, run *area.Run, text string) error {
	ev := resultEvent(s, agent, run, text)
	ev.Item = run.Item

	return recordAll(ctx, a, []journal.Event{ev})
}

// recordTaskResult journals the result on task key as the actor.
func recordTaskResult(ctx context.Context, a *app.App, s *session.Session, actor string, run *area.Run, key, text string) error {
	ev := resultEvent(s, actor, run, text)
	ev.Task = key

	return recordAll(ctx, a, []journal.Event{ev})
}

// recordReposResult journals a repos chat's hand-over on the agent and on task key.
func recordReposResult(ctx context.Context, a *app.App, s *session.Session, run *area.Run, key, text string) error {
	if err := recordChatResult(ctx, a, s, run.Area, run, text); err != nil {
		return err
	}

	return recordTaskResult(ctx, a, s, run.Area, run, key, text)
}

func recordAll(ctx context.Context, a *app.App, events []journal.Event) error {
	for i := range events {
		if _, err := journal.Record(ctx, a.DB, &events[i]); err != nil {
			return err
		}
	}

	return nil
}

// fileChatQuestion files the chat's question for the user: an ask on the run's item, whose answer goes to the item's
// leader, else the agent's own ask.
func fileChatQuestion(ctx context.Context, runs *area.Runs, agent string, run *area.Run, question string) error {
	if err := checkChatQuestion(agent, run, question); err != nil {
		return err
	}

	_, err := runs.AddChatAsk(ctx, agent, run.ID, run.Item, &area.Ask{Text: question})

	return err
}
