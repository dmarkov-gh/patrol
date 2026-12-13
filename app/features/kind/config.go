package kind

import (
	"patrol/sdk"
	"patrol/sdk/devkube"
	"patrol/sdk/standby"
)

// Section is the kind section of config.yml: the common blocks, the cluster keys and the devkube settings.
type Section struct {
	sdk.Common   `yaml:",inline"`
	standby.Kind `yaml:",inline"`

	Devkube devkube.Config `yaml:"devkube" doc:"the devkube settings"`
}

// DefaultSection is the section of a site that sets nothing.
func DefaultSection() *Section { return &Section{Devkube: *devkube.DefaultConfig()} }
