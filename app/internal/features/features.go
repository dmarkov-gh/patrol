// Package features holds the built-in features and the merge of a site's rows into them.
package features

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"go.yaml.in/yaml/v3"

	"patrol/internal/checks"
	"patrol/internal/icon"
	"patrol/internal/standby"
	"patrol/internal/tracker"
)

type (
	// Feature is live while the features in Needs are live and the checks in Live are up; ready while it is live, the
	// features in Needs are ready and the checks in Ready are up. Power starts it; Settings are its tuning keys.
	// Expert is the area agent that watches it; Lead the leader of its items.
	// Class is ClassCore for a feature built into patrol; Role (one of Roles) makes it a provider of that role.
	// A feature sets at most one of them. A need may name a role, which its provider fills; Via maps provider to role.
	Feature struct {
		Class     string         `yaml:"class,omitempty"    doc:"core for a feature built into patrol"`
		Role      string         `yaml:"role,omitempty"     doc:"the role it provides, for a provider feature"`
		What      string         `yaml:"what,omitempty"     doc:"one line saying what the feature is"`
		Icon      icon.Icon      `yaml:"icon,omitempty"     doc:"a lucide icon name in PascalCase"`
		Parent    string         `yaml:"parent,omitempty"   doc:"the feature it belongs under"`
		Needs     []string       `yaml:"needs,omitempty"    doc:"the features and checks it needs"`
		Live      []string       `yaml:"live,omitempty"     doc:"the checks that must be up for it to be live"`
		Ready     []string       `yaml:"ready,omitempty"    doc:"the checks that must be up for it to be ready"`
		Power     *standby.Power `yaml:"power,omitempty"    doc:"how it is started and stopped"`
		Settings  []string       `yaml:"settings,omitempty" doc:"its tuning keys"`
		Publishes []Publish      `yaml:"events,omitempty"   doc:"the event kinds it publishes"`
		Jobs      []string       `yaml:"jobs,omitempty"     doc:"its jobs"`
		Checks    []string       `yaml:"checks,omitempty"   doc:"its checks"`
		Route     string         `yaml:"route,omitempty"    doc:"its page route"`
		Pages     []string       `yaml:"pages,omitempty"    doc:"the page ids it owns besides its route"`
		Expert    string         `yaml:"expert,omitempty"   doc:"the area agent that watches it"`
		Lead      string         `yaml:"lead,omitempty"     doc:"the leader of its items"`
		Widgets   []Widget       `yaml:"widgets,omitempty"  doc:"the pin widgets it declares"`
		Allowed   []Capability   `yaml:"allow,omitempty"    doc:"the dangerous capabilities the user grants it"`
		// Grants, Seats and Controls come only from the Go row a package declares; no config or local row sets them.
		Grants   []Grant   `json:"-" yaml:"-"`
		Seats    []Seat    `json:"-" yaml:"-"`
		Controls []Control `json:"-" yaml:"-"`
		Requires []Require `json:"-" yaml:"-"`
		// Scripts are the feature's script jobs, `scripts/jobs/FEATURE/NAME`, job id `FEATURE/NAME`; a failure or a deep pass
		// is delivered to its Expert. Deep is the period of the Expert's deep pass, 0 for none; one feature holds it per agent.
		Scripts []Script      `json:"-" yaml:"-"`
		Deep    time.Duration `json:"-" yaml:"-"`
		Hears   []Hear        `json:"-" yaml:"-"`
		// Caps are the capabilities it declares; Commands and Subs are the names its module owns and Advised its switches
		// open to recommendations, filled by RowsOf.
		Caps     []Capability      `json:"-" yaml:"-"`
		Commands []string          `json:"-" yaml:"-"`
		Subs     []string          `json:"-" yaml:"-"`
		Advised  []AdvisedSwitch   `json:"-" yaml:"-"`
		Via      map[string]string `yaml:"-"`
		// CheckRows are the built-in rows of the checks the feature declares; Checks names them.
		CheckRows map[string]checks.Check `json:"-" yaml:"-"`
		// Order places a built-in feature on the page, ties by name; one without it follows the ordered ones.
		Order int `yaml:"-"`
		// Was are the feature's former names, so that a renamed feature is not taken for a new one.
		Was []string `json:"-" yaml:"-"`
	}

	// Script is a job run as an executable, every Every and killed at Timeout.
	Script struct {
		Name           string
		Every, Timeout time.Duration
	}

	// Widget is a pin's name, its Sizes as COLSxROWS from the smallest up, and what it offers to run.
	Widget struct {
		Name     string   `yaml:"name"               doc:"the widget's name"`
		Sizes    []string `yaml:"sizes"              doc:"its sizes as COLSxROWS, smallest first"`
		Jobs     []string `yaml:"jobs,omitempty"     doc:"the jobs its refresh runs; empty: no refresh"`
		Commands []string `yaml:"commands,omitempty" doc:"the feature's commands it offers without an argument"`
	}

	// Publish is an event kind the feature publishes, an exact name or `x.*`, and the payload keys its events carry.
	Publish struct {
		Kind string   `yaml:"kind"`
		Keys []string `yaml:"keys,omitempty"`
	}

	// Hear is a standing subscription the feature holds: By is the patrol handler's name, or HearAgents; Match its payload keys.
	Hear struct {
		Kind  string
		Match []string
		By    string
	}

	// Set is the features by name; decoding into a Set merges each row into the one already there, field by field.
	Set map[string]Feature
)

