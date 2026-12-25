package cli

import (
	"fmt"
	"os"
)

// claudeEnv is the variable Claude Code sets in the commands it runs.
const claudeEnv = "CLAUDECODE"

// terminal is what tells the user's own terminal from a Claude session that has no session name.
type terminal struct {
	launcher bool // launcherEnv is set
	claude   bool // claudeEnv is set
	tty      bool // stdin is a tty
}

func processTerminal() terminal {
	return terminal{launcher: os.Getenv(launcherEnv) != "", claude: os.Getenv(claudeEnv) != "", tty: isTerminal(os.Stdin)}
}

// ownTerminal refuses a command outside the user's own terminal; what ends "only the user …". A process of the same user
// that clears the environment and opens a pty passes.
func (c *Ctx) ownTerminal(what string) error {
	refuse := func(why string) error {
		return exitError{fmt.Errorf("only the user %s, on the page or in their own terminal: %s", what, why), exitUsage}
	}

	if name := c.caller().session; name != "" {
		return refuse("this is session " + name)
	}

	term := c.term
	if term == nil {
		term = new(processTerminal())
	}

	switch {
	case term.launcher:
		return refuse(launcherEnv + " is set, as in a chat of `patrol claude` and a terminal opened from one")
	case term.claude:
		return refuse(claudeEnv + " is set, as in a Claude Code session and a terminal opened from one")
	case !term.tty:
		return refuse("stdin is no tty")
	}

	return nil
}
