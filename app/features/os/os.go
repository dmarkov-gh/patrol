// Package os is the os feature: the machine, which must be unlocked for work that needs the user's session.
package os

import (
	"time"

	"patrol/sdk"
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

// Declaration is the module with no run bound; the core binds the runs of its job and commands by id.
func Declaration() sdk.Module {
	return sdk.Module{Name: Name, Feature: Row(),
		Jobs: []sdk.Job{{ID: sdk.JobAwake, Rank: 290, Class: sdk.JobClassLocal,
			Every: time.Minute, Timeout: 10 * time.Second,
			Label: "Awake", Refresh: true,
			Does: []string{"reads sleep assertions", "lists what keeps the Mac awake", "reads the lock and the display",
				"ends an expired mode"}}},
		Keeps: sdk.Owned{Tables: []string{"awake_mode"}},
		Commands: []sdk.Command{
			sdk.PageCommand(sdk.CmdAwakeMode, sdk.Enum("mode", "off", "system", "display"), sdk.Enum("hours", "0", "1", "4", "8")),
		},
		Sections: []sdk.BoardSection{{Key: "awake", Routes: []string{"patrol"}, Keeper: true}},
	}
}
