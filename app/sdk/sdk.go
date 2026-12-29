// Package sdk is all of patrol a local feature imports.
package sdk

import (
	"context"
	"time"

	"patrol/internal/agents"
	"patrol/internal/card"
	"patrol/internal/checks"
	"patrol/internal/dashboard"
	"patrol/internal/dispatch"
	"patrol/internal/features"
	"patrol/internal/icon"
	"patrol/internal/leader"
	"patrol/internal/localfeatures"
	"patrol/internal/roles"
	"patrol/internal/textcut"
	"patrol/internal/tracker"
)

// Icon is a lucide icon name a feature may draw.
type Icon = icon.Icon

const (
	IconActivity          = icon.IconActivity
	IconBoxes             = icon.IconBoxes
	IconBug               = icon.IconBug
	IconCompass           = icon.IconCompass
	IconContainer         = icon.IconContainer
	IconCPU               = icon.IconCPU
	IconDatabase          = icon.IconDatabase
	IconFileDiff          = icon.IconFileDiff
	IconFileText          = icon.IconFileText
	IconFolderGit2        = icon.IconFolderGit2
	IconGauge             = icon.IconGauge
	IconGitMerge          = icon.IconGitMerge
	IconHardHat           = icon.IconHardHat
	IconKeyRound          = icon.IconKeyRound
	IconLaptop            = icon.IconLaptop
	IconLayoutDashboard   = icon.IconLayoutDashboard
	IconMessageSquareText = icon.IconMessageSquareText
	IconNetwork           = icon.IconNetwork
	IconPackage           = icon.IconPackage
	IconPanelsTopLeft     = icon.IconPanelsTopLeft
	IconPin               = icon.IconPin
)

// The icons after P; one block of them all trips dupl against the command block below.
const (
	IconPuzzle      = icon.IconPuzzle
	IconRocket      = icon.IconRocket
	IconScanEye     = icon.IconScanEye
	IconScrollText  = icon.IconScrollText
	IconSend        = icon.IconSend
	IconShieldCheck = icon.IconShieldCheck
	IconShip        = icon.IconShip
	IconSmartphone  = icon.IconSmartphone
	IconSparkles    = icon.IconSparkles
	IconTerminal    = icon.IconTerminal
	IconTicket      = icon.IconTicket
	IconUsers       = icon.IconUsers
	IconWifi        = icon.IconWifi
)

// What a factory gets and returns.
type (
	Host    = localfeatures.Host
	Feature = localfeatures.Feature
	Pace    = localfeatures.Pace
	// Entry is the feature's manifest entry.
	Entry  = features.Feature
	Widget = features.Widget

	Publish = features.Publish
	Hear    = features.Hear
)

// HearAgents is the hearer of `job.failed`: every area agent with jobs.
const HearAgents = features.HearAgents

// Kinds are the kinds as Publishes without payload keys.
func Kinds(kinds ...string) []Publish { return features.Kinds(kinds...) }

const (
	RoleTracker  = features.RoleTracker
	RoleForge    = features.RoleForge
	RoleRuntime  = features.RoleRuntime
	RoleCluster  = features.RoleCluster
	RoleTerminal = features.RoleTerminal
	RoleModel    = features.RoleModel
)

// A feature's database access: the store it gets from its host, the connections the store hands out and the capabilities.
type (
	Store      = features.Store
	Conn       = features.Conn
	Capability = features.Capability
)

const (
	CapStoreOwn    = features.CapStoreOwn
	CapStoreRead   = features.CapStoreRead
	CapStoreWrite  = features.CapStoreWrite
	CapStoreDelete = features.CapStoreDelete
	CapGitRead     = features.CapGitRead
	CapGitPush     = features.CapGitPush
	CapForgeWrite  = features.CapForgeWrite
	CapNetwork     = features.CapNetwork
	CapFileOutside = features.CapFileOutside
	CapAgentLaunch = features.CapAgentLaunch
)

// A feature's grants of patrol verbs, its seats and its issue controls.
type (
	Grant   = features.Grant
	Seat    = features.Seat
	Script  = features.Script
	Control = features.Control
	Require = features.Require
)

