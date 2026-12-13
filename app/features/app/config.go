package app

import (
	"time"

	"patrol/sdk"
	"patrol/sdk/config"
	"patrol/sdk/paths"
)

// Section is the app section of config.yml: the common blocks and the keys the feature declares.
type Section struct {
	sdk.Common `yaml:",inline"`

	Log                config.Log    `yaml:"log" doc:"the logger"`
	Paths              paths.Config  `yaml:"paths" doc:"where the repos and the database live"`
	Languages          config.Lang   `yaml:"languages" doc:"the languages of the texts"`
	JobRunKeep         time.Duration `yaml:"job_run_keep" doc:"how long a finished job run stays recorded"`
	JobOutput          int           `yaml:"job_output" doc:"the bytes of a job script's output kept"`
	JobHandoverWait    time.Duration `yaml:"job_handover_wait" doc:"how long a reload or stop waits for running jobs"`
	ProfileSpan        time.Duration `yaml:"profile_span" doc:"how long a slow-board capture records the CPU profile"`
	ProfileGap         time.Duration `yaml:"profile_gap" doc:"the least time between the starts of two slow-board captures"`
	ProfileCommandSpan time.Duration `yaml:"profile_command_span" doc:"how long a user's capture records the CPU profile"`
	BuildTimeout       time.Duration `yaml:"build_timeout" doc:"how long a reload's build may run"`
	RuntimeReplyWait   time.Duration `yaml:"runtime_reply_wait" doc:"how long one answer on the runtime socket may take"`
	StartGap           time.Duration `yaml:"start_gap" doc:"the delay between the starts of jobs run together"`
	StartLimit         int           `yaml:"start_limit" doc:"the most jobs of one batch running at once"`
	ShutdownWait       time.Duration `yaml:"shutdown_wait" doc:"how long a stop, a reload and a chat's close wait for what still runs"`
	LoopsWait          time.Duration `yaml:"loops_wait" doc:"how long a returning run waits for the loops to close their rows"`
	SchemaRetryBase    time.Duration `yaml:"schema_retry_base" doc:"the first pause before a reload retries a database ahead of the build"`
	SchemaRetryMax     time.Duration `yaml:"schema_retry_max" doc:"the longest pause before that retry"`
	DumpTimeout        time.Duration `yaml:"dump_timeout" doc:"how long the board dump of a page error may take"`
	DumpRetryTimeout   time.Duration `yaml:"dump_retry_timeout" doc:"how long the dump's retry may take"`
	WarmTimeout        time.Duration `yaml:"warm_timeout" doc:"how long the warm of a new build tree may run"`
	RunRowTimeout      time.Duration `yaml:"run_row_timeout" doc:"how long the opening write of a job run's row may take"`
	LateRowTimeout     time.Duration `yaml:"late_row_timeout" doc:"how long the write that ends a job run's row may take"`
	LocalEvery         time.Duration `yaml:"local_every" doc:"how often the local features are read again"`
	InboxEvery         time.Duration `yaml:"inbox_every" doc:"how often the inbox of messages is polled"`
	MaxPatch           int           `yaml:"max_patch" doc:"the largest patch of a proposal the page carries, in bytes"`
	TickStaleAfter     time.Duration `yaml:"tick_stale_after" doc:"how late a job's tick may fire, as after a sleep, and still run"`
	ChecksTimeout      time.Duration `yaml:"checks_timeout" doc:"default check timeout; tcp, http and periodic cmd have shorter ones"`
}

// DefaultSection is the section of a site that sets nothing.
func DefaultSection() *Section { return &Section{Paths: *paths.DefaultConfig()} }
