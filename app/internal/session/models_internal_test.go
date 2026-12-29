package session

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"patrol/internal/config"
	"patrol/internal/tracker"
)

func TestModels(t *testing.T) {
	t.Parallel()

	y := &config.YAML{Strict: true, Data: []byte("app:\n  models: {planner: {model: opus, effort: high}}\n")}

	m, err := config.ReadOptional(y, "app:models", testModels())
	if err != nil {
		t.Fatal(err)
	}

	if m.Planner.Model != modelOpus || m.Planner.Effort != "high" {
		t.Errorf("planner %+v", m.Planner)
	}

	bad := &config.YAML{Data: []byte("app:\n  models: {chat: {model: 'opus; rm'}}\n")}
	if _, err = config.ReadOptional(bad, "app:models", testModels()); err == nil {
		t.Error("a model with a space passed")
	}
}

func TestAgentModels(t *testing.T) {
	t.Parallel()

	m, err := config.ReadOptional(&config.YAML{Data: []byte("app:\n  models: {}\n")}, "app:models", testModels())
	if err != nil {
		t.Fatal(err)
	}

	agents := map[string]Model{"architect": {Model: "opus", Effort: "high"}, "reviewer": {Model: "sonnet", Effort: "high"},
		"designer": {Model: "sonnet", Effort: "medium"}, "lead": {Model: "sonnet", Effort: "medium"},
		"coder": {Model: "sonnet", Effort: "medium"}, "editor": {Model: "sonnet", Effort: "medium"},
		"sage": {Model: "fable", Effort: "high"}, "planner": {Model: "opus", Effort: "medium"},
		"deputy": {Model: "opus", Effort: "medium"},
		"chat":   {Model: "sonnet", Effort: "medium"}, "rollout": {Model: "haiku", Effort: "medium"}}
	for name, want := range agents {
		if got := m.AgentProfile(name).Model; !reflect.DeepEqual(got, want) {
			t.Errorf("agent %s: %v, want %v", name, got, want)
		}
	}
}

func TestModelsAgentsOverride(t *testing.T) {
	t.Parallel()

	y := &config.YAML{Data: []byte("app:\n  models:\n    agents: {lead: {effort: high}, coder: {model: opus}}\n")}

	m, err := config.ReadOptional(y, "app:models", testModels())
	if err != nil {
		t.Fatal(err)
	}

	if got := m.AgentProfile("lead").Model; !reflect.DeepEqual(got, Model{Model: "sonnet", Effort: "high"}) {
		t.Errorf("lead %v", got)
	}

	if got := m.AgentProfile("coder").Model; !reflect.DeepEqual(got, Model{Model: "opus", Effort: "medium"}) {
		t.Errorf("coder %v", got)
	}

	if got := m.AgentProfile("sage").Model; !reflect.DeepEqual(got, Model{Model: "fable", Effort: "high"}) {
		t.Errorf("sage %v", got)
	}

	bad := &config.YAML{Data: []byte("app:\n  models:\n    agents: {lead: {model: 'a b'}}\n")}
	if _, err = config.ReadOptional(bad, "app:models", testModels()); err == nil {
		t.Error("a bad agent model passed")
	}

	landed := &config.YAML{Data: []byte("app:\n  models:\n    agents: {renovator: {landed: {effort: low}}}\n")}

	l, err := config.ReadOptional(landed, "app:models", testModels())
	if err != nil {
		t.Fatal(err)
	}

	if got := l.Agents["renovator"].Landed; got != (tracker.Tier{Model: "sonnet", Effort: "low"}) {
		t.Errorf("renovator landed %v", got)
	}

	badLanded := &config.YAML{Data: []byte("app:\n  models:\n    agents: {renovator: {landed: {model: 'a b'}}}\n")}
	if _, err = config.ReadOptional(badLanded, "app:models", testModels()); err == nil {
		t.Error("a bad landed model passed")
	}

	typo := &config.YAML{Data: []byte("app:\n  models:\n    agents: {leed: {effort: high}}\n")}
	if _, err = config.ReadOptional(typo, "app:models", testModels()); err == nil {
		t.Error("an unknown agent passed")
	}

	empty, err := config.ReadOptional(&config.YAML{Data: []byte("app:\n  models:\n    agents:\n")}, "app:models", testModels())
	if err != nil {
		t.Fatal(err)
	}

	if got := empty.AgentProfile("sage").Model; !reflect.DeepEqual(got, Model{Model: "fable", Effort: "high"}) {
		t.Errorf("empty agents wiped the defaults: sage %v", got)
	}
}

