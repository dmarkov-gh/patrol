package session

import (
	"encoding/json"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"patrol/internal/repotest"
	"patrol/internal/roles"
	"patrol/internal/sandboxset"
)

func TestRoleSettingsDenySkills(t *testing.T) {
	t.Parallel()

	const in = `{"permissions":{"deny":["Edit(/x/**)","Skill(loop)"]},"skillOverrides":{"other":"user-invocable-only"},` +
		`"sandbox":{"enabled":true}}`

	for _, role := range []string{roles.Planner, roles.Chat, roles.ResearchChat} {
		out, err := roleSettings(testRoles, in, role, roles.Session)
		if err != nil {
			t.Fatal(err)
		}

		checkDenySkills(t, role, out)
	}
}

func checkDenySkills(t *testing.T, role, out string) {
	t.Helper()

	denied := testRoles.For(role, roles.Session).DenySkills

	var doc struct {
		Permissions struct {
			Deny []string `json:"deny"`
		} `json:"permissions"`
		Overrides map[string]string `json:"skillOverrides"` //nolint:tagliatelle // Claude Code's key
		Sandbox   map[string]any    `json:"sandbox"`
	}

	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatal(err)
	}

	// The input's Edit rule stays, its Skill(loop) is not repeated and task-start gets neither entry.
	wantDeny := make([]string, 1, len(denied)+1)
	wantDeny[0] = "Edit(/x/**)"
	wantOver := map[string]string{"other": "user-invocable-only"}

	for _, name := range denied {
		wantDeny = append(wantDeny, "Skill("+name+")")
		wantOver[name] = "off"
	}

	slices.Sort(wantDeny)
	slices.Sort(doc.Permissions.Deny)

	if !slices.Equal(doc.Permissions.Deny, wantDeny) || !maps.Equal(doc.Overrides, wantOver) ||
		doc.Sandbox["enabled"] != true {
		t.Errorf("%s: settings %s", role, out)
	}
}

func TestRoleSettingsOtherRows(t *testing.T) {
	t.Parallel()

	bare, err := roleSettings(testRoles, `{}`, roles.Planner, roles.Session)
	if err != nil || !strings.Contains(bare, `"Skill(loop)"`) {
		t.Errorf("no permissions: %s, %v", bare, err)
	}

	const in = `{"permissions":{"deny":["Edit(/x/**)"]}}`

	for _, c := range []struct {
		role string
		kind roles.Kind
	}{{"coder", roles.Step}, {roles.Rollout, roles.Session}} {
		if got, err := roleSettings(testRoles, in, c.role, c.kind); err != nil || got != in {
			t.Errorf("%s: %s, %v", c.role, got, err)
		} else if strings.Contains(got, "skillOverrides") {
			t.Errorf("%s: skillOverrides added: %s", c.role, got)
		}
	}
}

func frontmatterTools(t *testing.T, agent string) []string {
	t.Helper()

	def, err := agentDef(filepath.Join(repotest.Path(".claude", "agents"), agent+".md"))
	if err != nil {
		t.Fatal(err)
	}

	var tools []string

	switch v := def["tools"].(type) {
	case []string:
		tools = v
	case []any:
		for _, e := range v {
			if s, ok := e.(string); ok {
				tools = append(tools, s)
			}
		}
	}

	return tools
}

func TestRoleStepKeepsFrontmatterTools(t *testing.T) {
	t.Parallel()

	for _, agent := range testRoles.AgentNames() {
		tools := frontmatterTools(t, agent)

		for _, d := range testRoles.For(agent, roles.Step).Drop {
			if slices.Contains(tools, d) {
				t.Errorf("%s: step drops %s, which its frontmatter tools list", agent, d)
			}
		}
	}
}

func TestAreaDropsFollowWrites(t *testing.T) {
	t.Parallel()

	for _, agent := range testRoles.AgentNames() {
		drop := testRoles.For(agent, roles.Area).Drop
		writes := sandboxset.Writes("area:"+agent+":1") != ""

		if writes && (slices.Contains(drop, "Edit") || slices.Contains(drop, "Write")) {
			t.Errorf("%s: area run writes but drops %v", agent, drop)
		}

		if got := testRoles.For(agent, roles.Ask).Drop; !slices.Contains(got, "Edit") || !slices.Contains(got, "Write") {
			t.Errorf("%s: expert launch keeps Edit or Write: %v", agent, got)
		}
	}

	for _, agent := range []string{"steward", "designer"} {
		if tools := frontmatterTools(t, agent); slices.Contains(tools, "Edit") || slices.Contains(tools, "Write") {
			t.Errorf("%s: frontmatter lists %v", agent, tools)
		}
	}
}