var (
	errNotMapping = errors.New("features must be a mapping")
	errOwnership  = errors.New("only needs, live, ready, power, what and icon are a row's; the other fields belong to the built-in manifest")
	errCoreLists  = errors.New("needs, live and ready of a core feature belong to the built-in manifest")

	// errLocal is a local feature the manifest refuses.
	errLocal = errors.New("local feature")

	// ErrRole is a need naming a role that no feature or several features hold.
	ErrRole = errors.New("feature role")
)

// ResolveNeeds replaces each need that names a role with the one feature of the set that holds it, recording the role in Via.
func ResolveNeeds(set Set) error {
	for _, name := range slices.Sorted(maps.Keys(set)) {
		f := set[name]

		if err := resolveFeature(name, &f, set); err != nil {
			return err
		}

		set[name] = f
	}

	return nil
}

// resolveFeature swaps f's role needs for providers found in set; a need that is a feature name stays.
func resolveFeature(name string, f *Feature, set Set) error {
	f.Via = nil

	var out []string

	for _, need := range f.Needs {
		if _, ok := set[need]; !ok && slices.Contains(Roles, need) {
			var holders []string

			for _, other := range slices.Sorted(maps.Keys(set)) {
				if set[other].Role == need {
					holders = append(holders, other)
				}
			}

			if len(holders) != 1 {
				return fmt.Errorf("%w %s: role %q has %d providers, want one", ErrRole, name, need, len(holders))
			}

			if f.Via == nil {
				f.Via = map[string]string{}
			}

			f.Via[holders[0]] = need
			need = holders[0]
		}

		if !slices.Contains(out, need) {
			out = append(out, need)
		}
	}

	f.Needs = out

	return nil
}

// The roles a provider can hold.
const (
	RoleTracker  = "tracker"
	RoleForge    = "forge"
	RoleRuntime  = "runtime"
	RoleCluster  = "cluster"
	RoleTerminal = "terminal"
	RoleModel    = "model"
)

// Roles are the roles a provider can hold.
//
//nolint:gochecknoglobals // a fixed list
var Roles = []string{RoleTracker, RoleForge, RoleRuntime, RoleCluster, RoleTerminal, RoleModel}

// ClassCore marks a feature built into patrol.
const ClassCore = "core"

// Manifest is the built-in feature rows with the sub-features and the local features added to them. The App owns one and
// passes it to whoever reads feature ownership.
type Manifest struct {
	rows       Set
	sections   map[string]func() any
	names      []string
	builtinIdx *owners
	local      atomic.Pointer[Set]
	subs       atomic.Pointer[Set]
	merged     atomic.Pointer[Set]
	index      atomic.Pointer[owners]
}

// owners maps a name to the first feature by name that lists it.
type owners struct{ jobs, agents, checks, pages map[string]string }

// NewManifest checks the built-in rows and resolves their role needs; sections are the constructors of the feature
// config sections by feature. It refuses a bad widget, a power block that fails Validate and an unresolved role need.
func NewManifest(rows Set, sections map[string]func() any) (*Manifest, error) {
	m := Set{}

	for name := range rows {
		f := rows[name]
		m[name] = clone(&f)
	}

	if err := checkWidgetJobs(m); err != nil {
		return nil, fmt.Errorf("features: %w", err)
	}

	for _, name := range slices.Sorted(maps.Keys(m)) {
		if err := CheckWidgets(name, m[name].Widgets); err != nil {
			return nil, fmt.Errorf("features: %w", err)
		}

		f := m[name]
		if err := CheckCaps(name, &f); err != nil {
			return nil, fmt.Errorf("features: %w", err)
		}

		if m[name].Power == nil {
			continue
		}

		if err := m[name].Power.Validate(); err != nil {
			return nil, fmt.Errorf("features: %s: %w", name, err)
		}
	}

	if err := ResolveNeeds(m); err != nil {
		return nil, fmt.Errorf("features: %w", err)
	}

	if err := cmp.Or(checkRowOwners(m), checkWas(m)); err != nil {
		return nil, fmt.Errorf("features: %w", err)
	}

	return &Manifest{rows: m, sections: maps.Clone(sections), names: pageOrder(m), builtinIdx: indexOf(m)}, nil
}

