package reviews

import (
	"time"

	"patrol/sdk"
)

// Section is the reviews section of config.yml: the common blocks and the keys the feature declares.
type Section struct {
	sdk.Common `yaml:",inline"`

	Slots          *int           `yaml:"slots" doc:"the reviews a rule takes at once"`
	StaleAfter     *time.Duration `yaml:"stale_after" doc:"how long a review waits for its author before it is stale"`
	ModulesTimeout time.Duration  `yaml:"modules_timeout" doc:"how long a review's go mod download may run"`
}

// DefaultSection is the section of a site that sets nothing.
func DefaultSection() *Section { return &Section{} }
