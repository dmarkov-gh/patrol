package store

import (
	"time"

	"patrol/sdk"
	"patrol/sdk/disk"
)

// Section is the store section of config.yml: the common blocks and the keys the feature declares.
type Section struct {
	sdk.Common `yaml:",inline"`

	DiskClasses    []disk.Class  `yaml:"disk_classes" doc:"the file classes patrol measures, the first glob match wins"`
	DiskFreeWarn   int           `yaml:"disk_free_warn" doc:"the free disk share in percent below which the page warns"`
	DiskFreeStop   int           `yaml:"disk_free_stop" doc:"the free disk share in percent below which new work stops"`
	CallKeep       time.Duration `yaml:"call_keep" doc:"how long a call row stays"`
	DiskSampleKeep time.Duration `yaml:"disk_sample_keep" doc:"how long a disk sample stays"`
	VacuumFree     float64       `yaml:"vacuum_free" doc:"the share of free pages from which the prune job vacuums the database"`
	WorkLooseMax   int64         `yaml:"work_loose_max" doc:"the KiB of loose objects from which the prune job repacks the work repo"`
	BackupKeep     int           `yaml:"backup_keep" doc:"how many dated database copies stay"`
}

// DefaultSection is the section of a site that sets nothing.
func DefaultSection() *Section { return &Section{} }
