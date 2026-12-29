package db

import (
	"time"

	"patrol/sdk"
	"patrol/sdk/db"
)

// Section is the db section of config.yml: the common blocks, the targets and the limits of a query.
type Section struct {
	sdk.Common `yaml:",inline"`

	Targets map[string]db.Target `yaml:"targets" doc:"the Postgres databases patrol db reads, by name; none keeps the feature off"`
	Rows    int                  `yaml:"rows"    doc:"the rows a query prints at most"`
	Bytes   int64                `yaml:"bytes"   doc:"the bytes a query prints at most"`
	Timeout time.Duration        `yaml:"timeout" doc:"how long a query may run"`
	Keep    time.Duration        `yaml:"keep"    doc:"how long a session's credentials and tunnel stay open, 0 for one query" zero:"one query"`
}

// DefaultSection is the section of a site that sets nothing: db stays off.
func DefaultSection() *Section {
	const (
		rows  = 200
		bytes = 256 << 10
	)

	return &Section{Rows: rows, Bytes: bytes, Timeout: 30 * time.Second, Keep: 5 * time.Minute}
}

// Validate refuses a limit out of bounds and a target patrol cannot reach.
func (s *Section) Validate() error { return s.config().Validate() }

func (s *Section) config() *db.Config {
	return &db.Config{Targets: s.Targets, Rows: s.Rows, Bytes: s.Bytes, Timeout: s.Timeout, Keep: s.Keep}
}
