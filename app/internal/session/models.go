package session

import (
	"cmp"
	"errors"
	"fmt"
	"regexp"
	"time"

	"go.yaml.in/yaml/v3"

	"patrol/internal/agents"
	"patrol/internal/roles"
	"patrol/internal/tracker"
)

type (
	// Config is the sessions section.
	Config struct {
		Planner     Model         `yaml:"planner"      doc:"the planner's model, effort and MCP servers"`
		Chat        Model         `yaml:"chat"         doc:"the model of new and research chats; an agent's chat takes its agent's"`
		Rollout     Model         `yaml:"rollout"      doc:"the rollout checks' model and effort"`
		ContextSave int           `yaml:"context_save" doc:"the context percent at which a planner saves its card and clears"`
		StepTimeout time.Duration `yaml:"step_timeout" doc:"a headless step that runs longer is killed"`
		ChecksIdle  time.Duration `yaml:"checks_idle"  doc:"a checks command that writes nothing for this long is killed"`
		StopTimeout time.Duration `yaml:"stop_timeout" doc:"how long a stop waits for a session to save"`

		StartWait      time.Duration `yaml:"start_wait"       doc:"how long starting a session waits for its workspace and tab"`
		StopWait       time.Duration `yaml:"stop_wait"        doc:"how long a stop waits for a claude to exit after its signal"`
		ChatCloseDelay time.Duration `yaml:"chat_close_delay" doc:"how long the turn that converted a chat may end before its workspace closes"`
		HandInWait     time.Duration `yaml:"hand_in_wait"     doc:"how long the headless run that hands in an ended chat's result may take"`
		AgentFresh     time.Duration `yaml:"agent_fresh"      doc:"how recently a subagent's log must have changed to count as running"`
		ClearAttempts  int           `yaml:"clear_attempts"   doc:"how many times a clear is typed before the session is left as it is"`
	}

	// Models are the claude model, and optional effort, each kind of session launches with.
	Models struct {
		Planner Model `yaml:"planner"`
		Chat    Model `yaml:"chat"`
		Rollout Model `yaml:"rollout"`
		// Agents are the model and effort of each .claude/agents agent, by name; TestAgentsFlagEveryAgent fails on a new file without one.
		Agents AgentModels `yaml:"agents"`

		roles *roles.Table
	}

	// Model is the claude model and effort of a session kind or agent.
	Model struct {
		Model  string   `yaml:"model"  doc:"the claude model"`
		Effort string   `yaml:"effort" doc:"the claude effort level"`
		MCP    []string `yaml:"mcp"    doc:"project .mcp.json servers added to the built-in set"`
	}

	// AgentModel adds the bound an issue's staffing picks within, and the area and leader Settings of the row.
	AgentModel struct {
		Model           `yaml:",inline"`
		agents.Settings `yaml:",inline"`

		Floor   tracker.Tier `yaml:"floor"   doc:"the lowest model and effort the staffing picks"`
		Ceiling tracker.Tier `yaml:"ceiling" doc:"the highest model and effort the staffing picks"`
		Landed  tracker.Tier `yaml:"landed"  doc:"the model and effort of a run on landed plan items only"`
	}

	// AgentModels decode over their defaults: an entry sets only the fields it names.
	AgentModels map[string]AgentModel
)

const (
	modelSonnet = "sonnet"
	modelHaiku  = "haiku"
	effMedium   = "medium"

	agentArchitect = "architect"
	agentCoder     = "coder"
	agentReviewer  = "reviewer"
)

