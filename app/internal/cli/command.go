package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"patrol/internal/area"
	"patrol/internal/gate"
	"patrol/internal/roles"
)

var (
	errNoCommand = errors.New("no patrol command: name one, `scripts/patrol` alone only prints the help")
	errHelpExit  = errors.New("a help request, not a command")
)

// patrolWords are the first words that call this CLI.
func patrolWords() []string {
	return []string{"scripts/patrol", "./scripts/patrol", "bin/patrol", "patrol"}
}

// commandCheck refuses a command whose dir does not exist (absolute, else under root) or one of whose literal
// `scripts/patrol` calls the CLI's own parser would refuse, and returns the dir absolute, root for none. A call with an
// expansion is not checked.
func commandCheck(root string) area.CommandCheck {
	return func(command, dir string) (string, error) {
		dir, err := absDir(root, dir)
		if err != nil {
			return dir, err
		}

		for _, words := range gate.LiteralCalls(command) {
			if !slices.Contains(patrolWords(), words[0]) {
				continue
			}

			if err := parseCall(words[1:]); err != nil {
				return dir, fmt.Errorf("`%s`: %w", words[0], err)
			}
		}

		return dir, nil
	}
}

// commandRefusal is the first patrol call of command that agent's area run may not run, "" for none; a command the CLI
// parser refuses is the agent's to correct.
func commandRefusal(tb *roles.Table, root string) func(agent, command string) string {
	check := commandCheck(root)

	return func(agent, command string) string {
		if _, err := check(command, ""); errors.Is(err, area.ErrCommandParse) {
			return ""
		}

		return gate.AreaRefused(&gate.Env{Roles: tb, Root: root, Cwd: root}, agent, command)
	}
}

// commandAgentRun says command is only patrol calls, each one agent's area run may run.
func commandAgentRun(tb *roles.Table, root string) func(agent, command string) bool {
	return func(agent, command string) bool {
		command = strings.TrimSpace(command)
		calls := gate.PlainCalls(command)

		for _, words := range calls {
			if !slices.Contains(patrolWords(), words[0]) || parseCall(words[1:]) != nil {
				return false
			}
		}

		return len(calls) > 0 && gate.AreaRefused(&gate.Env{Roles: tb, Root: root, Cwd: root}, agent, command) == ""
	}
}

// absDir is dir absolute, under root when relative and root when empty; a given dir must exist.
func absDir(root, dir string) (string, error) {
	if dir == "" {
		return root, nil
	}

	abs := dir
	if !filepath.IsAbs(abs) {
		abs = filepath.Join(root, dir)
	}

	if _, err := os.Stat(abs); err != nil {
		return abs, fmt.Errorf("dir %q: %w", dir, err)
	}

	return abs, nil
}

// parseCall runs kong over args, which runs no command, and prints nothing.
func parseCall(args []string) error {
	if len(args) == 0 {
		return errNoCommand
	}

	k, err := newParser(new(CLI))
	if err != nil {
		return err
	}

	k.Stdout, k.Stderr = io.Discard, io.Discard

	kctx, _, err := parse(k, args)

	switch {
	case err != nil:
		return fmt.Errorf("%w: %w", area.ErrCommandParse, err)
	case kctx == nil:
		return errHelpExit
	}

	return nil
}
