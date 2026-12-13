// Package claude is the claude feature: the Claude service and the accounts of its profiles.
package claude

import (
	"time"

	"patrol/sdk"
)

// Name is the claude feature.
const Name = "claude"

const probeEvery = 5 * time.Minute

// Row is the feature's built-in row.
func Row() sdk.Entry {
	const order = 30

	return sdk.Entry{
		Order:     order,
		Role:      sdk.RoleModel,
		What:      "The Claude service and the accounts of its profiles",
		Icon:      sdk.IconSparkles,
		Live:      []string{Name},
		Checks:    []string{Name},
		CheckRows: map[string]sdk.Check{Name: {Type: "cmd", Run: []string{"claude", "--version"}, Every: probeEvery}},
		Settings:  []string{"usage_threshold"},
	}
}

// Declaration is the module with no run bound.
func Declaration() sdk.Module {
	return sdk.Module{Name: Name, Feature: Row(), Section: func() any { return DefaultSection() },
		Pins: []sdk.Pin{{Name: widgetAccount, Sizes: []string{size2x1, size4x1, size4x2}}}}
}
