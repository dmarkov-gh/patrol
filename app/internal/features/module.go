package features

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"patrol/internal/journal"
	"patrol/internal/store"
	"patrol/internal/textcut"
)

// JobClass says what a job needs: network jobs wait for their feature, local ones read patrol's own state, the probe
// runs the checks, and a loop runs for the life of the process without a period.
type JobClass string

const (
	JobClassNetwork JobClass = "network"
	JobClassLocal   JobClass = "local"
	JobClassProbe   JobClass = "probe"
	JobClassLoop    JobClass = "loop"
)

// The tones of a SidebarRow and a pin; a PageRow takes neither ToneClaude nor ToneTeam.
const (
	ToneIdle   = "idle"
	ToneWork   = "work"
	ToneYou    = "you"
	ToneFail   = "fail"
	ToneDone   = "done"
	ToneClaude = "claude"
	ToneTeam   = "team"
)

// AllRoutes marks a board key that the page's shared frame reads on every route.
const AllRoutes = "*"

// Topic names what a Keeper update moved.
type Topic string

const (
	// TopicJobs is job state: Jobs, the job specs, owners and Errors by slot.
	TopicJobs Topic = "jobs"
	// TopicTasks is Board.Tasks.
	TopicTasks Topic = "tasks"
	// TopicSessions is Board.Sessions, Parked and Research.
	TopicSessions Topic = "sessions"
	// TopicDevkubes is Board.Devkubes.
	TopicDevkubes Topic = "devkubes"
	// TopicRepos is Board.RepoFacts.
	TopicRepos Topic = "repos"
	// TopicOther is every Keeper field the topics above do not name.
	TopicOther Topic = "other"
)

// The services a job may talk to.
const (
	ServiceGitLab     = "GitLab"
	ServiceKubernetes = "Kubernetes"
	ServiceJira       = "Jira"
)

// JobSpec is one job: everything but its owner (`jobs`) and its run function; the `jobs` section overrides its pace.
type JobSpec struct {
	ID string
	// Rank places the job in the start order, lowest first; 0 starts after the ranked ones, a loop after the others.
	Rank  int
	Class JobClass
	// Label is what the page and the sidebar call the job; unique. Service is GitLab, Kubernetes or Jira where the job calls one.
	Label, Service string
	// Does lists what a run does as short fragments, at least two, so no meta line holds one alone.
	Does []string
	// Slot is the sidebar's error slot the job reports into; empty: none.
	Slot string
	// Refresh: a bare `refresh` runs it. DuringStop: it runs while a stop waits for the sessions.
	Refresh, DuringStop bool
	// Every and Timeout are the pace of a scheduled job, none for a loop; Busy and Quiet (0: none) the intervals the job
	// takes while sessions run and while nothing changes.
	Every, Timeout, Busy, Quiet time.Duration
	// OwnDeadline: the job sets its own deadline.
	OwnDeadline bool
	// Gated: a local job that waits for its feature as a network job does.
	Gated bool
}

type forcedKey struct{}

// WithForced marks ctx as a job run the user asked for.
func WithForced(ctx context.Context) context.Context {
	return context.WithValue(ctx, forcedKey{}, true)
}

// Forced says ctx is a job run the user asked for.
func Forced(ctx context.Context) bool {
	forced, _ := ctx.Value(forcedKey{}).(bool)

	return forced
}

// Scheduled says the job runs on a period; a loop runs for the life of the process.
func (s *JobSpec) Scheduled() bool { return s.Class != JobClassLoop }