// CheckRows are the checks the built-in features declare, a copy; Validate names them and fills their defaults.
func (m *Manifest) CheckRows() checks.Config {
	out := checks.Config{}

	for _, name := range slices.Sorted(maps.Keys(m.rows)) {
		f := m.rows[name]
		maps.Copy(out, clone(&f).CheckRows)
	}

	return out
}

// checkRowOwners refuses a check row that two features declare.
func checkRowOwners(set Set) error {
	owner := map[string]string{}

	for _, name := range slices.Sorted(maps.Keys(set)) {
		for check := range set[name].CheckRows {
			if first, dup := owner[check]; dup {
				return fmt.Errorf("%w: check %s declared by %s and %s", ErrModule, check, first, name)
			}

			owner[check] = name
		}
	}

	return nil
}

// RowsOf are the Go rows of the modules by feature name, each with its module's jobs added to the ones its row lists
// (the agents' jobs) and the widgets of its pins; it refuses a feature listed twice and a job listed by both.
func RowsOf(mods []Module) (Set, error) {
	rows := make(Set, len(mods))

	for i := range mods {
		if _, ok := rows[mods[i].Name]; ok {
			return nil, fmt.Errorf("%w %s: listed twice", ErrModule, mods[i].Name)
		}

		f := clone(&mods[i].Feature)

		for j := range mods[i].Commands {
			f.Commands = append(f.Commands, mods[i].Commands[j].Name)
		}

		for j := range mods[i].Subscriptions {
			f.Subs = append(f.Subs, mods[i].Subscriptions[j].Name)
		}

		f.Advised = advisedOf(&mods[i])

		for j := range mods[i].Jobs {
			id := mods[i].Jobs[j].ID
			if slices.Contains(f.Jobs, id) {
				return nil, fmt.Errorf("%w %s: job %q is in its row; a module's jobs are its row's", ErrModule, mods[i].Name, id)
			}

			f.Jobs = append(f.Jobs, id)
		}

		for _, sc := range f.Scripts {
			id := ScriptID(mods[i].Name, sc.Name)
			if slices.Contains(f.Jobs, id) {
				return nil, fmt.Errorf("%w %s: job %q is declared twice", ErrModule, mods[i].Name, id)
			}

			f.Jobs = append(f.Jobs, id)
		}

		if len(mods[i].Pins) > 0 {
			f.Widgets = PinWidgets(mods[i].Pins)
		}

		rows[mods[i].Name] = f
	}

	return rows, nil
}

// IsLocal says name is a local feature.
func (m *Manifest) IsLocal(name string) bool {
	l := m.local.Load()
	if l == nil {
		return false
	}

	_, ok := (*l)[name]

	return ok
}

var (
	localName = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)
	subName   = regexp.MustCompile(`^[a-z][a-z0-9-]*/[a-z][a-z0-9_-]*$`)
)

// ValidLocalName says name is a lowercase word, as a local feature's name must be.
func ValidLocalName(name string) bool { return localName.MatchString(name) }

// Has says name is a built-in, sub or local feature.
func (m *Manifest) Has(name string) bool {
	_, ok := m.current()[name]

	return ok
}

// AddedNeeds are the needs that the manifest's feature name lacks, sub-features excluded; nil for a feature outside the manifest.
func (m *Manifest) AddedNeeds(name string, needs []string) []string {
	f, ok := m.rows[name]
	if !ok {
		return nil
	}

	var added []string

	for _, n := range needs {
		if !slices.Contains(f.Needs, n) && !m.isSub(n) {
			added = append(added, n)
		}
	}

	return added
}

// pageOrder sorts the names of set by their rows' Order, ties and rows without one by name, those last.
func pageOrder(set Set) []string {
	out := slices.Sorted(maps.Keys(set))
	slices.SortStableFunc(out, func(a, b string) int {
		oa, ob := set[a].Order, set[b].Order
		switch {
		case oa == ob:
			return 0
		case oa == 0:
			return 1
		case ob == 0:
			return -1
		}

		return oa - ob
	})

	return out
}

