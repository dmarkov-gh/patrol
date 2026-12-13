package errors

import (
	"time"

	"patrol/sdk"
)

// Section is the errors section of config.yml: the common blocks and the keys the feature declares.
type Section struct {
	sdk.Common `yaml:",inline"`

	ErrorRepeat int           `yaml:"error_repeat" doc:"recurrences in a week before an issue asks to ignore or fix"`
	SeenFor     time.Duration `yaml:"seen_for" doc:"how long an error key and fingerprint count as seen after the newest event"`
}

// DefaultSection is the section of a site that sets nothing.
func DefaultSection() *Section { return &Section{} }