type (
	// Job is a job a module owns; a loop with a Run is started by patrol.
	Job struct {
		JobSpec

		Run func(context.Context) error
	}

	// Command is a command a module owns; Page: the page may post it, its JSON fields Args rendering the line Run parses.
	Command struct {
		Name    string
		Page    bool
		Args    []Arg
		Entries Entries
		Senders []string // the features whose pins and sidebar rows may run it besides its own
		Run     func(ctx context.Context, arg string) (quit bool, err error)
	}

	// BoardSection is one top-level key of the board, the routes whose pages read it (AllRoutes: the frame does) and its Build;
	// without one the key comes from the shared board. A Push moves every key, one with keys only those; Kinds, Keeper, Stamp this one.
	BoardSection struct {
		Key    string
		Routes []string
		Build  func(context.Context) (any, error)
		// View is a zero value of exactly the type Build returns, pointer included; a dump's value is served in it.
		View any
		// Kinds are the journal kinds that move the key, as the manifest lists events; Keeper: the in-memory board's moves do.
		Kinds []string
		// KindsFrom adds the kinds that depend on the manifest.
		KindsFrom func(*Manifest) []string
		Keeper    bool
		// Reads are the Keeper topics that move the key; nil: every topic.
		Reads []Topic
		// Stamp is a cheap read of the key's database source; the key moves when the value differs from the last read.
		Stamp func(context.Context) (string, error)
	}

	// PageRow is a row of a local feature's page: Link is an http(s):// URL or a #/ route, Detail a muted second part.
	PageRow struct {
		Tone   string `json:"tone"`
		Text   string `json:"text"`
		Link   string `json:"link,omitempty"`
		Detail string `json:"detail,omitempty"`
	}

	// Held is what a reclaim class holds: entries and bytes.
	Held struct {
		Count int
		Bytes int64
	}

	// Owned names tables and work-relative slash paths (path.Match patterns) that a class or a module holds.
	Owned struct{ Tables, Entries []string }

	// Reclaim is a class: Held counts what Drop removes past keep; OnRequest: no prune job drops it; Settled: Clean drops all of it.
	Reclaim struct {
		Class, What        string
		Keep               time.Duration
		OnRequest, Settled bool
		Owns               Owned
		Held               func(ctx context.Context, now time.Time, keep time.Duration) (Held, error)
		Drop               func(ctx context.Context, now time.Time, keep time.Duration) (string, error)
	}

	// Subscription is a fixed `patrol` subscription a module owns; Run handles each event of Kind fitting Match, in its delivery's tx.
	Subscription struct {
		Name, Kind string
		Match      map[string][]string
		Run        func(ctx context.Context, q store.Querier, e *journal.Event) error
	}

	// Choice is a value of a switch and the page command with its fields that sets it; only a default may have no command.
	Choice struct {
		Value, Command string
		Args           map[string]string
	}

	// Switch is a setting kept outside config.yml. Key is unique among all features, Store where it is kept: `patrol.db: TABLE`
	// or a file; IsSet says the store holds a choice, else the Default acts. Value is that choice, "" without one, for a switch
	// whose value no board section of the patrol route has. Advised opens it to an agent's recommendation, which only the
	// user's own command sets; InEffect is then the value that acts now.
	Switch struct {
		Key, Doc, Default string
		Values            []Choice
		Store             string
		Advised           bool
		IsSet             func(context.Context) (bool, error)
		Value             func(context.Context) (string, error)
		InEffect          func(context.Context) (string, error)
	}

	// SettingLink leads to settings kept as records on a page: To is a #/ route with its anchor.
	SettingLink struct{ Key, Doc, To string }

	// Module is what a feature runs. Name is the feature; Feature its Go row, else NewRegistry's; Keeps live state.
	Module struct {
		Name    string
		Feature Feature
		// Section is the constructor of the feature's config section, its default value; nil for a feature without one.
		Section       func() any
		Jobs          []Job
		Commands      []Command
		Sections      []BoardSection
		Pins          []Pin // the feature's own pins; its row takes its Widgets from them
		Subscriptions []Subscription
		Targets       []Target // what an instruction may be addressed to
		Switches      []Switch
		Links         []SettingLink
		Sidebar       func(context.Context) []SidebarRow
		OnPublish     func(context.Context) // runs on each publish of the sidebar
		Reclaim       []Reclaim
		Keeps         Owned
		Asleep        func(context.Context) map[string]time.Time // the features its power holds stopped, each since
		// SidebarEntries are the rows of the Features block; only a built-in module's are read.
		SidebarEntries func(context.Context) []SidebarRow
		// Start runs once at patrol's start, after the page is up and before stop marks and jobs; only a built-in module's is read.
		Start func(context.Context)
		// Drop gives up the machine holds around a reload's exec, resume taking them back; only a built-in module's is read.
		Drop func() (resume func())
		// Switched runs after the user's feature switch and after the start's first checks; only a built-in module's is read.
		Switched func(context.Context) error
	}

	// Registry is the modules in manifest order and the start order of their jobs.
	Registry struct {
		man   *Manifest
		mods  []Module
		order []string
		jobs  map[string]Job
		cmds  map[string]Command
		// classes are the Reclaim classes by name.
		classes            map[string]Reclaim
		subNames, subKinds map[string]bool
		targets            map[string]bool // the taken target ids
		settings           map[string]bool // the taken keys of switches and links
	}
)