func TestDefaultBounds(t *testing.T) {
	t.Parallel()

	staffed := tracker.Bound{Floor: tracker.Tier{Model: "sonnet", Effort: "medium"}, Ceiling: tracker.Tier{Model: "opus", Effort: "high"}}
	want := tracker.Bounds{tracker.RoleArchitect: staffed, tracker.RoleReviewer: staffed,
		tracker.RoleCoder: {Floor: tracker.Tier{Model: "sonnet", Effort: "low"}, Ceiling: tracker.Tier{Model: "opus", Effort: "high"}}}

	if got := testModels().Bounds(); !reflect.DeepEqual(got, want) {
		t.Errorf("bounds %+v, want %+v", got, want)
	}
}

func TestModelsAgentBounds(t *testing.T) {
	t.Parallel()

	y := &config.YAML{Data: []byte("app:\n  models:\n    agents: {coder: {effort: high, ceiling: {model: fable}}}\n")}

	m, err := config.ReadOptional(y, "app:models", testModels())
	if err != nil {
		t.Fatal(err)
	}

	want := tracker.Bound{Floor: tracker.Tier{Model: "sonnet", Effort: "low"}, Ceiling: tracker.Tier{Model: "fable", Effort: "high"}}
	if got := m.Bounds()[tracker.RoleCoder]; got != want {
		t.Errorf("coder bound %+v, want %+v", got, want)
	}

	for _, bad := range []string{
		"{coder: {floor: {model: opus}, ceiling: {model: sonnet}}}",
		"{coder: {ceiling: {effort: huge}}}",
		"{reviewer: {model: haiku}}",
	} {
		y := &config.YAML{Data: []byte("app:\n  models:\n    agents: " + bad + "\n")}
		if _, err := config.ReadOptional(y, "app:models", testModels()); err == nil {
			t.Errorf("%s passed", bad)
		}
	}
}

func TestAgentProfilePick(t *testing.T) {
	t.Parallel()

	m := testModels()
	m.Chat.MCP = []string{"srv"}
	designer := m.Agents["designer"]
	designer.MCP = []string{"y"}
	m.Agents["designer"] = designer
	m.Agents["coder"] = AgentModel{Model: Model{Model: "opus", Effort: "low"},
		Floor: tracker.Tier{Model: "sonnet", Effort: "low"}, Ceiling: tracker.Tier{Model: "opus", Effort: "high"}}

	for _, c := range []struct {
		name, agent string
		pick        tracker.Tier
		want        Model
		bad         bool
	}{
		{name: "empty pick", agent: "chat", want: Model{Model: "sonnet", Effort: "medium", MCP: []string{"srv"}}},
		{name: "pick over default", agent: "chat", pick: tracker.Tier{Model: "opus", Effort: "max"}, want: Model{Model: "opus", Effort: "max", MCP: []string{"srv"}}},
		{name: "effort only", agent: "chat", pick: tracker.Tier{Effort: "low"}, want: Model{Model: "sonnet", Effort: "low", MCP: []string{"srv"}}},
		{name: "inside the bound", agent: "coder", pick: tracker.Tier{Model: "sonnet", Effort: "high"},
			want: Model{Model: "sonnet", Effort: "high"}},
		{name: "agent default", agent: "coder", want: Model{Model: "opus", Effort: "low"}},
		{name: "reviewer has no mcp", agent: "reviewer", want: Model{Model: "sonnet", Effort: "high"}},
		{name: "designer takes its own mcp", agent: "designer", want: Model{Model: "sonnet", Effort: "medium", MCP: []string{"y"}}},
		{name: "above the ceiling", agent: "coder", pick: tracker.Tier{Model: "fable"}, bad: true},
		{name: "below the floor", agent: "coder", pick: tracker.Tier{Model: "haiku"}, bad: true},
		{name: "effort above", agent: "coder", pick: tracker.Tier{Effort: "max"}, bad: true},
		{name: "off the ladder", agent: "chat", pick: tracker.Tier{Model: "gpt"}, bad: true},
		{name: "effort off the ladder", agent: "chat", pick: tracker.Tier{Effort: "huge"}, bad: true},
		{name: "unknown agent is open", agent: "nobody", pick: tracker.Tier{Model: "fable"}, want: Model{Model: "fable"}},
	} {
		p := m.AgentProfile(c.agent)

		got, err := p.Pick(c.pick)
		if c.bad {
			if !errors.Is(err, ErrModels) {
				t.Errorf("%s: err %v, want ErrModels", c.name, err)
			}

			continue
		}

		if err != nil || !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: got %+v, %v; want %+v", c.name, got, err, c.want)
		}
	}

	if got := m.Chat; got.Model != "sonnet" {
		t.Errorf("Pick changed the default: %+v", got)
	}
}

