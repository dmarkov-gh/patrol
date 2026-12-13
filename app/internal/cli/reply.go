package cli

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"patrol/internal/app"
	"patrol/internal/bus"
	"patrol/internal/session"
)

// ReplyCmd is `patrol reply`: a session's verdict on a message it read.
type ReplyCmd struct {
	ID      int64    `arg:"" help:"id of the message to answer"`
	Refuse  string   `placeholder:"WHY" help:"refuse the message, saying why"`
	Forward string   `placeholder:"NAME" help:"forward the message to session or agent NAME, TEXT or -f FILE added"`
	Close   string   `placeholder:"WHY" help:"close the message without an answer, saying why"`
	Read    bool     `help:"mark the message handled, no answer"`
	Option  string   `placeholder:"KEY" help:"answer a question with the option KEY, TEXT or -f FILE optional"`
	Ref     []string `placeholder:"KIND:ID" help:"add a ref to the answer (repeatable): item, task, file, commit, delivery, run or mr"`
	Fact    []string `placeholder:"NAME=VALUE" help:"add a fact to the answer (repeatable)"`

	Message
}

// Run writes the verdict on the delivered message of this session.
func (c *ReplyCmd) Run(k *Ctx) error {
	me := os.Getenv(session.Env)
	if me == "" {
		return fmt.Errorf("%w: patrol reply runs inside a session (%s is not set)", errUsage, session.Env)
	}

	a, err := k.App()
	if err != nil {
		return err
	}

	r, err := c.response(k, a, me)
	if err != nil {
		return err
	}

	copied, err := bus.RespondSession(k.Context, a.DB, c.ID, me, r)
	if errors.Is(err, bus.ErrNotHeld) || errors.Is(err, bus.ErrForward) || errors.Is(err, bus.ErrAnswer) {
		return exitError{err, exitUsage}
	}

	if err != nil {
		return err
	}

	if copied != 0 {
		fmt.Printf("%s %d to %s as %d\n", r.Verdict, c.ID, r.To, copied)

		return nil
	}

	fmt.Printf("%s %d\n", r.Verdict, c.ID)

	return nil
}

// response is the one verdict the arguments give.
func (c *ReplyCmd) response(k *Ctx, a *app.App, me string) (*bus.Response, error) {
	text, err := c.read(a.Paths.Work)
	if err != nil {
		return nil, err
	}

	verdict, ok := c.verdict(text)
	if !ok {
		return nil, fmt.Errorf("%w: give one verdict: TEXT or -f FILE, --option KEY, --read, --refuse WHY, --forward NAME or --close WHY",
			errUsage)
	}

	refs, facts, err := c.blocks()
	if err != nil {
		return nil, err
	}

	r := &bus.Response{Verdict: verdict, Text: text, By: me, At: time.Now().Unix(), Option: c.Option, Refs: refs, Facts: facts}

	switch verdict {
	case bus.VerdictRefused:
		r.Text = c.Refuse
	case bus.VerdictClosed:
		r.Text = c.Close
	case bus.VerdictForwarded:
		r.To = c.Forward
		r.Channel, err = c.forwardChannel(k, a)
	}

	return r, err
}

// blocks is the refs and facts of --ref KIND:ID and --fact NAME=VALUE.
func (c *ReplyCmd) blocks() (refs []bus.Ref, facts bus.Facts, err error) {
	for _, s := range c.Ref {
		kind, id, _ := strings.Cut(s, ":")

		ref := bus.Ref{Kind: kind, ID: id}
		if verr := ref.Validate(); verr != nil {
			return nil, nil, fmt.Errorf("%w: --ref %q is not KIND:ID: %w", errUsage, s, verr)
		}

		refs = append(refs, ref)
	}

	for _, s := range c.Fact {
		name, value, ok := strings.Cut(s, "=")
		if !ok || name == "" {
			return nil, nil, fmt.Errorf("%w: --fact %q is not NAME=VALUE", errUsage, s)
		}

		if facts == nil {
			facts = bus.Facts{}
		}

		facts[name] = value
	}

	return refs, facts, nil
}

// verdict is the one the flags and text name: a text or --option alone answers, --read, --refuse and --close take no text, --forward may.
func (c *ReplyCmd) verdict(text string) (string, bool) {
	var named []string

	for verdict, set := range map[string]bool{bus.VerdictRefused: c.Refuse != "", bus.VerdictClosed: c.Close != "",
		bus.VerdictForwarded: c.Forward != "", bus.VerdictRead: c.Read} {
		if set {
			named = append(named, verdict)
		}
	}

	switch {
	case len(named) == 0 && (strings.TrimSpace(text) != "" || c.Option != ""):
		return bus.VerdictAnswered, true
	case len(named) == 1 && (named[0] == bus.VerdictForwarded || text == ""):
		return named[0], true
	}

	return "", false
}

// forwardChannel is the channel NAME is reached on: session for a session row, run for an agent.
func (c *ReplyCmd) forwardChannel(k *Ctx, a *app.App) (string, error) {
	s, err := a.Sessions.Get(k.Context, c.Forward)
	if err != nil {
		return "", err
	}

	if s != nil {
		return bus.ChannelSession, nil
	}

	if a.Patrol != nil {
		if _, ok := a.Patrol.Areas().Get(c.Forward); ok {
			return bus.ChannelRun, nil
		}
	}

	return "", exitError{fmt.Errorf("no session or agent %s", c.Forward), exitUsage}
}
