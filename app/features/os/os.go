// Package os is the os feature: the machine, which must be unlocked for work that needs the user's session.
package os

import (
	"context"
	"time"

	"patrol/sdk"
	"patrol/sdk/machine"
	"patrol/sdk/page"
)

// Name is the os feature.
const Name = "os"

const (
	checkUnlocked = "unlocked"

	probeTimeout = 5 * time.Second
)

// Row is the feature's built-in row.
func Row() sdk.Entry {
	const order = 10

	return sdk.Entry{
		Caps:      []sdk.Capability{sdk.CapStoreOwn, sdk.CapStoreRead},
		Order:     order,
		What:      "The machine: watches whether work that needs your session can run; keeps it awake by mode",
		Icon:      sdk.IconLaptop,
		Live:      []string{checkUnlocked},
		Checks:    []string{checkUnlocked},
		Publishes: sdk.Kinds("awake.mode"),
		CheckRows: map[string]sdk.Check{checkUnlocked: {
			Type: "cmd", Run: []string{"scripts/unlocked"}, Every: time.Minute, Timeout: probeTimeout,
		}},
	}
}

// Host is the facts and actions the module takes from the core.
type Host interface {
	page.Boards
	// Store is the feature's database access, nil without a database.
	Store(feature string) *sdk.Store
	// Switched says the user turned the feature off.
	Switched(feature string) bool
	// DropRunnerAwake ends the runner's hold on the Mac until resume, nil without a runner.
	DropRunnerAwake() (resume func())
	// SetLowPower releases the sessions' run holds while on.
	SetLowPower(ctx context.Context, on bool) error
}

// Config is what the module holds the Mac and reads the machine with.
type Config struct {
	// Hold is the user's awake mode hold, nil: none.
	Hold *machine.UserHold
	// Exec replaces the os commands' runs, tests set it.
	Exec machine.Exec
}

// OS is the module over a host.
type OS struct {
	h   Host
	c   Config
	low lowPowerDrop
}

// New is the module over h.
func New(h Host, c Config) *OS { return &OS{h: h, c: c} }

// Module is the declaration with its runs and hooks.
func (o *OS) Module() sdk.Module {
	m := Declaration()
	m.Jobs[0].Run = o.refresh
	m.Commands[0].Run = o.setMode
	m.Start = o.restore
	m.Drop = o.drop
	m.Switched = o.endLowPower
	m.Switches[0].IsSet = sdk.SetByRow(o.h, Name, `SELECT count(*) FROM awake_mode`)

	return m
}

// Declaration is the module with no run bound.
func Declaration() sdk.Module {
	return sdk.Module{Name: Name, Feature: Row(),
		Jobs: []sdk.Job{{ID: sdk.JobAwake, Rank: 290, Class: sdk.JobClassLocal,
			Every: time.Minute, Timeout: 10 * time.Second,
			Label: "Awake", Refresh: true,
			Does: []string{"reads sleep assertions", "lists what keeps the Mac awake", "reads the lock and the display",
				"reads the battery", "ends an expired mode"}}},
		Keeps: sdk.Owned{Tables: []string{"awake_mode"}},
		Commands: []sdk.Command{
			sdk.PageCommand(sdk.CmdAwakeMode, sdk.Enum("mode", "off", "system", "display"), sdk.Enum("hours", "0", "1", "4", "8")),
		},
		Sections: []sdk.BoardSection{
			{Key: "awake", Routes: []string{"patrol"}, Keeper: true},
			{Key: "mac", Routes: []string{sdk.AllRoutes}, Keeper: true},
		},
		Switches: []sdk.Switch{{Key: "awake-mode", Doc: "What patrol keeps awake until you turn it off: nothing, the Mac or its display too",
			Default: sdk.StateOff, Store: "patrol.db: awake_mode",
			Values: sdk.Choices(sdk.CmdAwakeMode, "mode", map[string]string{"hours": "0"}, sdk.StateOff, "system", "display")}},
	}
}
