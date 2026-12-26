package features

import (
	"fmt"
	"slices"
	"strings"

	"patrol/internal/agents"
	"patrol/internal/tracker"
)

type (
	// TargetRepos says whether an instruction of a target names repos.
	TargetRepos string
	// Lifecycle is how long an instruction of a target holds.
	Lifecycle string
)

const (
	ReposNone     TargetRepos = "none"
	ReposOptional TargetRepos = "optional" // without a repo it holds in every repo
	ReposRequired TargetRepos = "required"

	// LifecycleStanding is a rule its readers follow until it is off; LifecycleRequest is work asked of a repo, done once.
	LifecycleStanding Lifecycle = "standing"
	LifecycleRequest  Lifecycle = "request"
)

// The area run kinds a reader may name, those area.Run stores.
const (
	RunDeep    = "deep"
	RunMessage = "message"
)

type (
	// Target is what an instruction is addressed to. Its ID is `FEATURE.NAME`, Does tells the user who reads it, when and what
	// it changes; Proposers are the agents that may propose one besides the user.
	Target struct {
		ID, Title, Does string
		Repos           TargetRepos
		Readers         []TargetReader
		Proposers       []string
		Lifecycle       Lifecycle
	}

	// TargetReader is an agent at Step of an item of Kind, in an area run of kind Run, or, with none of them, in its session;
	// the deputy, which has none of them, reads on each ask it has judged.
	TargetReader struct {
		Agent string
		Kind  tracker.Kind
		Step  string
		Run   string
	}
)

// Targets are the targets of every module, in module order.
func (r *Registry) Targets() []Target {
	var out []Target

	for i := range r.mods {
		out = append(out, r.mods[i].Targets...)
	}

	return out
}

// ProposableBy are the targets whose Proposers hold agent, in the order of targets.
func ProposableBy(targets []Target, agent string) []Target {
	var out []Target

	for i := range targets {
		if slices.Contains(targets[i].Proposers, agent) {
			out = append(out, targets[i])
		}
	}

	return out
}

// addTargets enters the module's targets; it refuses a malformed one and an id taken twice.
func (r *Registry) addTargets(m *Module) error {
	for i := range m.Targets {
		t := &m.Targets[i]

		if r.targets[t.ID] {
			return fmt.Errorf("%w %s: target %q is declared twice", ErrModule, m.Name, t.ID)
		}

		if err := checkTarget(m.Name, t); err != nil {
			return err
		}

		r.targets[t.ID] = true
	}

	return nil
}

func checkTarget(module string, t *Target) error {
	name, ok := strings.CutPrefix(t.ID, module+".")

	switch {
	case !ok || name == "" || strings.ContainsAny(t.ID, " \t\n"):
		return fmt.Errorf("%w %s: target %q is not %s.NAME", ErrModule, module, t.ID, module)
	case strings.TrimSpace(t.Title) == "" || strings.TrimSpace(t.Does) == "":
		return fmt.Errorf("%w %s: target %q needs a title and a description", ErrModule, module, t.ID)
	case !slices.Contains([]TargetRepos{ReposNone, ReposOptional, ReposRequired}, t.Repos):
		return fmt.Errorf("%w %s: target %q has unknown repos %q", ErrModule, module, t.ID, t.Repos)
	case t.Lifecycle != LifecycleStanding && t.Lifecycle != LifecycleRequest:
		return fmt.Errorf("%w %s: target %q has unknown lifecycle %q", ErrModule, module, t.ID, t.Lifecycle)
	case len(t.Readers) == 0:
		return fmt.Errorf("%w %s: target %q has no reader", ErrModule, module, t.ID)
	}

	for _, p := range t.Proposers {
		if !launched(p) {
			return fmt.Errorf("%w %s: target %q names proposer %q, which is no agent", ErrModule, module, t.ID, p)
		}
	}

	for i := range t.Readers {
		if err := checkReader(&t.Readers[i]); err != nil {
			return fmt.Errorf("%w %s: target %q: %w", ErrModule, module, t.ID, err)
		}
	}

	return nil
}

// launched says the registry of agents gives name a role.
func launched(name string) bool {
	return slices.ContainsFunc(agents.All(), func(a agents.Agent) bool { return a.Name == name && len(a.Roles) > 0 })
}

func checkReader(r *TargetReader) error {
	switch {
	case r.Agent == tracker.AuthorDeputy:
		if r.Kind != "" || r.Step != "" || r.Run != "" {
			return fmt.Errorf("%w: reader %s has no step and no area run", ErrModule, r.Agent)
		}
	case !launched(r.Agent) || r.Agent == agents.RoleChat:
		return fmt.Errorf("%w: reader %q is no agent", ErrModule, r.Agent)
	case r.Run != "" && (r.Kind != "" || r.Step != ""):
		return fmt.Errorf("%w: reader %s names a run and a step", ErrModule, r.Agent)
	case r.Run != "" && r.Run != RunDeep && r.Run != RunMessage:
		return fmt.Errorf("%w: reader %s names unknown run %q", ErrModule, r.Agent, r.Run)
	case (r.Kind != "" || r.Step != "") && !slices.Contains(stepsOf(r.Kind), r.Step):
		return fmt.Errorf("%w: reader %s names step %q, which an item of kind %q lacks", ErrModule, r.Agent, r.Step, r.Kind)
	}

	return nil
}

// stepsOf are the steps of kind's route and, for a review, the answers to comments, which are no move of the route.
func stepsOf(kind tracker.Kind) []string {
	var steps []string

	for _, r := range tracker.Reg().Routes {
		if r.Kind == kind {
			steps = slices.Clone(r.Steps)
		}
	}

	if kind == tracker.KindReview {
		steps = append(steps, tracker.StepAnswer, tracker.StepAnswerEdit)
	}

	return steps
}
