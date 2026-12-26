package tasks

import (
	"time"

	"patrol/sdk"
	"patrol/sdk/config"
	"patrol/sdk/gate"
)

// Section is the tasks section of config.yml: the common blocks and the keys the feature declares.
type Section struct {
	sdk.Common `yaml:",inline"`

	Make           gate.Make                   `yaml:"make" doc:"what patrol make runs for a part"`
	Limits         config.PartLimits           `yaml:"limits" doc:"how many failures a part may take before its leader is told"`
	Slots          *int                        `yaml:"slots" doc:"the tasks the foreman starts on its own"`
	PartParallel   *int                        `yaml:"part_parallel" doc:"the parts with a step running at once" live:"true"`
	StuckAfter     *time.Duration              `yaml:"stuck_after" doc:"how long a part may stand unchanged before it is stuck"`
	Steps          map[string]config.StepLimit `yaml:"steps" doc:"each part step's own limit, none by default"`
	PlannerTimeout time.Duration               `yaml:"planner_timeout" doc:"how long a planner may leave a note unacked"`
	CallTimeout    time.Duration               `yaml:"call_timeout" doc:"how long a redelivery pass may take"`
	MarkKeep       time.Duration               `yaml:"mark_keep" doc:"how long a retry, refusal or CI mark stays"`
	GuideAfter     time.Duration               `yaml:"guide_after" doc:"how long a design guide stays untaken before the foreman offers it"`
	MarkGrace      time.Duration               `yaml:"mark_grace" doc:"how long an MR's marks stay after no part has the MR"`
	StallAfter     time.Duration               `yaml:"stall_after" doc:"how long a step with no output may stand before it counts as stalled"`

	ShipTimeout  time.Duration `yaml:"ship_timeout" doc:"how long a ship or post may run; it may wait for a signing prompt"`
	WatchLongRun time.Duration `yaml:"watch_long_run" doc:"how long a step may run before the task watch calls it long"`
	EmptyKeep    time.Duration `yaml:"empty_keep" doc:"how long a task dir stays empty before it is dropped"`
	InfraReasons []string      `yaml:"infra_reasons" doc:"the GitLab failure reasons that mean a retry"`
}

// SettingEntries are the step limits an agent may recommend a value of.
func (*Section) SettingEntries() []string {
	steps := config.PartSteps()
	out := make([]string, 0, len(steps))

	for _, s := range steps {
		out = append(out, "steps."+s+".parallel")
	}

	return out
}

// DefaultSection is the section of a site that sets nothing.
func DefaultSection() *Section {
	return &Section{Make: *gate.DefaultMake(), Limits: config.DefaultFlow().Parts}
}
