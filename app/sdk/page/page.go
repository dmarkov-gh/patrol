// Package page is the page service a feature reads what the dashboard and the web server show through.
package page

import (
	"regexp"
	"time"

	"patrol/internal/dashboard"
	"patrol/internal/features"
	"patrol/internal/web"
)

type (
	// Board is the dashboard's board.
	Board = dashboard.Board
	// Keeper is the dashboard's keeper.
	Keeper = dashboard.Keeper
	// ResearchReport is one research report.
	ResearchReport = dashboard.ResearchReport
	// DiskFree is the free disk the page shows.
	DiskFree = dashboard.DiskFree
	// BusFailure is one failed delivery the page shows.
	BusFailure = dashboard.BusFailure
	// PluginVersion is a plugin of a marketplace in a profile.
	PluginVersion = web.PluginVersion
	// SyncTarget is a checkout a sync reaches.
	SyncTarget = dashboard.SyncTarget
	// BrokenPin is a pin that no longer resolves.
	BrokenPin = dashboard.BrokenPin
	// RecordLog is the log of a record.
	RecordLog = dashboard.RecordLog
	// DevkubeRow is one devkube row.
	DevkubeRow = web.DevkubeRow
	// DiskClass is one disk class row.
	DiskClass = web.DiskClass
	// RepoFact is one repository's facts.
	RepoFact = web.RepoFact
	// WorktreeFact is one worktree's facts.
	WorktreeFact = web.WorktreeFact
	// WorktreeSetup is one worktree's setup facts.
	WorktreeSetup = web.WorktreeSetupFact
	// RecordView is a record as the page shows it.
	RecordView = web.RecordView
	// Server is the web server.
	Server = web.Server
	// Config is the web section of the config.
	Config = web.Config
	// Dump is a dump of the page's state.
	Dump = web.Dump
)

// SyncWorktree is the sync target kind of a worktree.
const SyncWorktree = dashboard.SyncWorktree

// ErrNoRecord is the error of a record the page does not hold.
var ErrNoRecord = web.ErrNoRecord

// DefaultConfig is the web section's defaults.
func DefaultConfig() *Config { return web.DefaultConfig() }

// WriteDump writes d to path.
func WriteDump(path string, d *Dump) error { return web.WriteDump(path, d) }

// PluginLines are the page's lines for the plugins behind their marketplace.
func PluginLines(list []PluginVersion) []string { return dashboard.PluginLines(list) }

// ShowRoute is the shape of a route the page may be asked to show.
func ShowRoute() *regexp.Regexp { return dashboard.ShowRoute }

// MREventKinds are the journal kinds of the MR events.
func MREventKinds() []string { return dashboard.MREventKinds() }

// FeedKinds are the journal kinds the feed shows.
func FeedKinds(man *features.Manifest) []string { return dashboard.FeedKinds(man) }

// ResearchReports lists the research reports under the work dir.
func ResearchReports(work string) []ResearchReport { return dashboard.ResearchReports(work) }

// ShortDuration is d in the page's short form.
func ShortDuration(d time.Duration) string { return dashboard.ShortDuration(d) }

// PrunedKind is the journal kind a feature's prune records.
func PrunedKind(feature string) string { return dashboard.PrunedKind(feature) }

// SyncTargets are the checkouts of facts a sync reaches.
func SyncTargets(facts []RepoFact) []SyncTarget { return dashboard.SyncTargets(facts) }
