package roles

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"patrol/internal/agents"
	"patrol/internal/features"
	"patrol/internal/repotest"
)

func TestBuild(t *testing.T) {
	t.Parallel()

	rows := agents.All()
	if _, err := build(builtinSet(t), rows); err != nil {
		t.Fatal(err)
	}

	read := features.GrantSet(SetRead)
	show := features.Grant{Verb: "issue show", To: []string{read}}
	grant := func(verb string, to ...string) features.Grant { return features.Grant{Verb: verb, To: to} }
	group := func(name string, to ...string) features.Grant { return features.Grant{Verb: name, Group: true, To: to} }
	one := func(gs ...features.Grant) features.Set {
		return features.Set{"a": {Grants: append([]features.Grant{show}, gs...)}}
	}
	control := func(c ...Control) features.Set {
		return features.Set{"a": {Grants: []features.Grant{show}, Controls: c}}
	}
	seat := func(agent string) features.Seat { return features.Seat{Agent: agent} }
	seated := func(seats []features.Seat, gs ...features.Grant) features.Set {
		return features.Set{"a": {Grants: append([]features.Grant{show}, gs...), Seats: seats}}
	}
	coderA := []features.Seat{seat("coder")}
	output := func(agent, name string) features.Set {
		return seated([]features.Seat{{Agent: agent, Outputs: []string{name}}})
	}

	writes := func(agent string, paths ...string) features.Set {
		return seated([]features.Seat{{Agent: agent, Writes: paths}})
	}

	for name, set := range map[string]features.Set{
		"writes without area role":  writes("coder", "docs/x.md"),
		"writes outside docs":       writes("steward", "CLAUDE.md"),
		"writes under .claude":      writes("steward", ".claude/rules/x.md"),
		"writes glob":               writes("steward", "docs/*.md"),
		"writes dir":                writes("steward", "docs/sub"),
		"writes dotdot":             writes("steward", "docs/../CLAUDE.md"),
		"writes sessions doc":       writes("steward", "docs/sessions.md"),
		"writes vocabulary doc":     writes("steward", "docs/vocabulary.md"),
		"output unknown":            output("steward", "nope"),
		"outputs without area role": output("coder", features.OutputBroken),
		"output actions":            output("steward", features.OutputActions),
		"two features":              {"a": {Grants: []features.Grant{show}}, "b": {Grants: []features.Grant{show}}},
		"one twice":                 one(show),
		"group twice":               one(group("issue", features.GrantKind("step")), group("issue", features.GrantKind("ask"))),
		"unknown set":               one(grant("issue list", features.GrantSet("x"))),
		"unknown kind":              one(grant("issue list", features.GrantKind("walk"))),
		"session role":              one(grant("issue list", features.GrantSession("nobody"))),
		"no model":                  seated([]features.Seat{seat("planner")}),
		"seat twice":                seated([]features.Seat{seat("coder"), seat("coder")}),
		"no seat":                   one(grant("issue list", features.GrantSeat("coder", "a"))),
		"group seat":                seated(coderA, group("issue", features.GrantSeat("coder", "a"))),
		"other seat": {
			"a": {Grants: []features.Grant{show}, Seats: coderA},
			"b": {Grants: []features.Grant{grant("issue list", features.GrantSeat("coder", "a"))}},
		},
		"grantee form": one(grant("issue list", "coder")),
		"no grantee":   one(grant("issue list")),
		"group to set": one(group("issue", read)),
		"bad verb":     one(grant("Issue list", read)),
		"bad arg":      one(grant("steward [key]", read)),
		"bad group":    one(group("issue list", features.GrantKind("step"))),
		"session-stop": one(grant("send session-stop", features.GrantSession(Planner))),
		"send":         one(grant("send", features.GrantSession(Planner))),
		"user verb":    one(grant("issue stop", features.GrantKind("area"))),
		"control cli": {"a": {
			Grants:   []features.Grant{show, grant("issue close", read)},
			Controls: []Control{{Name: "close", Does: "closes", CLI: []string{"issue close"}, Who: []string{WhoUser}}},
		}},
		"control tap": {"a": {
			Grants:   []features.Grant{show, grant("send issue-x", read)},
			Controls: []Control{{Name: "x", Does: "x", Page: []string{"issue-x"}, Who: []string{WhoUser}}},
		}},
		"empty":           {"a": {}},
		"control who":     control(Control{Name: "a", Does: "b", Who: []string{"robot"}}),
		"control twice":   control(Control{Name: "a", Does: "b", Who: []string{WhoUser}}, Control{Name: "a", Does: "c", Who: []string{WhoUser}}),
		"control steward": control(Control{Name: "a", Does: "b", Steward: "close", Who: []string{WhoUser}}),
		"control page":    control(Control{Name: "a", Does: "b", Page: []string{"Issue-x"}, Who: []string{WhoUser}}),
	} {
		if _, err := build(set, rows); err == nil {
			t.Errorf("%s: built", name)
		}
	}

	if _, err := build(seated(coderA, grant("issue list", features.GrantSeat("coder", "a"))), rows); err != nil {
		t.Errorf("a grant to a declared seat: %v", err)
	}
}