var (
	ErrModels = errors.New("models config")
	flagValue = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._\[\]-]*$`)
)

// DefaultConfig is what the sessions section decodes over.
//
//nolint:mnd // the section's defaults
func DefaultConfig() *Config {
	return &Config{
		Planner:     Model{Model: modelOpus, Effort: effMedium},
		Chat:        Model{Model: modelSonnet, Effort: effMedium},
		Rollout:     Model{Model: modelHaiku, Effort: effMedium},
		ContextSave: 60, StepTimeout: time.Hour, ChecksIdle: 30 * time.Minute, StopTimeout: 5 * time.Minute,
		StartWait: 10 * time.Second, StopWait: 10 * time.Second, ChatCloseDelay: 5 * time.Second, HandInWait: 5 * time.Minute,
		AgentFresh: 15 * time.Minute, ClearAttempts: 3,
	}
}

func (c *Config) Validate() error {
	if c.ContextSave <= 0 || c.ContextSave > 100 || c.StepTimeout <= 0 || c.ChecksIdle <= 0 || c.StopTimeout <= 0 {
		return fmt.Errorf("%w: context_save must be 1 to 100, step_timeout, checks_idle and stop_timeout above 0", ErrModels)
	}

	if err := c.validateWaits(); err != nil {
		return err
	}

	return (&Models{Planner: c.Planner, Chat: c.Chat, Rollout: c.Rollout, Agents: DefaultAgents()}).Validate()
}

// Models are c's models with am.
func (c *Config) Models(am AgentModels) *Models {
	return &Models{Planner: c.Planner, Chat: c.Chat, Rollout: c.Rollout, Agents: am}
}

// validateWaits refuses a wait, a delay or an attempt count that is not above 0.
func (c *Config) validateWaits() error {
	if c.StartWait <= 0 || c.StopWait <= 0 || c.ChatCloseDelay <= 0 || c.HandInWait <= 0 || c.AgentFresh <= 0 || c.ClearAttempts <= 0 {
		return fmt.Errorf("%w: start_wait, stop_wait, chat_close_delay, hand_in_wait, agent_fresh and clear_attempts above 0", ErrModels)
	}

	return nil
}

// NewModels are the default models.
func NewModels() *Models { return DefaultConfig().Models(DefaultAgents()) }

// WithRoles sets the grant table the profiles read, and returns m; a nil m stays nil.
func (m *Models) WithRoles(tb *roles.Table) *Models {
	if m != nil {
		m.roles = tb
	}

	return m
}

// Roles is the grant table the profiles read.
func (m *Models) Roles() *roles.Table { return m.roles }

// DefaultAgents is what the agents section decodes over: the registry's rows with a model.
func DefaultAgents() AgentModels {
	out := AgentModels{}

	rows := agents.All()

	for i := range rows {
		r := &rows[i]
		if r.Model == "" {
			continue
		}

		out[r.Name] = AgentModel{Model: Model{Model: r.Model, Effort: r.Effort, MCP: r.MCP},
			Floor:   tracker.Tier{Model: r.Floor.Model, Effort: r.Floor.Effort},
			Ceiling: tracker.Tier{Model: r.Ceiling.Model, Effort: r.Ceiling.Effort},
			Landed:  tracker.Tier{Model: r.Landed.Model, Effort: r.Landed.Effort}}
	}

	return out
}

func (a *AgentModels) UnmarshalYAML(n *yaml.Node) error {
	var raw map[string]AgentModel
	if err := n.Decode(&raw); err != nil {
		return fmt.Errorf("%w: agents: %w", ErrModels, err)
	}

	if *a == nil {
		*a = AgentModels{}
	}

	for name := range raw {
		v, cur := raw[name], (*a)[name]
		t := overTier(tracker.Tier{Model: cur.Model.Model, Effort: cur.Effort}, tracker.Tier{Model: v.Model.Model, Effort: v.Effort})
		cur.Model.Model, cur.Effort = t.Model, t.Effort

		if v.MCP != nil {
			cur.MCP = v.MCP
		}

		cur.Floor = overTier(cur.Floor, v.Floor)
		cur.Ceiling = overTier(cur.Ceiling, v.Ceiling)
		cur.Landed = overTier(cur.Landed, v.Landed)
		cur.Settings = v.Settings
		(*a)[name] = cur
	}

	return nil
}

// Settings are the area and leader keys of the rows that name any, by agent.
func (a AgentModels) Settings() map[string]agents.Settings {
	out := make(map[string]agents.Settings, len(a))

	for name := range a {
		out[name] = a[name].Settings
	}

	return out
}

// checkBound says what is wrong with the bound, or with the default outside it.
func (a *AgentModel) checkBound() error {
	b := tracker.Bound{Floor: a.Floor, Ceiling: a.Ceiling}
	if err := b.Check(); err != nil {
		return err
	}

	if !b.Holds(tracker.Tier{Model: a.Model.Model, Effort: a.Effort}) {
		return fmt.Errorf("%w: %s %s is outside %s", tracker.ErrInvalid, a.Model.Model, a.Effort, b)
	}

	return nil
}

func (m *Models) Validate() error {
	all := map[string]Model{"planner": m.Planner, "chat": m.Chat, "rollout": m.Rollout}
	// yaml.v3 skips UnmarshalYAML for an empty `agents:`, leaving nil.
	if m.Agents == nil {
		m.Agents = DefaultAgents()
	}

	if err := m.Agents.Validate(); err != nil {
		return err
	}

	for name, v := range all {
		if !flagValue.MatchString(v.Model) || v.Effort != "" && !flagValue.MatchString(v.Effort) {
			return fmt.Errorf("%w: %s: model %q, effort %q", ErrModels, name, v.Model, v.Effort)
		}

		if err := checkMCP(name, v.MCP); err != nil {
			return err
		}
	}

	return nil
}

// checkMCP refuses a server name that cannot sit in a flag value; path is the config key of the section.
func checkMCP(path string, servers []string) error {
	for _, s := range servers {
		if !flagValue.MatchString(s) {
			return fmt.Errorf("%w: %s.mcp: server %q", ErrModels, path, s)
		}
	}

	return nil
}

func (a AgentModels) Validate() error {
	known := DefaultAgents()

	for name := range a {
		v := a[name]
		if _, ok := known[name]; !ok {
			return fmt.Errorf("%w: team.agents.%s: no such agent", ErrModels, name)
		}

		if err := v.checkBound(); err != nil {
			return fmt.Errorf("%w: agents.%s: %w", ErrModels, name, err)
		}

		if !flagValue.MatchString(v.Model.Model) || v.Effort != "" && !flagValue.MatchString(v.Effort) {
			return fmt.Errorf("%w: agents.%s: model %q, effort %q", ErrModels, name, v.Model.Model, v.Effort)
		}

		if l := v.Landed; l.Model != "" && !flagValue.MatchString(l.Model) || l.Effort != "" && !flagValue.MatchString(l.Effort) {
			return fmt.Errorf("%w: agents.%s.landed: model %q, effort %q", ErrModels, name, l.Model, l.Effort)
		}

		if err := checkMCP("agents."+name, v.MCP); err != nil {
			return err
		}
	}

	return nil
}

// Bounds are the bounds of the staffed roles' agents.
func (m *Models) Bounds() tracker.Bounds {
	b := tracker.Bounds{}

	for role, agent := range map[string]string{tracker.RoleArchitect: agentArchitect, tracker.RoleCoder: agentCoder,
		tracker.RoleReviewer: agentReviewer} {
		b[role] = m.AgentProfile(agent).Bound
	}

	return b
}

// With is m with t's set model and effort over its own.
func (m Model) With(t tracker.Tier) Model {
	m.Model, m.Effort = cmp.Or(t.Model, m.Model), cmp.Or(t.Effort, m.Effort)

	return m
}

func overTier(cur, v tracker.Tier) tracker.Tier {
	return tracker.Tier{Model: cmp.Or(v.Model, cur.Model), Effort: cmp.Or(v.Effort, cur.Effort)}
}