// Section is a new default value of the config section the feature declared, nil for one that declared none.
func (m *Manifest) Section(name string) any {
	if def := m.sections[name]; def != nil {
		return def()
	}

	return nil
}

// WidgetsOf are the widgets the feature declares, nil when it has none.
func (m *Manifest) WidgetsOf(feature string) []Widget {
	return cloneWidgets(m.current()[feature].Widgets)
}

// IconUse are set's taken icons as `Icon (feature)` in feature-name order and the rest of icon.All.
func IconUse(set Set) (taken, free []string) {
	used := map[icon.Icon]bool{}

	for _, name := range slices.Sorted(maps.Keys(set)) {
		if i := set[name].Icon; i != "" {
			used[i] = true

			taken = append(taken, fmt.Sprintf("%s (%s)", i, name))
		}
	}

	for _, i := range icon.All {
		if !used[i] {
			free = append(free, string(i))
		}
	}

	return taken, free
}

// Names are the built-in feature names in page order.
func (m *Manifest) Names() []string { return slices.Clone(m.names) }

// LocalNames are the local features' names, sorted.
func (m *Manifest) LocalNames() []string {
	if l := m.local.Load(); l != nil {
		return slices.Sorted(maps.Keys(*l))
	}

	return nil
}

// LocalSet is a copy of the local features, nil when there are none.
func (m *Manifest) LocalSet() Set {
	l := m.local.Load()
	if l == nil || len(*l) == 0 {
		return nil
	}

	out := make(Set, len(*l))
	for name := range *l {
		f := (*l)[name]
		out[name] = clone(&f)
	}

	return out
}

// SetLocal stores the local features beside the built-in ones; checkLocal lists what it refuses.
func (m *Manifest) SetLocal(set Set) error {
	builtin := m.rows
	all := maps.Clone(builtin)

	if s := m.subs.Load(); s != nil {
		maps.Copy(all, *s)
	}

	maps.Copy(all, set)

	for _, name := range slices.Sorted(maps.Keys(set)) {
		f := set[name]

		if err := resolveFeature(name, &f, builtin); err != nil {
			return fmt.Errorf("%w %s: %w", errLocal, name, err)
		}

		if err := checkLocal(name, &f, builtin, all); err != nil {
			return err
		}
	}

	l := make(Set, len(set))

	for name := range set {
		f := set[name]
		if err := resolveFeature(name, &f, builtin); err != nil {
			return fmt.Errorf("%w %s: %w", errLocal, name, err)
		}

		l[name] = clone(&f)
	}

	m.local.Store(&l)
	m.rebuild()

	return nil
}

// SetSubs stores the generated sub-features; each is named "<manifest feature>/<word>" with that feature as Parent.
func (m *Manifest) SetSubs(set Set) error {
	builtin := m.rows
	s := make(Set, len(set))

	for _, name := range slices.Sorted(maps.Keys(set)) {
		f := set[name]
		parent, _, _ := strings.Cut(name, "/")

		if _, ok := builtin[parent]; !ok || !subName.MatchString(name) || f.Parent != parent {
			return fmt.Errorf("%w %s: not <manifest feature>/<word> under its Parent", errLocal, name)
		}

		s[name] = clone(&f)
	}

	m.subs.Store(&s)
	m.rebuild()

	return nil
}

// checkLocal refuses a built-in or malformed name, owned fields (agents, checks, settings, pages, expert, lead, power),
// a manifest route, a job not "<name>/…", events but "<name>.*", an unknown need, events a built-in lists under the name and
// a bad widget.
func checkLocal(name string, f *Feature, builtin, all Set) error {
	if _, ok := builtin[name]; ok || !localName.MatchString(name) {
		return fmt.Errorf("%w %s: the name is a built-in feature or no lowercase word", errLocal, name)
	}

	if ownsManifest(f) {
		return fmt.Errorf(
			"%w %s: agents, checks, settings, pages, grants, controls, expert, lead, power, class and role belong to the built-in manifest",
			errLocal, name)
	}

	if err := checkLocalNames(name, f, builtin); err != nil {
		return err
	}

	if err := checkLocalWidgets(name, f); err != nil {
		return fmt.Errorf("%w %s: %w", errLocal, name, err)
	}

	for _, need := range f.Needs {
		if _, ok := all[need]; !ok {
			return fmt.Errorf("%w %s: needs %q, which is no feature", errLocal, name, need)
		}
	}

	return nil
}

