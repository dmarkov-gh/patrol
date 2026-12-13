// Package roles is the one map of what each role a session runs as may use: plugins, skills, dropped tools and the
// patrol verbs the features grant, and of who may do what to an issue.
package roles

import (
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"

	"patrol/internal/agents"
	"patrol/internal/features"
)

// Kind is how a role is launched; a session role (the planner, chats, rollout) has no kind of its own.
type Kind string

const (
	Session Kind = "session"
	Step    Kind = "step"
	Ask     Kind = "ask"
	Area    Kind = "area"
)

// The session roles.
const (
	Planner      = "planner"
	Chat         = "chat"
	ResearchChat = "research-chat"
	AgentChat    = "agent-chat"
	WorktreeChat = "worktree-chat"
	ReposChat    = "repos-chat"
	ReviewChat   = "review-chat"
	Rollout      = "rollout"
)

// Row is what one role may use in one kind of launch: DropWithoutBrowser the tools it also disallows without a browser,
// Verbs the patrol calls and Groups the bare usage groups, both sorted; Outputs what an area run may return.
type Row struct {
	Plugins, Skills, DenySkills, Drop, DropWithoutBrowser, Verbs, Groups, Outputs []string
	DisableSlash                                                                  bool
}

// spec is a launch default or a seat sum; NoVerbs are the verb prefixes a default takes out after the sum.
type spec struct {
	Plugins, Skills, DenySkills, Drop, DropWithoutBrowser, Sets, Verbs, Groups, NoVerbs []string
	DisableSlash                                                                        bool
}

// Table is the grant table of the compiled features, frozen once built.
type Table struct {
	lacks    []features.Lack
	Sets     map[string][]string
	Kinds    map[string]*spec
	Sessions map[string]*spec
	Controls []Control
	Agents   map[string]*spec    // the sum of the seats of every agent with a model
	Seats    map[string]*spec    // each seat's own, by AGENT@FEATURE
	Runs     map[string][]Kind   // the headless kinds an agent's roles launch it in
	Outputs  map[string][]string // the run outputs of every agent with the area role
	Writes   map[string][]string // the doc files each agent with the area role writes, from its seats
}

var (
	errVerb    = errors.New("malformed verb")
	errSeat    = errors.New("bad seat")
	errGrantee = errors.New("unknown grantee")
	errTwice   = errors.New("granted twice")
	errEmpty   = errors.New("no feature grants a verb")
	errWrites  = errors.New("bad write grant")
	verbForm   = regexp.MustCompile(`^[a-z][a-z0-9-]*( [a-z][a-z0-9-]*)*( \[[A-Z]+\])?$`)
	docFile    = regexp.MustCompile(`^docs(/[A-Za-z0-9][A-Za-z0-9_-]*)*/[A-Za-z0-9][A-Za-z0-9_-]*\.md$`)
	groupForm  = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)
)

// New builds the grant table from the compiled features of man alone, never from config or local rows; a table that
// does not build is the returned error.
func New(man *features.Manifest) (*Table, error) {
	set := man.Builtin()

	t, err := build(set, agents.All())
	if err != nil {
		return nil, err
	}

	t.lacks = lacks(set, t)

	return t, nil
}

// Lacks are the requirements of the compiled features that no grant meets, sorted.
func (t *Table) Lacks() []features.Lack { return slices.Clone(t.lacks) }

// LacksOf are the requirements of set, the local features, that no compiled grant meets, sorted.
func (t *Table) LacksOf(set features.Set) []features.Lack { return lacks(set, t) }

// lacks are the requires of set whose verb its grantee does not have; an unknown grantee lacks it too.
func lacks(set features.Set, t *Table) []features.Lack {
	var out []features.Lack

	for _, name := range slices.Sorted(maps.Keys(set)) {
		for _, r := range set[name].Requires {
			if !slices.Contains(t.granteeVerbs(r.By), r.Verb) {
				out = append(out, features.Lack{Feature: name, Verb: r.Verb, By: r.By})
			}
		}
	}

	slices.SortFunc(out, func(a, b features.Lack) int {
		return strings.Compare(a.Feature+"\x00"+a.Verb+"\x00"+a.By, b.Feature+"\x00"+b.Verb+"\x00"+b.By)
	})

	return out
}

