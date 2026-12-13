package usage

import (
	"context"
	"errors"
	"fmt"

	"patrol/sdk/proc"
	"patrol/sdk/usage"
)

const envConfigDir = "CLAUDE_CONFIG_DIR"

// probe reads each account's limits with claude's local /usage command, which makes no model turn.
func (u *Usage) probe(ctx context.Context) error {
	if u.d.Sessions == nil {
		return nil
	}

	read := map[string]bool{}

	for _, np := range u.d.Sessions.NamedProfiles() {
		account := u.d.Sessions.Account(np.Name)
		if read[account] {
			continue
		}

		limits, err := u.readUsage(ctx, np.Dir)
		for attempt := 1; attempt < u.c.ProbeAttempts && err != nil && ctx.Err() == nil; attempt++ {
			limits, err = u.readUsage(ctx, np.Dir)
		}

		if ctx.Err() != nil {
			return fmt.Errorf("usage probe: %w", ctx.Err())
		}

		if err != nil {
			u.logFailure(ctx, np.Name, err)

			continue
		}

		read[account] = true
		u.d.Note(ctx, np.Name, account, limits)
	}

	return nil
}

// logFailure warns on an empty or limitless report, which an account without limits gives, and errors on the rest.
func (u *Usage) logFailure(ctx context.Context, profile string, err error) {
	if errors.Is(err, errNoReport) || errors.Is(err, errNoLimits) {
		u.h.Board().Warnf("  usage: probe %s: %v", profile, err)

		return
	}

	u.h.Board().Errorf(ctx, "usage", "  usage: probe %s: %v", profile, err)
}

// readUsage runs /usage on the config dir, "" claude's default one, without hooks, MCP or settings.
func (u *Usage) readUsage(ctx context.Context, dir string) (usage.Limits, error) {
	ctx, cancel := context.WithTimeout(ctx, u.c.ProbeTimeout)
	defer cancel()

	env := append(proc.Environ(envConfigDir), "CMUX_CLAUDE_HOOKS_DISABLED=1")
	if dir != "" {
		env = append(env, envConfigDir+"="+dir)
	}

	argv := usage.Args(u.bin)

	out, err := proc.OutputEnv(ctx, env, argv[0], argv[1:]...)
	if err != nil {
		return usage.Limits{}, err
	}

	return parseUsage(out)
}
