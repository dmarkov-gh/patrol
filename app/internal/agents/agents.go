// Package agents is the one registry of an agent: what the page, the Team, the agents and the models read of it. It
// imports no patrol package.
package agents

import (
	"bytes"
	_ "embed"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"go.yaml.in/yaml/v3"
)

// The brief selectors an agent run reads, and the panels its page shows.
const (
	RulesDesigner  = "designer"
	RulesRenovator = "renovator"

	BriefDesign  = "design"
	BriefLanded  = "landed"
	BriefQuality = "quality"

	DocArchitecture = "architecture"
	DocSessions     = "sessions"
	DocVocabulary   = "vocabulary"

	PanelKit      = "kit"
	PanelDocs     = "docs"
	PanelSecurity = "security"
	PanelUsage    = "usage"
	PanelHunt     = "hunt"
	PanelClasses  = "classes"

	RoleStep    = "step"
	RoleExpert  = "expert"
	RoleArea    = "area"
	RoleLeader  = "leader"
	RolePlanner = "planner"
	RoleChat    = "chat"
)

type (
	// Tier is a claude model and effort.
	Tier struct {
		Model  string `yaml:"model"`
		Effort string `yaml:"effort"`
	}

	// Brief picks the area run's prompt: Rules the rule set, Deep the deep-pass sections in order, Docs the docs it names.
	Brief struct {
		Rules string   `yaml:"rules"`
		Deep  []string `yaml:"deep"`
		Docs  []string `yaml:"docs"`
	}

	// Area is the built-in area of an agent: Title is the agent's, apart from the member's.
	Area struct {
		Title  string   `yaml:"title"`
		Topics []string `yaml:"topics"`
		Scope  string   `yaml:"scope"`
		Paths  []string `yaml:"paths"`
	}

	JobOverride struct {
		Every   *time.Duration `yaml:"every,omitempty"   doc:"the job's interval"`
		Timeout *time.Duration `yaml:"timeout,omitempty" doc:"how long a run of the job may take"`
	}

	// Settings are the keys of an agent's config row for its area role; nil keeps the built-in.
	Settings struct {
		Deep          *time.Duration         `yaml:"deep,omitempty"          doc:"the deep pass interval; 0s turns it off"`
		Jobs          map[string]JobOverride `yaml:"jobs,omitempty"          doc:"the agent's jobs by name"`
		Subscriptions *bool                  `yaml:"subscriptions,omitempty" doc:"false drops the agent's standing subscriptions"`
	}

	// Agent is a row: Nick is the page's display name, Kind the critter drawn, Tool the tool a duty critter carries,
	// Department the Team heading, Roles its Role* parts. A Model marks a .claude/agents agent; Landed is the tier of its
	// message run that holds only landed plan items.
	Agent struct {
		Name       string   `yaml:"name"`
		Nick       string   `yaml:"nick"`
		Kind       string   `yaml:"kind"`
		Tool       string   `yaml:"tool"`
		Department string   `yaml:"department"`
		Title      string   `yaml:"title"`
		What       string   `yaml:"what"`
		Model      string   `yaml:"model"`
		Effort     string   `yaml:"effort"`
		Skill      string   `yaml:"skill"`
		Floor      Tier     `yaml:"floor"`
		Ceiling    Tier     `yaml:"ceiling"`
		Landed     Tier     `yaml:"landed"`
		MCP        []string `yaml:"mcp"`
		Panels     []string `yaml:"panels"`
		Brief      Brief    `yaml:"brief"`
		Roles      []string `yaml:"roles"`
		Area       *Area    `yaml:"area"`

		Subscriptions *bool `yaml:"subscriptions"`
	}

	table struct {
		Agents []Agent           `yaml:"agents"`
		Moved  map[string]string `yaml:"moved"`
	}
)

//go:embed agents.yml
var source []byte

var load = sync.OnceValue(func() table { //nolint:gochecknoglobals // the embedded agents.yml, a constant parsed once
	t, err := parse(source)
	if err != nil {
		panic("agents: agents.yml: " + err.Error())
	}

	return t
})

var (
	errNoName   = errors.New("row has no name")
	errDupName  = errors.New("duplicate name")
	errNoKind   = errors.New("row has no kind")
	errNoDept   = errors.New("row has no department")
	errNoTitle  = errors.New("row has neither a title nor an area")
	errDupNick  = errors.New("duplicate nick")
	errAreaNick = errors.New("area row has no nick")
	errMovedKey = errors.New("moved key is no nick")
	errUnknown  = errors.New("unknown value")
	errNoArea   = errors.New("subscriptions belong to a row with an area")
)