// build collects the seats, grants and controls of set onto the launch profiles and the launches of each agent in rows
// that has a model.
func build(set features.Set, rows []agents.Agent) (*Table, error) {
	t := &Table{
		Sets: map[string][]string{}, Kinds: kindProfiles(), Sessions: sessionProfiles(), Agents: map[string]*spec{},
		Seats: map[string]*spec{}, Runs: map[string][]Kind{}, Outputs: map[string][]string{}, Writes: map[string][]string{},
	}

	for _, name := range setNames() {
		t.Sets[name] = nil
	}

	for i := range rows {
		r := &rows[i]
		if r.Model == "" {
			continue
		}

		t.Agents[r.Name] = &spec{}
		t.Runs[r.Name] = runs(r.Roles)
	}

	if err := t.seat(set); err != nil {
		return nil, err
	}

	t.outputs(set, rows)

	if err := t.checkSets(); err != nil {
		return nil, err
	}

	for _, name := range set.PageOrder() {
		t.Controls = append(t.Controls, features.CloneControls(set[name].Controls)...)
	}

	if err := t.checkControls(); err != nil {
		return nil, err
	}

	if err := t.grant(set); err != nil {
		return nil, err
	}

	return t, nil
}

// runs are the headless kinds the registry roles launch an agent in, in Step, Ask, Area order.
func runs(roles []string) []Kind {
	var out []Kind

	if slices.Contains(roles, agents.RoleStep) {
		out = append(out, Step)
	}

	if slices.Contains(roles, agents.RoleExpert) {
		out = append(out, Ask)
	}

	if slices.Contains(roles, agents.RoleArea) {
		out = append(out, Area)
	}

	return out
}

// RunsOf are the headless kinds agent is launched in, nil for one without a model.
func (t *Table) RunsOf(agent string) []Kind { return slices.Clone(t.Runs[agent]) }

// For is the row of role in a launch of kind: an agent's is the kind's default plus its seat sum, less NoVerbs; an
// agent without a model runs no verb; bashBound cuts verbs and groups. In Session a name that is no session role is an
// agent's chat.
func (t *Table) For(role string, kind Kind) *Row {
	if kind == Session {
		if s, ok := t.Sessions[role]; ok {
			return t.row(nil, s)
		}

		return t.chatRow(role)
	}

	base := t.Kinds[string(kind)]
	if base == nil {
		return &Row{}
	}

	if sum, ok := t.Agents[role]; ok {
		r := t.row(base, sum)
		if kind == Area {
			r.Outputs = slices.Clone(t.Outputs[role])
		}

		if bound := bashBound(role, kind); bound != nil {
			r.Verbs = slices.DeleteFunc(r.Verbs, func(v string) bool { return !slices.Contains(bound, v) })
			r.Groups = nil
		}

		return r
	}

	return &Row{
		DenySkills: slices.Clone(base.DenySkills), Drop: slices.Clone(base.Drop),
		DropWithoutBrowser: slices.Clone(base.DropWithoutBrowser), DisableSlash: base.DisableSlash,
	}
}

// WritesOf are the sorted doc files, root-relative, agent writes in its own runs, nil for none.
func (t *Table) WritesOf(agent string) []string { return slices.Clone(t.Writes[agent]) }

// OutputsOf are the sorted run outputs of agent, nil for one without the area role.
func (t *Table) OutputsOf(agent string) []string { return slices.Clone(t.Outputs[agent]) }

// AccessOf is the access feature name declares, copied.
func (t *Table) AccessOf(name string, f *features.Feature) Access {
	a := Access{Allowed: features.CloneGrants(f.Grants), Controls: features.CloneControls(f.Controls)}

	for i := range f.Seats {
		s := &f.Seats[i]
		a.Seated = append(a.Seated, SeatRow{Agent: s.Agent, Verbs: t.SeatVerbs(s.Agent, name)})
	}

	return a
}

// SeatVerbs are the sorted verbs of the seat AGENT@FEATURE: its sets' and its grants', nil when there is no such seat or no table.
func (t *Table) SeatVerbs(agent, feature string) []string {
	if t == nil {
		return nil
	}

	s := t.Seats[agent+"@"+feature]
	if s == nil {
		return nil
	}

	return sortedSet(t.verbs(s))
}