const (
	WhoUser    = features.WhoUser
	WhoSteward = features.WhoSteward
	WhoAuthor  = features.WhoAuthor
	WhoPatrol  = features.WhoPatrol

	SetRead    = roles.SetRead
	SetExpert  = roles.SetExpert
	SetSession = roles.SetSession
	SetTask    = roles.SetTask

	LaunchStep = string(roles.Step)
	LaunchAsk  = string(roles.Ask)
	LaunchArea = string(roles.Area)

	OutputIssues        = features.OutputIssues
	OutputAsks          = features.OutputAsks
	OutputJobs          = features.OutputJobs
	OutputInstructions  = features.OutputInstructions
	OutputSubscribe     = features.OutputSubscribe
	OutputMessages      = features.OutputMessages
	OutputBroken        = features.OutputBroken
	OutputLandedChecked = features.OutputLandedChecked
	OutputActions       = features.OutputActions
	OutputMessageFiles  = features.OutputMessageFiles
	OutputDeep          = features.OutputDeep
	OutputTriage        = features.OutputTriage
	OutputTasks         = features.OutputTasks
	OutputSettings      = features.OutputSettings

	OutputDeputyRechecked = features.OutputDeputyRechecked
	OutputFindingClasses  = features.OutputFindingClasses

	SessionPlanner      = roles.Planner
	SessionChat         = roles.Chat
	SessionResearchChat = roles.ResearchChat
	SessionAgentChat    = roles.AgentChat
	SessionWorktreeChat = roles.WorktreeChat
	SessionReposChat    = roles.ReposChat
	SessionReviewChat   = roles.ReviewChat
	SessionRollout      = roles.Rollout
)

// GrantSet is the grantee of a verb set.
func GrantSet(name string) string { return features.GrantSet(name) }

// GrantKind is the grantee of a launch kind.
func GrantKind(kind string) string { return features.GrantKind(kind) }

// GrantSession is the grantee of a session role.
func GrantSession(role string) string { return features.GrantSession(role) }

// GrantSeat is the grantee of the agent's seat in feature.
func GrantSeat(agent, feature string) string { return features.GrantSeat(agent, feature) }

// Check is a built-in check's row.
type Check = checks.Check

// The module and its parts.
type (
	Module       = features.Module
	Job          = features.Job
	JobSpec      = features.JobSpec
	Command      = features.Command
	Arg          = features.Arg
	ArgKind      = features.ArgKind
	EntryPoint   = features.EntryPoint
	BoardSection = features.BoardSection
	PageRow      = features.PageRow
	Reclaim      = features.Reclaim
	Held         = features.Held
	Owned        = features.Owned
	Subscription = features.Subscription
	Topic        = features.Topic
)

// A feature's settings outside config.yml, from Module.Switches and Module.Links.
type (
	Switch      = features.Switch
	Choice      = features.Choice
	SettingLink = features.SettingLink
)

// Choices are the values of a Switch that the page command sets with the value in its field arg beside the fixed fields.
func Choices(command, arg string, fixed map[string]string, values ...string) []Choice {
	return features.Choices(command, arg, fixed, values...)
}

// SetByRow is a Switch's IsSet: the feature's count query finds a row; h is the feature's host.
func SetByRow(h interface{ Store(feature string) *Store }, feature, query string, args ...any) func(context.Context) (bool, error) {
	return features.SetByRow(h, feature, query, args...)
}

// StateByRow is a Switch's InEffect: StateOn when the feature's count query finds a row, else StateOff.
func StateByRow(h interface{ Store(feature string) *Store }, feature, query string, args ...any) func(context.Context) (string, error) {
	found := SetByRow(h, feature, query, args...)

	return func(ctx context.Context) (string, error) {
		on, err := found(ctx)
		if err != nil {
			return "", err
		}

		return leader.OnOff(on), nil
	}
}

// What an instruction is addressed to, from Module.Targets.
type (
	// Target is FEATURE.NAME with its Title, what it Does for the user, its Repos, Readers, Proposers and Lifecycle.
	Target = features.Target
	// TargetReader is an agent at a Step of an item Kind, in an area Run, or, with none of them, in its session.
	TargetReader = features.TargetReader
)

const (
	ReposNone     = features.ReposNone
	ReposOptional = features.ReposOptional
	ReposRequired = features.ReposRequired

	LifecycleStanding = features.LifecycleStanding
	LifecycleRequest  = features.LifecycleRequest

	RunDeep    = features.RunDeep
	RunMessage = features.RunMessage

	StepTriage = tracker.StepTriage
	StepReview = tracker.StepReview
	StepRefute = tracker.StepRefute
	StepAnswer = tracker.StepAnswer
	StepDraft  = tracker.StepDraft
)

