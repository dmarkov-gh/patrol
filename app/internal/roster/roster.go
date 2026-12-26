// Package roster is the Team page: every role patrol runs, by department, with its critter, model and prompts.
package roster

import (
	"cmp"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"patrol/internal/agents"
	"patrol/internal/area"
	"patrol/internal/roles"
	"patrol/internal/session"
	"patrol/internal/tracker"
)

type (
	// Member is one role; Nick is its display name. Many names the critters drawn for a role of many; Name the one critter of a role of one.
	Member struct {
		Role    string      `json:"role"`
		Kind    string      `json:"kind"`
		Nick    string      `json:"nick,omitempty"`
		Title   string      `json:"title"`
		What    string      `json:"what"`
		Many    []string    `json:"many,omitempty"`
		Name    string      `json:"name,omitempty"`
		Model   string      `json:"model,omitempty"`
		Effort  string      `json:"effort,omitempty"`
		Prompts []string    `json:"prompts,omitempty"`
		Stage   string      `json:"stage,omitempty"`
		Roles   []string    `json:"roles,omitempty"`
		Panels  []string    `json:"panels,omitempty"`
		Writes  bool        `json:"writes,omitempty"`
		Chat    *ChatLaunch `json:"chat,omitempty"`
		Outputs []string    `json:"outputs,omitempty"`
	}

	// ChatLaunch is what a chat with the member starts with: Models and Efforts are the ladders its bound allows, Files the
	// context it reads besides the repo, Browser "cmux" or "none".
	ChatLaunch struct {
		Model   string   `json:"model"`
		Effort  string   `json:"effort"`
		Models  []string `json:"models"`
		Efforts []string `json:"efforts"`
		MCP     []string `json:"mcp,omitempty"`
		Skills  []string `json:"skills,omitempty"`
		Files   []string `json:"files,omitempty"`
		Browser string   `json:"browser"`
	}

	// build is what Team reads to draw its members.
	build struct {
		models *session.Models
		root   string
		skills []string
		stage  map[string]string
		ex     map[string]extra
	}

	Dept struct {
		ID      string   `json:"id"`
		Title   string   `json:"title"`
		What    string   `json:"what"`
		Members []Member `json:"members"`
	}

	// extra is what Team adds to a registry row: the critters drawn for a role of many, and the model and prompts of a
	// role that is no agent file.
	extra struct {
		many    []string
		model   func(*session.Models) session.Model
		prompts []string
	}
)

const (
	claudeMD  = "CLAUDE.md"
	agentDir  = ".claude/agents/"
	skillDir  = ".claude/skills/"
	skillFile = "/SKILL.md"

	deptLeaders = "leaders"
	deptAreas   = "areas"
)

// kittens are drawn by model name, one coat each.
var kittens = []string{"opus", "sonnet", "haiku"} //nolint:gochecknoglobals // read-only names

func skill(name string) string { return skillDir + name + skillFile }

func agent(name string) string { return agentDir + name + ".md" }

// extras are the rows Team draws beyond their registry fields.
func extras() map[string]extra {
	of := func(name string) func(*session.Models) session.Model {
		return func(m *session.Models) session.Model { return m.AgentProfile(name).Model }
	}
	planner, chat, rollout, reviewer := of(roles.Planner), of(roles.Chat), of(roles.Rollout), of(tracker.RoleReviewer)

	return map[string]extra{
		"planner": {many: []string{"DEMO-1", "DEMO-2", "DEMO-5"}, model: planner,
			prompts: []string{skill(agents.Skill("planner")), claudeMD}},
		"chat":  {many: []string{"chat-1", "chat-2", "chat-3"}, model: chat, prompts: []string{claudeMD, skill("task-new")}},
		"agent": {many: kittens},
		"shell": {many: []string{"b1", "b2", "b3"}},
		"coder": {many: kittens},
		"review": {many: []string{"review:1", "review:2", "review:3"}, model: reviewer,
			prompts: []string{agent(tracker.RoleReviewer)}},
		"rollout": {many: []string{"rollout:svc:prod:v1", "rollout:svc:prod:v2", "rollout:svc:stage:v1"}, model: rollout,
			prompts: []string{skill("rollout-check")}},
		tracker.RoleSteward: {prompts: []string{agent(tracker.RoleSteward), claudeMD}},
	}
}

// stages maps a role to the stepper stages of its steps, for the roles the registry draws with one.
func stages() map[string]string {
	reg := tracker.Reg()
	out := map[string]string{}

	for i := range reg.Roles {
		role := reg.Roles[i]
		if role.Stage == "" {
			continue
		}

		var list []string

		for _, s := range reg.Steps {
			if s.Role == role.Key && !slices.Contains(list, s.Stage) {
				list = append(list, s.Stage)
			}
		}

		out[role.Key] = strings.Join(list, " · ")
	}

	return out
}

// skillNames are the skills of root's .claude/skills, sorted.
func skillNames(root string) []string {
	entries, err := os.ReadDir(filepath.Join(root, ".claude", "skills"))
	if err != nil {
		return nil
	}

	var out []string

	for _, e := range entries {
		if _, serr := os.Stat(filepath.Join(root, ".claude", "skills", e.Name(), "SKILL.md")); serr == nil {
			out = append(out, e.Name())
		}
	}

	return out
}