// AgentNames are the agents the map has rows for, sorted.
func (t *Table) AgentNames() []string { return slices.Sorted(maps.Keys(t.Agents)) }

// SessionRoles are the session roles, sorted.
func (t *Table) SessionRoles() []string { return slices.Sorted(maps.Keys(t.Sessions)) }

// chatRow is the agent-chat row with the verbs and groups of agent's headless area run added, bashBound applied; an
// agent without the area role adds the area kind's own.
func (t *Table) chatRow(agent string) *Row {
	out := t.row(nil, t.Sessions[AgentChat])

	run := t.row(t.Kinds[string(Area)], nil)
	if slices.Contains(t.Runs[agent], Area) {
		run = t.For(agent, Area)
	}

	out.Verbs = sortedSet(slices.Concat(out.Verbs, run.Verbs))
	out.Groups = sortedSet(slices.Concat(out.Groups, run.Groups))

	return out
}

// without reports whether a verb starts with one of the word prefixes in no.
func without(no []string) func(string) bool {
	return func(verb string) bool {
		return slices.ContainsFunc(no, func(p string) bool { return verb == p || strings.HasPrefix(verb, p+" ") })
	}
}

// seat sums each feature's seats into its agents' specs and keeps each seat's own; a seat of an agent without a
// model, a bad output and an agent seated twice by one feature are refused.
func (t *Table) seat(set features.Set) error {
	for _, name := range slices.Sorted(maps.Keys(set)) {
		seats := set[name].Seats
		for i := range seats {
			s := &seats[i]
			key := s.Agent + "@" + name
			where := "features " + name + ": seat " + key

			switch {
			case t.Agents[s.Agent] == nil:
				return fmt.Errorf("%s: %w: agent without a model", where, errSeat)
			case t.Seats[key] != nil:
				return fmt.Errorf("%s: %w: seated twice", where, errSeat)
			}

			area := slices.Contains(t.Runs[s.Agent], Area)
			if err := checkOutputs(where, area, slices.Concat(s.Outputs, s.NoOutputs)); err != nil {
				return err
			}

			if err := t.grantWrites(where, s); err != nil {
				return err
			}

			t.Seats[key] = &spec{Plugins: union(nil, s.Plugins), Sets: union(nil, s.Sets), Drop: union(nil, s.Drop)}

			sp := t.Agents[s.Agent]
			sp.Plugins, sp.Sets, sp.Drop = union(sp.Plugins, s.Plugins), union(sp.Sets, s.Sets), union(sp.Drop, s.Drop)
		}
	}

	return nil
}

// loadedDocs are the docs a session always loads; they change only by a proposal.
func loadedDocs() []string { return []string{"docs/sessions.md", "docs/vocabulary.md"} }

// grantWrites records the doc files of seat s; a seat without the area role, a path that is not one exact
// `.md` file under docs/ and an always-loaded doc are refused.
func (t *Table) grantWrites(where string, s *features.Seat) error {
	if len(s.Writes) > 0 && !slices.Contains(t.Runs[s.Agent], Area) {
		return fmt.Errorf("%s: %w: writes on an agent without the area role", where, errWrites)
	}

	for _, w := range s.Writes {
		if !docFile.MatchString(w) || slices.Contains(loadedDocs(), w) {
			return fmt.Errorf("%s: %w: %q", where, errWrites, w)
		}
	}

	t.Writes[s.Agent] = sortedSet(slices.Concat(t.Writes[s.Agent], s.Writes))

	return nil
}

// checkOutputs refuses outputs on an agent without the area role, an unknown one and actions, which only the leader
// role gives.
func checkOutputs(where string, area bool, names []string) error {
	if len(names) > 0 && !area {
		return fmt.Errorf("%s: %w: outputs on an agent without the area role", where, errSeat)
	}

	for _, o := range names {
		if o == features.OutputActions || !slices.Contains(features.KnownOutputs(), o) {
			return fmt.Errorf("%s: %w: output %q", where, errSeat, o)
		}
	}

	return nil
}

