package usage

import (
	"time"

	"patrol/sdk"
)

// Section is the usage section of config.yml: the common blocks and the keys the feature declares.
type Section struct {
	sdk.Common `yaml:",inline"`

	UsageProbeTimeout  time.Duration `yaml:"usage_probe_timeout" doc:"how long one /usage read of an account may take"`
	UsageProbeAttempts int           `yaml:"usage_probe_attempts" doc:"how many times a failed /usage read of an account is tried"`
}

// DefaultSection is the section of a site that sets nothing.
func DefaultSection() *Section { return &Section{} }
