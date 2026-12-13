package cli

import (
	"context"
	"fmt"
	"os"
	"strings"

	"patrol/internal/app"
	"patrol/internal/instruction"
	"patrol/internal/session"
)

// InstructionCmd is `patrol instruction`; an added instruction's source is the user, or for a session its task or its name.
type InstructionCmd struct {
	List   InstructionList   `cmd:"" default:"withargs" help:"the live instructions; with REPOs, the open repo instructions for them with their marks"`
	Show   InstructionShow   `cmd:"" help:"an instruction with its detail and the notes of its marks"`
	Add    InstructionAdd    `cmd:"" write:"" help:"proposes an instruction to the user; a FILE's first line is the text, the rest its detail"`
	Take   InstructionTake   `cmd:"" write:"" help:"records that task KEY works on repo instruction ID in REPO; its merge marks it done"`
	AskOff InstructionAskOff `cmd:"" write:"" name:"ask-off" help:"asks the user to turn off an instruction marked [may ask off], with the reason"`
}

// InstructionList is `instruction list`.
type InstructionList struct {
	Repos []string `arg:"" optional:"" name:"repo" help:"repos to list the open repo instructions of"`
}

// Run prints the instructions.
func (c *InstructionList) Run(k *Ctx) error {
	a, err := k.App()
	if err != nil {
		return err
	}

	resolved := make([]string, 0, len(c.Repos))

	for _, r := range c.Repos {
		path, rerr := resolveRepo(a, r)
		if rerr != nil {
			return rerr
		}

		noteExpanded(r, path)

		resolved = append(resolved, path)
	}

	var list []instruction.Instruction

	if len(resolved) > 0 {
		list, err = a.Instructions.Open(k.Context, resolved...)
	} else {
		list, err = a.Instructions.List(k.Context)
	}

	if err != nil {
		return err
	}

	for i := range list {
		printInstructionLine(&list[i])
	}

	return nil
}

func printInstructionLine(x *instruction.Instruction) {
	fmt.Printf("#%d [%s] [%s] (%s) %s\n", x.ID, x.State, targetOf(x), x.Source, x.Text)

	if x.Reason != "" {
		fmt.Printf("    ask-off by %s: %s\n", x.Asker, x.Reason)
	}

	for _, m := range x.Marks {
		switch {
		case m.DoneAt != 0:
			fmt.Printf("    %s: done %s\n", m.Repo, m.MR)
		case m.Task != "":
			fmt.Printf("    %s: taken by %s\n", m.Repo, m.Task)
		default:
			fmt.Printf("    %s: open\n", m.Repo)
		}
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
		state := "open"

		switch {
		case m.DoneAt != 0:
			state = "done " + m.MR
		case m.Task != "":
			state = "taken by " + m.Task
		}

		if m.Note != "" {
			state += " — " + m.Note
		}

		fmt.Printf("    %s: %s\n", m.Repo, state)
	}

	return nil
}

// targetOf is an instruction's target, `everyone` when empty.
func targetOf(x *instruction.Instruction) string {
	if x.Target == "" {
		return "everyone"
	}

	return x.Target
}

// InstructionAskOff is `instruction ask-off`.
type InstructionAskOff struct {
	ID   int64  `arg:"" help:"instruction ID"`
	Repo string `help:"the repo the work is done in, for a repo instruction: a path under the repos dir, or a unique suffix"`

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

	s, err := runningSession(k.Context, a)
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

// askOffRepo is the repo path of an ask-off's --repo, patrol's own as it is.
func askOffRepo(a *app.App, repo string) (string, error) {
	if repo == "" || repo == instruction.RepoPatrol {
		return repo, nil
	}

	path, err := resolveRepo(a, repo)
	if err != nil {
		return "", err
	}

	noteExpanded(repo, path)

	return path, nil
}

// runningSession is the session the command runs in, nil outside one.
func runningSession(ctx context.Context, a *app.App) (*session.Session, error) {
	name := os.Getenv(session.Env)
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
	Target string `short:"t" default:"" help:"\"agent:<name> repo:<path>…\" in any mix; agents narrow who reads it, repos where; empty: everyone"`
	AskOff bool   `help:"lets an agent ask the user to turn it off once its work is done"`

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

	source, err := instructionSource(k.Context, a)
	if err != nil {
		return err
	}

	id, err := a.Instructions.Add(k.Context, text, detail, c.Target, source, c.AskOff)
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

// instructionSource is the user, or for a session its task, `steward` or its name.
func instructionSource(ctx context.Context, a *app.App) (string, error) {
	name := os.Getenv(session.Env)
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
