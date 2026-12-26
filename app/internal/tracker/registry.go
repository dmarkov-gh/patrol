package tracker

import (
	"cmp"

	"patrol/internal/agents"
)

// RoleInfo is how the page draws a role: its display Name, critter, whether it is an expert, its stage and what it is doing.
type RoleInfo struct {
	Key     string `json:"key"`
	Label   string `json:"label"`
	Name    string `json:"name"`
	Critter string `json:"critter"`
	Expert  bool   `json:"expert,omitempty"`
	Stage   string `json:"stage,omitempty"`
	Verb    string `json:"verb"`
}

// StepInfo is a step's stage on the stepper and the role that runs it.
type StepInfo struct {
	Key   string `json:"key"`
	Stage string `json:"stage"`
	Role  string `json:"role"`
}

// Registry is every role, step, stepper stage and route the page draws, in order; the page keeps no copy.
type Registry struct {
	Roles  []RoleInfo  `json:"roles"`
	Steps  []StepInfo  `json:"steps"`
	Stages []string    `json:"stages"`
	Routes []RouteInfo `json:"routes"`
	// Moved maps an old page route to the page that replaced it.
	Moved map[string]string `json:"moved"`
}

// StageLand is the stepper's stage after the last step.
const StageLand = "land"

func Reg() Registry {
	const answering = "answering"

	roles := []RoleInfo{
		{Key: RoleSteward, Label: "Steward", Verb: "triaging"},
		{Key: RoleLead, Label: "Lead", Expert: true, Stage: StepPlan, Verb: "grooming"},
		{Key: RoleArchitect, Label: "Architect", Expert: true, Stage: StepPlan, Verb: "planning"},
		{Key: RoleCoder, Label: "Coder", Stage: StepCode, Verb: "coding"},
		{Key: RoleReviewer, Label: "Reviewer", Stage: StepReview, Verb: "reviewing"},
		{Key: RoleTester, Label: "Test", Stage: StepTest, Verb: "testing the branch"},
		{Key: RoleDesigner, Label: "Designer", Expert: true, Stage: StepDesign, Verb: "design review"},
		{Key: RoleSage, Label: "Sage", Expert: true, Verb: answering},
		{Key: AuthorDeputy, Label: "Deputy", Verb: answering},
		{Key: RoleForeman, Label: "Foreman", Verb: "shipping"},
		{Key: RoleInspector, Label: "Inspector", Verb: "inspecting"},
		{Key: RoleEditor, Label: "Editor", Verb: "drafting"},
		{Key: RolePatrol, Label: RolePatrol, Verb: "landing"},
	}

	for i := range roles {
		e := agents.Of(roles[i].Key)
		roles[i].Name = cmp.Or(e.Nick, roles[i].Key)
		roles[i].Critter = e.Kind
	}

	return Registry{
		Roles: roles,
		Steps: []StepInfo{
			{Key: StepTriage, Stage: StepPlan, Role: RoleSteward},
			{Key: StepGroom, Stage: StepPlan, Role: RoleLead},
			{Key: StepPlan, Stage: StepPlan, Role: RoleArchitect},
			{Key: StepMockup, Stage: StepMockup, Role: RoleDesigner},
			{Key: StepCode, Stage: StepCode, Role: RoleCoder},
			{Key: StepChecks, Stage: StepChecks, Role: RolePatrol},
			{Key: StepReview, Stage: StepReview, Role: RoleReviewer},
			{Key: StepDesign, Stage: StepDesign, Role: RoleDesigner},
			{Key: StepTest, Stage: StepTest, Role: RoleTester},
			{Key: StepMake, Stage: StepMake, Role: RolePatrol},
			{Key: StepDraft, Stage: StepDraft, Role: RoleEditor},
			{Key: StepShip, Stage: StepShip, Role: RolePatrol},
			{Key: StepCI, Stage: StepCI, Role: RolePatrol},
			{Key: StepTeamReview, Stage: StepTeamReview, Role: RolePatrol},
			{Key: StepMerged, Stage: StepMerged, Role: RolePatrol},
			{Key: StepRollout, Stage: StepRollout, Role: RolePatrol},
			{Key: StepRefute, Stage: StepRefute, Role: RoleReviewer},
			{Key: StepPost, Stage: StepPost, Role: RolePatrol},
			{Key: StepEdit, Stage: StepEdit, Role: RoleEditor},
			{Key: StepAnswer, Stage: StepReview, Role: RoleReviewer},
			{Key: StepAnswerEdit, Stage: StepReview, Role: RoleEditor},
		},
		Stages: []string{StepPlan, StepMockup, StepCode, StepReview, StepDesign, StepChecks, StageLand},
		Routes: routes(),
		Moved:  agents.Moved(),
	}
}
