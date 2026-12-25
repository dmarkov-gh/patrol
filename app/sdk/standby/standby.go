// Package standby is the standby service a feature reads and moves the power of docker and kind through.
package standby

import (
	"context"
	"time"

	"patrol/internal/checks"
	"patrol/internal/features"
	"patrol/internal/standby"
)

type (
	// Power is a standby unit's power state.
	Power = standby.Power
	// Config is the standby section of the config.
	Config = standby.Config
	// Kind is a kind of unit.
	Kind = standby.Kind
	// Exec runs the standby commands.
	Exec = standby.Exec
	// Store keeps the standby state.
	Store = standby.Store
	// Node is one unit of the power graph.
	Node = standby.Node
	// Move is one start or stop.
	Move = standby.Move
	// Units are the units of a snapshot.
	Units = standby.Units
	// Row is one unit as the page shows it.
	Row = standby.Row
	// Owner is what a container belongs to.
	Owner = standby.Owner
	// Container is one docker container.
	Container = standby.Container
	// Use is the resources the containers use.
	Use = standby.Use
	// DiskRow is one docker disk row.
	DiskRow = standby.DiskRow
	// Namespace is one cluster namespace.
	Namespace = standby.Namespace
)

// The verbs of a move and the label that names a make target.
const (
	VerbStart    = standby.VerbStart
	VerbStop     = standby.VerbStop
	MakeLabelKey = standby.MakeLabelKey
)

// ErrUnmanaged is the error of a unit standby does not manage.
var ErrUnmanaged = standby.ErrUnmanaged

// DefaultConfig is the standby section's defaults.
func DefaultConfig() *Config { return standby.DefaultConfig() }

// NewStore is the standby store over db.
func NewStore(db features.Conn) *Store {
	return standby.NewStore(features.ServiceDB(db, features.AsOpened))
}

// Moves are the moves that bring nodes to their wanted power at now.
func Moves(nodes []Node, now time.Time) []Move { return standby.Moves(nodes, now) }

// Needed maps each node to the nodes that need it.
func Needed(nodes []Node) map[string][]string { return standby.Needed(nodes) }

// ReadsUp reports whether the checks names read the unit as up.
func ReadsUp(reg *checks.Registry, names []string) bool { return standby.ReadsUp(reg, names) }

// ReadsDown reports whether some check of names reads down.
func ReadsDown(reg *checks.Registry, names []string) bool { return standby.ReadsDown(reg, names) }

// RunChecks runs the checks names.
func RunChecks(ctx context.Context, reg *checks.Registry, names []string) {
	standby.RunChecks(ctx, reg, names)
}

// ParseContainers reads docker's container list.
func ParseContainers(data []byte, o Owner) ([]Container, error) {
	return standby.ParseContainers(data, o)
}

// ParseStats reads docker's stats of list.
func ParseStats(data []byte, list []Container) (Use, error) { return standby.ParseStats(data, list) }

// ParseDisk reads docker's disk use.
func ParseDisk(data []byte) ([]DiskRow, error) { return standby.ParseDisk(data) }

// ParseNamespaces reads the cluster's namespaces and pods, system naming the system namespaces.
func ParseNamespaces(namespaces, pods []byte, system []string) ([]Namespace, error) {
	return standby.ParseNamespaces(namespaces, pods, system)
}
