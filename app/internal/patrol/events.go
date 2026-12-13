package patrol

import (
	"context"

	"patrol/internal/session"
)

// ownRoute is the route of patrol's workspace, else "".
func (p *Patrol) ownRoute(workspace string) string {
	if workspace == p.workspace && workspace != "" {
		return focusRoute("", patrolName, "")
	}

	return ""
}

// workspaceRoute is the page of the workspace on screen: its session's (task, chat, agent), "" for one patrol does not own.
func (p *Patrol) workspaceRoute(ctx context.Context, workspace string) string {
	if route := p.ownRoute(workspace); route != "" {
		return route
	}

	var task, kind, name string

	if list, err := p.sessions.List(ctx, "workspace = ? AND state = ?", workspace, session.StateRunning); err == nil && len(list) > 0 {
		kind = string(list[0].Kind)
		name = list[0].Name

		if list[0].Kind == session.KindPlanner || list[0].Kind == session.KindChat {
			task = list[0].Task
		}
	}

	return focusRoute(task, kind, name)
}

// setFocus stores the route and has the page streams send it at once; exact marks an explicit show.
func (p *Patrol) setFocus(route string, exact bool) {
	p.focusMu.Lock()
	p.focus = route
	p.focusSeq++
	p.focusExact = exact
	p.focusMu.Unlock()

	p.web.Push()
}

func (p *Patrol) focused() (route string, seq int64, exact bool) {
	p.focusMu.Lock()
	defer p.focusMu.Unlock()

	return p.focus, p.focusSeq, p.focusExact
}

// focusRoute is the page route for a workspace: its planner's task, else its running session's kind; an agent chat's is its agent.
func focusRoute(task, kind, name string) string {
	agent, isAgentChat := session.AgentChatOf(name)

	switch {
	case task != "":
		return "task/" + task
	case kind == patrolName:
		return patrolName
	case kind == string(session.KindChat) && isAgentChat:
		return "patrol/feature/team/" + agent
	case kind == string(session.KindChat):
		return "chats"
	}

	return ""
}
