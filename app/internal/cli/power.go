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

// cmdPower is the page command that sets the same switch.
const cmdPower = "power"

// PowerCmd is `patrol power [on|off|start|stop FEATURE]`.
type PowerCmd struct {
	Action  *string `arg:"" optional:"" enum:"on,off,start,stop" help:"on or off: the feature's auto switch; start or stop: the feature by hand, while its switch is off"`
	Feature *string `arg:"" optional:"" help:"a feature with power, docker or kind"`
}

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
		if err := store.Set(ctx, name, action == leader.StateOn, who.actor()); err != nil {
			return err
		}

		return settleSwitch(ctx, a, cmdPower+" "+action+" "+name)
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

	unit := func(name string) standby.Unit {
		f := a.Features[name]

		return standby.Unit{Needs: f.Needs, Ready: f.Ready, Power: f.Power}
	}

	off := features.UserOff(ctx, a.DB)
	by := features.SwitchedBy(a.Features, off)

	for _, name := range standby.Chain(unit, feature) {
		if root, ok := by[name]; ok {
			return fmt.Errorf("%s: %s; `patrol feature on %s`", name, features.OffWhy(root, features.NewOff(ctx, a.DB)[root]), root)
		}
	}

	err := standby.Wake(ctx, &standby.WakeOptions{Feature: feature, Unit: unit, Store: store,
		Registry: checks.NewRegistry(a.Checks, a.Paths.Root), Kick: func() { _ = patrol.Send("refresh " + dispatch.JobPower) }})
	if errors.Is(err, standby.ErrTimeout) {
		return fmt.Errorf("%w; `patrol run` starts it", err)
	}

	return err
}

// powerWaitDevkube waits for the kind cluster, else for docker, before a devkube command.
func powerWaitDevkube(ctx context.Context, a *app.App) error {
	if cluster := a.Manifest.OfRole(features.RoleCluster); a.Features[cluster].Power.Managed() {
		return powerWait(ctx, a, cluster)
	}

	return powerWait(ctx, a, a.Manifest.OfRole(features.RoleRuntime))
}