// SwitchEnable is the key of the switch patrol gives each feature the user may turn off; no module takes it.
const SwitchEnable = "enable"

// ErrModule is a module the manifest or another module refuses.
var ErrModule = errors.New("module")

// NewRegistry orders the modules by the manifest and links each to its entry; it refuses a module the manifest lacks or
// lists twice, a job the entry lacks, a duplicate key, an unknown route and a jobOrder not listing each job once.
func NewRegistry(man *Manifest, mods []Module, jobOrder []string) (*Registry, error) {
	set := man.current()
	r := &Registry{man: man, order: slices.Clone(jobOrder), jobs: map[string]Job{}, cmds: map[string]Command{}, classes: map[string]Reclaim{},
		subNames: map[string]bool{}, subKinds: map[string]bool{}, targets: map[string]bool{},
		settings: map[string]bool{SwitchEnable: true}}
	keys, routes := map[string]bool{}, knownRoutes(set)

	for i := range mods {
		if err := checkRow(&mods[i], set); err != nil {
			return nil, err
		}
	}

	for _, name := range slices.Concat(man.names, man.LocalNames()) {
		var own []int

		for i := range mods {
			if mods[i].Name == name {
				own = append(own, i)
			}
		}

		if len(own) > 1 {
			return nil, fmt.Errorf("%w %s: listed twice", ErrModule, name)
		}

		for _, i := range own {
			m, f := mods[i], set[name]
			m.Feature = clone(&f)

			if err := r.add(&m, keys, routes); err != nil {
				return nil, err
			}

			r.mods = append(r.mods, m)
		}
	}

	if err := errors.Join(checkBareWidgets(set, mods), r.checkOrder()); err != nil {
		return nil, err
	}

	return r, nil
}

// checkRow refuses a module whose feature set lacks.
func checkRow(m *Module, set Set) error {
	if _, ok := set[m.Name]; !ok {
		return fmt.Errorf("%w %q: the manifest has no such feature", ErrModule, m.Name)
	}

	return nil
}

func knownRoutes(set Set) map[string]bool {
	routes := map[string]bool{AllRoutes: true}

	for name := range set {
		routes[set[name].Route] = true

		for _, p := range set[name].Pages {
			routes[p] = true
		}
	}

	delete(routes, "")

	return routes
}

// addSections refuses a section key taken twice and a route no feature owns.
func addSections(m *Module, keys, routes map[string]bool) error {
	for i := range m.Sections {
		s := &m.Sections[i]
		if keys[s.Key] {
			return fmt.Errorf("%w %s: board key %q is declared twice", ErrModule, m.Name, s.Key)
		}

		keys[s.Key] = true

		for _, route := range s.Routes {
			if !routes[route] {
				return fmt.Errorf("%w %s: board key %q names route %q, which no feature owns", ErrModule, m.Name, s.Key, route)
			}
		}
	}

	return nil
}

// CheckRuns refuses a module that declares a scheduled job, a command, a class or a subscription without its run, a switch
// without its IsSet, or a marked one without its InEffect, or a pin without its Build. A loop needs no run.
func (r *Registry) CheckRuns() error {
	for i := range r.mods {
		if err := checkRuns(&r.mods[i]); err != nil {
			return err
		}
	}

	return nil
}

