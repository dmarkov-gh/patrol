package tasks

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"patrol/internal/card"
	"patrol/internal/journal"
	"patrol/internal/paths"
	"patrol/internal/proc"
	"patrol/internal/session"
)

type (
	Event struct {
		At   int64  `json:"at"`
		Kind string `json:"kind"`
		Text string `json:"text"`
		Who  string `json:"who,omitempty"`
		// Message is the delivery a note or an answer rode on, 0 for none.
		Message int64 `json:"message,omitempty"`
	}

	FeedEvent struct {
		Event

		Task string
	}
)

// messagePayload is the payload of a comment or an answer: the delivery it rode on.
type messagePayload struct {
	Message int64 `json:"message"`
}

// Log appends patrol's act to the task's journal.
func (t *Tasks) Log(ctx context.Context, key, kind, text string) error {
	return t.LogAs(ctx, key, kind, actorPatrol, text)
}

// LogAs appends to the task's journal as who, a member or a session name, recorded as its member and that session.
func (t *Tasks) LogAs(ctx context.Context, key, kind, who, text string) error {
	actor, name := journal.By(who)

	_, err := journal.Record(ctx, t.db, &journal.Event{At: t.now().Unix(), Kind: kind, Actor: actor, Task: key, Text: text,
		Session: name})
	if err != nil {
		return fmt.Errorf("log %s: %w", key, err)
	}

	return nil
}

// Feed is the newest n events of the given kinds across tasks, newest first.
func (t *Tasks) Feed(ctx context.Context, kinds []string, n int) ([]FeedEvent, error) {
	if len(kinds) == 0 {
		return nil, nil
	}

	events, err := journal.List(ctx, t.db, &journal.Query{Kinds: kinds, Limit: n, Newest: true})
	if err != nil {
		return nil, err
	}

	out := make([]FeedEvent, 0, len(events))
	for k := len(events) - 1; k >= 0; k-- {
		out = append(out, FeedEvent{Task: events[k].Task, Event: taskEvent(&events[k])})
	}

	return out, nil
}

// Journal is the task's last n events, oldest first.
func (t *Tasks) Journal(ctx context.Context, key string, n int) ([]Event, error) {
	events, err := journal.List(ctx, t.db, &journal.Query{Task: key, Skip: journal.Chatter(), Limit: n, Newest: true})
	if err != nil {
		return nil, fmt.Errorf("journal %s: %w", key, err)
	}

	out := make([]Event, 0, len(events))
	for k := range events {
		out = append(out, taskEvent(&events[k]))
	}

	return out, nil
}

// chatResultSay: the say is the research chat's result to its task's planner.
func chatResultSay(e *journal.Event) bool {
	var p struct {
		Sender string `json:"sender"`
	}

	return e.Task != "" && e.Session == e.Task && json.Unmarshal(e.Payload, &p) == nil && p.Sender == session.TaskChatName(e.Task)
}

func taskEvent(e *journal.Event) Event {
	if e.Kind == journal.Say {
		if chatResultSay(e) {
			return Event{At: e.At, Kind: "chat.result", Text: e.Text, Who: e.Actor}
		}

		return Event{At: e.At, Kind: "mail", Text: "to " + e.Session + ": " + e.Text, Who: e.Actor}
	}

	var p messagePayload

	if e.Kind == EventComment || e.Kind == KindAskAnswered {
		_ = json.Unmarshal(e.Payload, &p)
	}

	return Event{At: e.At, Kind: e.Kind, Text: e.Text, Who: e.Actor, Message: p.Message}
}

// CommitCard commits the task's files in the _work repo, if any changed.
func (t *Tasks) CommitCard(ctx context.Context, key, message string) error {
	err := t.commitCard(ctx, "tasks/"+key, message)

	t.mu.Lock()
	defer t.mu.Unlock()

	if err != nil {
		if t.uncommitted == nil {
			t.uncommitted = map[string]bool{}
		}

		t.uncommitted[key] = true
	} else {
		delete(t.uncommitted, key)
	}

	return err
}

const commitRetryWait = 300 * time.Millisecond

// commitWarn commits the card after a render, retrying a few times for an index.lock race; any failure only warns.
func (t *Tasks) commitWarn(ctx context.Context, key, message string) {
	after := t.after
	if after == nil {
		after = time.After
	}

	err := t.CommitCard(ctx, key, message)
	for range 3 {
		if err == nil || !strings.Contains(err.Error(), "index.lock") {
			break
		}

		select {
		case <-ctx.Done():
			return
		case <-after(commitRetryWait):
		}

		err = t.CommitCard(ctx, key, message)
	}

	if err != nil {
		fmt.Fprintf(t.errOut(), "patrol: %s card not committed: %v\n", key, err)
	}
}