// SetsArea says the settings tune an agent: its deep pass, jobs or subscriptions.
func (s *Settings) SetsArea() bool { return s.Deep != nil || len(s.Jobs) > 0 || s.Subscriptions != nil }

func parse(data []byte) (table, error) {
	var t table

	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)

	if err := dec.Decode(&t); err != nil {
		return table{}, fmt.Errorf("decode: %w", err)
	}

	names := map[string]bool{}
	nicks := map[string]string{}

	for i := range t.Agents {
		a := &t.Agents[i]

		if err := a.check(); err != nil {
			return table{}, err
		}

		if names[a.Name] {
			return table{}, fmt.Errorf("%s: %w", a.Name, errDupName)
		}

		names[a.Name] = true

		if a.Nick == "" {
			continue
		}

		low := strings.ToLower(a.Nick)
		if other, dup := nicks[low]; dup {
			return table{}, fmt.Errorf("%s and %s: %w", other, a.Name, errDupNick)
		}

		nicks[low] = a.Name
	}

	for old := range t.Moved {
		if _, ok := nicks[old]; !ok {
			return table{}, fmt.Errorf("moved %s: %w", old, errMovedKey)
		}
	}

	return t, nil
}

func (a *Agent) check() error {
	switch {
	case a.Name == "":
		return errNoName
	case a.Kind == "":
		return fmt.Errorf("%s: %w", a.Name, errNoKind)
	case a.Department == "":
		return fmt.Errorf("%s: %w", a.Name, errNoDept)
	case a.Title == "" && a.Area == nil:
		return fmt.Errorf("%s: %w", a.Name, errNoTitle)
	case a.Area != nil && a.Nick == "":
		return fmt.Errorf("%s: %w", a.Name, errAreaNick)
	}

	return a.checkValues()
}

func (a *Agent) checkValues() error {
	var errs []error

	if a.Area == nil && a.Subscriptions != nil {
		errs = append(errs, fmt.Errorf("%s: %w", a.Name, errNoArea))
	}

	for what, v := range map[string]struct{ got, allowed []string }{
		"panel":       {a.Panels, []string{PanelKit, PanelDocs, PanelSecurity, PanelUsage, PanelHunt, PanelClasses}},
		"role":        {a.Roles, []string{RoleStep, RoleExpert, RoleArea, RoleLeader, RolePlanner, RoleChat}},
		"brief rules": {nonEmpty(a.Brief.Rules), []string{RulesDesigner, RulesRenovator}},
		"brief deep":  {a.Brief.Deep, []string{BriefDesign, BriefLanded, BriefQuality}},
		"brief docs":  {a.Brief.Docs, Docs()},
	} {
		for _, g := range v.got {
			if !slices.Contains(v.allowed, g) {
				errs = append(errs, fmt.Errorf("%s: %s %q: %w", a.Name, what, g, errUnknown))
			}
		}
	}

	return errors.Join(errs...)
}

func nonEmpty(s string) []string {
	if s == "" {
		return nil
	}

	return []string{s}
}

// Docs are the names of the docs a brief may name.
func Docs() []string { return []string{DocArchitecture, DocSessions, DocVocabulary} }

// DocPath is the root-relative file of a doc.
func DocPath(name string) string { return "docs/" + name + ".md" }

func docSubject(name string) string {
	switch name {
	case DocArchitecture:
		return "the layout's detail: patrol.db, cards, team folders, config profiles, local/, the flows, the area role and intake"
	case DocSessions:
		return "the planner, research chat, session rows, the loop, MR events and review items"
	case DocVocabulary:
		return "one word per concept in prose, UI strings, help text and prompts, and the retired words"
	}

	return ""
}

// DocsLine names each doc by its absolute path under root with its subject; "" for none.
func DocsLine(root string, names []string) string {
	if len(names) == 0 {
		return ""
	}

	var b strings.Builder

	b.WriteString("Docs of patrol your role needs, read each before you act on its subject:\n")

	for _, n := range names {
		fmt.Fprintf(&b, "- %s: %s\n", filepath.Join(root, DocPath(n)), docSubject(n))
	}

	return b.String()
}

// All are the rows in file order, the agents in the page's order first.
func All() []Agent { return slices.Clone(load().Agents) }

// Of is the row of an agent id; the zero Agent when the id is unknown.
func Of(id string) Agent {
	rows := load().Agents

	for i := range rows {
		if rows[i].Name == id {
			return rows[i]
		}
	}

	return Agent{}
}

// Skill is the skill an agent's prompt names; empty when the row names none.
func Skill(name string) string { return Of(name).Skill }

// Moved maps each old route, a nick in lower case, to the page that replaced it.
func Moved() map[string]string { return maps.Clone(load().Moved) }
