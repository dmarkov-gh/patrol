package security

import (
	"time"

	"patrol/sdk"
	"patrol/sdk/config"
	"patrol/sdk/gate"
)

// Section is the security section of config.yml: the common blocks and the keys the feature declares.
type Section struct {
	sdk.Common `yaml:",inline"`

	ProbeTimeout time.Duration `yaml:"probe_timeout" doc:"how long the security check's page request may take"`
	ReplTimeout  time.Duration `yaml:"repl_timeout" doc:"how long the security check's read of cmux's REPL scope may take"`

	Gate    gate.Config    `yaml:"gate" doc:"what the gate lets a session run"`
	Sandbox config.Sandbox `yaml:"sandbox" doc:"what the sandbox allows beyond the built-in lists"`
}

// DefaultSection is the section of a site that sets nothing.
func DefaultSection() *Section { return &Section{Gate: *gate.DefaultConfig()} }
