package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"

	"patrol/internal/app"
	"patrol/internal/patrol"
	"patrol/internal/session"
	"patrol/internal/sock"
	"patrol/internal/tasktracker"
)

const (
	kindJira        = "jira"
	toolUpdateIssue = "update_issue"
	toolCreateIssue = "create_issue"
)

// JiraCmd is `patrol jira`: read-only; exit 2 for a key outside the project, 3 for one not mine.
type JiraCmd struct {
	Me          JiraMe          `cmd:"" help:"the user's account"`
	Get         JiraGet         `cmd:"" help:"a Jira issue as text"`
	Search      JiraSearch      `cmd:"" help:"Jira issues matching a JQL query"`
	Transitions JiraTransitions `cmd:"" help:"the statuses a Jira issue can move to"`
}

// exitNotMine is the exit code of an issue that is not the user's, and of a session that already runs.
const exitNotMine = 3

// jiraOut prints out unless err is a refusal, which exits with its own code.
func jiraOut(out string, err error) error {
	switch {
	case errors.Is(err, tasktracker.ErrKey):
		return exitError{err, exitUsage}
	case errors.Is(err, tasktracker.ErrNotMine):
		return exitError{err, exitNotMine}
	case err != nil:
		return err
	}

	fmt.Print(out)

	return nil
}

// jiraRead answers r through the built app's tracker, else the running patrol's warm client, else one the app builds,
// which runs the credential commands.
func jiraRead(k *Ctx, r tasktracker.Request) (string, error) {
	if k.app != nil {
		return tasktracker.Answer(k.Context, k.app.TaskTracker, r)
	}

	socket := k.jiraSocket
	if socket == nil {
		socket = patrol.JiraSocket
	}

	if path, err := socket(); err == nil {
		out, err := tasktracker.Ask(k.Context, k.wire, path, r)
		if !errors.Is(err, sock.ErrNoServer) {
			return out, err
		}
	}

	a, err := k.App()
	if err != nil {
		return "", err
	}

	return tasktracker.Answer(k.Context, a.TaskTracker, r)
}

// JiraMe is `jira me`.
type JiraMe struct{}

// Run prints the account.
func (c *JiraMe) Run(k *Ctx) error {
	return jiraOut(jiraRead(k, tasktracker.Request{Op: tasktracker.OpMe}))
}

// JiraGet is `jira get`.
type JiraGet struct {
	Key string `arg:"" help:"Jira issue key"`
}

// Run prints the issue.
func (c *JiraGet) Run(k *Ctx) error {
	return jiraOut(jiraRead(k, tasktracker.Request{Op: tasktracker.OpGet, Key: c.Key}))
}

// JiraTransitions is `jira transitions`.
type JiraTransitions struct {
	Key string `arg:"" help:"Jira issue key"`
}

// Run prints the transitions.
func (c *JiraTransitions) Run(k *Ctx) error {
	return jiraOut(jiraRead(k, tasktracker.Request{Op: tasktracker.OpTransitions, Key: c.Key}))
}

// JiraSearch is `jira search`.
type JiraSearch struct {
	JQL string `arg:"" help:"the query"`
	Max int    `arg:"" optional:"" default:"20" help:"how many issues at most"`
}

// Run prints the matches, one a line.
func (c *JiraSearch) Run(k *Ctx) error {
	if c.Max < 1 || c.Max > tasktracker.MaxSearch {
		return bad("max", strconv.Itoa(c.Max))
	}

	return jiraOut(jiraRead(k, tasktracker.Request{Op: tasktracker.OpSearch, JQL: c.JQL, Max: c.Max}))
}

//nolint:tagliatelle // Claude Code's hook input and the Jira tools' own argument names
type jiraHookInput struct {
	Event string `json:"hook_event_name"`
	Tool  string `json:"tool_name"`
	Input struct {
		Key       string  `json:"issueKey"`
		Status    string  `json:"status"`
		AccountID *string `json:"accountId"`
		Project   string  `json:"project"`
		Desc      string  `json:"descriptionMarkdown"`
		Fields    struct {
			Summary string `json:"summary"`
		} `json:"fields"`
	} `json:"tool_input"`
}

// jiraHook refuses, before the call, a description that breaks jira.md's form, and journals after it a Jira write a
// task's session made through an MCP server, as no other hook sees it.
func jiraHook(ctx context.Context, a *app.App) error {
	var in jiraHookInput

	_ = json.NewDecoder(os.Stdin).Decode(&in)

	if in.Event == "PreToolUse" {
		return jiraRefusal(&in, a.Text.JiraBlocks())
	}

	text := jiraText(&in)
	if text == "" {
		return nil
	}

	name := os.Getenv(session.Env)

	s, err := a.Sessions.Get(ctx, name)
	if err != nil || s == nil || s.Task == "" {
		return err
	}

	return a.Tasks.LogAs(ctx, s.Task, kindJira, name, text)
}

// jiraRefusal is exit 2 with the fault of the description an update_issue or create_issue writes; nil otherwise.
func jiraRefusal(in *jiraHookInput, blocks []string) error {
	_, tool, _ := strings.Cut(in.Tool, "__jira_")
	if !slices.Contains([]string{toolUpdateIssue, toolCreateIssue}, tool) || in.Input.Desc == "" {
		return nil
	}

	fault := jiraDescFault(in.Input.Desc, blocks)
	if fault == "" {
		return nil
	}

	return exitError{fmt.Errorf("the Jira description breaks .claude/skills/task-start/jira.md: %s; fix the text and write again", fault), exitUsage}
}

// jiraText says what a Jira write did; "" for a read or a tool it does not know.
func jiraText(in *jiraHookInput) string {
	_, tool, ok := strings.Cut(in.Tool, "__jira_")
	if !ok {
		return ""
	}

	if say := jiraSayers()[tool]; say != nil {
		return say(in)
	}

	return ""
}

func jiraSayers() map[string]func(*jiraHookInput) string {
	return map[string]func(*jiraHookInput) string{
		"add_comment":          func(in *jiraHookInput) string { return "commented on " + in.Input.Key },
		"transition_to_status": func(in *jiraHookInput) string { return "moved " + in.Input.Key + " to " + in.Input.Status },
		"transition_issue":     func(in *jiraHookInput) string { return "moved " + in.Input.Key },
		"append_description":   func(in *jiraHookInput) string { return "added to the description of " + in.Input.Key },
		toolUpdateIssue:        jiraUpdated,
		"assign_issue":         jiraAssigned,
		toolCreateIssue: func(in *jiraHookInput) string {
			return fmt.Sprintf("created an issue in %s: %s", in.Input.Project, in.Input.Fields.Summary)
		},
	}
}

func jiraUpdated(in *jiraHookInput) string {
	if in.Input.Desc != "" {
		return "rewrote the description of " + in.Input.Key
	}

	return "updated " + in.Input.Key
}

func jiraAssigned(in *jiraHookInput) string {
	if in.Input.AccountID == nil || *in.Input.AccountID == "" {
		return "unassigned " + in.Input.Key
	}

	return "assigned " + in.Input.Key
}
