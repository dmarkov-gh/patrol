// Package expert is `patrol ask`: one headless, read-only expert answer, recorded where it was asked.
package expert

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"

	"patrol/internal/card"
	"patrol/internal/claude"
	"patrol/internal/issueflow"
	"patrol/internal/journal"
	"patrol/internal/session"
	"patrol/internal/tracker"
)

// EventCall is the journal kind of one expert call; its payload is a Call.
const EventCall = tracker.EventExpert

// SessionPrefix starts an ask session's name, `ask:AGENT:N`.
const SessionPrefix = "ask"

const (
	ResAnswer = "answer"
	ResUnsure = "unsure"

	EndTimeout  = session.EndTimeout
	EndTokens   = session.EndTokens
	EndLaunch   = session.EndLaunch
	EndNoAnswer = "no answer"
)

var (
	ErrNested = errors.New("an expert does not call an expert")
	ErrSelf   = errors.New("an agent does not ask itself")
	ErrAgent  = errors.New("not an expert")
	ErrItem   = errors.New("the session already names an item")
	ErrScope  = errors.New("outside the expert's scope")
)

// Evidence is what work needs before it is filed as an issue.
const Evidence = "seen twice, or it cost the user a correction, a wait or a refusal, or a check fails; never a guessed cause"

// Sage is the expert outside every agent.
const Sage = "sage"

// Caller is who asks and what the call is recorded on.
type Caller struct {
	Session string `json:"session,omitempty"` // "" outside a patrol session
	Agent   string `json:"agent,omitempty"`   // the caller's own agent
	Item    int64  `json:"item,omitempty"`
	Step    int64  `json:"step,omitempty"`
	Task    string `json:"task,omitempty"`
}

var (
	taskSession = regexp.MustCompile(`^` + card.TaskKey + `(?::|$)`)
	areaSession = regexp.MustCompile(`^area:([a-z-]+):\d+$`)
)

// CallerOf is the caller of the session name; item is `--issue`, for a session that names none.
func CallerOf(name string, item int64) (Caller, error) {
	c := Caller{Session: name, Item: item}
	n, isStep := tracker.ParseStepSession(name)

	switch {
	case IsSession(name):
		return c, ErrNested
	case isStep:
		if item != 0 && item != n.Item {
			return c, fmt.Errorf("%w: #%d", ErrItem, n.Item)
		}

		c.Item, c.Agent, c.Step = n.Item, n.Role, n.Step
	case areaSession.MatchString(name):
		c.Agent = areaSession.FindStringSubmatch(name)[1]
	case taskSession.MatchString(name):
		c.Task = taskSession.FindStringSubmatch(name)[1]
	}

	return c, nil
}

// Who names the caller in a prompt and a feed line.
func (c *Caller) Who() string {
	switch {
	case c.Session == "":
		return "the user"
	case c.Session == tracker.AuthorDeputy:
		return "the deputy"
	case c.Step != 0:
		return fmt.Sprintf("the %s of item #%d", c.Agent, c.Item)
	case c.Agent != "":
		return fmt.Sprintf("the %s agent's area run", c.Agent)
	}

	return c.Session
}

// Check refuses an agent that is not one of experts or is the caller's own.
func (c *Caller) Check(agent string, experts []string) error {
	if !slices.Contains(experts, agent) {
		return fmt.Errorf("%w: %s; experts: %s", ErrAgent, agent, strings.Join(experts, ", "))
	}

	if agent == c.Agent {
		return fmt.Errorf("%w: %s", ErrSelf, agent)
	}

	return nil
}

// IsSession says name is an ask session.
func IsSession(name string) bool { return strings.HasPrefix(name, SessionPrefix+":") }

// Answer is the expert's typed answer; Issues are work found outside the question.
type Answer struct {
	Result string          `json:"result"`
	Answer string          `json:"answer"`
	Why    []string        `json:"why,omitempty"`
	Flip   string          `json:"flip,omitempty"`
	Risks  []string        `json:"risks,omitempty"`
	Issues []tracker.Aside `json:"issues,omitempty"`
}

// Call is one expert call; Delivery is the id of its question row, which with its reply holds the question and answer.
type Call struct {
	Agent    string   `json:"agent"`
	Caller   Caller   `json:"caller"`
	Repo     string   `json:"repo,omitempty"`
	Question string   `json:"question,omitempty"`
	Answer   *Answer  `json:"answer,omitempty"`
	End      string   `json:"end,omitempty"` // why there is no answer
	Tokens   int      `json:"tokens"`
	Minutes  int      `json:"minutes"`
	Model    string   `json:"model,omitempty"`
	Delivery int64    `json:"delivery,omitempty"`
	Filed    []int64  `json:"filed,omitempty"`   // the issues filed from the answer
	Unfiled  []string `json:"unfiled,omitempty"` // why an issue of the answer was not filed
}

// Fill takes how the call ended into c; an answer in result leaves no end.
func (c *Call) Fill(end string, tokens int, model string, result *claude.Record, minutes int) {
	c.Tokens, c.Model, c.Answer, c.Minutes = tokens, model, answerOf(result), minutes

	switch {
	case c.Answer != nil:
		c.End = ""
	case end == "":
		c.End = EndNoAnswer
	default:
		c.End = end
	}
}

// answerOf is the answer of a result record, its structured output or else the JSON fenced in its text.
func answerOf(r *claude.Record) *Answer {
	if r == nil {
		return nil
	}

	raw := []byte(r.Structured)
	if len(raw) == 0 || string(raw) == "null" {
		raw = issueflow.Fenced(r.Result)
	}

	var a Answer
	if json.Unmarshal(raw, &a) != nil || a.Result == "" {
		return nil
	}

	return &a
}

