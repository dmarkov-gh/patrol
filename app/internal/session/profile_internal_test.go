package session

import (
	"encoding/json"
	"flag"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"patrol/internal/config"
	"patrol/internal/roles"
	"patrol/internal/tracker"
)

var update = flag.Bool("update", false, "rewrite testdata/profiles.golden.json")

const profilesGolden = "testdata/profiles.golden.json"

type (
	goldenProfile struct {
		Prompt  string                     `json:"prompt"`
		Notes   string                     `json:"notes"`
		Model   string                     `json:"model"`
		Effort  string                     `json:"effort"`
		MCP     []string                   `json:"mcp"`
		Floor   tracker.Tier               `json:"floor"`
		Ceiling tracker.Tier               `json:"ceiling"`
		Causes  []roles.Kind               `json:"causes"`
		Rows    map[roles.Kind]goldenCause `json:"rows"`
	}

	goldenCause struct {
		Plugins    []string `json:"plugins"`
		Skills     []string `json:"skills"`
		DenySkills []string `json:"deny_skills"`
		Drop       []string `json:"drop"`
	}
)

func profilesOf(m *Models) map[string]goldenProfile {
	out := map[string]goldenProfile{}

	for _, name := range slices.Concat(testRoles.AgentNames(), testRoles.SessionRoles()) {
		p := m.AgentProfile(name)
		g := goldenProfile{Prompt: p.Prompt, Notes: p.Notes, Model: p.Model.Model, Effort: p.Model.Effort, MCP: p.Model.MCP,
			Floor: p.Bound.Floor, Ceiling: p.Bound.Ceiling, Causes: p.Causes, Rows: map[roles.Kind]goldenCause{}}

		for _, c := range p.Causes {
			r := p.Row(c)
			g.Rows[c] = goldenCause{Plugins: r.Plugins, Skills: r.Skills, DenySkills: r.DenySkills, Drop: r.Drop}
		}

		out[name] = g
	}

	return out
}

func TestAgentProfilesGolden(t *testing.T) {
	t.Parallel()

	got := profilesOf(testModels())

	if *update {
		raw, err := json.MarshalIndent(got, "", "  ")
		if err != nil {
			t.Fatal(err)
		}

		if err = os.WriteFile(filepath.FromSlash(profilesGolden), append(raw, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	raw, err := os.ReadFile(filepath.FromSlash(profilesGolden))
	if err != nil {
		t.Fatal(err)
	}

	var golden map[string]goldenProfile
	if err = json.Unmarshal(raw, &golden); err != nil {
		t.Fatal(err)
	}

	for _, name := range slices.Sorted(maps.Keys(got)) {
		want, ok := golden[name]
		if !ok {
			t.Errorf("%s has no golden profile; rerun with -update", name)

			continue
		}

		if !reflect.DeepEqual(got[name], want) {
			t.Errorf("%s profile %+v, golden %+v", name, got[name], want)
		}
	}

	for name := range golden {
		if _, ok := got[name]; !ok {
			t.Errorf("golden profile %s names no agent or session role", name)
		}
	}
}

func TestAgentProfileOverride(t *testing.T) {
	t.Parallel()

	y := &config.YAML{Data: []byte("app:\n  models:\n    agents: {coder: {model: opus, effort: high, mcp: [docs], " +
		"floor: {model: sonnet, effort: medium}, ceiling: {model: opus, effort: max}}}\n")}

	m, err := config.ReadOptional(y, "app:models", testModels())
	if err != nil {
		t.Fatal(err)
	}

	got, base := m.AgentProfile("coder"), testModels().AgentProfile("coder")
	want := Model{Model: "opus", Effort: "high", MCP: []string{"docs"}}
	bound := tracker.Bound{Floor: tracker.Tier{Model: "sonnet", Effort: "medium"}, Ceiling: tracker.Tier{Model: "opus", Effort: "max"}}

	if !reflect.DeepEqual(got.Model, want) || got.Bound != bound {
		t.Errorf("coder profile %+v, want %+v within %v", got, want, bound)
	}

	for _, c := range got.Causes {
		if !reflect.DeepEqual(got.Row(c), base.Row(c)) {
			t.Errorf("config changed the coder's %s row", c)
		}
	}
}

func TestAgentProfileOf(t *testing.T) {
	t.Parallel()

	m := testModels()

	for session, want := range map[string]string{
		"item:3:coder:7":        "coder",
		"ask:sage:5":            "sage",
		"area:steward:2":        "steward",
		"chat-agent-renovator":  "renovator",
		"chat-review-4":         agentReviewer,
		"chat-0102-1504":        roles.Chat,
		"chat-DEMO-1":           roles.ResearchChat,
		"DEMO-1":                roles.Planner,
		"rollout:svc:prod:v1:x": roles.Rollout,
	} {
		if got := m.AgentProfileOf(session); !reflect.DeepEqual(got, m.AgentProfile(want)) {
			t.Errorf("%s runs on %s, want %s", session, got.Name, want)
		}
	}

	if m.AgentProfileOf("chat-DEMO-1").Model.Model != m.Chat.Model {
		t.Error("a research chat does not take sessions.chat")
	}

	if got := m.AgentProfile("nobody").Causes; got != nil {
		t.Errorf("an unknown name runs in %v", got)
	}
}
