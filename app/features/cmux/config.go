package cmux

import (
	"time"

	"patrol/sdk"
)

// Section is the cmux section of config.yml: the common blocks and the keys the feature declares.
type Section struct {
	sdk.Common `yaml:",inline"`

	NotifyTimeout time.Duration `yaml:"notify_timeout" doc:"how long a cmux notification may take"`
	CLITimeout    time.Duration `yaml:"cli_timeout" doc:"how long a cmux command with no deadline of its own may run"`
	Retries       int           `yaml:"retries" doc:"how often an overloaded or withdrawn cmux request is sent again"`
	SocketTimeout time.Duration `yaml:"socket_timeout" doc:"how long one request on the cmux socket may take"`
	EventsTimeout time.Duration `yaml:"events_timeout" doc:"how long one read of cmux's events may take"`
	EventsRetry   time.Duration `yaml:"events_retry" doc:"the pause before the cmux event stream reconnects"`
	DockEvery     time.Duration `yaml:"dock_every" doc:"the longest the Dock flag goes unchecked without a cmux event"`
}

// DefaultSection is the section of a site that sets nothing.
func DefaultSection() *Section { return &Section{} }
