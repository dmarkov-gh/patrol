// Package deps is the deps feature: the dependencies patrol and the repos run on.
package deps

import (
	"time"

	"patrol/sdk"
)

// Name is the deps feature.
const Name = "deps"

const agentCurator = "curator"

// Row is the feature's built-in row.
func Row() sdk.Entry {
	const order = 170

	return sdk.Entry{
		Order:  order,
		What:   "The dependencies patrol and the repos run on",
		Icon:   sdk.IconPackage,
		Expert: agentCurator,
		Scripts: []sdk.Script{
			{Name: "go-outdated", Every: 168 * time.Hour, Timeout: 15 * time.Minute},
			{Name: "npm-outdated", Every: 168 * time.Hour, Timeout: 15 * time.Minute},
		},
		Deep: 168 * time.Hour,
	}
}

// Declaration is the module with no run bound.
func Declaration() sdk.Module {
	return sdk.Module{Name: Name, Feature: Row()}
}
