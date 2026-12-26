package features

import (
	"time"

	"patrol/internal/checks"
	"patrol/internal/icon"
	"patrol/internal/standby"
)

// FixedFields are the feature fields its declaration owns, which a site's section cannot set.
func FixedFields() []string {
	return []string{fieldClass, fieldRole, fieldParent, fieldSettings, fieldEvents, fieldRoute, fieldPages, fieldExpert,
		fieldLead, fieldWidgets}
}

// The manifest fields a site's section cannot set.
const (
	fieldClass    = "class"
	fieldRole     = "role"
	fieldParent   = "parent"
	fieldSettings = "settings"
	fieldEvents   = "events"
	fieldRoute    = "route"
	fieldPages    = "pages"
	fieldExpert   = "expert"
	fieldLead     = "lead"
	fieldWidgets  = "widgets"
)

type (
	// Common are the blocks every feature's section of config.yml takes besides its own keys.
	Common struct {
		Needs  []string          `yaml:"needs,omitempty"  doc:"the features and checks it needs"`
		Live   []string          `yaml:"live,omitempty"   doc:"the checks that must be up for it to be live"`
		Ready  []string          `yaml:"ready,omitempty"  doc:"the checks that must be up for it to be ready"`
		Power  *standby.Power    `yaml:"power,omitempty"  doc:"how it is started and stopped"`
		What   string            `yaml:"what,omitempty"   doc:"one line saying what the feature is"`
		Icon   icon.Icon         `yaml:"icon,omitempty"   doc:"a lucide icon name in PascalCase"`
		Allow  []Capability      `yaml:"allow,omitempty"  doc:"the dangerous capabilities the user grants it"`
		Jobs   map[string]JobRow `yaml:"jobs,omitempty"   doc:"the feature's jobs by name"`
		Checks checks.Config     `yaml:"checks,omitempty" doc:"the feature's checks by name"`
	}

	// JobRow is one job's row; a row sets only the fields it names.
	JobRow struct {
		Owner   string        `yaml:"owner,omitempty"   doc:"patrol or the agent that owns the job"`
		Every   time.Duration `yaml:"every,omitempty"   doc:"the job's interval"`
		Timeout time.Duration `yaml:"timeout,omitempty" doc:"how long a run of the job may take"`
		Busy    time.Duration `yaml:"busy,omitempty"    doc:"mrs: CI runs or events came; reviews: one waits; releases, deployed: a deploy runs"`
		Quiet   time.Duration `yaml:"quiet,omitempty"   doc:"mrs: every MR a draft; rollouts: none near; deployed: nothing to deploy"`
	}
)
