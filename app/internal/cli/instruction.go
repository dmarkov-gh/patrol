package cli

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"patrol/internal/app"
	"patrol/internal/instruction"
	"patrol/internal/session"
)

// InstructionCmd is `patrol instruction`; an added instruction's source is the user, or for a session its task or its name.
type InstructionCmd struct {
	List   InstructionList   `cmd:"" default:"withargs" help:"the live instructions; with REPOs, the requests and guides already asked for them (proposed, open, rejected) with their marks"`
	Show   InstructionShow   `cmd:"" help:"an instruction with its detail and the notes of its marks"`
	Add    InstructionAdd    `cmd:"" write:"" help:"proposes an instruction to the user; a FILE's first line is the text, the rest its detail"`
	Take   InstructionTake   `cmd:"" write:"" help:"records that task KEY works on request ID in REPO; its merge marks it done"`
	AskOff InstructionAskOff `cmd:"" write:"" name:"ask-off" help:"asks the user to turn off an instruction marked [may ask off], with the reason"`
}

// InstructionList is `instruction list`.
type InstructionList struct {
	Repos []string `arg:"" optional:"" name:"repo" help:"repos to list the open requests and guides of"`
}

// Run prints the instructions.
func (c *InstructionList) Run(k *Ctx) error {
	a, err := k.App()
	if err != nil {
		return err
	}

	resolved, err := resolveRepos(a, c.Repos)
	if err != nil {
		return err
	}

	if len(resolved) > 0 {
		return printAsked(k.Context, a, resolved)
	}

	list, err := a.Instructions.List(k.Context)
	if err != nil {
		return err
	}

	for i := range list {
		printInstructionLine(&list[i])
	}

	return nil
}

// printAsked prints what was asked of repos: open requests and guides, proposed and rejected ones too, with their marks.
func printAsked(ctx context.Context, a *app.App, repos []string) error {
	list, err := a.Instructions.Asked(ctx, repos, 0)
	if err != nil {
		return err
	}

	for i := range list {
		x := &list[i]
		fmt.Printf("%s [%s] (%s)\n", instruction.AskedLine(x), targetOf(x), x.Source)

		for _, m := range x.Marks {
			if slices.Contains(repos, m.Repo) {
				fmt.Printf("    %s: %s\n", m.Repo, markState(&m))
			}
		}
	}

	return nil
}

const markOpen = "open"

func markState(m *instruction.Mark) string {
	state := markOpen

	switch {
	case m.DoneAt != 0:
		state = strings.TrimSpace("done " + m.MR)
	case m.Task != "":
		state = "taken by " + m.Task
	case m.Offer != 0:
		state = fmt.Sprintf("offered to the user as task #%d", m.Offer)
	case m.Chat != "":
		state = "in chat " + m.Chat
	}

	if m.Note != "" {
		state += " — " + m.Note
	}

	return state
}

// resolveRepos are the paths under the repos dir of repos given as a path or a unique suffix.
func resolveRepos(a *app.App, repos []string) ([]string, error) {
	out := make([]string, 0, len(repos))

	for _, r := range repos {
		path, err := resolveRepo(a, r)
		if err != nil {
			return nil, err
		}

		noteExpanded(r, path)

		out = append(out, path)
	}

	return out, nil
}

func printInstructionLine(x *instruction.Instruction) {
	fmt.Printf("#%d [%s] [%s] (%s) %s\n", x.ID, x.State, targetOf(x), x.Source, x.Text)

	if x.Reason != "" {
		fmt.Printf("    ask-off by %s: %s\n", x.Asker, x.Reason)
	}

	for _, m := range x.Marks {
		fmt.Printf("    %s: %s\n", m.Repo, markState(&m))
	}
}

// InstructionShow is `instruction show`.
type InstructionShow struct {
	ID int64 `arg:"" help:"instruction ID"`
}

// Run prints the instruction.
func (c *InstructionShow) Run(k *Ctx) error {
	a, err := k.App()
	if err != nil {
		return err
	}

	x, err := a.Instructions.Get(k.Context, c.ID)
	if err != nil {
		return exitError{err, exitUsage}
	}

	fmt.Printf("#%d [%s] [%s] (%s) %s\n", x.ID, x.State, targetOf(&x), x.Source, x.Text)

	if x.Reason != "" {
		fmt.Printf("ask-off by %s: %s\n", x.Asker, x.Reason)
	}

	if x.Rejected != "" {
		fmt.Printf("rejected: %s\n", x.Rejected)
	}

	if x.Detail != "" {
		fmt.Printf("\n%s\n\n", x.Detail)
	}

	for _, m := range x.Marks {
		fmt.Printf("    %s: %s\n", m.Repo, markState(&m))
	}

	return nil
}

// targetOf is the id of an instruction's target, `no target` when empty.
func targetOf(x *instruction.Instruction) string {
	if x.Target == "" {
		return "no target"
	}

	return x.Target
}

// InstructionAskOff is `instruction ask-off`.
type InstructionAskOff struct {
	ID   int64  `arg:"" help:"instruction ID"`
	Repo string `help:"the repo the work is done in, for an instruction with repos: a path under the repos dir, or a unique suffix"`

	Message
}