func TestOutputsOf(t *testing.T) {
	t.Parallel()

	base := sortedSet(features.BaseOutputs())
	with := func(more ...string) []string { return sortedSet(append(slices.Clone(base), more...)) }

	for agent, want := range map[string][]string{
		"renovator": with(features.OutputDeep),
		"mechanic":  with(features.OutputBroken, features.OutputMessageFiles),
		"steward":   with(features.OutputLandedChecked, features.OutputActions, features.OutputTriage),
		"foreman":   with(features.OutputActions, features.OutputTasks),
		"keeper":    base,
		"coder":     nil,
	} {
		if got := testTable(t).OutputsOf(agent); !slices.Equal(got, want) {
			t.Errorf("%s outputs %v, want %v", agent, got, want)
		}
	}
}

func TestSeatSum(t *testing.T) {
	t.Parallel()

	steward := features.GrantSeat("steward", "a")
	verbs := []string{"issue list", "worktree rm", "reset", "localtest", "repos-sync", "issue add", "propose", "reply"}
	grants := make([]features.Grant, 0, len(verbs)+1)
	grants = append(grants, features.Grant{Verb: "issue show", To: []string{features.GrantSet(SetRead)}})

	for _, verb := range verbs {
		grants = append(grants, features.Grant{Verb: verb, To: []string{steward}})
	}

	tb, err := build(features.Set{"a": {Grants: grants, Seats: []features.Seat{{Agent: "steward", Drop: []string{"Bash"}}}}},
		agents.All())
	if err != nil {
		t.Fatal(err)
	}

	for kind, want := range map[Kind]struct{ has, lacks []string }{
		Step:    {has: []string{"issue list", "worktree rm", "reset", "localtest", "repos-sync", "issue add", "propose", "reply"}},
		Area:    {has: []string{"issue list", "propose"}, lacks: []string{"worktree rm", "reset", "localtest", "repos-sync", "issue add", "reply"}},
		Ask:     {has: []string{"issue list"}, lacks: []string{"worktree rm", "reset", "localtest", "repos-sync", "issue add", "propose", "reply"}},
		Session: {has: []string{"issue list", "propose"}, lacks: []string{"worktree rm", "reset", "localtest", "repos-sync", "issue add", "reply"}},
	} {
		got := tb.For("steward", kind).Verbs
		for _, v := range want.has {
			if !slices.Contains(got, v) {
				t.Errorf("%s steward lacks %q", kind, v)
			}
		}

		for _, v := range want.lacks {
			if slices.Contains(got, v) {
				t.Errorf("%s steward has %q", kind, v)
			}
		}
	}

	if drop := tb.For("steward", Ask).Drop; !slices.Contains(drop, "Edit") || !slices.Contains(drop, "Write") || !slices.Contains(drop, "Bash") {
		t.Errorf("ask drop with a seat drop = %v", drop)
	}

	if got := tb.SeatVerbs("steward", "a"); !slices.Contains(got, "issue list") || !slices.Equal(got, tb.granteeVerbs(steward)) {
		t.Errorf("seat verbs = %v", got)
	}

	if got := tb.SeatVerbs("steward", "b"); len(got) != 0 {
		t.Errorf("unknown seat verbs = %v", got)
	}
}

