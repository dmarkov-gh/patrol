package events

import (
	"time"

	"patrol/sdk"
)

// Section is the events section of config.yml: the common blocks and the keys the feature declares.
type Section struct {
	sdk.Common `yaml:",inline"`

	JournalKeep time.Duration `yaml:"journal_keep" doc:"how long a settled item's or task's journal line stays"`
	ChatterKeep time.Duration `yaml:"chatter_keep" doc:"how long a chatter line stays"`
}

// DefaultSection is the section of a site that sets nothing.
func DefaultSection() *Section { return &Section{} }
