package page

import (
	"patrol/sdk"
	"patrol/sdk/page"
)

// Section is the page section of config.yml: the common blocks and the page's keys.
type Section struct {
	sdk.Common  `yaml:",inline"`
	page.Config `yaml:",inline"`
}

// DefaultSection is the section of a site that sets nothing.
func DefaultSection() *Section { return &Section{Config: *page.DefaultConfig()} }
