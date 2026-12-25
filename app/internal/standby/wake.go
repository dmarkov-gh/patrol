package standby

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"patrol/internal/checks"
)

// ErrDown is a feature patrol does not start whose ready checks are down.
var ErrDown = errors.New("down, and patrol does not start it")

type (
	// Unit is a feature as Wake reads it: the features it needs, the checks that say it is ready and its power.
	Unit struct {
		Needs, Ready []string
		Power        *Power
	}

	// WakeOptions are the feature to wake and what Wake reads and calls.
	WakeOptions struct {
		Feature string
		// Unit is the feature of a name, the zero Unit for none.
		Unit func(name string) Unit
		// Off says the user turned the feature or one of its needs off.
		Off      bool
		Store    *Store
		Registry *checks.Registry
		// Kick runs the power job soon.
		Kick func()
	}
)

// Chain is the managed features the feature needs, through their needs too, deepest first, then the feature itself.
func Chain(unit func(name string) Unit, feature string) []string {
	return append(managedNeeds(unit, feature, nil), feature)
}

func managedNeeds(unit func(name string) Unit, feature string, out []string) []string {
	for _, need := range unit(feature).Needs {
		if !unit(need).Power.Managed() || slices.Contains(out, need) {
			continue
		}

		out = append(managedNeeds(unit, need, out), need)
	}

	return out
}

// Wake marks the feature's chain wanted, kicks the power job and waits for each one's ready checks within its
// StartWait; a feature that is unmanaged, switched off or Off is only checked once, down being ErrDown.
func Wake(ctx context.Context, o *WakeOptions) error {
	u := o.Unit(o.Feature)

	if !u.Power.Managed() || o.Off || !o.Store.On(ctx, o.Feature) {
		RunChecks(ctx, o.Registry, u.Ready)

		if !ReadsUp(o.Registry, u.Ready) {
			return fmt.Errorf("%s: %w", o.Feature, ErrDown)
		}

		return nil
	}

	chain := Chain(o.Unit, o.Feature)

	for _, name := range chain {
		if err := o.Store.Want(ctx, name); err != nil {
			return err
		}
	}

	o.Kick()

	for _, name := range chain {
		u := o.Unit(name)
		if err := waitReady(ctx, o.Registry, name, &u); err != nil {
			return err
		}
	}

	return nil
}

func waitReady(ctx context.Context, reg *checks.Registry, name string, u *Unit) error {
	wctx, cancel := context.WithTimeout(ctx, u.Power.StartWait)
	defer cancel()

	err := until(wctx, poll(u.Power.StartWait), func(ctx context.Context) bool {
		RunChecks(ctx, reg, u.Ready)

		return ReadsUp(reg, u.Ready)
	})

	switch {
	case err == nil:
		return nil
	case ctx.Err() != nil:
		return fmt.Errorf("%s: %w", name, ctx.Err())
	}

	return fmt.Errorf("%s: %w within %s", name, err, u.Power.StartWait)
}