func ownsManifest(f *Feature) bool {
	return len(f.Checks)+len(f.Settings)+len(f.Pages)+len(f.Grants)+len(f.Seats)+len(f.Controls) > 0 ||
		f.Expert != "" || f.Lead != "" || f.Power != nil ||
		f.Class != "" || f.Role != ""
}

// checkLocalNames refuses the jobs, events and route of the feature that another feature's names cover.
func checkLocalNames(name string, f *Feature, builtin Set) error {
	for _, id := range f.Jobs {
		if rest, ok := strings.CutPrefix(id, name+"/"); !ok || !localName.MatchString(rest) {
			return fmt.Errorf("%w %s: job %q is not %s/<job>", errLocal, name, id, name)
		}
	}

	if f.Publishes != nil && !slices.Equal(f.EventKinds(), []string{name + ".*"}) {
		return fmt.Errorf("%w %s: events may only be %s.*", errLocal, name, name)
	}

	if f.Route != "" && knownRoutes(builtin)[f.Route] {
		return fmt.Errorf("%w %s: route %q belongs to a built-in feature", errLocal, name, f.Route)
	}

	for other := range builtin {
		if slices.ContainsFunc(builtin[other].Publishes, func(e Publish) bool { return strings.HasPrefix(e.Kind, name+".") }) {
			return fmt.Errorf("%w %s: %s already lists events under %q", errLocal, name, other, name+".")
		}
	}

	return nil
}

// OwnerOfJob is the feature that lists the job, or "" when none does.
func (m *Manifest) OwnerOfJob(id string) string {
	return m.ownerOf(id, func(o *owners) map[string]string { return o.jobs })
}

// OwnerOfScript is the feature that lists the agent's script, else the agent's own (a site script).
func (m *Manifest) OwnerOfScript(owner, id string) string {
	return cmp.Or(m.OwnerOfJob(id), m.OwnerOfAgent(owner))
}

// OwnerOfAgent is the feature the agent is expert of, or "" when it is no expert.
func (m *Manifest) OwnerOfAgent(name string) string {
	return m.ownerOf(name, func(o *owners) map[string]string { return o.agents })
}

// OwnerOfCheck is the feature that lists the check, or "" when none does.
func (m *Manifest) OwnerOfCheck(name string) string {
	return m.ownerOf(name, func(o *owners) map[string]string { return o.checks })
}

// OwnerOfPage is the feature that lists the page, or "" when none does.
func (m *Manifest) OwnerOfPage(id string) string {
	return m.ownerOf(id, func(o *owners) map[string]string { return o.pages })
}

// OwnerOfEvent is the first feature by name whose events match the kind, or "" when none does.
func (m *Manifest) OwnerOfEvent(kind string) string {
	set := m.current()

	for _, feature := range slices.Sorted(maps.Keys(set)) {
		for _, entry := range set[feature].Publishes {
			if EventMatches(entry.Kind, kind) {
				return feature
			}
		}
	}

	return ""
}

// EventMatches: an entry covers itself; "x.*" covers every kind starting "x.", a written prefix "x.*" too.
func EventMatches(entry, kind string) bool {
	if prefix, ok := strings.CutSuffix(entry, "*"); ok && strings.HasSuffix(prefix, ".") {
		return strings.HasPrefix(kind, prefix)
	}

	return entry == kind
}

// HearAgents is the hearer of `job.failed`: every area agent with jobs holds its own subscription.
const HearAgents = "agents"

// Kinds are the kinds as Publishes without payload keys.
func Kinds(kinds ...string) []Publish {
	out := make([]Publish, 0, len(kinds))

	for _, k := range kinds {
		out = append(out, Publish{Kind: k})
	}

	return out
}

// EventKinds are the kinds of the feature's Publishes, in order.
func (f *Feature) EventKinds() []string {
	out := make([]string, 0, len(f.Publishes))

	for _, p := range f.Publishes {
		out = append(out, p.Kind)
	}

	return out
}

// UnmarshalYAML reads a scalar as the kind and a mapping as kind and keys.
func (p *Publish) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind == yaml.ScalarNode {
		*p = Publish{Kind: n.Value}

		return nil
	}

	type plain Publish

	var out plain
	if err := n.Decode(&out); err != nil {
		return fmt.Errorf("event: %w", err)
	}

	*p = Publish(out)

	return nil
}