// A feature's own rows in the cmux sidebar, from Module.Sidebar; docs/ui/pages/cmux.md says what each field draws.
type (
	// SidebarRow shows with one action: Route, Copy, URL or Command (its feature's, one SentBy it or `page ROUTE`); a
	// WorkspaceRow takes a Route or none. Its Key must not change with its text: a new key redraws the row.
	SidebarRow = features.SidebarRow
	// SidebarWord is a word at a row's right edge in its tone, cut to 20 characters as a row's Status is.
	SidebarWord = features.SidebarWord
	// SidebarAction is a menu item: a Label, an optional Icon and exactly one action, as a row's.
	SidebarAction = features.SidebarAction
	// SidebarSign is an icon with a count after the text of a RowLeader row.
	SidebarSign = features.SidebarSign
	// SidebarWorkspace binds a row to a cmux workspace: its bell, or the row as the workspace's own.
	SidebarWorkspace = features.SidebarWorkspace
	// Mark comes from CountMark, DoneMark or FailMark.
	Mark = features.Mark
)

// The shapes, signs, menu icons and workspace modes of a SidebarRow.
const (
	RowLeader = features.RowLeader
	RowTask   = features.RowTask
	RowPart   = features.RowPart

	SignHeld   = features.SignHeld
	SignAsks   = features.SignAsks
	SignWork   = features.SignWork
	SignPaused = features.SignPaused
	SignQueued = features.SignQueued

	ActionPause    = features.ActionPause
	ActionPlay     = features.ActionPlay
	ActionTerminal = features.ActionTerminal

	WorkspaceBell = features.WorkspaceBell
	WorkspaceRow  = features.WorkspaceRow
)

// CountMark is the number n in tone.
func CountMark(n int, tone string) Mark { return features.CountMark(n, tone) }

// DoneMark is a check mark, with n after it when it is over 0.
func DoneMark(n int) Mark { return features.DoneMark(n) }

// FailMark is a fail mark, with n after it when it is over 0.
func FailMark(n int) Mark { return features.FailMark(n) }

// A feature's own pins; docs/ui/pages/pins.md says what each part draws at each size.
type (
	// Pin is declared in Module.Pins: a Widget (its Name and Sizes, the smallest first) and a Build.
	Pin = features.Pin
	// PinBuild returns the pin's content now; it reads memory or the database and never waits.
	PinBuild = features.PinBuild
	// PinBody is the content: a Head, Parts with the most important first, Buttons and the Tone of the icon.
	PinBody = features.PinBody
	// PinSidebar overrides the words of the pin's row in the sidebar's Features block: Text for the title, Sub under it.
	// Without it the row is the Tone, Head.Title and the first count, mark or line off the Peek; with none, no row is offered.
	PinSidebar = features.PinSidebar
	// PinEntry is that row, from PinBody.Entry.
	PinEntry = features.PinEntry
	// PinHead is the icon and title, the feature's icon and the pin's name when empty.
	PinHead = features.PinHead
	// PinPart comes from PinText, PinLine, PinCount, PinDone, PinFail, PinDots, PinMeter, PinRings or PinCritter; its
	// On(sizes), InPeek() and Muted() say where and how it shows.
	PinPart = features.PinPart
	// PinSpan is a run of text in a tone, with a time the page writes after it.
	PinSpan = features.PinSpan
	// PinDot is a dot in a tone and its text.
	PinDot = features.PinDot
	// PinGauge is a percent of a PinMeter or PinRings.
	PinGauge = features.PinGauge
	// PinButton runs a page command of the module: Cmd is its name, Args the values of its declared fields. It is inert, with
	// the reason, while the feature is off, lacks an `allow` grant, or a phone that may not run it has the page open.
	PinButton = features.PinButton
)

// The board keys of the pins and of the widgets a page offers to pin; PushPins moves both.
const (
	KeyPins       = features.KeyPins
	KeyPinCatalog = features.KeyPinCatalog
)

// The core widgets, whose names an own pin may not take.
const (
	PinMember  = features.PinMember
	PinFeature = features.PinFeature
	PinPage    = features.PinPage
	PinRecord  = features.PinRecord
)

// PinLine is a line of text in spans, each in its tone.
func PinLine(spans ...PinSpan) PinPart { return features.PinLine(spans...) }

// PinText is a line of plain text.
func PinText(text string) PinPart { return features.PinText(text) }

