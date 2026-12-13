package cli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"patrol/internal/cmux"
	"patrol/internal/session"
	"patrol/internal/tracker"
)

// shotsDir is where a research chat's captures go, under its task's card dir.
const shotsDir = "shots"

// CmuxCmd is `patrol cmux`.
type CmuxCmd struct {
	Get  CmuxGet  `cmd:"" help:"prints one allowlisted read-only cmux reply for sessions that cannot reach its socket; a step session is refused"`
	Repl CmuxRepl `cmd:"" help:"for an issue's coder step: the browser REPL's guide, its lane's preview address and an eval locked to that page"`
	Shot CmuxShot `cmd:"" help:"inside a task's research chat with the cmux/browser box ticked: saves a capture of the cmux window, sidebar included, under _work/tasks/KEY/shots/ and prints its path"`
}

// CmuxGet is `cmux get`.
type CmuxGet struct {
	What string   `arg:"" help:"an rpc method, a read verb or events; anything else is refused with the allowed list"`
	Args []string `arg:"" optional:"" passthrough:"" name:"args" help:"--workspace/--window V for a read verb, --limit N and --after SEQ for events"`
}

// Run prints the reply.
func (c *CmuxGet) Run(k *Ctx) error {
	name := os.Getenv(session.Env)
	if _, ok := tracker.ParseStepSession(name); ok {
		return exitError{fmt.Errorf("cmux get is not for a step session: %s", name), exitUsage}
	}

	reply, err := cmux.Get(k.Context, c.What, c.Args)
	if err != nil {
		if errors.Is(err, cmux.ErrGetRefused) {
			return exitError{err, exitUsage}
		}

		return err
	}

	if _, err = os.Stdout.Write(reply); err != nil {
		return fmt.Errorf("print reply: %w", err)
	}

	return nil
}

// CmuxShot is `cmux shot`.
type CmuxShot struct {
	Key TaskKey `arg:"" help:"task key"`
}

// Run saves the capture and prints its path.
func (c *CmuxShot) Run(k *Ctx) error {
	key, name := string(c.Key), os.Getenv(session.Env)
	if name != session.TaskChatName(key) {
		return exitError{fmt.Errorf("cmux shot runs only inside the research chat of %s", key), exitUsage}
	}

	a, err := k.App()
	if err != nil {
		return err
	}

	s, err := a.Sessions.Get(k.Context, name)
	if err != nil {
		return err
	}

	if s == nil || s.Kind != session.KindChat || s.State != session.StateRunning || !s.Browser {
		return exitError{fmt.Errorf("%s has no cmux/browser box ticked: reopen the chat with it", name), exitUsage}
	}

	dir := filepath.Join(a.Paths.Cards(), key, shotsDir)

	if err = os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("shots dir: %w", err)
	}

	out := filepath.Join(dir, time.Now().Format("20060102-150405")+".png")

	if err := cmux.Shot(k.Context, out); err != nil {
		return err
	}

	fmt.Println(out)

	return nil
}