func TestModelsMCPKey(t *testing.T) {
	t.Parallel()

	data := "app:\n  models:\n    planner: {mcp: [jira]}\n    chat: {model: opus, mcp: [jira, docs]}\n    rollout: {mcp: [jira]}\n" +
		"    agents: {coder: {effort: high, mcp: [docs]}}\n"

	m, err := config.ReadOptional(&config.YAML{Strict: true, Data: []byte(data)}, "app:models", testModels())
	if err != nil {
		t.Fatal(err)
	}

	for name, c := range map[string]struct {
		got  Model
		want Model
	}{
		"planner": {m.Planner, Model{Model: "opus", Effort: "medium", MCP: []string{"jira"}}},
		"chat":    {m.Chat, Model{Model: "opus", Effort: "medium", MCP: []string{"jira", "docs"}}},
		"rollout": {m.Rollout, Model{Model: "haiku", Effort: "medium", MCP: []string{"jira"}}},
		"coder":   {m.AgentProfile("coder").Model, Model{Model: "sonnet", Effort: "high", MCP: []string{"docs"}}},
		"lead":    {m.AgentProfile("lead").Model, Model{Model: "sonnet", Effort: "medium"}},
	} {
		if !reflect.DeepEqual(c.got, c.want) {
			t.Errorf("%s %+v, want %+v", name, c.got, c.want)
		}
	}
}

func TestModelsMCPRefusesBadName(t *testing.T) {
	t.Parallel()

	for _, bad := range []string{"planner: {mcp: ['a b']}", "agents: {lead: {mcp: ['a b']}}"} {
		y := &config.YAML{Data: []byte("app:\n  models:\n    " + bad + "\n")}
		if _, err := config.ReadOptional(y, "app:models", testModels()); err == nil || !strings.Contains(err.Error(), "mcp") {
			t.Errorf("%s passed", bad)
		}
	}
}

func TestModelsChatKey(t *testing.T) {
	t.Parallel()

	m, err := config.ReadOptional(&config.YAML{Strict: true, Data: []byte("app:\n  models: {chat: {model: opus}}\n")}, "app:models", testModels())
	if err != nil {
		t.Fatal(err)
	}

	if m.Chat.Model != modelOpus || m.Chat.Effort != "medium" {
		t.Errorf("chat %+v", m.Chat)
	}

	if _, err = config.ReadOptional(&config.YAML{Strict: true, Data: []byte("app:\n  models: {scratch: {model: opus}}\n")}, "app:models", testModels()); err == nil {
		t.Error("models.scratch was accepted")
	}
}