func TestForChat(t *testing.T) {
	t.Parallel()

	tb := testTable(t)
	base := tb.For(AgentChat, Session)

	if want := []string{"agent act", "chat done", "page view"}; !slices.Equal(base.Verbs, want) {
		t.Errorf("agent chat's own verbs %v, want %v", base.Verbs, want)
	}

	for agent := range tb.Agents {
		run := tb.row(tb.Kinds[string(Area)], nil)
		if slices.Contains(tb.Runs[agent], Area) {
			run = tb.For(agent, Area)
		}

		if got, want := tb.For(agent, Session).Verbs, sortedSet(slices.Concat(base.Verbs, run.Verbs)); !slices.Equal(got, want) {
			t.Errorf("%s chat verbs %v, want its area run's %v", agent, got, want)
		}
	}

	if got := tb.For("designer", Session).Verbs; !slices.Equal(got, []string{"agent act", "chat done", "issue show", "page view", "preview diff", "preview shift"}) {
		t.Errorf("designer chat verbs %v", got)
	}

	steward := tb.For("steward", Session)

	if !slices.Equal(steward.Drop, base.Drop) || !slices.Equal(steward.Plugins, base.Plugins) ||
		!slices.Equal(steward.DenySkills, base.DenySkills) || steward.DisableSlash != base.DisableSlash {
		t.Errorf("steward chat launch %+v, want the agent-chat row's %+v", steward, base)
	}

	if got := tb.For("nobody", Session); !slices.Equal(got.Verbs, sortedSet(slices.Concat(base.Verbs,
		tb.row(tb.Kinds[string(Area)], nil).Verbs))) || len(got.Drop) == 0 || !slices.Equal(got.Drop, base.Drop) ||
		!slices.Equal(got.DenySkills, base.DenySkills) {
		t.Errorf("unknown agent chat %+v, want the area kind's verbs over %+v", got, base)
	}

	checkChatNarrowed(t, tb)
}

// checkChatNarrowed: a verb the step gate narrows is in the agent's step row and out of its chat row.
func checkChatNarrowed(t *testing.T, tb *Table) {
	t.Helper()

	for agent, verb := range map[string]string{
		"tester": "devkube up", "coder": "worktree rm", "lead": "reset", "designer": "sidebar shot demo",
	} {
		if !slices.Contains(tb.For(agent, Step).Verbs, verb) {
			t.Errorf("step %s lacks %q", agent, verb)
		}

		if slices.Contains(tb.For(agent, Session).Verbs, verb) {
			t.Errorf("chat %s has %q", agent, verb)
		}
	}
}

