// Package worknet is the work-net feature: the work network, where the git hosts live.
package worknet

import (
	"time"

	"patrol/sdk"
)

// Name is the work-net feature.
const Name = "work-net"

const (
	checkFailing = "failing"
	netFeature   = "net"

	failAfter = 3
	holdMax   = 15 * time.Minute
)

// Row is the feature's built-in row; its work-net check is the site's, in config.
func Row() sdk.Entry {
	const order = 40

	return sdk.Entry{
		Order:  order,
		What:   "The work network, where the git hosts live",
		Icon:   sdk.IconNetwork,
		Parent: netFeature,
		Needs:  []string{netFeature},
		Live:   []string{Name, checkFailing},
		Checks: []string{Name, checkFailing},
		CheckRows: map[string]sdk.Check{checkFailing: {
			Type: "jobs", FailAfter: failAfter, Hold: time.Minute, HoldMax: holdMax,
		}},
	}
}

// Declaration is the module with no run bound.
func Declaration() sdk.Module { return sdk.Module{Name: Name, Feature: Row()} }