// Modules are the modules in manifest order.
func (r *Registry) Modules() []Module { return slices.Clone(r.mods) }

// Subscriptions are the subscriptions of every module, in module order.
func (r *Registry) Subscriptions() []Subscription {
	var out []Subscription

	for i := range r.mods {
		out = append(out, r.mods[i].Subscriptions...)
	}

	return out
}

// With is a copy of the registry with the modules added, runs set in process by a local feature's factory; their jobs start last.
func (r *Registry) With(mods []Module) (*Registry, error) {
	set := r.man.current()
	b := &Registry{man: r.man, mods: slices.Clone(r.mods), order: slices.Clone(r.order), jobs: maps.Clone(r.jobs), cmds: maps.Clone(r.cmds),
		classes: maps.Clone(r.classes), subNames: maps.Clone(r.subNames), subKinds: maps.Clone(r.subKinds), targets: maps.Clone(r.targets),
		settings: maps.Clone(r.settings)}
	keys, routes := map[string]bool{}, knownRoutes(set)

	for i := range r.mods {
		for k := range r.mods[i].Sections {
			keys[r.mods[i].Sections[k].Key] = true
		}
	}

	for i := range mods {
		m := mods[i]

		f, ok := set[m.Name]
		if !ok {
			return nil, fmt.Errorf("%w %q: the manifest has no such feature", ErrModule, m.Name)
		}

		if slices.ContainsFunc(b.mods, func(o Module) bool { return o.Name == m.Name }) {
			return nil, fmt.Errorf("%w %s: listed twice", ErrModule, m.Name)
		}

		m.Feature = clone(&f)

		if err := b.add(&m, keys, routes); err != nil {
			return nil, err
		}

		if err := b.addRuns(&m); err != nil {
			return nil, err
		}

		b.mods = append(b.mods, m)
	}

	return b, nil
}

// Job is the job with id.
func (r *Registry) Job(id string) (Job, bool) {
	j, ok := r.jobs[id]

	return j, ok
}

// Class is the reclaim class a module declares as name.
func (r *Registry) Class(name string) (Reclaim, bool) {
	c, ok := r.classes[name]

	return c, ok
}

// Jobs are every job in start order.
func (r *Registry) Jobs() []Job { return r.pick(func(*Job) bool { return true }) }

// ScheduledJobs are the jobs that run on a period, in start order.
func (r *Registry) ScheduledJobs() []Job { return r.pick(func(j *Job) bool { return j.Scheduled() }) }

// LoopIDs are the ids of the loops, which run for the life of the process.
func (r *Registry) LoopIDs() []string { return r.ids(func(j *Job) bool { return !j.Scheduled() }) }

// NetworkIDs are the ids of the jobs that wait for their feature.
func (r *Registry) NetworkIDs() []string {
	return r.ids(func(j *Job) bool { return j.Class == JobClassNetwork })
}

// GatedIDs are the jobs that wait for their feature: the network ones and the local ones marked Gated.
func (r *Registry) GatedIDs() []string {
	return r.ids(func(j *Job) bool { return j.Class == JobClassNetwork || j.Gated })
}

// RefreshIDs are what a bare `refresh` runs.
func (r *Registry) RefreshIDs() []string { return r.ids(func(j *Job) bool { return j.Refresh }) }

// Command is the command with name.
func (r *Registry) Command(name string) (Command, bool) {
	c, ok := r.cmds[name]

	return c, ok
}

// PageCommands are the commands the page may post, in module order.
func (r *Registry) PageCommands() []Command {
	var out []Command

	for i := range r.mods {
		for _, c := range r.mods[i].Commands {
			if c.Page {
				out = append(out, r.cmds[c.Name])
			}
		}
	}

	return out
}

// MovedBy says a journal event of kind moves the section.
func (s *BoardSection) MovedBy(kind string) bool {
	return slices.ContainsFunc(s.Kinds, func(entry string) bool { return EventMatches(entry, kind) })
}

