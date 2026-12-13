// Package roadmap is the roadmap feature: the plans that carry the app forward.
package roadmap

import (
	"time"

	"patrol/sdk"
)

// Name is the roadmap feature.
const Name = "roadmap"

const agentRenovator = "renovator"

// Row is the feature's built-in row.
func Row() sdk.Entry {
	const order = 190

	return sdk.Entry{
		Order:  order,
		What:   "The plans that carry the app forward",
		Icon:   sdk.IconCompass,
		Expert: agentRenovator,
		Deep:   168 * time.Hour,
		Seats: []sdk.Seat{{Agent: agentRenovator, NoOutputs: []string{sdk.OutputAsks},
			Outputs: []string{sdk.OutputMessageFiles, sdk.OutputDeep}, Writes: []string{"docs/architecture.md"}}},
	}
}

// Declaration is the module with no run bound.
func Declaration() sdk.Module {
	return sdk.Module{Name: Name, Feature: Row()}
}