func TestAgentsMatchFiles(t *testing.T) {
	t.Parallel()

	files, err := filepath.Glob(repotest.Path(".claude", "agents", "*.md"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no agent files: %v", err)
	}

	names := make([]string, 0, len(files))
	for _, f := range files {
		names = append(names, strings.TrimSuffix(filepath.Base(f), ".md"))
	}

	slices.Sort(names)

	if got := testTable(t).AgentNames(); !slices.Equal(got, names) {
		t.Errorf("rows %v, agent files %v", got, names)
	}
}

// TestLaunchTablesPinned holds the session roles and run kinds that sessionLaunches and runKinds in
// internal/claude/launch_test.go copy; a change here needs a golden launch there.
func TestLaunchTablesPinned(t *testing.T) {
	t.Parallel()

	want := []string{AgentChat, Chat, Planner, ReposChat, ResearchChat, ReviewChat, Rollout, WorktreeChat}
	if got := slices.Sorted(maps.Keys(sessionProfiles())); !slices.Equal(got, want) {
		t.Errorf("session roles %v, want %v: update sessionLaunches in internal/claude/launch_test.go", got, want)
	}

	if got := runs([]string{agents.RoleArea, agents.RoleExpert, agents.RoleStep}); !slices.Equal(got, []Kind{Step, Ask, Area}) {
		t.Errorf("run kinds %v: update runKinds in internal/claude/launch_test.go", got)
	}

	if got := runs([]string{agents.RoleArea}); !slices.Equal(got, []Kind{Area}) {
		t.Errorf("run kinds of the area role alone %v: only the expert role is asked", got)
	}
}

func TestRuns(t *testing.T) {
	t.Parallel()

	ask := testTable(t).For("steward", Ask)

	for _, c := range []struct {
		args []string
		want bool
	}{
		{[]string{"issue", "show", "1"}, true},
		{[]string{"issue"}, true},
		{[]string{"issue", "close", "1"}, false},
		{[]string{"part"}, false},
		{[]string{"part", "show"}, true},
		{[]string{"steward"}, false},
		{[]string{"steward", "debrief"}, false},
		{[]string{"steward", "debrief", "K-1"}, false},
		{[]string{"audit", "a", "b"}, true},
		{[]string{"ask", "sage"}, false},
		{[]string{"zzz"}, false},
		{nil, false},
	} {
		if got := ask.Runs(c.args); got != c.want {
			t.Errorf("ask %v = %v", c.args, got)
		}
	}

	if !testTable(t).For("steward", Area).Runs([]string{"ask", "sage"}) {
		t.Error("an area run may not ask")
	}

	area := testTable(t).For("steward", Area)
	if !area.Runs([]string{"steward", "debrief"}) || !area.Runs([]string{"steward", "debrief", "K-1"}) ||
		area.Runs([]string{"steward", "debrief", "K-1", "x"}) || area.Runs([]string{"steward", "other"}) {
		t.Error("an area run runs steward debrief with at most one key")
	}

	for _, args := range [][]string{{"propose", "config.yml", "-f", "x", "--issue", "1", "-m", "w"}, {"config", "check", "-f", "x"}} {
		if !area.Runs(args) || ask.Runs(args) {
			t.Errorf("%v: area runs it, ask does not", args)
		}
	}

	if area.Runs([]string{"config", "show"}) {
		t.Error("an area run may not run other config verbs")
	}
}

func TestForStep(t *testing.T) {
	t.Parallel()

	reviewer := testTable(t).For("reviewer", Step).Verbs
	own := []string{"checks vitest", "repos show", "record rows", "record show", "record tables"}
	read := slices.DeleteFunc(slices.Clone(reviewer), func(v string) bool { return slices.Contains(own, v) })

	if len(read) != len(reviewer)-len(own) {
		t.Errorf("reviewer verbs %v", reviewer)
	}

	if got := testTable(t).For("coder", Step).Verbs; !slices.Equal(got, sortedSet(append(slices.Clone(read), "propose", "proposal withdraw", "reply", "worktree import", "worktree cherry-pick", "worktree rm", "worktree mv", "worktree chmod", "worktree restore", "worktree replace", "worktree fmt", "sidebar shot demo", "testoverlap", "localtest", "feature generate", "checks times", "checks profile", "checks vitest", "checks sample", "checks stress", "checks lint", "checks wall", "area asks", "instruction list", "instruction show", "tests touched", "sdk needs", "repos show", "log", "repos tags", "cmux repl guide", "cmux repl url", "cmux repl eval", "prompt render"))) {
		t.Errorf("coder verbs %v", got)
	}

	if got := testTable(t).For("designer", Step); !slices.Equal(got.Verbs, []string{"preview diff", "preview shift", "sidebar shot demo"}) ||
		len(got.Groups) != 0 {
		t.Errorf("designer verbs %v, groups %v", got.Verbs, got.Groups)
	}

	checkSidebarShot(t)
}

// checkSidebarShot: only the coder and designer steps shoot the sidebar, and only its demo.
func checkSidebarShot(t *testing.T) {
	t.Helper()

	for _, role := range []string{"coder", "designer"} {
		if !testTable(t).For(role, Step).Runs([]string{"sidebar", "shot", "demo", "--out", "D"}) {
			t.Errorf("%s step does not run sidebar shot demo", role)
		}

		if testTable(t).For(role, Step).Runs([]string{"sidebar", "shot", "patrol", "--out", "D"}) {
			t.Errorf("%s step runs sidebar shot patrol", role)
		}
	}

	for _, role := range []string{"reviewer", "lead", "architect", "tester"} {
		if testTable(t).For(role, Step).Runs([]string{"sidebar", "shot", "demo", "--out", "D"}) {
			t.Errorf("%s step runs sidebar shot", role)
		}
	}
}

func TestLeadReadVerbs(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		role string
		args []string
		want bool
	}{
		{"lead", []string{"job", "runs", "keeper"}, true},
		{"lead", []string{"area", "asks"}, true},
		{"lead", []string{"area", "show", "keeper"}, true},
		{"lead", []string{"area", "subscriptions"}, true},
		{"lead", []string{"task", "show", "DEMO-1"}, true},
		{"lead", []string{"task", "log", "DEMO-1"}, true},
		{"lead", []string{"jira", "get", "DEMO-1"}, true},
		{"lead", []string{"area", "answer", "1", "done"}, false},
		{"lead", []string{"area", "say", "keeper", "x"}, false},
		{"lead", []string{"task", "set", "DEMO-1", "x"}, false},
		{"lead", []string{"jira", "search", "x"}, false},
		{"reviewer", []string{"job", "runs", "keeper"}, false},
		{"reviewer", []string{"task", "show", "DEMO-1"}, false},
		{"coder", []string{"job", "runs", "keeper"}, false},
		{"coder", []string{"task", "show", "DEMO-1"}, false},
		{"lead", []string{"sdk", "needs", "deps"}, true},
		{"coder", []string{"sdk", "needs", "deps"}, true},
		{"architect", []string{"sdk", "needs", "deps"}, true},
		{"reviewer", []string{"sdk", "needs", "deps"}, false},
		{"coder", []string{"bundle", "entry", "--from", "D"}, true},
		{"architect", []string{"bundle", "entry", "--from", "D"}, true},
		{"lead", []string{"audit"}, true},
		{"lead", []string{"issue", "watch", "--json"}, true},
		{"lead", []string{"item", "ask", "1"}, true},
		{"reviewer", []string{"issue", "watch"}, true},
		{"reviewer", []string{"item", "ask", "1"}, true},
		{"lead", []string{"calls", "x"}, true},
		{"lead", []string{"checks", "code"}, true},
		{"coder", []string{"checks", "code"}, false},
		{"reviewer", []string{"checks", "code"}, false},
		{"coder", []string{"calls", "x"}, false},
		{"reviewer", []string{"calls", "x"}, false},
		{"coder", []string{"audit"}, false},
		{"architect", []string{"audit"}, false},
		{"reviewer", []string{"audit"}, false},
		{"lead", []string{"repos-sync", "repo"}, true},
		{"architect", []string{"repos-sync", "repo"}, true},
		{"reviewer", []string{"repos-sync", "repo"}, false},
		{"coder", []string{"repos-sync", "repo"}, false},
		{"lead", []string{"stats-stored", "-b", "cause"}, true},
		{"lead", []string{"stats"}, false},
		{"reviewer", []string{"stats-stored"}, false},
		{"coder", []string{"stats-stored"}, false},
		{"architect", []string{"stats-stored"}, false},
		{"coder", []string{"runtime"}, false},
		{"architect", []string{"repos", "show", "repo", "a"}, true},
		{"coder", []string{"repos", "show", "repo", "a"}, true},
		{"reviewer", []string{"repos", "show", "repo", "a"}, true},
		{"lead", []string{"repos", "show", "repo", "a"}, false},
	} {
		if got := testTable(t).For(c.role, Step).Runs(c.args); got != c.want {
			t.Errorf("%s runs %v = %v, want %v", c.role, c.args, got, c.want)
		}
	}

	if testTable(t).For("architect", Ask).Runs([]string{"repos-sync", "repo"}) {
		t.Error("the architect expert runs repos-sync")
	}
}