// Published says some feature publishes the kind: an exact kind by any entry covering it, its keys those of an exact entry
// (nil when none); a glob `x.*` when an entry starts with `x.` or covers it, with nil keys.
func (m *Manifest) Published(kind string) (keys []string, ok bool) {
	set := m.current()
	prefix, glob := strings.CutSuffix(kind, "*")

	for _, feature := range slices.Sorted(maps.Keys(set)) {
		for _, p := range set[feature].Publishes {
			switch {
			case glob && (strings.HasPrefix(p.Kind, prefix) || EventMatches(p.Kind, kind)):
				ok = true
			case !glob && p.Kind == kind:
				return slices.Clone(p.Keys), true
			case !glob && EventMatches(p.Kind, kind):
				ok = true
			}
		}
	}

	return nil, ok
}

// ExpertOf is the area agent that watches the feature, or "" when none does.
func (m *Manifest) ExpertOf(feature string) string {
	return m.current()[feature].Expert
}

// ExpertFeatures are the features the area agent watches, in page order; nil when it watches none.
func (m *Manifest) ExpertFeatures(agent string) []string {
	var out []string

	for _, name := range m.names {
		if m.rows[name].Expert == agent {
			out = append(out, name)
		}
	}

	return out
}

// LeadOf is the leader of the feature's items, or "" for a feature without items.
func (m *Manifest) LeadOf(feature string) string {
	return m.current()[feature].Lead
}

// LedBy is the first feature by name whose manifest lead is lead, or "" when none is.
func (m *Manifest) LedBy(lead string) string {
	if lead == "" {
		return ""
	}

	set := m.current()

	for _, feature := range slices.Sorted(maps.Keys(set)) {
		if set[feature].Lead == lead {
			return feature
		}
	}

	return ""
}

// OfRole is the one feature that provides role, or "" when none or several do.
func (m *Manifest) OfRole(role string) string { return OfRoleIn(m.current(), role) }

// OfRoleIn is OfRole over set.
func OfRoleIn(set Set, role string) string {
	if role == "" {
		return ""
	}

	found := ""

	for name := range set {
		if set[name].Role != role {
			continue
		}

		if found != "" {
			return ""
		}

		found = name
	}

	return found
}

// OfItem is the feature that holds items of the kind.
func (m *Manifest) OfItem(kind tracker.Kind) string { return m.LedBy(tracker.LeaderOf(kind)) }

const (
	kindPlanner = "planner"
	kindRollout = "rollout"
	kindChat    = "chat"
	areaPrefix  = "area"
	partsOfCall = 3
)

// OfSession is the feature a session works for, "" for none: a step's item kind (itemKind, "" when the item is gone), an
// area agent's, the parts' one for a planner, rollout or task chat; an `ask:` call or a chat without a task has none.
func (m *Manifest) OfSession(name, kind, task, itemKind string) string {
	if _, ok := tracker.ParseStepSession(name); ok {
		if itemKind == "" {
			return ""
		}

		return m.OfItem(tracker.Kind(itemKind))
	}

	if parts := strings.Split(name, ":"); len(parts) == partsOfCall {
		if parts[0] == areaPrefix {
			return cmp.Or(m.LedBy(parts[1]), m.OwnerOfAgent(parts[1]))
		}

		if parts[0] == "ask" {
			return ""
		}
	}

	switch kind {
	case kindChat:
		if task == "" {
			return ""
		}

		return m.OfItem(tracker.KindPart)
	case kindPlanner, kindRollout:
		return m.OfItem(tracker.KindPart)
	}

	return ""
}

// OfJob is the feature a job works for: the one that lists it, else an agent's by its lead or expert.
func (m *Manifest) OfJob(owner, name string) string {
	if owner == "" || owner == tracker.RolePatrol {
		return m.OwnerOfJob(name)
	}

	return cmp.Or(m.OwnerOfJob(name), m.LedBy(owner), m.OwnerOfAgent(owner))
}

// indexOf maps each job, agent, check, page and setting name to the first feature by name that lists it.
func indexOf(set Set) *owners {
	o := &owners{
		jobs:   map[string]string{},
		agents: map[string]string{},
		checks: map[string]string{},
		pages:  map[string]string{},
	}

	for _, name := range slices.Sorted(maps.Keys(set)) {
		f := set[name]

		for _, kind := range []struct {
			into  map[string]string
			names []string
		}{
			{o.jobs, f.Jobs},
			{o.checks, f.Checks},
			{o.pages, f.Pages},
		} {
			for _, n := range kind.names {
				if _, ok := kind.into[n]; !ok {
					kind.into[n] = name
				}
			}
		}
	}

	indexAgents(set, o.agents)

	return o
}

