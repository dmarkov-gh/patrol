// Package machine is the machine service a feature samples and keeps the host's processes through.
package machine

import (
	"patrol/internal/features"
	"patrol/internal/machine"
)

type (
	// Sample is one reading of the machine.
	Sample = machine.Sample
	// Host is the machine's totals.
	Host = machine.Host
	// Tier is a process's weight class.
	Tier = machine.Tier
	// Proc is one process.
	Proc = machine.Proc
	// Owner is what a process belongs to.
	Owner = machine.Owner
	// Repository keeps the samples.
	Repository = machine.Repository
)

// NewRepository is the samples' repository over db.
func NewRepository(db features.Conn) *Repository {
	return machine.NewRepository(features.ServiceDB(db, features.AsOpened))
}

// MacmonArgs is the macmon command line.
func MacmonArgs() []string { return machine.MacmonArgs() }

// PSArgs is the ps command line.
func PSArgs() []string { return machine.PSArgs() }

// ParseHost reads macmon's output.
func ParseHost(out []byte) (Host, error) { return machine.ParseHost(out) }

// ParsePS reads ps's output.
func ParsePS(out []byte) ([]Proc, error) { return machine.ParsePS(out) }

// TopArgs is the top command line.
func TopArgs() []string { return machine.TopArgs() }

// ParseTop reads top's output as footprints by pid.
func ParseTop(out []byte) (map[int]int64, error) { return machine.ParseTop(out) }

// WithFootprints sets each process's footprint from byPID.
func WithFootprints(procs []Proc, byPID map[int]int64) []Proc {
	return machine.WithFootprints(procs, byPID)
}

// Attribute sets each process's owner from owners.
func Attribute(procs []Proc, owners map[int]Owner) []Proc {
	return machine.Attribute(procs, owners)
}

// Heavy is the heavy processes of procs.
func Heavy(procs []Proc) []Proc { return machine.Heavy(procs) }
