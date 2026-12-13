package sessions

import (
	"time"

	"patrol/sdk"
	"patrol/sdk/session"
)

// Section is the sessions section of config.yml: the common blocks and the session keys.
type Section struct {
	sdk.Common     `yaml:",inline"`
	session.Config `yaml:",inline"`

	EndedSpan      time.Duration `yaml:"ended_span" doc:"how long an ended session stays under its feature"`
	LimitGrace     time.Duration `yaml:"limit_grace" doc:"how long a step whose rejected limit names no reset time is held"`
	StatuslineKeep time.Duration `yaml:"statusline_keep" doc:"how long a session's saved statusline reading stays"`
	LaunchRowKeep  time.Duration `yaml:"launch_row_keep" doc:"how long a finished launch row stays"`
}

// DefaultSection is the section of a site that sets nothing.
func DefaultSection() *Section { return &Section{Config: *session.DefaultConfig()} }