func TestForSessionVerbs(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		role string
		args []string
		want bool
	}{
		{Planner, []string{"task", "design", "K-1"}, true},
		{Planner, []string{"issue", "watch"}, true},
		{Planner, []string{"item", "ask", "1"}, true},
		{AgentChat, []string{"issue", "watch"}, false},
		{"nobody", []string{"issue", "watch"}, true},
		{"nobody", []string{"item", "ask", "1"}, true},
		{Planner, []string{"task", "ask", "K-1"}, true},
		{Planner, []string{"issue", "close", "1"}, false},
		{Planner, []string{"task"}, true},
		{ResearchChat, []string{"chat", "done"}, true},
		{ResearchChat, []string{"task", "chat-done", "K-1"}, false},
		{ResearchChat, []string{"chat", "research", "slug"}, true},
		{Chat, []string{"chat", "done"}, true},
		{ResearchChat, []string{"task", "ask", "K-1"}, false},
		{Chat, []string{"task", "start", "K-1"}, true},
		{Chat, []string{"task", "design", "K-1"}, false},
		{Rollout, []string{"rollout", "record", "1", "smoke"}, true},
		{Rollout, []string{"task", "design", "K-1"}, false},
		{Rollout, []string{"task", "show", "K-1"}, true},
		{Planner, []string{"part", "show", "1"}, true},
		{Planner, []string{"rollout", "list"}, true},
		{Planner, []string{"area", "say", "renovator", "x"}, true},
		{ResearchChat, []string{"part", "show", "1"}, true},
		{ResearchChat, []string{"area", "show", "renovator"}, true},
		{ResearchChat, []string{"area", "say", "renovator", "x"}, true},
		{ResearchChat, []string{"ship", "plan", "K-1"}, true},
		{ResearchChat, []string{"task", "release", "K-1"}, false},
		{ResearchChat, []string{"part", "retry", "1"}, true},
		{ResearchChat, []string{"devkube", "ui-up", "/w"}, true},
		{Planner, []string{"devkube", "ui-up", "/w"}, false},
		{Planner, []string{"part", "retry", "1"}, false},
		{Chat, []string{"part", "retry", "1"}, false},
		{Chat, []string{"area", "say", "renovator", "x"}, true},
		{AgentChat, []string{"chat", "done"}, true},
		{AgentChat, []string{"agent", "chat-done", "renovator"}, false},
		{AgentChat, []string{"chat", "research", "slug"}, false},
		{AgentChat, []string{"agent", "chat", "renovator"}, false},
		{AgentChat, []string{"agent", "act", "-f", "a.json"}, true},
		{AgentChat, []string{"task", "new", "K-1"}, false},
		{AgentChat, []string{"send", "agent-chat", "renovator"}, false},
		{"nobody", []string{"issue", "add"}, false},
		{"nobody", []string{"reply", "5"}, false},
		{"nobody", []string{"area", "show", "renovator"}, true},
	} {
		if got := testTable(t).For(c.role, Session).Runs(c.args); got != c.want {
			t.Errorf("%s %v = %v", c.role, c.args, got)
		}
	}
}

