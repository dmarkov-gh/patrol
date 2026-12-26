package roster

import (
	"bytes"
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"patrol/internal/agents"
	"patrol/internal/area"
	"patrol/internal/repotest"
	"patrol/internal/session"
)

func members(t *testing.T) map[string]Member {
	t.Helper()

	out := map[string]Member{}

	for _, d := range Team(repotest.RootOf(".claude/agents", ".claude/skills"), session.NewModels().WithRoles(testRoles), area.Builtin()) {
		for i := range d.Members {
			m := d.Members[i]
			if _, dup := out[m.Role]; dup {
				t.Errorf("role %s twice", m.Role)
			}

			out[m.Role] = m
		}
	}

	return out
}

var update = flag.Bool("update", false, "rewrite testdata/team.golden.json")

// TestTeamGolden holds Team's output with every nick out of it, so the nicks script stays clean.
func TestTeamGolden(t *testing.T) {
	t.Parallel()

	team := Team(repotest.RootOf(".claude/agents", ".claude/skills"), session.NewModels().WithRoles(testRoles), area.Builtin())

	for i := range team {
		for _, role := range []string{"foreman", "inspector"} {
			team[i].What = strings.ReplaceAll(team[i].What, agents.Of(role).Nick, role)
		}

		for j := range team[i].Members {
			team[i].Members[j].Nick = ""

			if c := team[i].Members[j].Chat; c != nil {
				c.Skills = nil
			}
		}
	}

	got, err := json.MarshalIndent(team, "", "  ")
	if err != nil {
		t.Fatal(err)
	}

	got = append(got, '\n')
	path := filepath.Join("testdata", "team.golden.json")

	if *update {
		if err = os.WriteFile(path, got, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	if !bytes.Equal(got, want) {
		t.Errorf("Team differs from %s; rerun with -update to see the diff in git", path)
	}
}

func TestSkillsStayOutOfTheTeamGolden(t *testing.T) {
	t.Parallel()

	skilled := t.TempDir()
	dir := filepath.Join(skilled, ".claude", "skills", "extra")

	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), nil, 0o600); err != nil {
		t.Fatal(err)
	}

	listed := false
	cleared := func(root string) []byte {
		team := Team(root, session.NewModels().WithRoles(testRoles), area.Builtin())

		for i := range team {
			for j := range team[i].Members {
				if c := team[i].Members[j].Chat; c != nil {
					listed = listed || slices.Contains(c.Skills, "extra")
					c.Skills = nil
				}
			}
		}

		out, err := json.Marshal(team)
		if err != nil {
			t.Fatal(err)
		}

		return out
	}

	if !bytes.Equal(cleared(t.TempDir()), cleared(skilled)) {
		t.Error("a skill changes Team beyond Chat.Skills")
	}

	if !listed {
		t.Error("no Chat.Skills lists the skill")
	}
}

func TestPromptsExist(t *testing.T) {
	t.Parallel()

	for role, m := range members(t) {
		for _, p := range m.Prompts {
			if _, err := os.Stat(repotest.Path(p)); err != nil {
				t.Errorf("%s: %v", role, err)
			}
		}
	}
}

func TestEveryAgentHasARole(t *testing.T) {
	t.Parallel()

	all := members(t)

	for name, mdl := range session.NewModels().WithRoles(testRoles).Agents {
		m, ok := all[name]
		if !ok {
			t.Errorf("agent %s has no role", name)

			continue
		}

		if m.Model != mdl.Model.Model || m.Effort != mdl.Effort {
			t.Errorf("%s: %s %s, want %s %s", name, m.Model, m.Effort, mdl.Model.Model, mdl.Effort)
		}
	}
}

func TestTeamKinds(t *testing.T) {
	t.Parallel()

	all := members(t)

	for role, m := range all {
		if m.Kind == "" {
			t.Errorf("%s has no kind", role)
		}
	}

	for _, role := range []string{"review", "agent"} {
		if _, ok := all[role]; !ok {
			t.Errorf("%s is not on the team", role)
		}
	}
}

func TestMembersCarryTheirRegistryRow(t *testing.T) {
	t.Parallel()

	all := members(t)

	for _, row := range agents.All() {
		m, ok := all[row.Name]
		if !ok {
			continue
		}

		if !slices.Equal(m.Roles, row.Roles) || !slices.Equal(m.Panels, row.Panels) || m.Writes != (row.Area != nil) {
			t.Errorf("%s: roles %v panels %v writes %v, want %v %v %v",
				row.Name, m.Roles, m.Panels, m.Writes, row.Roles, row.Panels, row.Area != nil)
		}
	}

	if got := all["keeper"].Panels; len(got) != 0 {
		t.Errorf("keeper panels %v, want none", got)
	}

	if got := all["chat"].Roles; !slices.Equal(got, []string{agents.RoleChat}) {
		t.Errorf("chat roles %v, want chat", got)
	}

	if !all["renovator"].Writes || all["coder"].Writes {
		t.Errorf("writes: renovator %v, coder %v, want true and false", all["renovator"].Writes, all["coder"].Writes)
	}
}

func TestChatLaunch(t *testing.T) { //nolint:gocyclo // one scenario per member
	t.Parallel()

	all := members(t)

	chat := all["chat"].Chat
	if chat == nil || chat.Model != "sonnet" || chat.Browser != "cmux" || !slices.Equal(chat.Models, []string{"haiku", "sonnet", "opus", "fable"}) ||
		!slices.Equal(chat.Efforts, []string{"low", "medium", "high", "xhigh", "max"}) {
		t.Errorf("chat launch %+v", chat)
	}

	coder := all["coder"].Chat
	if coder == nil || !slices.Equal(coder.Models, []string{"sonnet", "opus"}) || !slices.Equal(coder.Efforts, []string{"low", "medium", "high"}) {
		t.Errorf("coder launch %+v, want the ladders of its bound", coder)
	}

	if d := all["designer"].Chat; d == nil || d.Browser != "cmux" || !slices.Contains(d.Files, "_work/team/designer/notes.md") {
		t.Errorf("designer launch %+v, want the cmux browser and its notes", d)
	}

	if k := all["keeper"].Chat; k == nil || k.Browser != "none" {
		t.Errorf("keeper launch %+v, want no browser", k)
	}

	if all["coder"].Chat.Files != nil {
		t.Errorf("a step agent has no notes file: %v", all["coder"].Chat.Files)
	}

	for role, m := range all {
		if m.Chat == nil {
			continue
		}

		if role != "chat" && agents.Of(role).Model == "" {
			t.Errorf("%s carries a chat launch without an agent file", role)
		}

		if slices.Contains(m.Chat.Skills, "deep-research") {
			t.Errorf("%s lists a denied skill", role)
		}
	}

	for _, role := range []string{"planner", "shell", "review", "deputy"} {
		if all[role].Chat != nil {
			t.Errorf("%s carries a chat launch", role)
		}
	}
}

func TestStages(t *testing.T) {
	t.Parallel()

	all := members(t)
	for role, want := range map[string]string{"designer": "mockup · design", "lead": "plan", "sage": "", "coder": "code"} {
		if got := all[role].Stage; got != want {
			t.Errorf("%s stage %q, want %q", role, got, want)
		}
	}
}
