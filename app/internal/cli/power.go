package cli

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"time"

	"patrol/internal/app"
	"patrol/internal/checks"
	"patrol/internal/dispatch"
	"patrol/internal/features"
	"patrol/internal/leader"
	"patrol/internal/patrol"
	"patrol/internal/session"
	"patrol/internal/standby"
)

// PowerCmd is `patrol power [on|off|start|stop FEATURE]`.
type PowerCmd struct {
	Action  *string `arg:"" optional:"" enum:"on,off,start,stop" help:"on or off: the feature's auto switch; start or stop: the feature by hand, while its switch is off"`
	Feature *string `arg:"" optional:"" help:"a feature with power, docker or kind"`
}

const powerPoll = 2 * time.Second

// Run prints each feature's switch, or sets one or taps a start or stop.
func (c *PowerCmd) Run(k *Ctx) error {
	if c.Action == nil {
		return c.print(k)
	}

	if c.Feature == nil {
		return fmt.Errorf("%w: power [on|off|start|stop FEATURE]", errUsage)
	}

	if os.Getenv(session.Env) != "" {
		msg := "only the user turns a feature's power on or off and starts or stops it: the page, or power in your own terminal"

		return exitError{errors.New(msg), exitUsage}
	}

	a, err := k.App()
	if err != nil {
		return err
	}

	if serr := setPower(k.Context, a, k.caller(), *c.Action, *c.Feature); serr != nil {
		return serr
	}

	_ = patrol.Send("refresh " + dispatch.JobPower)

	return nil
}

// setPower turns a managed feature's switch on or off, or taps its start or stop.
func setPower(ctx context.Context, a *app.App, who caller, action, name string) error {
	if f, ok := a.Features[name]; !ok || f.Power == nil {
		return exitError{fmt.Errorf("%w: %s is no feature with power", errUsage, name), exitUsage}
	} else if onOff := action == leader.StateOn || action == leader.StateOff; !f.Power.Managed() && (!f.Power.SwitchOnly() || !onOff) {
		return fmt.Errorf("%w: %s", standby.ErrUnmanaged, name)
	}

	store := standby.NewStore(a.DB)

	if action == leader.StateOn || action == leader.StateOff {
		return store.Set(ctx, name, action == leader.StateOn, who.actor())
	}

	return store.Request(ctx, name, action)
}

func (c *PowerCmd) print(k *Ctx) error {
	a, err := k.App()
	if err != nil {
		return err
	}

	names := powerFeatures(a)

	rows, err := standby.NewStore(a.DB).Rows(k.Context, names)
	if err != nil {
		return err
	}

	for _, name := range names {
		r := rows[name]

		line := "not configured"
		if p := a.Features[name].Power; p.Managed() || p.SwitchOnly() {
			line = leader.OnOff(r.On)
			if r.At > 0 {
				line += fmt.Sprintf(" (%s, %s)", r.By, time.Unix(r.At, 0).Format("01-02 15:04"))
			}
		}

		if r.Error != "" {
			line += ", last error: " + r.Error
		}

		fmt.Printf("%-9s %s\n", name, line)
	}

	return nil
}

// powerFeatures are the features with power, by name.
func powerFeatures(a *app.App) []string {
	return slices.DeleteFunc(slices.Sorted(maps.Keys(a.Features)), func(name string) bool { return a.Features[name].Power == nil })
}

// powerWait wakes the feature through its power needs and waits for their ready checks, then its own, each within its
// start_wait; it returns at once while the feature is unmanaged or its switch is off.
func powerWait(ctx context.Context, a *app.App, feature string) error {
	f := a.Features[feature]
	store := standby.NewStore(a.DB)

	if !f.Power.Managed() || !store.On(ctx, feature) {
		return nil
	}

	chain := append(powerNeeds(a, feature, nil), feature)

	off := features.UserOff(ctx, a.DB)
	by := features.SwitchedBy(a.Features, off)

	for _, name := range chain {
		if root, ok := by[name]; ok {
			return fmt.Errorf("%s is turned off by you (%s); `patrol feature on %s`", name, root, root)
		}
	}

	for _, name := range chain {
		if err := store.Want(ctx, name); err != nil {
			return err
		}
	}

	_ = patrol.Send("refresh " + dispatch.JobPower)

	reg := checks.NewRegistry(a.Checks, a.Paths.Root)

	for _, name := range chain {
		f := a.Features[name]
		if err := waitReady(ctx, reg, name, &f); err != nil {
			return err
		}
	}

	return nil
}

// powerNeeds are the managed features with power the feature needs, through their needs too, deepest first.
func powerNeeds(a *app.App, feature string, out []string) []string {
	for _, need := range a.Features[feature].Needs {
		if f := a.Features[need]; !f.Power.Managed() || slices.Contains(out, need) {
			continue
		}

		out = append(powerNeeds(a, need, out), need)
	}

	return out
}

func waitReady(ctx context.Context, reg *checks.Registry, name string, f *patrol.Feature) error {
	ctx, cancel := context.WithTimeout(ctx, f.Power.StartWait)
	defer cancel()

	t := time.NewTicker(powerPoll)
	defer t.Stop()

	for {
		standby.RunChecks(ctx, reg, f.Ready)

		if standby.ReadsUp(reg, f.Ready) {
			return nil
		}

		select {
		case <-ctx.Done():
			return fmt.Errorf("%s: %w within %s; `patrol run` starts it", name, standby.ErrTimeout, f.Power.StartWait)
		case <-t.C:
		}
	}
}

// powerWaitDevkube waits for the kind cluster, else for docker, before a devkube command.
func powerWaitDevkube(ctx context.Context, a *app.App) error {
	if cluster := a.Manifest.OfRole(features.RoleCluster); a.Features[cluster].Power.Managed() {
		return powerWait(ctx, a, cluster)
	}

	return powerWait(ctx, a, a.Manifest.OfRole(features.RoleRuntime))
}
