package session

import (
	"fmt"
	"slices"

	"patrol/internal/agents"
	"patrol/internal/roles"
	"patrol/internal/tracker"
)

// AgentProfile is what every launch of an agent or session role starts from: Prompt and Notes are repo-relative, Bound
// the tiers its staffing and chat picker keep to, Causes the launches it runs in.
type AgentProfile struct {
	roles               *roles.Table
	Name, Prompt, Notes string
	Model               Model
	Bound               tracker.Bound
	Causes              []roles.Kind
}

// AgentProfile is the profile of an agent or session role: team.agents.NAME over the registry row for an agent,
// sessions.planner, sessions.rollout or sessions.chat for those session roles; any other name runs in no launch.
func (m *Models) AgentProfile(name string) AgentProfile {
	p := AgentProfile{roles: m.roles, Name: name, Causes: []roles.Kind{roles.Session}}
	row := agents.Of(name)

	switch name {
	case roles.Planner:
		p.Model, p.Prompt = m.Planner, ".claude/skills/"+row.Skill+"/SKILL.md"
	case roles.Rollout:
		p.Model, p.Prompt = m.Rollout, ".claude/skills/rollout-check/SKILL.md"
	case roles.Chat, roles.ResearchChat:
		p.Model = m.Chat
	default:
		a, ok := m.Agents[name]
		if !ok {
			if !slices.Contains(m.roles.SessionRoles(), name) {
				p.Causes = nil
			}

			return p
		}

		p.Model, p.Bound, p.Prompt = a.Model, tracker.Bound{Floor: a.Floor, Ceiling: a.Ceiling}, ".claude/agents/"+name+".md"
		p.Causes = append(m.roles.RunsOf(name), roles.Session)
	}

	if slices.Contains(row.Roles, agents.RoleArea) {
		p.Notes = "_work/team/" + name + "/notes.md"
	}

	return p
}

// AgentProfileOf is the profile a session runs on by its name: a step's role, the agent of an ask, area run or agent
// chat, the reviewer of a review chat, else the planner, rollout, research-chat or chat profile.
func (m *Models) AgentProfileOf(session string) AgentProfile {
	s, ok := tracker.ParseSession(session)
	if !ok {
		return m.AgentProfile(session)
	}

	switch s.Kind {
	case tracker.SessionStep:
		return m.AgentProfile(s.Role)
	case tracker.SessionAsk, tracker.SessionArea, tracker.SessionAgentChat:
		return m.AgentProfile(s.Agent)
	case tracker.SessionReviewChat:
		return m.AgentProfile(agentReviewer)
	case tracker.SessionPlanner:
		return m.AgentProfile(roles.Planner)
	case tracker.SessionRollout:
		return m.AgentProfile(roles.Rollout)
	case tracker.SessionResearchChat:
		return m.AgentProfile(roles.ResearchChat)
	}

	return m.AgentProfile(roles.Chat)
}

// Row is what the profile may use in a launch of cause; config never changes it.
func (p *AgentProfile) Row(cause roles.Kind) *roles.Row { return p.roles.For(p.Name, cause) }

// Pick is Model with t's set fields over it, within Bound, refusing a field off the ladder or outside the bound.
func (p *AgentProfile) Pick(t tracker.Tier) (Model, error) {
	if t.Model != "" && !slices.Contains(tracker.Models(), t.Model) ||
		t.Effort != "" && !slices.Contains(tracker.EffortLevels(), t.Effort) || p.Bound.Clamp(t) != t {
		return Model{}, fmt.Errorf("%w: chat model %s is not within %s", ErrModels, t, p.Bound)
	}

	mdl := p.Model.With(t)
	c := p.Bound.Clamp(tracker.Tier{Model: mdl.Model, Effort: mdl.Effort})
	mdl.Model, mdl.Effort = c.Model, c.Effort

	return mdl, nil
}
