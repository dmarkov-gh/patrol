package rollouts

import (
	"time"

	"patrol/sdk"
	"patrol/sdk/config"
)

// Section is the rollouts section of config.yml: the common blocks and the keys the feature declares.
type Section struct {
	sdk.Common `yaml:",inline"`

	Release       config.Release `yaml:"release" doc:"the release and rollout settings"`
	Kube          config.Kube    `yaml:"kube" doc:"the kube clusters and workloads"`
	RolloutPing   time.Duration  `yaml:"rollout_ping" doc:"rollout reminder gap after a change; unchanged repeats daily"`
	RolloutRepeat time.Duration  `yaml:"rollout_repeat" doc:"how often the reminder of an unchanged rollout state repeats"`
}

// DefaultSection is the section of a site that sets nothing.
func DefaultSection() *Section {
	return &Section{Release: *config.DefaultRelease(), Kube: *config.DefaultKube()}
}
