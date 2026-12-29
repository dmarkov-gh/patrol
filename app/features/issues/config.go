package issues

import (
	"time"

	"patrol/sdk"
	"patrol/sdk/config"
)

// Section is the issues section of config.yml: the common blocks and the keys the feature declares.
type Section struct {
	sdk.Common   `yaml:",inline"`
	config.Queue `yaml:",inline"`

	Limits           config.IssueLimits `yaml:"limits" doc:"how many rounds, failures and send-backs an issue may take before it moves up"`
	IssueKeep        time.Duration      `yaml:"issue_keep" doc:"how long a closed issue stays on the page before it is deleted"`
	LandFilesWait    time.Duration      `yaml:"land_files_wait" doc:"how long the writes of a land's files may take"`
	HeadTTL          time.Duration      `yaml:"head_ttl" doc:"the oldest main head the cards compare with"`
	PreviewLife      time.Duration      `yaml:"preview_life" doc:"life of a hand-started lane preview; a step's serve till it ends"`
	PreviewReadyWait time.Duration      `yaml:"preview_ready_wait" doc:"how long a started preview may take to serve its page"`

	PreviewBuildTimeout time.Duration `yaml:"preview_build_timeout" doc:"how long a preview's page and Go build may run"`
	IdleAfter           time.Duration `yaml:"idle_after" doc:"how long an issue may stand with no step before the log says why"`
	LandRetryFirst      time.Duration `yaml:"land_retry_first" doc:"the wait after a land failed for no conflict, doubled per failure"`
	LandRetryMax        time.Duration `yaml:"land_retry_max" doc:"the longest wait between two tries of a failing land"`
	LocalGitTimeout     time.Duration `yaml:"local_git_timeout" doc:"how long one git call on the live local repo may run"`
	FullOutputBytes     int           `yaml:"full_output_bytes" doc:"the bytes of a failed check's whole output that are saved"`
	LocalPatchCap       int           `yaml:"local_patch_cap" doc:"the bytes of the local/ patch a review prompt carries"`
	LayoutRules         []string      `yaml:"layout_rules" doc:"title, target, fade, row, separator: sent to the coder, not only noted"`
}

// DefaultSection is the section of a site that sets nothing.
func DefaultSection() *Section {
	return &Section{Queue: *config.DefaultQueue(), Limits: config.DefaultFlow().Issues}
}