// MovedByTopics says a Keeper update that moved topics (none: it named nothing) moves the section.
func (s *BoardSection) MovedByTopics(topics []Topic) bool {
	if !s.Keeper {
		return false
	}

	return len(topics) == 0 || s.Reads == nil || slices.ContainsFunc(s.Reads, func(t Topic) bool { return slices.Contains(topics, t) })
}

// Sections are the board sections of every module, in module order.
func (r *Registry) Sections() []BoardSection {
	var out []BoardSection

	for i := range r.mods {
		out = append(out, r.mods[i].Sections...)
	}

	return out
}

// Unowned are the tables and the work-relative entries that no class's Owns and no module's Keeps names.
func (r *Registry) Unowned(tables, entries []string) Owned {
	var named Owned

	for i := range r.mods {
		owned := r.mods[i].owned()
		named.Tables = append(named.Tables, owned.Tables...)
		named.Entries = append(named.Entries, owned.Entries...)
	}

	return Owned{
		Tables:  slices.DeleteFunc(slices.Clone(tables), func(t string) bool { return slices.Contains(named.Tables, t) }),
		Entries: slices.DeleteFunc(slices.Clone(entries), func(e string) bool { return matches(named.Entries, e) }),
	}
}

// TableOwner is the module whose Keeps or a class's Owns names table, "" for none.
func (r *Registry) TableOwner(table string) string {
	for i := range r.mods {
		if slices.Contains(r.mods[i].owned().Tables, table) {
			return r.mods[i].Name
		}
	}

	return ""
}

// owned is what the module's Keeps and its classes' Owns name.
func (m *Module) owned() Owned {
	out := Owned{Tables: slices.Clone(m.Keeps.Tables), Entries: slices.Clone(m.Keeps.Entries)}

	for _, c := range m.Reclaim {
		out.Tables = append(out.Tables, c.Owns.Tables...)
		out.Entries = append(out.Entries, c.Owns.Entries...)
	}

	return out
}

// pageTone is the tone of a PageRow, ToneIdle for one it does not take.
func pageTone(tone string) string {
	if tone == ToneClaude || tone == ToneTeam {
		return ToneIdle
	}

	return cleanTone(tone)
}

// SweepText names n files or dirs a prune removed; empty for none.
func SweepText(n int, what string) string {
	if n == 0 {
		return ""
	}

	return fmt.Sprintf("swept %d %s", n, what)
}

// PrunedText names the items a prune removed, what being one of them ("closed issue"); empty for none.
func PrunedText(ids []int64, what string) string {
	switch len(ids) {
	case 0:
		return ""
	case 1:
		return fmt.Sprintf("pruned %s #%d", what, ids[0])
	}

	tags := make([]string, 0, len(ids))
	for _, id := range ids {
		tags = append(tags, fmt.Sprintf("#%d", id))
	}

	return fmt.Sprintf("pruned %d %ss (%s)", len(ids), what, strings.Join(tags, ", "))
}

// LocalKey is the board key of a local feature's page section.
func LocalKey(name string) string { return "local_" + name }

// PageSection is the board section of a local feature's page: its rows, cleaned, under LocalKey on the patrol route.
func PageSection(name string, rows func(context.Context) []PageRow) BoardSection {
	return BoardSection{
		Key:    LocalKey(name),
		Routes: []string{"patrol"},
		View:   []PageRow(nil),
		Build: func(ctx context.Context) (any, error) {
			out := []PageRow{}

			if rows == nil {
				return out, nil
			}

			for _, row := range rows(ctx) {
				row.Tone = pageTone(row.Tone)
				row.Text = textcut.FirstLine(row.Text)

				if !strings.HasPrefix(row.Link, "http://") && !strings.HasPrefix(row.Link, "https://") && !strings.HasPrefix(row.Link, "#/") {
					row.Link = ""
				}

				out = append(out, row)
			}

			return out, nil
		},
	}
}

