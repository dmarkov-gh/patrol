package roles

import "strings"

// The verb sets a grant may name.
const (
	SetRead    = "read"
	SetExpert  = "expert"
	SetSession = "session"
	SetTask    = "task"
)

func setNames() []string { return []string{SetRead, SetExpert, SetSession, SetTask} }

// bashBound are the only verbs of a launch whose Bash the gate holds to them, nil for any other.
func bashBound(role string, kind Kind) []string {
	if role != "designer" {
		return nil
	}

	preview := []string{"preview diff", "preview shift"}

	switch kind {
	case Step:
		return append(preview, "sidebar shot demo")
	case Ask, Area:
		return append(preview, "issue show")
	case Session:
	}

	return nil
}

// kindProfiles are the defaults of each launch cause besides its granted verbs and groups.
func kindProfiles() map[string]*spec {
	const agent, notebook, sync, add = "Agent", "NotebookEdit", "repos-sync", "issue add"

	const withdraw = "proposal withdraw"

	return map[string]*spec{
		string(Step): {DisableSlash: true},
		string(Ask): {
			DisableSlash: true, Drop: []string{agent, "Edit", "Write", notebook}, Sets: []string{SetExpert},
			NoVerbs: append(laneVerbs(), sync, add, "propose", withdraw, "reply", "ask", "steward debrief"),
		},
		string(Area): {
			DisableSlash: true, Drop: []string{agent, notebook}, Sets: []string{SetExpert},
			NoVerbs: append(laneVerbs(), sync, add, withdraw, "reply"),
		},
	}
}

// laneVerbs are the verb prefixes that need a step, or its own worktree or run dir.
func laneVerbs() []string {
	return append(strings.Fields("worktree devkube reset sidebar"), "localtest", "testoverlap", "tests touched",
		"feature generate", "checks stress", "checks lint", "checks vitest", "checks profile", "checks json", "cmux repl")
}

// unusedSkills are the bundled and plugin skills patrol does not use.
func unusedSkills() []string {
	return []string{
		"deep-research", "design", "design-sync", "dataviz", "update-config", "verify", "debug", "code-review", "simplify",
		"batch", "fewer-permission-prompts", "doctor", "loop", "schedule", "claude-api", "workflow-authoring", "run",
		"run-skill-generator", "plugin-authoring",
	}
}

func toolsUnused() []string {
	return []string{
		"CronCreate", "CronDelete", "CronList", "ScheduleWakeup", "RemoteTrigger", "EnterWorktree", "ExitWorktree",
		"SendMessage", "Workflow", "DesignSync", "Monitor", "LSP",
	}
}

// sessionProfiles are each session role's row besides its granted verbs and groups.
func sessionProfiles() map[string]*spec {
	local := func() []string { return []string{"local@patrol-local"} }
	browser := func() []string { return []string{"mcp__browser__*"} }
	chat := func(sets ...string) *spec {
		return &spec{Plugins: local(), Drop: toolsUnused(), DropWithoutBrowser: browser(), DenySkills: unusedSkills(), Sets: sets}
	}

	return map[string]*spec{
		Planner: {
			Plugins: local(), Drop: append([]string{"AskUserQuestion"}, toolsUnused()...), Sets: []string{SetSession, SetTask},
			DenySkills: unusedSkills(),
		},
		Chat:         chat(SetSession),
		ResearchChat: chat(SetSession, SetTask),
		AgentChat:    chat(),
		WorktreeChat: chat(SetSession),
		ReposChat:    chat(SetSession),
		ReviewChat:   chat(SetRead),
		Rollout:      {Plugins: local(), Drop: toolsUnused()},
	}
}
