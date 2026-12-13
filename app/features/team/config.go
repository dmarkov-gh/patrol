package team

import (
	"time"

	"patrol/sdk"
	"patrol/sdk/config"
	"patrol/sdk/session"
)

// Section is the team section of config.yml: the common blocks and the keys the feature declares.
type Section struct {
	sdk.Common `yaml:",inline"`

	Agents        session.AgentModels `yaml:"agents" doc:"the agents' rows by name"`
	Experts       config.Expert       `yaml:"experts" doc:"the expert calls' limits"`
	AreaParallel  int                 `yaml:"area_parallel" doc:"deep passes running at once"`
	AreaTimeout   time.Duration       `yaml:"area_timeout" doc:"an agent run that runs longer is stopped"`
	StepLogKeep   time.Duration       `yaml:"step_log_keep" doc:"how long a closed item's step logs stay whole"`
	LeaderDaily   time.Duration       `yaml:"leader_daily" doc:"the gap between the leaders' daily passes"`
	BatchQuiet    time.Duration       `yaml:"batch_quiet" doc:"how long a leader's messages are quiet before they go out together"`
	BatchMax      time.Duration       `yaml:"batch_max" doc:"the longest a leader holds a message for batching"`
	NeedsQuiet    time.Duration       `yaml:"needs_quiet" doc:"batch_quiet once the set holds a needs-you message"`
	NeedsMax      time.Duration       `yaml:"needs_max" doc:"batch_max once the set holds a needs-you message"`
	MaxRefusals   int                 `yaml:"max_refusals" doc:"the refused calls an agent run's issue body lists"`
	FirstRecheck  time.Duration       `yaml:"first_recheck" doc:"how long after landing the steward first rechecks an issue"`
	QualityWindow time.Duration       `yaml:"quality_window" doc:"how far back the supervisor's digest reads"`
	DumpKeep      time.Duration       `yaml:"dump_keep" doc:"how long a page error's board dump stays"`
}

// DefaultSection is the section of a site that sets nothing.
func DefaultSection() *Section { return &Section{Experts: *config.DefaultExpert()} }
