// Package repos is the repos service a feature reads the repositories' config through.
package repos

import (
	"patrol/internal/repocfg"
)

type (
	// Entries are the repositories' entries.
	Entries = repocfg.Entries
	// Config is the repos section of the config.
	Config = repocfg.Config
)

// The entries file and the refs of a repository's analysis.
const (
	EntriesFile  = repocfg.EntriesFile
	RefBootstrap = repocfg.RefBootstrap
	RefNew       = repocfg.RefNew
	RefGone      = repocfg.RefGone
	RefAnalyze   = repocfg.RefAnalyze
)

// LoadEntries reads the entries file.
func LoadEntries(file string) (Entries, error) { return repocfg.LoadEntries(file) }