// PinCount is a number in tone with text after it; at 1x1 the number stands over the pin's name.
func PinCount(n int, tone, text string) PinPart { return features.PinCount(n, tone, text) }

// PinDone is a check mark with text after it; at 1x1 the mark stands over the pin's name.
func PinDone(text string) PinPart { return features.PinDone(text) }

// PinFail is a fail mark with text after it; at 1x1 the mark stands over the pin's name.
func PinFail(text string) PinPart { return features.PinFail(text) }

// PinDots is a row of dots, each with its text.
func PinDots(dots ...PinDot) PinPart { return features.PinDots(dots...) }

// PinMeter is a bar with its label and percent.
func PinMeter(g PinGauge) PinPart { return features.PinMeter(g) }

// PinRings are rings with their percents inside, two at most at 2x1.
func PinRings(gauges ...PinGauge) PinPart { return features.PinRings(gauges...) }

// PinCritter draws a critter in the icon's place.
func PinCritter(kind, name string) PinPart { return features.PinCritter(kind, name) }

// PinRecordLink draws a record's ref and title in the title's place.
func PinRecordLink(table, id, state string) PinPart { return features.PinRecordLink(table, id, state) }

// PushPins rebuilds the pins on every open page; call it, with the factory's Host, when what a Build reads changed.
func PushPins(n Notices) { features.PushPins(n) }

// Notices is the part of the Host PushPins takes.
type Notices = features.Notices

// PageCommand is a command the page may post with the fields args.
func PageCommand(name string, args ...Arg) Command { return features.PageCommand(name, args...) }

// PageSection is the board section of a local feature's page: its rows under the feature's key.
func PageSection(name string, rows func(context.Context) []PageRow) BoardSection {
	return features.PageSection(name, rows)
}

// PageCommandsWith are page commands of the names, each with the fields args.
func PageCommandsWith(args []Arg, names ...string) []Command {
	return features.PageCommandsWith(args, names...)
}

// Field is a required field of a page command.
func Field(name string, kind ArgKind) Arg { return features.Field(name, kind) }

// Enum is a required field of one of values.
func Enum(name string, values ...string) Arg { return features.Enum(name, values...) }

// Pick is an optional `name=value` field, bounded to values when any.
func Pick(name string, values ...string) Arg { return features.Pick(name, values...) }

// Flag is an optional field rendering name when true.
func Flag(name string) Arg { return features.Flag(name) }

// Note is the optional ` -- TEXT` field named note.
func Note() Arg { return features.Note() }

// The entry points of a page command.
const (
	EntryLoopback = features.EntryLoopback
	EntryTailnet  = features.EntryTailnet
)

// The kinds of a page command's fields.
const (
	ArgID        = features.ArgID
	ArgIDs       = features.ArgIDs
	ArgItem      = features.ArgItem
	ArgName      = features.ArgName
	ArgTask      = features.ArgTask
	ArgMR        = features.ArgMR
	ArgEnum      = features.ArgEnum
	ArgFlag      = features.ArgFlag
	ArgPick      = features.ArgPick
	ArgSHA       = features.ArgSHA
	ArgDigest    = features.ArgDigest
	ArgVersion   = features.ArgVersion
	ArgDurations = features.ArgDurations
	ArgJobs      = features.ArgJobs
	ArgRoute     = features.ArgRoute
	ArgURL       = features.ArgURL
	ArgPath      = features.ArgPath
	ArgPaths     = features.ArgPaths
	ArgRepo      = features.ArgRepo
	ArgAbsPath   = features.ArgAbsPath
	ArgBranch    = features.ArgBranch
	ArgSlug      = features.ArgSlug
	ArgWord      = features.ArgWord
	ArgToken     = features.ArgToken
	ArgText      = features.ArgText
	ArgLine      = features.ArgLine
)

const (
	JobClassNetwork = features.JobClassNetwork
	JobClassLocal   = features.JobClassLocal
	JobClassProbe   = features.JobClassProbe
	JobClassLoop    = features.JobClassLoop
)

const (
	TopicTasks    = features.TopicTasks
	TopicSessions = features.TopicSessions
	TopicDevkubes = features.TopicDevkubes
	TopicRepos    = features.TopicRepos
	TopicOther    = features.TopicOther
)

