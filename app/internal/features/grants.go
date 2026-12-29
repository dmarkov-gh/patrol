package features

import (
	"slices"
	"strings"
)

type (
	// Grant gives a patrol verb (the words after `patrol`, its last word `[ARG]` for one optional argument), or with
	// Group a bare group that only prints usage, to the grantees in To: GrantSet, GrantKind, GrantSession, GrantSeat.
	Grant struct {
		Verb  string
		Group bool
		To    []string
	}

	// Seat hires Agent for the declaring feature in every launch of the agent: the plugins, verb sets and dropped tools
	// it adds to the launch's default. Outputs and NoOutputs are the output blocks it adds to and drops from the area run;
	// Writes are the exact doc files, root-relative under docs/, the agent writes in its own runs.
	Seat struct {
		Agent               string
		Plugins, Sets, Drop []string
		Outputs, NoOutputs  []string
		Writes              []string
	}

	// Require is a verb the feature needs By a grantee (GrantSet, GrantKind, GrantSession or GrantSeat form).
	Require struct {
		Verb string
		By   string
	}

	// Lack is a Require of Feature that no grant meets.
	Lack struct {
		Feature, Verb, By string
	}

	// Control is one thing done to an issue: the page commands of the user's tap, the CLI verbs only the user runs, the
	// steward's action and who may do it.
	Control struct {
		Name    string   `yaml:"name"`
		Does    string   `yaml:"does"`
		Page    []string `yaml:"page"`
		CLI     []string `yaml:"cli"`
		Steward string   `yaml:"steward"`
		Who     []string `yaml:"who"`
	}
)

// The members a control names in who.
const (
	WhoUser    = "user"
	WhoSteward = "steward"
	WhoAuthor  = "author"
	WhoPatrol  = "patrol"
)

// The outputs of an area run.
const (
	OutputIssues        = "issues"
	OutputAsks          = "asks"
	OutputJobs          = "jobs"
	OutputInstructions  = "instructions"
	OutputSubscribe     = "subscribe"
	OutputMessages      = "messages"
	OutputBroken        = "broken"
	OutputLandedChecked = "landed_checked"
	OutputActions       = "actions"
	OutputDeep          = "deep"
	// OutputTriage has a run decide the new issues handed to it (`triage`) and level groomed ones (`levels`).
	OutputTriage = "triage"
	// OutputTasks has a run propose tasks to the user from the open requests of repos.
	OutputTasks = "tasks"
	// OutputMessageFiles has a message run file issues, jobs and instructions; no block of the schema.
	OutputMessageFiles = "message_files"
	// OutputSettings has a run recommend config.yml values, which the user applies or rejects.
	OutputSettings = "settings"
	// OutputDeputyRechecked has guard answer for each issue of a check of the deputy's answers.
	OutputDeputyRechecked = "deputy_rechecked"
	// OutputFindingClasses has supervisor answer each class of findings that repeats across issues.
	OutputFindingClasses = "finding_classes"
)

// BaseOutputs are the outputs every area run has unless a seat drops them.
func BaseOutputs() []string {
	return []string{OutputIssues, OutputAsks, OutputJobs, OutputInstructions, OutputSubscribe, OutputMessages,
		OutputSettings}
}

// KnownOutputs are all the outputs of an area run.
func KnownOutputs() []string {
	return append(BaseOutputs(), OutputBroken, OutputLandedChecked, OutputActions, OutputMessageFiles, OutputDeep, OutputTriage,
		OutputTasks, OutputDeputyRechecked, OutputFindingClasses)
}

// The first word of a grantee, before its `:`.
const (
	GranteeSet     = "set"
	GranteeKind    = "kind"
	GranteeSession = "session"
	GranteeSeat    = "seat"
)

// GrantSet is the grantee of a verb set: every role the set is given to.
func GrantSet(name string) string { return GranteeSet + ":" + name }

// GrantKind is the grantee of a launch kind (step, ask, area): every agent launched so.
func GrantKind(kind string) string { return GranteeKind + ":" + kind }

// GrantSession is the grantee of a session role.
func GrantSession(role string) string { return GranteeSession + ":" + role }

// GrantSeat is the grantee of the agent's seat in feature, given only by that feature.
func GrantSeat(agent, feature string) string { return GranteeSeat + ":" + agent + "@" + feature }

// Line is what the control does with the page commands, verbs and steward action that do it.
func (c *Control) Line() string {
	var by []string

	if len(c.Page) > 0 {
		by = append(by, "page "+strings.Join(c.Page, ", "))
	}

	if len(c.CLI) > 0 {
		by = append(by, "patrol "+strings.Join(c.CLI, ", patrol "))
	}

	if c.Steward != "" {
		by = append(by, "steward "+c.Steward)
	}

	if len(by) == 0 {
		return c.Does
	}

	return c.Does + " (" + strings.Join(by, "; ") + ")"
}

// CloneControls copies the controls with their lists.
func CloneControls(in []Control) []Control {
	out := slices.Clone(in)

	for i := range out {
		out[i].Page, out[i].CLI, out[i].Who = slices.Clone(out[i].Page), slices.Clone(out[i].CLI), slices.Clone(out[i].Who)
	}

	return out
}

// CloneGrants copies the grants with their grantees.
func CloneGrants(in []Grant) []Grant {
	out := slices.Clone(in)

	for i := range out {
		out[i].To = slices.Clone(out[i].To)
	}

	return out
}

// CloneSeats copies the seats with their lists.
func CloneSeats(in []Seat) []Seat {
	out := slices.Clone(in)

	for i := range out {
		out[i].Plugins, out[i].Sets, out[i].Drop = slices.Clone(out[i].Plugins), slices.Clone(out[i].Sets), slices.Clone(out[i].Drop)
		out[i].Outputs, out[i].NoOutputs = slices.Clone(out[i].Outputs), slices.Clone(out[i].NoOutputs)
		out[i].Writes = slices.Clone(out[i].Writes)
	}

	return out
}

// String says which feature lacks which verb for whom.
func (l Lack) String() string {
	return "feature " + l.Feature + " lacks " + l.Verb + " for " + l.By
}

// CloneRequires copies the requires.
func CloneRequires(in []Require) []Require { return slices.Clone(in) }

// PageOrder is the names of set in page order.
func (s Set) PageOrder() []string { return pageOrder(s) }