// addRuns checks the module's runs and puts its jobs in the start order.
func (r *Registry) addRuns(m *Module) error {
	if err := checkRuns(m); err != nil {
		return err
	}

	for i := range m.Jobs {
		r.order = append(r.order, m.Jobs[i].ID)
	}

	return nil
}

// add checks one module and enters its jobs, commands and section keys; keys holds the section keys taken so far.
func (r *Registry) add(m *Module, keys, routes map[string]bool) error {
	m.Sections = slices.Clone(m.Sections)

	for i := range m.Sections {
		if from := m.Sections[i].KindsFrom; from != nil {
			m.Sections[i].Kinds = slices.Concat(m.Sections[i].Kinds, from(r.man))
		}
	}

	for i := range m.Jobs {
		j := &m.Jobs[i]
		if !slices.Contains(m.Feature.Jobs, j.ID) {
			return fmt.Errorf("%w %s: job %q is not in its manifest entry", ErrModule, m.Name, j.ID)
		}

		if _, dup := r.jobs[j.ID]; dup {
			return fmt.Errorf("%w %s: job %q is declared twice", ErrModule, m.Name, j.ID)
		}

		r.jobs[j.ID] = *j
	}

	for i := range m.Commands {
		c := &m.Commands[i]
		if _, dup := r.cmds[c.Name]; dup {
			return fmt.Errorf("%w %s: command %q is declared twice", ErrModule, m.Name, c.Name)
		}

		if err := errors.Join(checkArgs(c), checkSenders(c, r.man.current())); err != nil {
			return err
		}

		r.cmds[c.Name] = *c
	}

	if err := CheckWidgetCommands(m.Name, m.Feature.Widgets, m.Commands); err != nil {
		return err
	}

	if err := r.addClasses(m); err != nil {
		return err
	}

	if err := r.addSubscriptions(m); err != nil {
		return err
	}

	if err := errors.Join(r.addTargets(m), r.addSettings(m)); err != nil {
		return err
	}

	return addSections(m, keys, routes)
}

// addSettings refuses a switch or link that lacks a part and a key taken twice.
func (r *Registry) addSettings(m *Module) error {
	take := func(key, fault string) error {
		if fault == "" && r.settings[key] {
			fault = "is declared twice"
		}

		if fault != "" {
			return fmt.Errorf("%w %s: setting %q %s", ErrModule, m.Name, key, fault)
		}

		r.settings[key] = true

		return nil
	}

	for i := range m.Switches {
		fault := m.Switches[i].fault()
		if fault == "" && m.Switches[i].Advised && r.man.IsLocal(m.Name) {
			fault = "is a local feature's, which takes no recommendation"
		}

		if err := take(m.Switches[i].Key, fault); err != nil {
			return err
		}
	}

	for _, l := range m.Links {
		fault := ""
		if l.Key == "" || l.Doc == "" || l.To == "" {
			fault = "needs a key, a description and a target"
		}

		if err := take(l.Key, fault); err != nil {
			return err
		}
	}

	return nil
}

// fault is what the switch's declaration lacks, "" for nothing.
func (s *Switch) fault() string {
	switch {
	case s.Key == "" || s.Doc == "" || s.Store == "":
		return "needs a key, a description and a store"
	case !slices.ContainsFunc(s.Values, func(c Choice) bool { return c.Value == s.Default }):
		return fmt.Sprintf("has the default %q, which is none of its values", s.Default)
	case slices.ContainsFunc(s.Values, func(c Choice) bool { return c.Command == "" && c.Value != s.Default }):
		return "has a value no command sets"
	case s.Advised && strings.Contains(s.Key, "."):
		return "takes recommendations, so its key has no dot, which marks a key of config.yml"
	}

	return ""
}

// Choices are the values of a switch that command sets with the value in its field arg beside the fixed fields.
func Choices(command, arg string, fixed map[string]string, values ...string) []Choice {
	out := make([]Choice, 0, len(values))

	for _, v := range values {
		args := map[string]string{arg: v}
		maps.Copy(args, fixed)

		out = append(out, Choice{Value: v, Command: command, Args: args})
	}

	return out
}

