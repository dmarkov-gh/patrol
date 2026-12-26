package errors

import (
	"time"

	"patrol/sdk"
)

const (
	defaultHuntLines = 4000
	defaultHuntModel = "opus"
)

// Section is the errors section of config.yml: the common blocks and the keys the feature declares.
type Section struct {
	sdk.Common `yaml:",inline"`

	ErrorRepeat int           `yaml:"error_repeat" doc:"recurrences in a week before an issue asks to ignore or fix"`
	SeenFor     time.Duration `yaml:"seen_for" doc:"how long an error key and fingerprint count as seen after the newest event"`
	HuntLines   int           `yaml:"hunt_lines" doc:"the most lines one weekly bug hunt of the mechanic reads"`
	HuntModel   string        `yaml:"hunt_model" doc:"the model of a bug hunt; the mechanic's other runs keep their own"`
}

// DefaultSection is the section of a site that sets nothing.
func DefaultSection() *Section {
	return &Section{HuntLines: defaultHuntLines, HuntModel: defaultHuntModel}
}
