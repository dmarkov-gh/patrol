// Package config is the config service a feature reads its section and the shared section types through.
package config

import (
	"patrol/internal/checks"
	"patrol/internal/config"
	"patrol/internal/expert"
	"patrol/internal/flow"
	"patrol/internal/kube"
	"patrol/internal/lang"
	"patrol/internal/leader"
	"patrol/internal/logs"
	"patrol/internal/queue"
	"patrol/internal/release"
	"patrol/internal/security"
)

type (
	// Parser reads config sections.
	Parser = config.Parser
	// Checks is the checks section.
	Checks = checks.Config
	// Log is the log section.
	Log = logs.Config
	// Lang is the languages section.
	Lang = lang.Config
	// Expert is the experts section.
	Expert = expert.Config
	// Queue is the queue section.
	Queue = queue.Config
	// Flow is the flow section.
	Flow = flow.Config
	// IssueLimits are the flow's issue limits.
	IssueLimits = flow.IssueLimits
	// PartLimits are the flow's part limits.
	PartLimits = flow.PartLimits
	// StepLimit is a part's or review's step limit.
	StepLimit = leader.StepLimit
	// Release is the release settings.
	Release = release.Settings
	// Kube is the kube section.
	Kube = kube.Config
	// Sandbox is the sandbox section.
	Sandbox = security.Config
)

// ErrChecks is the error of an invalid checks section.
var ErrChecks = checks.ErrConfig

// ReadOptional parses the section at path into cfg; an absent section keeps the defaults.
func ReadOptional[T any](p Parser, path string, cfg *T) (*T, error) {
	return config.ReadOptional(p, path, cfg)
}

// DefaultExpert is the experts section's defaults.
func DefaultExpert() *Expert { return expert.DefaultConfig() }

// DefaultQueue is the queue section's defaults.
func DefaultQueue() *Queue { return queue.Default() }

// DefaultFlow is the flow section's defaults.
func DefaultFlow() *Flow { return flow.DefaultConfig() }

// PartSteps are the steps a part's step limits name.
func PartSteps() []string { return leader.PartSteps() }

// ReviewSteps are the steps a review's step limits name.
func ReviewSteps() []string { return leader.ReviewSteps() }

// DefaultRelease is the release settings' defaults.
func DefaultRelease() *Release { return release.DefaultSettings() }

// DefaultKube is the kube section's defaults.
func DefaultKube() *Kube { return kube.DefaultConfig() }