func TestExpertReadVerbs(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		agent string
		kind  Kind
	}{{"foreman", Area}, {"sage", Ask}, {"architect", Ask}} {
		for _, a := range []struct {
			args []string
			want bool
		}{
			{[]string{"bundle", "entry", "--from", "D"}, true},
			{[]string{"instruction", "list"}, true},
			{[]string{"issue", "watch"}, true},
			{[]string{"item", "ask", "1"}, true},
			{[]string{"runtime"}, true},
			{[]string{"instruction", "show", "2"}, true},
			{[]string{"review", "list"}, true},
			{[]string{"proposal", "list", "--all"}, true},
			{[]string{"proposal", "show", "1"}, true},
			{[]string{"instruction", "add"}, false},
			{[]string{"proposal", "withdraw", "1"}, false},
		} {
			if got := testTable(t).For(c.agent, c.kind).Runs(a.args); got != a.want {
				t.Errorf("%s/%v runs %v = %v, want %v", c.agent, c.kind, a.args, got, a.want)
			}
		}
	}
}

var unusedTools = []string{
	"CronCreate", "CronDelete", "CronList", "ScheduleWakeup", "RemoteTrigger", "EnterWorktree",
	"ExitWorktree", "SendMessage", "Workflow", "DesignSync", "Monitor", "LSP",
}

func TestForDrops(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		role string
		kind Kind
		want []string
	}{
		{"renovator", Area, []string{"Agent", "NotebookEdit"}},
		{"guard", Area, []string{"Agent", "NotebookEdit"}},
		{"renovator", Ask, []string{"Agent", "Edit", "Write", "NotebookEdit"}},
		{"nobody", Ask, []string{"Agent", "Edit", "Write", "NotebookEdit"}},
		{Planner, Session, append([]string{"AskUserQuestion"}, unusedTools...)},
		{Chat, Session, unusedTools},
		{ResearchChat, Session, unusedTools},
		{AgentChat, Session, unusedTools},
		{ReviewChat, Session, unusedTools},
		{Rollout, Session, unusedTools},
	} {
		if got := testTable(t).For(c.role, c.kind).Drop; !slices.Equal(got, c.want) {
			t.Errorf("%s %s drop %v", c.role, c.kind, got)
		}
	}

	if got := testTable(t).For(Chat, Session).DropWithoutBrowser; !slices.Equal(got, []string{"mcp__browser__*"}) {
		t.Errorf("chat drop %v", got)
	}
}

