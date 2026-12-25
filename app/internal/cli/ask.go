package cli

import (
	"errors"
	"fmt"
	"os"

	"patrol/internal/expert"
	"patrol/internal/session"
)

// AskCmd is `patrol ask`.
type AskCmd struct {
	Agent string `arg:"" help:"the expert: sage, or an agent from patrol area list"`
	Issue int64  `short:"i" placeholder:"ID" help:"the steward issue the call is about, for a session that names none; for a landed one the designer also gets the page with its land and the page before it"`
	Repo  string `short:"r" placeholder:"REPO" help:"adds local/experts/AGENT/REPO.md, the expert's notes on that repo"`

	Message
}

// Run asks and prints the answer; a call without one exits 1.
func (c *AskCmd) Run(k *Ctx) error {
	caller, err := expert.CallerOf(os.Getenv(session.Env), c.Issue)
	if err != nil {
		return exitError{err, exitUsage}
	}

	a, err := k.App()
	if err != nil {
		return err
	}

	question, err := c.required(a.Paths.Work)
	if err != nil {
		return err
	}

	call, err := a.Patrol.Ask(k.Context, &caller, c.Agent, c.Repo, question)
	if errors.Is(err, expert.ErrAgent) || errors.Is(err, expert.ErrSelf) || errors.Is(err, expert.ErrScope) {
		return exitError{err, exitUsage}
	}

	if err != nil {
		return err
	}

	fmt.Println(call.Text())

	if call.Answer == nil {
		return exitError{errors.New("the expert gave no answer"), 1}
	}

	return nil
}
