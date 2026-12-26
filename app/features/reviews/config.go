package reviews

import (
	"time"

	"patrol/sdk"
	"patrol/sdk/config"
)

// Section is the reviews section of config.yml: the common blocks and the keys the feature declares.
type Section struct {
	sdk.Common `yaml:",inline"`

	Slots          *int                        `yaml:"slots" doc:"the reviews a rule takes at once" live:"true"`
	StaleAfter     *time.Duration              `yaml:"stale_after" doc:"how long a review waits for its author before it is stale"`
	Steps          map[string]config.StepLimit `yaml:"steps" doc:"each review step's own limit, none by default"`
	ModulesTimeout time.Duration               `yaml:"modules_timeout" doc:"how long a review's go mod download may run"`
}

// SettingEntries are the step limits an agent may recommend a value of.
func (*Section) SettingEntries() []string {
	steps := config.ReviewSteps()
	out := make([]string, 0, len(steps))

	for _, s := range steps {
		out = append(out, "steps."+s+".parallel")
	}

	return out
}

// DefaultSection is the section of a site that sets nothing.
func DefaultSection() *Section { return &Section{} }