// Event is the journal row of c on its caller's timelines, the question and answer left out of the payload.
func (c *Call) Event(name string) *journal.Event {
	bare := *c
	bare.Question, bare.Answer = "", nil

	return &journal.Event{Kind: EventCall, Actor: journal.Member(cmp.Or(c.Caller.Session, "user")),
		Text: strings.TrimSuffix(c.Agent+": "+firstLine(c.Question), ": "), Item: c.Caller.Item, Step: c.Caller.Step,
		Task: c.Caller.Task, Session: name, Payload: journal.JSON(&bare)}
}

// Schema is the JSON schema of an answer.
func Schema() string {
	str := map[string]any{typeKey: typeString}
	strs := map[string]any{typeKey: typeArray, keyItems: str}
	issue := map[string]any{typeKey: typeObject, keyRequired: []string{keyKind, keyTitle, keyBody},
		keyProperties: map[string]any{keyKind: map[string]any{keyEnum: tracker.Categories()}, keyTitle: str, keyBody: str}}

	return answerSchema([]string{ResAnswer, ResUnsure}, map[string]any{"why": strs, "flip": str, "risks": strs,
		"issues": map[string]any{typeKey: typeArray, keyItems: issue}})
}

const (
	typeKey       = "type"
	typeString    = "string"
	typeArray     = "array"
	typeObject    = "object"
	keyItems      = "items"
	keyRequired   = "required"
	keyProperties = "properties"
	keyResult     = "result"
	keyEnum       = "enum"
	keyKind       = "kind"
	keyTitle      = "title"
	keyBody       = "body"
)

// answerSchema is an object of a result among results, the answer text and the optional extra properties.
func answerSchema(results []string, extra map[string]any) string {
	props := map[string]any{keyResult: map[string]any{keyEnum: results}, ResAnswer: map[string]any{typeKey: typeString}}
	maps.Copy(props, extra)

	raw, _ := json.Marshal(map[string]any{typeKey: typeObject, keyRequired: []string{keyResult, ResAnswer}, //nolint:errchkjson // literal
		keyProperties: props})

	return string(raw)
}

// PlainRule and IssueShowRule are the Bash rule of ask and area run prompts; the caller adds what holds for a redirect.
const (
	PlainRule = "every Bash call is one plain command: no `cd` (the cwd already is patrol's root), pipe, `2>&1` or " +
		"`;`/`&&` chain"
	IssueShowRule = "`scripts/patrol issue show` takes several IDs."
)

// Prompt is what the expert reads: who asks, the rules, its notes, the repo notes, its instructions block, the question.
func Prompt(c *Caller, agentNotes, repoNotes, instructions, question string) string {
	var b strings.Builder

	fmt.Fprintf(&b, "Expert call from %s; answer once, patrol records the question and your answer.\n", c.Who())
	b.WriteString("Read-only: read files and run read-only commands; never edit, commit, build, start a server or call " +
		"`scripts/patrol ask`; " + PlainRule + ", and no redirect; " + IssueShowRule + "\n")
	b.WriteString("Quote a glob in a flag (`--include='*.go'`, `--exclude='*_test.go'`): zsh fails a bare one with " +
		"`no matches found`.\n")
	b.WriteString("Answer `answer`: `answer` is the decision or finding in one or two sentences; `why` the facts that " +
		"settle it, each with `path:line` or the caller's evidence; `flip` the finding that would change it and how to check " +
		"it cheaply; `risks` what it can break and how to notice. Answer `unsure` when the facts do not settle it: `answer` " +
		"names what is missing.\n")
	b.WriteString("Only work outside the question that names the change to make and has evidence (" + Evidence + ") " +
		"goes into `issues` of the answer: `title` one imperative line, `body` what happened, where with `path:line`, and " +
		"what done looks like, both in your session's language; never run `scripts/patrol issue add`. A measurement, " +
		"research, a manual check or a guess is no issue: put it into `risks` or `answer`.\n")

	if agentNotes != "" {
		b.WriteString("\n" + agentNotes)
	}

	if repoNotes != "" {
		fmt.Fprintf(&b, "\nNotes on this repo:\n%s\n", repoNotes)
	}

	if instructions != "" {
		b.WriteString("\n" + instructions)
	}

	fmt.Fprintf(&b, "\nQuestion:\n%s\n", question)

	return b.String()
}

// Text is a call as the caller reads it.
func (c *Call) Text() string {
	var b strings.Builder

	if a := c.Answer; a != nil {
		fmt.Fprintf(&b, "%s: %s\n", a.Result, a.Answer)
		list(&b, "why", a.Why)

		if a.Flip != "" {
			fmt.Fprintf(&b, "would change it: %s\n", a.Flip)
		}

		list(&b, "risks", a.Risks)
	} else {
		fmt.Fprintf(&b, "no answer: %s\n", c.End)
	}

	if len(c.Filed) > 0 {
		ids := make([]string, len(c.Filed))
		for i, id := range c.Filed {
			ids[i] = fmt.Sprintf("#%d", id)
		}

		fmt.Fprintf(&b, "filed: %s\n", strings.Join(ids, ", "))
	}

	list(&b, "not filed", c.Unfiled)

	fmt.Fprintf(&b, "%s · %dk tokens · %d min", c.Agent, c.Tokens/1000, c.Minutes) //nolint:mnd // k

	if c.Model != "" {
		b.WriteString(" · " + c.Model)
	}

	return b.String()
}

func list(b *strings.Builder, title string, items []string) {
	if len(items) == 0 {
		return
	}

	b.WriteString(title + ":\n")

	for _, it := range items {
		b.WriteString("- " + it + "\n")
	}
}

func firstLine(s string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(s), "\n")

	return line
}