func (t *Tasks) commitCard(ctx context.Context, path, message string) error {
	if err := t.ensureWork(ctx); err != nil {
		return err
	}

	return commitIn(ctx, t.paths.Work, path, message)
}

// commitEnv is Unsigned with pathspecs literal: a session may have named a file like a glob.
func commitEnv() []string {
	return slices.Concat(proc.Unsigned(), []string{envLiteralPathspecs})
}

// commitIn commits path in the repo at dir, unsigned, if it changed.
func commitIn(ctx context.Context, dir, path, message string) error {
	return commitPaths(ctx, dir, []string{path}, message)
}

// commitPaths commits the paths in the repo at dir as one commit, unsigned, if any changed.
func commitPaths(ctx context.Context, dir string, files []string, message string) error {
	git := func(args ...string) (string, error) { return proc.GitEnv(ctx, dir, commitEnv(), args...) }

	status, err := git(append([]string{"status", "--porcelain", argsEnd}, files...)...)
	if err != nil || strings.TrimSpace(status) == "" {
		return err
	}

	_, err = git(append([]string{gitAdd, flagAll, argsEnd}, files...)...)
	if err == nil {
		_, err = git(append([]string{gitCommit, flagQuiet, flagMessage, message, argsEnd}, files...)...)
	}

	return err
}

var (
	taskKey      = regexp.MustCompile(`^` + card.TaskKey + `$`)
	workTask     = regexp.MustCompile(`^tasks/` + card.TaskKey + `$`)
	workEpic     = regexp.MustCompile(`^tasks/epics/(` + card.JiraKey + `)$`)
	workResearch = regexp.MustCompile(`^tasks/research/([a-z0-9][a-z0-9-]*)$`)

	ErrWorkPath  = errors.New("not a card path")
	ErrWorkScope = errors.New("outside the session's scope")
	ErrNoReport  = errors.New("no research report")
)

// WorkPath returns the card dir holding a path under _work, its commit subject and, for a task dir, its key.
func WorkPath(p string) (dir, subject, key string, err error) {
	parts := strings.Split(strings.TrimPrefix(filepath.Clean(p), paths.WorkDir+"/"), "/")

	for _, n := range []int{2, 3} {
		if len(parts) < n {
			continue
		}

		d := strings.Join(parts[:n], "/")

		if m := workTask.FindStringSubmatch(d); m != nil {
			return d, "Update " + m[1] + " card", m[1], nil
		}

		if m := workEpic.FindStringSubmatch(d); m != nil {
			return d, "Update epic " + m[1], "", nil
		}

		if m := workResearch.FindStringSubmatch(d); m != nil {
			return d, "Update research " + m[1], "", nil
		}
	}

	return "", "", "", fmt.Errorf("%w: %q; KEY, tasks/epics/KEY or tasks/research/SLUG, or a file in one", ErrWorkPath, p)
}

// CheckWorkScope refuses a worker-like session, and a task's planner for another task's dir.
func CheckWorkScope(sess, key string) error {
	if strings.Contains(sess, ":") {
		return fmt.Errorf("%w: %s is not a planner", ErrWorkScope, sess)
	}

	if key != "" && taskKey.MatchString(sess) && key != sess {
		return fmt.Errorf("%w: %s is %s's card", ErrWorkScope, key, sess)
	}

	return nil
}

// CommitPath commits a validated WorkPath in the _work repo, if it changed.
func (t *Tasks) CommitPath(ctx context.Context, path, subject string) error {
	return t.commitCard(ctx, path, subject)
}

// DeleteResearch removes tasks/research/SLUG with its kept conversation and commits the removal in the _work repo.
func (t *Tasks) DeleteResearch(ctx context.Context, slug string) error {
	rel := "tasks/research/" + slug
	if !workResearch.MatchString(rel) {
		return fmt.Errorf("%w: %q", ErrWorkPath, slug)
	}

	dir := filepath.Join(t.paths.Work, rel)
	if _, err := os.Stat(dir); err != nil {
		return fmt.Errorf("%w: %s: %w", ErrNoReport, slug, err)
	}

	err := os.RemoveAll(dir)
	if err != nil {
		return fmt.Errorf("delete research %s: %w", slug, err)
	}

	err = t.sessions.DropReport(ctx, slug)
	if err != nil {
		return err
	}

	return t.CommitPath(ctx, rel, "Delete research "+slug)
}

func (t *Tasks) workGit(ctx context.Context, args ...string) (string, error) {
	return proc.GitEnv(ctx, t.paths.Work, commitEnv(), args...)
}

func (t *Tasks) cardPath(key string) string {
	return filepath.Join(t.paths.Cards(), key, "task.md")
}