// outputs fills the run outputs of each agent with the area role: the base set and its seats' adds, less their drops.
func (t *Table) outputs(set features.Set, rows []agents.Agent) {
	for i := range rows {
		r := &rows[i]
		if !slices.Contains(t.Runs[r.Name], Area) {
			continue
		}

		add, drop := features.BaseOutputs(), []string(nil)

		for name := range set {
			seats := set[name].Seats
			for k := range seats {
				if s := &seats[k]; s.Agent == r.Name {
					add, drop = append(add, s.Outputs...), append(drop, s.NoOutputs...)
				}
			}
		}

		if slices.Contains(r.Roles, agents.RoleLeader) {
			add = append(add, features.OutputActions)
		}

		t.Outputs[r.Name] = sortedSet(slices.DeleteFunc(add, func(o string) bool { return slices.Contains(drop, o) }))
	}
}

// union is a with each value of b it lacks appended.
func union(a, b []string) []string {
	for _, v := range b {
		if !slices.Contains(a, v) {
			a = append(a, v)
		}
	}

	return a
}

type (
	// Access is what a feature declares for the page: the grants it gives, the seats it hires and its controls.
	Access struct {
		Allowed  []features.Grant
		Seated   []SeatRow
		Controls []features.Control
	}

	// SeatRow is a seat of a feature with its verbs.
	SeatRow struct {
		Agent string
		Verbs []string
	}
)

// granteeVerbs are the verbs a grantee in the Grant form has, nil for an unknown one.
func (t *Table) granteeVerbs(by string) []string {
	kind, name, _ := strings.Cut(by, ":")

	switch kind {
	case features.GranteeSet:
		return t.Sets[name]
	case features.GranteeKind:
		if s := t.Kinds[name]; s != nil {
			return t.row(s, nil).Verbs
		}
	case features.GranteeSession:
		if s := t.Sessions[name]; s != nil {
			return t.row(nil, s).Verbs
		}
	case features.GranteeSeat:
		agent, feature, _ := strings.Cut(name, "@")

		return t.SeatVerbs(agent, feature)
	}

	return nil
}

// specs are the kind, session, agent and seat specs.
func (t *Table) specs() []*spec {
	return slices.Concat(slices.Collect(maps.Values(t.Kinds)), slices.Collect(maps.Values(t.Sessions)),
		slices.Collect(maps.Values(t.Agents)), slices.Collect(maps.Values(t.Seats)))
}

// checkSets refuses a launch or profile naming a set that is none.
func (t *Table) checkSets() error {
	for _, s := range t.specs() {
		for _, name := range s.Sets {
			if _, ok := t.Sets[name]; !ok {
				return fmt.Errorf("set %q: %w", name, errGrantee)
			}
		}
	}

	return nil
}

// grant gives each grant of set to its grantees; a verb or group granted twice, a malformed one, an unknown grantee and
// a grant of what only the user does are refused.
func (t *Table) grant(set features.Set) error {
	seen := map[string]string{}
	only := t.userOnly()

	for _, name := range slices.Sorted(maps.Keys(set)) {
		for _, g := range set[name].Grants {
			where := "features " + name

			key := "verb " + g.Verb
			if g.Group {
				key = "group " + g.Verb
			}

			if by, ok := seen[key]; ok {
				return fmt.Errorf("%s: %s: %w, by %s too", where, key, errTwice, by)
			}

			seen[key] = name

			if err := checkGrant(where, &g, only); err != nil {
				return err
			}

			for _, to := range g.To {
				if err := t.give(&g, to, name); err != nil {
					return fmt.Errorf("%s: %s: %w", where, key, err)
				}
			}
		}
	}

	if len(seen) == 0 {
		return errEmpty
	}

	return nil
}

func checkGrant(where string, g *features.Grant, only [][]string) error {
	switch {
	case g.Group && !groupForm.MatchString(g.Verb), !g.Group && !verbForm.MatchString(g.Verb):
		return fmt.Errorf("%s: %q: %w", where, g.Verb, errVerb)
	case len(g.To) == 0:
		return fmt.Errorf("%s: %q: %w: none", where, g.Verb, errGrantee)
	case g.Group:
		return nil
	}

	return checkUserOnly(where, g.Verb, only)
}

