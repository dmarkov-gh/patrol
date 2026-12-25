package claude

import (
	"slices"
	"testing"

	"patrol/internal/roles"
)

func TestRoleArgs(t *testing.T) {
	t.Parallel()

	const unused = "CronCreate,CronDelete,CronList,ScheduleWakeup,RemoteTrigger,EnterWorktree," +
		"ExitWorktree,SendMessage,Workflow,DesignSync,Monitor,LSP"

	for _, c := range []struct {
		name, role string
		kind       roles.Kind
		browser    bool
		want       []string
	}{
		{"planner", roles.Planner, roles.Session, false, []string{"--disallowedTools", "AskUserQuestion," + unused}},
		{"chat browser", roles.Chat, roles.Session, true, []string{"--disallowedTools", unused}},
		{"chat no browser", roles.Chat, roles.Session, false, []string{"--disallowedTools", unused + ",mcp__browser__*"}},
		{"research chat browser", roles.ResearchChat, roles.Session, true, []string{"--disallowedTools", unused}},
		{"research chat no browser", roles.ResearchChat, roles.Session, false, []string{"--disallowedTools", unused + ",mcp__browser__*"}},
		{"ask", "sage", roles.Ask, false, []string{"--disallowedTools", "Agent,Edit,Write,NotebookEdit", "--disable-slash-commands"}},
		{"area", "architect", roles.Area, false, []string{"--disallowedTools", "Agent,NotebookEdit", "--disable-slash-commands"}},
		{"renovator area", "renovator", roles.Area, false, []string{"--disallowedTools", "Agent,NotebookEdit", "--disable-slash-commands"}},
		{"step", "coder", roles.Step, false, []string{"--disable-slash-commands"}},
		{"rollout", roles.Rollout, roles.Session, true, []string{"--disallowedTools", unused}},
	} {
		if got := roleArgs(testRoles, c.role, c.kind, c.browser); !slices.Equal(got, c.want) {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

func TestOnly(t *testing.T) {
	t.Parallel()

	argv := []string{"claude", "--print", "--settings", "s"}
	want := []string{"claude", "--tools", "Read,Grep", "--no-session-persistence", "--print", "--settings", "s"}
	was := slices.Clone(argv)

	if got := Only(argv, "Read", "Grep"); !slices.Equal(got, want) || !slices.Equal(argv, was) {
		t.Errorf("%v: %v, want %v", was, got, want)
	}
}

func TestNarrow(t *testing.T) {
	t.Parallel()

	for _, c := range []struct{ argv, want []string }{
		{[]string{"claude", "--disallowedTools", "Agent,Write", "--settings", "s"},
			[]string{"claude", "--disallowedTools", "Agent,Write,Bash", "--settings", "s"}},
		{[]string{"claude", "--settings", "s"}, []string{"claude", "--disallowedTools", "Bash,Write", "--settings", "s"}},
	} {
		was := slices.Clone(c.argv)
		if got := Narrow(c.argv, "Bash", "Write"); !slices.Equal(got, c.want) || !slices.Equal(c.argv, was) {
			t.Errorf("%v: %v, want %v", was, got, c.want)
		}
	}
}