// The tones: patrol's colours of a state. ToneClaude is a claude at work, ToneTeam a wait for other people; a PageRow takes neither.
const (
	ToneIdle   = features.ToneIdle
	ToneWork   = features.ToneWork
	ToneYou    = features.ToneYou
	ToneFail   = features.ToneFail
	ToneDone   = features.ToneDone
	ToneClaude = features.ToneClaude
	ToneTeam   = features.ToneTeam
)

// RegisterLocal adds a local feature's factory; its package calls it from init.
func RegisterLocal(name string, f localfeatures.Factory) { localfeatures.Register(name, f) }

func SweepText(n int, what string) string { return features.SweepText(n, what) }

func PrunedText(ids []int64, what string) string { return features.PrunedText(ids, what) }

func Older(work string, patterns []string, keep time.Duration, now time.Time) []string {
	return features.Older(work, patterns, keep, now)
}

// FirstLine is the first line of the trimmed s, itself trimmed.
func FirstLine(s string) string { return textcut.FirstLine(s) }

// Forced says ctx is a job run the user asked for.
func Forced(ctx context.Context) bool { return features.Forced(ctx) }

// What a core feature reads of patrol.
type (
	CoreHost = features.Host
)

const (
	ClassCore = features.ClassCore
	AllRoutes = features.AllRoutes
	RowKeep   = features.RowKeep
	SlotTasks = dashboard.SlotTasks

	TaskKey = card.TaskKey

	EventGarageSeen = dashboard.EventGarageSeen
)

// The job ids of the core features.
const (
	JobAreas          = dispatch.JobAreas
	JobSessionUpkeep  = dispatch.JobSessionUpkeep
	JobItemSteps      = dispatch.JobItemSteps
	JobWorkspacesDock = dispatch.JobWorkspacesDock
	JobPower          = dispatch.JobPower
	JobRepoFacts      = dispatch.JobRepoFacts
	JobWeb            = dispatch.JobWeb
	JobMRFlows        = dispatch.JobMRFlows
	JobAutoRebase     = dispatch.JobAutoRebase
)

// The commands of the core features.
const (
	CmdFocus   = dispatch.CmdFocus
	CmdPark    = dispatch.CmdPark
	CmdResume  = dispatch.CmdResume
	CmdChat    = dispatch.CmdChat
	CmdDB      = dispatch.CmdDB
	CmdCleanup = dispatch.CmdCleanup
	CmdReset   = dispatch.CmdReset

	CmdAreaAsk     = dispatch.CmdAreaAsk
	CmdAreaClear   = dispatch.CmdAreaClear
	CmdAreaDeep    = dispatch.CmdAreaDeep
	CmdAgentChat   = dispatch.CmdAgentChat
	CmdAgentSketch = dispatch.CmdAgentSketch
	CmdIntake      = dispatch.CmdIntake
	CmdDismiss     = dispatch.CmdDismiss
	CmdCauseSeen   = dispatch.CmdCauseSeen
	CmdError       = dispatch.CmdError

	CmdForce        = dispatch.CmdForce
	CmdRefresh      = dispatch.CmdRefresh
	CmdStop         = dispatch.CmdStop
	CmdReload       = dispatch.CmdReload
	CmdLog          = dispatch.CmdLog
	CmdCopy         = dispatch.CmdCopy
	CmdQuit         = dispatch.CmdQuit
	CmdFeature      = dispatch.CmdFeature
	CmdDeliveryRead = dispatch.CmdDeliveryRead

	CmdBridge   = dispatch.CmdBridge
	CmdLookout  = dispatch.CmdLookout
	CmdKit      = dispatch.CmdKit
	CmdPage     = dispatch.CmdPage
	CmdPanel    = dispatch.CmdPanel
	CmdOpen     = dispatch.CmdOpen
	CmdShow     = dispatch.CmdShow
	CmdMainPage = dispatch.CmdMainPage
	CmdBrowse   = dispatch.CmdBrowse
	CmdDump     = dispatch.CmdDump
	// CmdProfileCapture saves a runtime profile of patrol.
	CmdProfileCapture = dispatch.CmdProfileCapture
	CmdPlugins        = dispatch.CmdPlugins
)

const (
	CheckPlugins = dispatch.CheckPlugins
	CheckTypeTCP = checks.TypeTCP
	CheckTypeJob = checks.TypeJob
	CheckUnknown = checks.Unknown
)

// OfRoleIn is OfRole over fs.
func OfRoleIn(fs map[string]Entry, role string) string { return features.OfRoleIn(fs, role) }

