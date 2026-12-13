package net

import "patrol/sdk"

// Section is the net section of config.yml: the common blocks and the key the feature declares.
type Section struct {
	sdk.Common `yaml:",inline"`

	Target string `yaml:"target" doc:"host:port the internet check connects to"`
}

// DefaultSection is the section of a site that sets nothing.
func DefaultSection() *Section { return &Section{Target: internetTarget} }

// CheckTargets are the targets the section sets on its checks, by check name; a check row of the same name wins.
func (s *Section) CheckTargets() map[string]string { return map[string]string{checkInternet: s.Target} }
