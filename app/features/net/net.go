// Package net is the net feature: the internet connection.
package net

import (
	"time"

	"patrol/sdk"
)

// Name is the net feature.
const Name = "net"

const (
	checkInternet  = "internet"
	internetTarget = "api.anthropic.com:443"

	probeEvery = 30 * time.Second
	failAfter  = 3
	passAfter  = 2
)

// Row is the feature's built-in row.
func Row() sdk.Entry {
	const order = 20

	return sdk.Entry{
		Order:  order,
		What:   "The internet connection",
		Icon:   sdk.IconWifi,
		Live:   []string{checkInternet},
		Checks: []string{checkInternet},
		CheckRows: map[string]sdk.Check{checkInternet: {
			Type: "tcp", Target: internetTarget, Every: probeEvery, FailAfter: failAfter, PassAfter: passAfter,
		}},
	}
}

// Declaration is the feature's module.
func Declaration() sdk.Module {
	return sdk.Module{Name: Name, Feature: Row(), Section: func() any { return DefaultSection() }}
}
