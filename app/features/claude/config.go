package claude

import (
	"patrol/sdk"
	"patrol/sdk/session"
)

// Section is the claude section of config.yml: the common blocks and the keys the feature declares.
type Section struct {
	sdk.Common `yaml:",inline"`

	Profiles       map[string]session.Profile `yaml:"profiles" doc:"the claude profiles by name"`
	Folders        []session.Folder           `yaml:"folders" doc:"the folders that run on a profile"`
	UsageThreshold int                        `yaml:"usage_threshold" doc:"the percent of a window at which an account counts as limited"`
}

// DefaultSection is the section of a site that sets nothing.
func DefaultSection() *Section { return &Section{} }