// indexAgents maps an agent to the feature it is expert of: core, then parentless, then child; the last name on a tie.
func indexAgents(set Set, into map[string]string) {
	rank := map[string]int{}

	for _, name := range slices.Sorted(maps.Keys(set)) {
		f := set[name]
		if f.Expert == "" {
			continue
		}

		if prev, ok := rank[f.Expert]; !ok || expertRank(&f) <= prev {
			rank[f.Expert], into[f.Expert] = expertRank(&f), name
		}
	}
}

const (
	rankCore = iota
	rankRoot
	rankChild
)

func expertRank(f *Feature) int {
	switch {
	case f.Class == ClassCore:
		return rankCore
	case f.Parent == "":
		return rankRoot
	}

	return rankChild
}

// Builtin is a copy of the built-in rows.
func (m *Manifest) Builtin() Set {
	out := make(Set, len(m.rows))

	for name := range m.rows {
		f := m.rows[name]
		out[name] = clone(&f)
	}

	return out
}

// UnmarshalYAML decodes each row onto a copy of its name in the set: a listed field replaces, a new name starts empty,
// and needs, live and ready of a built-in feature are added to.
func (s *Set) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind != yaml.MappingNode {
		return fmt.Errorf("%w: line %d", errNotMapping, n.Line)
	}

	if *s == nil {
		*s = Set{}
	}

	for i := 0; i+1 < len(n.Content); i += 2 {
		name := n.Content[i].Value

		f, err := s.mergeRow(name, n.Content[i+1])
		if err != nil {
			return fmt.Errorf("features.%s: %w", name, err)
		}

		(*s)[name] = f
	}

	return nil
}

// Apply merges the blocks of a feature's config section into its row, a site-only name added.
func (s Set) Apply(name string, c *Common) error {
	var node yaml.Node

	err := node.Encode(struct {
		Needs []string       `yaml:"needs,omitempty"`
		Live  []string       `yaml:"live,omitempty"`
		Ready []string       `yaml:"ready,omitempty"`
		Power *standby.Power `yaml:"power,omitempty"`
		What  string         `yaml:"what,omitempty"`
		Icon  icon.Icon      `yaml:"icon,omitempty"`

		Allow []Capability `yaml:"allow,omitempty"`
	}{c.Needs, c.Live, c.Ready, c.Power, c.What, c.Icon, c.Allow})
	if err != nil {
		return fmt.Errorf("encode: %w", err)
	}

	if len(node.Content) == 0 {
		return nil
	}

	f, err := s.mergeRow(name, &node)
	if err != nil {
		return err
	}

	s[name] = f

	return nil
}

func (s Set) mergeRow(name string, row *yaml.Node) (Feature, error) {
	old, exists := s[name]
	f := clone(&old)

	if err := row.Decode(&f); err != nil {
		return f, fmt.Errorf("decode: %w", err)
	}

	if exists {
		f.Needs, f.Live, f.Ready = unionKeep(old.Needs, f.Needs), unionKeep(old.Live, f.Live), unionKeep(old.Ready, f.Ready)
	}

	if field := ownedField(&f, &old, exists); field != "" {
		return f, fmt.Errorf("%s: %w", field, errOwnership)
	}

	if field := changedList(&f, &old); exists && old.Class == ClassCore && field != "" {
		return f, fmt.Errorf("%s: %w", field, errCoreLists)
	}

	if slices.Equal(f.Needs, old.Needs) {
		return f, nil
	}

	if err := resolveFeature(name, &f, s); err != nil {
		return f, err
	}

	keepVia(&f, old.Via)

	return f, nil
}

// keepVia restores the roles of the providers f still needs after resolveFeature rebuilt Via.
func keepVia(f *Feature, via map[string]string) {
	for provider, role := range via {
		if slices.Contains(f.Needs, provider) {
			if f.Via == nil {
				f.Via = map[string]string{}
			}

			f.Via[provider] = role
		}
	}
}

// unionKeep is old followed by the names of add it lacks.
func unionKeep(old, add []string) []string {
	out := slices.Clone(old)

	for _, s := range add {
		if !slices.Contains(out, s) {
			out = append(out, s)
		}
	}

	return out
}

// changedList names the first of needs, live and ready that f changes against old.
func changedList(f, old *Feature) string {
	switch {
	case !slices.Equal(f.Needs, old.Needs):
		return "needs"
	case !slices.Equal(f.Live, old.Live):
		return "live"
	case !slices.Equal(f.Ready, old.Ready):
		return "ready"
	}

	return ""
}