// Run asks the user to turn the instruction off, as the session that runs it or as the user.
func (c *InstructionAskOff) Run(k *Ctx) error {
	a, err := k.App()
	if err != nil {
		return err
	}

	reason, err := c.read(a.Paths.Work)
	if err != nil {
		return err
	}

	if reason == "" {
		return fmt.Errorf("%w: instruction ask-off ID [--repo REPO] REASON…|-f FILE", errUsage)
	}

	repo, err := askOffRepo(a, c.Repo)
	if err != nil {
		return err
	}

	s, err := runningSession(k.Context, a, k.caller().session)
	if err != nil {
		return err
	}

	if s != nil {
		err = a.Instructions.AskOffSession(k.Context, s, c.ID, reason, repo)
	} else {
		err = a.Instructions.AskOff(k.Context, c.ID, userSender, reason, repo)
	}

	if err != nil {
		return exitError{err, exitUsage}
	}

	if s != nil && s.Task != "" {
		_ = a.Tasks.LogAs(k.Context, s.Task, "steward", s.Name, fmt.Sprintf("asked to turn off instruction #%d", c.ID))
	}

	fmt.Printf("instruction #%d: the user decides on the page\n", c.ID)

	return nil
}

// askOffRepo is the repo path of an ask-off's --repo.
func askOffRepo(a *app.App, repo string) (string, error) {
	if repo == "" {
		return "", nil
	}

	path, err := resolveRepo(a, repo)
	if err != nil {
		return "", err
	}

	noteExpanded(repo, path)

	return path, nil
}

// runningSession is the caller's session by its name, nil outside one.
func runningSession(ctx context.Context, a *app.App, name string) (*session.Session, error) {
	if name == "" {
		return nil, nil //nolint:nilnil // no session is no error
	}

	return a.Sessions.Get(ctx, name)
}

// InstructionTake is `instruction take`.
type InstructionTake struct {
	ID   int64    `arg:"" help:"instruction ID"`
	Key  TaskKey  `arg:"" help:"task key"`
	Repo string   `arg:"" help:"repo path under the repos dir, or a unique suffix"`
	Note []string `arg:"" optional:"" name:"note" help:"shown with the mark"`
}

// Run records the task as working on the instruction.
func (c *InstructionTake) Run(k *Ctx) error {
	a, err := k.App()
	if err != nil {
		return err
	}

	repo, err := resolveRepo(a, c.Repo)
	if err != nil {
		return err
	}

	noteExpanded(c.Repo, repo)

	if err = a.Instructions.Take(k.Context, c.ID, string(c.Key), repo, strings.Join(c.Note, " ")); err != nil {
		return exitError{err, exitUsage}
	}

	_ = a.Tasks.LogAs(k.Context, string(c.Key), "steward", k.caller().actor(), fmt.Sprintf("took instruction #%d", c.ID))

	return nil
}

// InstructionAdd is `instruction add`.
type InstructionAdd struct {
	Target string   `short:"t" required:"" placeholder:"ID" help:"the declared target that says who reads it and when; an unknown ID lists them"`
	Repo   []string `short:"r" sep:"none" help:"a repo the target is about, repeated per repo: a path under the repos dir, or a unique suffix"`
	AskOff bool     `help:"lets an agent ask the user to turn it off once its work is done"`

	Message
}

// Run files the instruction.
func (c *InstructionAdd) Run(k *Ctx) error {
	a, err := k.App()
	if err != nil {
		return err
	}

	text, err := c.required(a.Paths.Work)
	if err != nil {
		return err
	}

	var detail string
	if c.File != "" {
		text, detail, _ = strings.Cut(text, "\n")
	}

	source, err := instructionSource(k.Context, a, k.caller().session)
	if err != nil {
		return err
	}

	repos, err := resolveRepos(a, c.Repo)
	if err != nil {
		return err
	}

	agent, err := instructionAgent(k.Context, a, k.caller().session)
	if err != nil {
		return err
	}

	if err = a.Instructions.MayPropose(agent, c.Target); err != nil {
		return exitError{err, exitUsage}
	}

	if agent == "" && a.Instructions.ForDeputy(c.Target) {
		err = k.ownTerminal("writes an instruction for the deputy")
		if err != nil {
			return err
		}
	}

	id, err := a.Instructions.Add(k.Context, text, detail, c.Target, repos, source, c.AskOff)
	if err != nil {
		return exitError{err, exitUsage}
	}

	x, err := a.Instructions.Get(k.Context, id)
	if err != nil {
		return err
	}

	fmt.Printf("instruction #%d %s\n", id, x.State)

	return nil
}

// instructionAgent is the agent the named session speaks as, empty for the user outside a session.
func instructionAgent(ctx context.Context, a *app.App, name string) (string, error) {
	s, err := runningSession(ctx, a, name)
	if err != nil || s == nil {
		return "", err
	}

	return instruction.Agent(s), nil
}

// instructionSource is the user, or for a named session its task, `steward` or its name.
func instructionSource(ctx context.Context, a *app.App, name string) (string, error) {
	if name == "" {
		return userSender, nil
	}

	s, err := a.Sessions.Get(ctx, name)
	if err != nil {
		return "", err
	}

	switch {
	case s == nil:
		return "", fmt.Errorf("%s=%s names no session", session.Env, name)
	case s.Task != "":
		return s.Task, nil
	default:
		return s.Name, nil
	}
}
