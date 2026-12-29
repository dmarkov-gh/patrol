package cli

import (
	"context"
	"errors"
	"fmt"
	"time"

	"patrol/internal/app"
	"patrol/internal/dispatch"
	"patrol/internal/leader"
)

// IntakeCmd is `patrol intake [LEADER on|off]`.
type IntakeCmd struct {
	Leader *string `arg:"" optional:"" enum:"steward,foreman,inspector" help:"steward, foreman or inspector"`
	State  *string `arg:"" optional:"" enum:"on,off" help:"on or off"`
}

// Run prints each leader's intake, or sets one.
func (c *IntakeCmd) Run(k *Ctx) error {
	if c.Leader != nil && c.State == nil {
		return fmt.Errorf("%w: intake [LEADER on|off]", errUsage)
	}

	if c.State != nil && k.caller().session != "" {
		msg := "only the user turns an intake on or off: the page, or intake in your own terminal"

		return exitError{errors.New(msg), exitUsage}
	}

	a, err := k.App()
	if err != nil {
		return err
	}

	in := &leader.Intake{DB: a.DB, Now: time.Now}

	if c.State != nil {
		if err := in.Set(k.Context, *c.Leader, *c.State == leader.StateOn, k.caller().actor()); err != nil {
			return err
		}

		return settleSwitch(k.Context, a, dispatch.CmdIntake+" "+*c.Leader+" "+*c.State)
	}

	return printIntakes(k.Context, in)
}

// settleSwitch closes as applied the open recommendation that the user's command line just followed.
func settleSwitch(ctx context.Context, a *app.App, line string) error {
	if _, err := a.Proposals.SettleSwitch(ctx, line, a.ProposalHooks); err != nil {
		return fmt.Errorf("the switch is set, its recommendation stays open: %w", err)
	}

	return nil
}

func printIntakes(ctx context.Context, in *leader.Intake) error {
	all, err := in.All(ctx)
	if err != nil {
		return err
	}

	for _, s := range all {
		state := leader.OnOff(s.On)
		if s.At > 0 {
			state += fmt.Sprintf(" (%s, %s)", s.By, time.Unix(s.At, 0).Format("01-02 15:04"))
		}

		fmt.Printf("%-9s %s\n", s.Leader, state)
	}

	return nil
}