// give adds g of feature to the grantee to; a set takes no group.
func (t *Table) give(g *features.Grant, to, feature string) error {
	kind, name, _ := strings.Cut(to, ":")

	if _, ok := t.Sets[name]; ok && kind == features.GranteeSet && !g.Group {
		t.Sets[name] = append(t.Sets[name], g.Verb)

		return nil
	}

	specs := t.grantees(kind, name, feature, g.Group)
	if len(specs) == 0 {
		return fmt.Errorf("%q: %w", to, errGrantee)
	}

	for _, s := range specs {
		if g.Group {
			s.Groups = append(s.Groups, g.Verb)
		} else {
			s.Verbs = append(s.Verbs, g.Verb)
		}
	}

	return nil
}

// grantees are the kind or session spec a grantee of feature names, or a seat's own and its agent's sum, none when
// unknown; a seat takes no group and only its own feature's grants.
func (t *Table) grantees(kind, name, feature string, group bool) []*spec {
	var s *spec

	switch kind {
	case features.GranteeKind:
		s = t.Kinds[name]
	case features.GranteeSession:
		s = t.Sessions[name]
	case features.GranteeSeat:
		agent, of, _ := strings.Cut(name, "@")
		if own := t.Seats[name]; own != nil && !group && of == feature {
			return []*spec{own, t.Agents[agent]}
		}

		return nil
	}

	if s == nil {
		return nil
	}

	return []*spec{s}
}

func checkVerbs(where string, verbs []string) error {
	for _, v := range verbs {
		if !verbForm.MatchString(v) {
			return fmt.Errorf("%s: %q: %w", where, v, errVerb)
		}
	}

	return nil
}

// verbs are the verbs of the spec's sets, then its own.
func (t *Table) verbs(s *spec) []string {
	var out []string

	for _, name := range s.Sets {
		out = append(out, t.Sets[name]...)
	}

	return append(out, s.Verbs...)
}

// sortedSet is in sorted with each value once, nil when empty.
func sortedSet(in []string) []string {
	if len(in) == 0 {
		return nil
	}

	out := slices.Clone(in)
	slices.Sort(out)

	return slices.Compact(out)
}

// row is the default base with the sum over added, less base's NoVerbs.
func (t *Table) row(base, over *spec) *Row {
	if base == nil {
		base = &spec{}
	}

	if over == nil {
		over = &spec{}
	}

	both := func(b, o []string) []string { return union(slices.Clone(b), o) }
	verbs := slices.DeleteFunc(slices.Concat(t.verbs(base), t.verbs(over)), without(base.NoVerbs))

	return &Row{
		Plugins:            both(base.Plugins, over.Plugins),
		Skills:             both(base.Skills, over.Skills),
		DenySkills:         both(base.DenySkills, over.DenySkills),
		Drop:               both(base.Drop, over.Drop),
		DropWithoutBrowser: both(base.DropWithoutBrowser, over.DropWithoutBrowser),
		Verbs:              sortedSet(verbs),
		Groups:             sortedSet(slices.Concat(base.Groups, over.Groups)),
		DisableSlash:       base.DisableSlash || over.DisableSlash,
	}
}

// EnabledPlugins maps every installed plugin id to whether the row lists it; a listed id that is not installed is left out.
func (r *Row) EnabledPlugins(installed []string) map[string]bool {
	out := make(map[string]bool, len(installed))

	for _, id := range installed {
		out[id] = slices.Contains(r.Plugins, id)
	}

	return out
}

// Runs reports whether args, the words after patrol, are a bare group of the row or start with one of its verbs; a
// verb ending in `[ARG]` takes at most one word more.
func (r *Row) Runs(args []string) bool {
	if len(args) == 1 && slices.Contains(r.Groups, args[0]) {
		return true
	}

	return slices.ContainsFunc(r.Verbs, func(v string) bool { return matches(v, args) })
}

// verbWords are the verb's words without its optional `[ARG]`, and whether it has one.
func verbWords(verb string) ([]string, bool) {
	words := strings.Fields(verb)
	if strings.HasPrefix(words[len(words)-1], "[") {
		return words[:len(words)-1], true
	}

	return words, false
}

func matches(verb string, args []string) bool {
	words, optional := verbWords(verb)

	if len(args) < len(words) || !slices.Equal(args[:len(words)], words) {
		return false
	}

	return !optional || len(args) <= len(words)+1
}