func TestAgentRowsDisableSlashCommands(t *testing.T) {
	t.Parallel()

	for _, agent := range testTable(t).AgentNames() {
		for _, kind := range []Kind{Step, Ask, Area} {
			if !testTable(t).For(agent, kind).DisableSlash {
				t.Errorf("%s %s keeps slash commands", agent, kind)
			}
		}
	}

	for _, role := range []string{Planner, Chat, ResearchChat, AgentChat, ReviewChat, Rollout} {
		if testTable(t).For(role, Session).DisableSlash {
			t.Errorf("%s disables slash commands", role)
		}
	}
}

// ownSkills are the skill dirs of patrol and, when local/ exists, the site.
func ownSkills() map[string]bool {
	own := map[string]bool{}

	for _, dir := range []string{
		repotest.Path(".claude", "skills"),
		repotest.Path("local", "claude", "plugin", "skills"),
	} {
		entries, _ := os.ReadDir(dir)
		for _, e := range entries {
			own[e.Name()] = true
		}
	}

	return own
}

func TestDenySkillsSparePatrolSkills(t *testing.T) {
	t.Parallel()

	own := ownSkills()
	rows := map[string]*Row{}

	for _, role := range []string{Planner, Chat, ResearchChat, AgentChat, ReviewChat, Rollout} {
		rows[role] = testTable(t).For(role, Session)
	}

	for _, agent := range testTable(t).AgentNames() {
		for _, kind := range []Kind{Step, Ask, Area} {
			rows[agent+" "+string(kind)] = testTable(t).For(agent, kind)
		}
	}

	for name, row := range rows {
		for _, skill := range row.DenySkills {
			if own[skill] || strings.HasPrefix(skill, "local:") {
				t.Errorf("%s denies the skill %s of patrol or the site", name, skill)
			}
		}
	}

	for _, role := range []string{Planner, Chat, ResearchChat} {
		if n := len(rows[role].DenySkills); n != 19 {
			t.Errorf("%s denies %d skills, want 19", role, n)
		}
	}
}

func TestEnabledPluginsPerRole(t *testing.T) {
	t.Parallel()

	installed := []string{"context7@official", "local@patrol-local", "cc-plugin-privacy@builtin"}
	site := map[string]bool{"context7@official": false, "local@patrol-local": true, "cc-plugin-privacy@builtin": false}
	none := map[string]bool{"context7@official": false, "local@patrol-local": false, "cc-plugin-privacy@builtin": false}

	for _, c := range []struct {
		role string
		kind Kind
		want map[string]bool
	}{
		{"coder", Step, none},
		{"sage", Ask, none},
		{"renovator", Area, none},
		{"nobody", Step, none},
		{"tester", Step, site},
		{Planner, Session, site},
		{Chat, Session, site},
		{ResearchChat, Session, site},
		{Rollout, Session, site},
	} {
		if got := testTable(t).For(c.role, c.kind).EnabledPlugins(installed); !maps.Equal(got, c.want) {
			t.Errorf("%s %s: %v, want %v", c.role, c.kind, got, c.want)
		}
	}

	if got := testTable(t).For(Planner, Session).EnabledPlugins(nil); len(got) != 0 {
		t.Errorf("nothing installed: %v", got)
	}
}

func TestForUnknownAgentAndAsk(t *testing.T) {
	t.Parallel()

	for _, kind := range []Kind{Step, Ask, Area} {
		row := testTable(t).For("nobody", kind)
		if len(row.Verbs) != 0 || len(row.Groups) != 0 || !row.DisableSlash || !slices.Equal(row.Drop, testTable(t).For("sage", kind).Drop) {
			t.Errorf("unknown agent %s: %+v", kind, row)
		}
	}

	if slices.Contains(testTable(t).For("sage", Ask).Verbs, "ask") || !slices.Contains(testTable(t).For("sage", Area).Verbs, "ask") {
		t.Error("ask verbs")
	}

	checkUndeclaredFeature(t)
}