// What the net, os, jira, gitlab and rollouts features declare.
const (
	JobAwake          = dispatch.JobAwake
	CmdAwakeMode      = dispatch.CmdAwakeMode
	JobJiraTasks      = dispatch.JobJiraTasks
	JobReleaseRows    = dispatch.JobReleaseRows
	JobRolloutChecks  = dispatch.JobRolloutChecks
	JobDeployedRefs   = dispatch.JobDeployedRefs
	ServiceJira       = features.ServiceJira
	ServiceKubernetes = features.ServiceKubernetes
	SlotMRs           = dashboard.SlotMRs
)

// ErrAnswered marks a job's deadline that came after its service had answered.
var ErrAnswered = dispatch.ErrAnswered

const (
	StateOn  = leader.StateOn
	StateOff = leader.StateOff
)

// Common are the blocks every feature's section of config.yml takes; the other types are the keys the sections declare.
type (
	Common = features.Common
)

// FeatureUserOff are the features the user turned off, with the time.
func FeatureUserOff(ctx context.Context, c Conn) map[string]time.Time {
	return features.UserOff(ctx, features.ServiceDB(c, features.Reads))
}

// FeatureSwitchedBy maps each feature that is off, or needs one, to the feature the user turned off.
func FeatureSwitchedBy(fs features.Set, off map[string]time.Time) map[string]string {
	return features.SwitchedBy(fs, off)
}

// JobMachine is the machine feature's job.
const JobMachine = dispatch.JobMachine

// What the reviews and tasks features read of patrol.
const (
	JobReviewMRs  = dispatch.JobReviewMRs
	ServiceGitLab = features.ServiceGitLab
	SlotReviews   = dashboard.SlotReviews
)

// The commands of the reviews and tasks features.
const (
	CmdReviewPage = dispatch.CmdReviewPage

	CmdStart      = dispatch.CmdStart
	CmdStartAll   = dispatch.CmdStartAll
	CmdTaskChat   = dispatch.CmdTaskChat
	CmdTaskResume = dispatch.CmdTaskResume
	CmdSeen       = dispatch.CmdSeen
	CmdConsole    = dispatch.CmdConsole
	CmdMerge      = dispatch.CmdMerge
	CmdTag        = dispatch.CmdTag
	CmdProd       = dispatch.CmdProd
	CmdItemDrop   = dispatch.CmdItemDrop
	CmdRestart    = dispatch.CmdRestart
	CmdHome       = dispatch.CmdHome
	CmdCard       = dispatch.CmdCard
	CmdDrop       = dispatch.CmdDrop
	CmdPurge      = dispatch.CmdPurge
	CmdRelease    = dispatch.CmdRelease
	CmdStage      = dispatch.CmdStage
	CmdRebase     = dispatch.CmdRebase
	CmdUntrack    = dispatch.CmdUntrack

	CmdMRDraft     = dispatch.CmdMRDraft
	CmdMRReviewers = dispatch.CmdMRReviewers

	CmdRolloutNow    = dispatch.CmdRolloutNow
	CmdRolloutStop   = dispatch.CmdRolloutStop
	CmdRolloutCancel = dispatch.CmdRolloutCancel
	CmdRolloutDelete = dispatch.CmdRolloutDelete
	CmdRolloutExtend = dispatch.CmdRolloutExtend
	CmdRolloutSkip   = dispatch.CmdRolloutSkip
	CmdRolloutRun    = dispatch.CmdRolloutRun
	CmdPost          = dispatch.CmdPost
	CmdPartStop      = dispatch.CmdPartStop
	CmdPartReset     = dispatch.CmdPartReset
	CmdPartClose     = dispatch.CmdPartClose
	CmdPartRetry     = dispatch.CmdPartRetry
)

const (
	ScratchKeep = features.ScratchKeep

	EventStoreCleaned = dashboard.EventStoreCleaned
	EventStoreReset   = dashboard.EventStoreReset
)

// Manifest is the feature rows with their owners; the core hands a module its own through its Host.
type Manifest = features.Manifest

// Agents are the names of the members, in the order of their rows.
func Agents() []string {
	all := agents.All()
	out := make([]string, 0, len(all))

	for i := range all {
		out = append(out, all[i].Name)
	}

	return out
}

// StepOf is the item and role a step session runs for; ok is false for any other session.
func StepOf(session string) (item int64, role string, ok bool) {
	s, ok := tracker.ParseStepSession(session)

	return s.Item, s.Role, ok
}
