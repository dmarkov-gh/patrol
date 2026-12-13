package app

import (
	"time"

	"patrol/internal/featurelist"
	"patrol/internal/features"
	"patrol/internal/gitlab"
	"patrol/internal/jira"
)

// The sections of the two provider features are declared here, in the composition root: a feature imports no provider client.
type (
	// jiraSection is the jira section of config.yml: the common blocks and the Jira keys.
	jiraSection struct {
		features.Common `yaml:",inline"`
		jira.Config     `yaml:",inline"`
	}

	// gitlabSection is the gitlab section: the common blocks, the GitLab keys, the team and a pipeline's grace.
	gitlabSection struct {
		features.Common `yaml:",inline"`
		gitlab.Config   `yaml:",inline"`
		gitlab.Team     `yaml:",inline"`

		CIGrace      time.Duration `yaml:"ci_grace"      doc:"how long a ci step waits for an MR head's pipeline; then it ends as no pipeline"`
		EventKeep    time.Duration `yaml:"event_keep"    doc:"how long a seen MR event stays"`
		GoneGrace    time.Duration `yaml:"gone_grace"    doc:"how long the events of a task with no row yet stay"`
		PilotTimeout time.Duration `yaml:"pilot_timeout" doc:"how long the follow-up of one MR event may run"`
	}
)

// NewManifest is a new manifest of the built-in features with the provider sections.
func NewManifest() (*features.Manifest, error) { return featurelist.Manifest(providerSections()) }

// providerSections are the constructors of the two provider sections by feature.
func providerSections() map[string]func() any {
	return map[string]func() any{
		"jira":   func() any { return new(jiraSection) },
		"gitlab": func() any { return new(gitlabSection) },
	}
}