// checkUndeclaredFeature: without the jira feature no row runs its verbs.
func checkUndeclaredFeature(t *testing.T) {
	t.Helper()

	set := builtinSet(t)
	delete(set, "jira")

	tb, err := build(set, agents.All())
	if err != nil {
		t.Fatal(err)
	}

	for key := range resolvedOf(tb) {
		kind, role, _ := strings.Cut(key, " ")
		if tb.For(role, Kind(kind)).Runs([]string{"jira", "me"}) {
			t.Errorf("%s runs a verb of an undeclared feature", key)
		}
	}
}

func TestStatsVerbs(t *testing.T) {
	t.Parallel()

	for _, agent := range []string{"treasurer", "steward", "keeper", "supervisor"} {
		for _, kind := range []Kind{Ask, Area} {
			row := testTable(t).For(agent, kind)
			if !row.Runs([]string{"stats-stored", "-d", "14", "-b", "role-model"}) {
				t.Errorf("%s %s does not run stats-stored", agent, kind)
			}

			if !row.Runs([]string{"calls", "x"}) {
				t.Errorf("%s %s does not run calls", agent, kind)
			}

			for _, args := range [][]string{{"stats"}, {"stats", "-b", "cause"}, {"stats", "--recount"}} {
				if row.Runs(args) {
					t.Errorf("%s %s runs %v", agent, kind, args)
				}
			}
		}
	}

	if !testTable(t).For("treasurer", Session).Runs([]string{"stats-stored", "-b", "task"}) {
		t.Error("an agent chat does not run stats-stored")
	}
}

func TestLacksOfLocal(t *testing.T) {
	t.Parallel()

	verbs := testTable(t).For(Rollout, Session).Verbs
	if len(verbs) == 0 {
		t.Skip("rollout has no verb")
	}

	met := features.Require{Verb: verbs[0], By: features.GrantSession(Rollout)}
	unmet := features.Require{Verb: "no such verb", By: features.GrantSession(Rollout)}

	got := testTable(t).LacksOf(features.Set{"mine": {Requires: []features.Require{unmet}}})
	if want := (features.Lack{Feature: "mine", Verb: unmet.Verb, By: unmet.By}); len(got) != 1 || got[0] != want {
		t.Errorf("unmet = %v, want %v", got, want)
	}

	if got := testTable(t).LacksOf(features.Set{"mine": {Requires: []features.Require{met}}}); len(got) != 0 {
		t.Errorf("met = %v, want none", got)
	}
}

func TestLacks(t *testing.T) {
	t.Parallel()

	rows := agents.All()
	read, rollout := features.GrantSet(SetRead), features.GrantSession(Rollout)
	show := features.Grant{Verb: "issue show", To: []string{read}}
	add := features.Grant{Verb: "issue add", To: []string{rollout}}
	need := func(by string) []features.Require { return []features.Require{{Verb: "issue add", By: by}} }

	for name, tc := range map[string]struct {
		grants []features.Grant
		by     string
		want   bool
	}{
		"met":             {[]features.Grant{show, add}, rollout, false},
		"removed":         {[]features.Grant{show}, rollout, true},
		"unknown grantee": {[]features.Grant{show, add}, features.GrantSession("nobody"), true},
		"set grantee":     {[]features.Grant{show, {Verb: "issue add", To: []string{read}}}, read, false},
	} {
		set := features.Set{"a": {Grants: tc.grants, Requires: need(tc.by)}}

		tbl, err := build(set, rows)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}

		got := lacks(set, tbl)
		if tc.want {
			if want := (features.Lack{Feature: "a", Verb: "issue add", By: tc.by}); len(got) != 1 || got[0] != want {
				t.Errorf("%s: lacks = %v, want %v", name, got, want)
			}
		} else if len(got) != 0 {
			t.Errorf("%s: lacks = %v, want none", name, got)
		}
	}
}

func TestBuiltinHasNoLacks(t *testing.T) {
	t.Parallel()

	if got := testTable(t).Lacks(); len(got) != 0 {
		t.Errorf("Lacks = %v, want none", got)
	}
}

func TestWritesOf(t *testing.T) {
	t.Parallel()

	if got := testTable(t).WritesOf("renovator"); !slices.Equal(got, []string{"docs/architecture.md"}) {
		t.Errorf("renovator writes %v", got)
	}

	for _, agent := range []string{"guard", "steward", "coder", "nobody"} {
		if got := testTable(t).WritesOf(agent); got != nil {
			t.Errorf("%s writes %v", agent, got)
		}
	}
}