// SetByRow is an IsSet: the feature's count query finds a row; false without a store.
func SetByRow(h interface{ Store(feature string) *Store }, feature, query string, args ...any) func(context.Context) (bool, error) {
	return func(ctx context.Context) (bool, error) {
		s := h.Store(feature)
		if s == nil {
			return false, nil
		}

		var n int
		if err := s.Read().QueryRowContext(ctx, query, args...).Scan(&n); err != nil {
			return false, fmt.Errorf("count: %w", err)
		}

		return n > 0, nil
	}
}

// checkSenders refuses a sender set lacks.
func checkSenders(c *Command, set Set) error {
	for _, s := range c.Senders {
		if _, ok := set[s]; !ok {
			return fmt.Errorf("%w: command %q names sender %q, which is no feature", ErrModule, c.Name, s)
		}
	}

	return nil
}

// checkRuns is CheckRuns of one module.
func checkRuns(m *Module) error {
	missing := func(what, id string) error {
		return fmt.Errorf("%w %s: %s %q has no run", ErrModule, m.Name, what, id)
	}

	for i := range m.Jobs {
		if j := &m.Jobs[i]; j.Scheduled() && j.Run == nil {
			return missing("job", j.ID)
		}
	}

	for i := range m.Commands {
		if m.Commands[i].Run == nil {
			return missing("command", m.Commands[i].Name)
		}
	}

	for i := range m.Reclaim {
		if c := &m.Reclaim[i]; c.Held == nil || c.Drop == nil {
			return missing("class", c.Class)
		}
	}

	for _, s := range m.Subscriptions {
		if s.Run == nil {
			return missing("subscription", s.Name)
		}
	}

	if i := slices.IndexFunc(m.Switches, func(s Switch) bool { return s.IsSet == nil || s.Advised && s.InEffect == nil }); i >= 0 {
		return missing("switch", m.Switches[i].Key)
	}

	return checkPins(m)
}

// addSubscriptions refuses an empty name or kind, either twice (one `patrol` row per kind), an unpublished kind, a match key
// outside the kind's keys, a subscription its feature does not hear and a Hear but HearAgents with no subscription.
func (r *Registry) addSubscriptions(m *Module) error {
	for i := range m.Subscriptions {
		s := &m.Subscriptions[i]

		switch {
		case s.Name == "" || s.Kind == "":
			return fmt.Errorf("%w %s: a subscription needs a name and a kind", ErrModule, m.Name)
		case r.subNames[s.Name]:
			return fmt.Errorf("%w %s: subscription %q is declared twice", ErrModule, m.Name, s.Name)
		case r.subKinds[s.Kind]:
			return fmt.Errorf("%w %s: subscription kind %q is declared twice", ErrModule, m.Name, s.Kind)
		}

		if err := checkHeard(r.man, m, s); err != nil {
			return err
		}

		r.subNames[s.Name], r.subKinds[s.Kind] = true, true
	}

	return checkHears(m)
}

// checkHeard refuses a subscription to an unpublished kind, one matching a key the kind lacks and one its feature does not hear.
func checkHeard(man *Manifest, m *Module, s *Subscription) error {
	keys, _ := man.Published(s.Kind)
	match := slices.Sorted(maps.Keys(s.Match))

	switch {
	case man.OwnerOfEvent(s.Kind) == "":
		return fmt.Errorf("%w %s: subscription %q kind %q is in no feature's events", ErrModule, m.Name, s.Name, s.Kind)
	case len(keys) > 0 && slices.ContainsFunc(match, func(k string) bool { return !slices.Contains(keys, k) }):
		return fmt.Errorf("%w %s: subscription %q matches a key kind %q does not carry", ErrModule, m.Name, s.Name, s.Kind)
	case !slices.ContainsFunc(m.Feature.Hears, func(h Hear) bool { return heardBy(&h, s, match) }):
		return fmt.Errorf("%w %s: subscription %q is not in its feature's hears", ErrModule, m.Name, s.Name)
	}

	return nil
}