// ownedField names the first manifest-owned field f changes against old; parent, settings and events are owned only
// for a built-in feature, which a site-only one may set. Needs, live, ready, power, what and icon are the row's.
func ownedField(f, old *Feature, builtin bool) string {
	owned := []struct {
		name    string
		changed bool
	}{
		{"jobs", !slices.Equal(f.Jobs, old.Jobs)}, {"checks", !slices.Equal(f.Checks, old.Checks)}, {fieldRoute, f.Route != old.Route},
		{"pages", !slices.Equal(f.Pages, old.Pages)}, {fieldExpert, f.Expert != old.Expert}, {"lead", f.Lead != old.Lead},
		{fieldClass, f.Class != old.Class}, {"role", f.Role != old.Role}, {"widgets", !sameWidgets(f.Widgets, old.Widgets)},
		{fieldParent, builtin && f.Parent != old.Parent}, {"settings", builtin && !slices.Equal(f.Settings, old.Settings)},
		{fieldEvents, builtin && !samePublishes(f.Publishes, old.Publishes)},
	}

	for _, o := range owned {
		if o.changed {
			return o.name
		}
	}

	return ""
}

func samePublishes(a, b []Publish) bool {
	return slices.EqualFunc(a, b, func(x, y Publish) bool { return x.Kind == y.Kind && slices.Equal(x.Keys, y.Keys) })
}

func clone(src *Feature) Feature {
	f := *src

	f.Needs, f.Live, f.Ready = slices.Clone(f.Needs), slices.Clone(f.Live), slices.Clone(f.Ready)
	f.Settings, f.Pages = slices.Clone(f.Settings), slices.Clone(f.Pages)
	f.Publishes, f.Hears = slices.Clone(f.Publishes), slices.Clone(f.Hears)

	for i := range f.Publishes {
		f.Publishes[i].Keys = slices.Clone(f.Publishes[i].Keys)
	}

	for i := range f.Hears {
		f.Hears[i].Match = slices.Clone(f.Hears[i].Match)
	}

	f.Jobs, f.Checks = slices.Clone(f.Jobs), slices.Clone(f.Checks)
	f.Caps, f.Allowed = slices.Clone(f.Caps), slices.Clone(f.Allowed)
	f.Commands, f.Subs, f.Was = slices.Clone(f.Commands), slices.Clone(f.Subs), slices.Clone(f.Was)
	f.Advised, f.Via = slices.Clone(f.Advised), maps.Clone(f.Via)

	if f.CheckRows != nil {
		f.CheckRows = make(map[string]checks.Check, len(src.CheckRows))

		for name := range src.CheckRows {
			c := src.CheckRows[name]
			c.Run, c.Before = slices.Clone(c.Run), slices.Clone(c.Before)
			f.CheckRows[name] = c
		}
	}

	f.Widgets = cloneWidgets(f.Widgets)
	f.Grants, f.Controls = CloneGrants(f.Grants), CloneControls(f.Controls)
	f.Scripts = slices.Clone(f.Scripts)
	f.Requires, f.Seats = CloneRequires(f.Requires), CloneSeats(f.Seats)

	if f.Power != nil {
		pw := *f.Power
		pw.Start, pw.Stop, pw.Keep = slices.Clone(pw.Start), slices.Clone(pw.Stop), slices.Clone(pw.Keep)
		f.Power = &pw
	}

	return f
}

// isSub says name is a registered sub-feature.
func (m *Manifest) isSub(name string) bool {
	s := m.subs.Load()
	if s == nil {
		return false
	}

	_, ok := (*s)[name]

	return ok
}

// current is the manifest with the local features.
func (m *Manifest) current() Set {
	if cur := m.merged.Load(); cur != nil {
		return *cur
	}

	return m.rows
}

// rebuild makes merged and the owner index from the manifest, the sub-features and the local features.
func (m *Manifest) rebuild() {
	all := maps.Clone(m.rows)

	if s := m.subs.Load(); s != nil {
		maps.Copy(all, *s)
	}

	if l := m.local.Load(); l != nil {
		maps.Copy(all, *l)
	}

	m.merged.Store(&all)
	m.index.Store(indexOf(all))
}

func (m *Manifest) ownerOf(name string, pick func(*owners) map[string]string) string {
	o := m.index.Load()
	if o == nil {
		o = m.builtinIdx
	}

	return pick(o)[name]
}

// ScriptID is the id of a feature's script job, and of its deep job with the name DeepJob.
func ScriptID(feature, name string) string { return feature + "/" + name }

// DeepJob is the name of the job that queues the Expert's deep pass.
const DeepJob = "deep"
