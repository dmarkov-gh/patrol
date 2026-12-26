// Package rollouts is the rollouts service a feature keeps rollouts through.
package rollouts

import (
	"patrol/internal/card"
	"patrol/internal/release"
	"patrol/internal/rollouts"
)

type (
	// Repository keeps the rollouts.
	Repository = rollouts.Repository
	// Rollout is one deploy and its checks.
	Rollout = rollouts.Rollout
	// Releaser follows merged MRs to prod and checks the deploys.
	Releaser = release.Releaser
	// Runs is what one workload of a service runs.
	Runs = release.Runs
	// Card is a task's card.
	Card = card.Card
)

// ServiceOf is the service of an MR named `!IID project`.
func ServiceOf(name string) string { return release.ServiceOf(name) }

// CardServices are the services of c's task.
func CardServices(c *Card) []string { return release.CardServices(c) }