// checkHears refuses a Hear of the module's feature, HearAgents aside, that no subscription of the module is.
func checkHears(m *Module) error {
	for i := range m.Feature.Hears {
		h := &m.Feature.Hears[i]
		if h.By == HearAgents {
			continue
		}

		if !slices.ContainsFunc(m.Subscriptions, func(s Subscription) bool { return heardBy(h, &s, slices.Sorted(maps.Keys(s.Match))) }) {
			return fmt.Errorf("%w %s: hears %q by %q, which no subscription of the module is", ErrModule, m.Name, h.Kind, h.By)
		}
	}

	return nil
}

// heardBy says h declares s, whose sorted match keys are match.
func heardBy(h *Hear, s *Subscription, match []string) bool {
	return h.By == s.Name && h.Kind == s.Kind && slices.Equal(slices.Sorted(slices.Values(h.Match)), match)
}

// addClasses enters the module's classes; it refuses a class declared twice and a malformed entry pattern.
func (r *Registry) addClasses(m *Module) error {
	for _, c := range m.Reclaim {
		if _, dup := r.classes[c.Class]; dup {
			return fmt.Errorf("%w %s: class %q is declared twice", ErrModule, m.Name, c.Class)
		}

		if err := checkOwned(m.Name, &c.Owns); err != nil {
			return err
		}

		r.classes[c.Class] = c
	}

	return checkOwned(m.Name, &m.Keeps)
}

// checkOwned refuses an entry pattern path.Match cannot read.
func checkOwned(module string, o *Owned) error {
	for _, e := range o.Entries {
		if _, err := path.Match(e, ""); err != nil {
			return fmt.Errorf("%w %s: entry pattern %q: %w", ErrModule, module, e, err)
		}
	}

	return nil
}

// FreshKeep is the keep of a fresh start: its cutoff takes in the current second, which Clean's keep of 0 leaves out, and
// a class applies it to rows a prune job spares for a grace or until they are seen.
const FreshKeep = -time.Second

// RowKeep is how long the rows of a settled class stay before a prune job drops them; ScratchKeep is that of scratch files.
const (
	RowKeep     = 30 * 24 * time.Hour
	ScratchKeep = 14 * 24 * time.Hour
)

func matches(patterns []string, entry string) bool {
	return slices.ContainsFunc(patterns, func(p string) bool {
		ok, _ := path.Match(p, entry)

		return ok
	})
}

// Older lists the paths under work that match the work-relative patterns and were last written more than keep before now.
func Older(work string, patterns []string, keep time.Duration, now time.Time) []string {
	var out []string

	for _, p := range patterns {
		found, _ := filepath.Glob(filepath.Join(work, filepath.FromSlash(p)))

		for _, f := range found {
			if info, err := os.Lstat(f); err == nil && now.Sub(info.ModTime()) > keep && !slices.Contains(out, f) {
				out = append(out, f)
			}
		}
	}

	return out
}

// checkOrder refuses a jobOrder that misses a job, repeats one or names one no module declares.
func (r *Registry) checkOrder() error {
	seen := map[string]bool{}

	for _, id := range r.order {
		if _, ok := r.jobs[id]; !ok || seen[id] {
			return fmt.Errorf("%w: job order names %q, which is unknown or repeated", ErrModule, id)
		}

		seen[id] = true
	}

	if len(seen) != len(r.jobs) {
		return fmt.Errorf("%w: job order lists %d of %d jobs", ErrModule, len(seen), len(r.jobs))
	}

	return nil
}

func (r *Registry) pick(keep func(*Job) bool) []Job {
	out := make([]Job, 0, len(r.order))

	for _, id := range r.order {
		if j := r.jobs[id]; keep(&j) {
			out = append(out, j)
		}
	}

	return out
}

func (r *Registry) ids(keep func(*Job) bool) []string {
	jobs := r.pick(keep)
	out := make([]string, 0, len(jobs))

	for i := range jobs {
		out = append(out, jobs[i].ID)
	}

	return out
}