// launch is what a chat with a starts with, nil for a role with no chat.
func (b *build) launch(a *agents.Agent) *ChatLaunch {
	browser := session.BrowserNone

	switch {
	case a.Name == roles.Chat:
		browser = session.BrowserCmux
	case a.Model == "" || len(a.Roles) == 0:
		return nil
	case session.AgentBrowser(b.root, a.Name):
		browser = session.BrowserCmux
	}

	p := b.models.AgentProfile(a.Name)

	mdl, err := p.Pick(tracker.Tier{})
	if err != nil {
		return nil
	}

	var files []string
	if p.Notes != "" {
		files = []string{p.Notes}
	}

	bound := p.Bound
	denied := p.Row(roles.Session).DenySkills

	return &ChatLaunch{
		Model: mdl.Model, Effort: mdl.Effort, MCP: mdl.MCP, Files: files, Browser: string(browser),
		Models:  slices.DeleteFunc(tracker.Models(), func(m string) bool { return bound.Clamp(tracker.Tier{Model: m}).Model != m }),
		Efforts: slices.DeleteFunc(tracker.EffortLevels(), func(e string) bool { return bound.Clamp(tracker.Tier{Effort: e}).Effort != e }),
		Skills:  slices.DeleteFunc(slices.Clone(b.skills), func(s string) bool { return slices.Contains(denied, s) }),
	}
}

// member is the row drawn as a Team member, with the model and prompts of its agent file or its extra.
func (b *build) member(a *agents.Agent) Member {
	m := Member{Role: a.Name, Kind: a.Kind, Nick: a.Nick, Name: a.Tool, Title: a.Title, What: a.What, Stage: b.stage[a.Name],
		Roles: a.Roles, Panels: a.Panels, Writes: a.Area != nil, Chat: b.launch(a)}
	e := b.ex[a.Name]
	m.Many = e.many

	var mdl session.Model

	switch {
	case e.model != nil:
		mdl = e.model(b.models)
	case a.Model != "":
		mdl = b.models.AgentProfile(a.Name).Model
	}

	m.Model, m.Effort = mdl.Model, mdl.Effort

	switch {
	case e.prompts != nil:
		m.Prompts = e.prompts
	case a.Model != "":
		m.Prompts = []string{agent(a.Name)}
	}

	return m
}

// areaDepts are the leaders, then every other agent, each in the registry's order.
func (b *build) areaDepts(areas area.Areas) (leaders, rest Dept) {
	leaders = Dept{ID: deptLeaders, Title: "Leaders",
		What: "Each runs one board: takes work by its intake, hands steps to the flow, answers hand-offs"}
	rest = Dept{ID: deptAreas, Title: "Area agents",
		What: "Each knows one part of patrol and runs on its own: on call, a deep pass by interval, an answer to a message"}

	for i := range areas {
		x := &areas[i]
		row := agents.Of(x.Agent)
		row.Title, row.What = cmp.Or(row.Title, x.Title), cmp.Or(row.What, strings.Join(x.Topics, ", "))
		m := b.member(&row)
		m.Role, m.Outputs = x.Agent, b.models.Roles().OutputsOf(x.Agent)

		if row.Department == deptLeaders {
			leaders.Members = append(leaders.Members, m)
		} else {
			rest.Members = append(rest.Members, m)
		}
	}

	return leaders, rest
}

// deptMembers are the members of the rows in department id, in the registry's order.
func (b *build) deptMembers(id string) []Member {
	var out []Member

	rows := agents.All()

	for i := range rows {
		if rows[i].Department == id {
			out = append(out, b.member(&rows[i]))
		}
	}

	return out
}

// Team is every department with the models the config gives; root is the repo root its chats launch from.
func Team(root string, models *session.Models, areas area.Areas) []Dept {
	b := &build{models: models, root: root, skills: skillNames(root), stage: stages(), ex: extras()}
	leaders, areaDept := b.areaDepts(areas)

	return []Dept{
		{ID: "you", Title: "You", What: "The one everyone waits for, eventually", Members: b.deptMembers("you")},
		{ID: "patrol", Title: "Patrol", What: "The loop that watches Jira, MRs, pipelines and deploys and launches every session",
			Members: b.deptMembers("patrol")},
		{ID: "tasks", Title: "Tasks", What: "One planner per Jira task up to its design; " + agents.Of(tracker.RoleForeman).Nick +
			" runs its parts through the flow", Members: b.deptMembers("tasks")},
		{ID: "reviews", Title: "Reviews", What: "Reviews of other people's MRs " + agents.Of(tracker.RoleInspector).Nick +
			"'s rules take", Members: b.deptMembers("reviews")},
		{ID: "rollouts", Title: "Deploys", What: "Deploys watched on stage and prod", Members: b.deptMembers("rollouts")},
		leaders,
		areaDept,
		{ID: tracker.RoleSteward, Title: "Issues",
			What: "The flow every issue, part and review runs: groom, plan, code, checks, review and design, then land or " +
				"ship",
			Members: b.deptMembers(tracker.RoleSteward)},
	}
}
