package app

import (
	"errors"
	"io"
	"maps"
	"os"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"

	"patrol/internal/agents"
	"patrol/internal/checks"
	"patrol/internal/config"
	"patrol/internal/features"
	"patrol/internal/lang"
	"patrol/internal/patrol"
	"patrol/internal/proposal"
	"patrol/internal/queue"
	"patrol/internal/session"
	"patrol/internal/tracker"
	"patrol/internal/web"
)

// view is the effective config the Patrol page shows, every value marked set when the site's file names it.
func (a *App) view(sh *shared, s *sections) *web.ConfigView {
	var (
		data []byte
		file string
	)

	if y, ok := a.Config.(*config.YAML); ok {
		data, file = y.Data, y.Path
	}

	v := View(file, data, effective(sh, s), routes(s.profiles, s.patrol.WorkAgents()))

	mark(v, data, s.man)

	return v
}

// mark adds to v, the view of the file data, each row's default, store and whether an edit is live, the file's hash, the
// kind of each key the page edits and the YAML of what the file sets besides them.
func mark(v *web.ConfigView, data []byte, man *features.Manifest) {
	if d, err := defaultView(); err == nil {
		markDefaults(v, d)
	}

	builtin := man.Builtin()

	for _, sec := range v.Sections {
		_, own := builtin[sec.Name]

		for i := range sec.Rows {
			r := &sec.Rows[i]
			r.Store, r.Live = config.FileName, man.Live(sec.Name, r.Key)

			if !own && r.Doc == "" {
				r.Doc = "an option of the local feature " + sec.Name + ", which declares no description"
			}
		}
	}

	markZeros(v, man)

	if len(data) == 0 {
		return
	}

	v.Hash = proposal.Sum(data)

	kinds := map[string]string{}
	for _, k := range man.Settings() {
		kinds[k.Key] = k.Name()
	}

	pieces := configPieces(data, man)

	for i := range v.Sections {
		sec := &v.Sections[i]

		for j := range sec.Rows {
			sec.Rows[j].Edit = kinds[sec.Name+"."+sec.Rows[j].Key]
		}

		sec.Pieces = pieces[sec.Name]
		docPieces(sec)
	}
}

// docPieces gives each piece the code describes no key of, one of a local feature, the doc of its row.
func docPieces(sec *web.ConfigSection) {
	for i := range sec.Pieces {
		p := &sec.Pieces[i]

		if k := rowAt(sec.Rows, p.Key); p.Doc == "" && k >= 0 {
			p.Doc = sec.Rows[k].Doc
		}
	}
}

func rowAt(rows []web.ConfigRow, key string) int {
	return slices.IndexFunc(rows, func(r web.ConfigRow) bool { return r.Key == key })
}

// markZeros sets on each row what 0 means for its key.
func markZeros(v *web.ConfigView, man *features.Manifest) {
	zeros := map[string]string{}
	for _, k := range man.Settings() {
		zeros[k.Key] = k.Zero
	}

	for _, sec := range v.Sections {
		for i := range sec.Rows {
			sec.Rows[i].Zero = zeros[sec.Name+"."+sec.Rows[i].Key]
		}
	}
}

// addZeros gives n, the encoded section, a 0 for every key that declares what 0 means and that it lacks, so the key
// keeps its row.
func addZeros(n *yaml.Node, name string, sec any) {
	for _, k := range features.SectionSettings(name, sec) {
		if k.Zero != "" {
			addZero(n, strings.Split(strings.TrimPrefix(k.Key, name+"."), "."))
		}
	}
}

func addZero(n *yaml.Node, path []string) {
	for i, part := range path {
		if n.Kind != yaml.MappingNode {
			return
		}

		next := lookup(n, part)
		if next == nil {
			next = &yaml.Node{Kind: yaml.MappingNode}
			if i == len(path)-1 {
				next = &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!int", Value: "0"}
			}

			// An empty mapping encodes in flow style.
			n.Style = 0
			at := len(n.Content)

			if i > 0 && path[i-1] == "steps" {
				at = sortedAt(n, part)
			}

			n.Content = slices.Insert(n.Content, at, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: part}, next)
		}

		n = next
	}
}

// sortedAt is the index in the content of the mapping n of its first key that sorts after key, else its length.
func sortedAt(n *yaml.Node, key string) int {
	for i := 0; i+1 < len(n.Content); i += 2 {
		if n.Content[i].Value > key {
			return i
		}
	}

	return len(n.Content)
}

// defaultView is the view of an empty document: every value is the code default.
func defaultView() (*web.ConfigView, error) {
	y := &config.YAML{Strict: true}

	sh, err := readShared(y, io.Discard)
	if err != nil {
		return nil, err
	}

	s, err := readSections(y)
	if err != nil {
		return nil, err
	}

	return View("", nil, effective(sh, s), nil), nil
}

// markDefaults sets each row's Builtin: an unset row's own value, a set one's as d has it, "" for a key d lacks; a set row
// equal to a value d has is marked Default.
func markDefaults(v, d *web.ConfigView) {
	want := map[string]string{}

	for _, sec := range d.Sections {
		for i := range sec.Rows {
			want[sec.Name+"\x00"+sec.Rows[i].Key] = sec.Rows[i].Value
		}
	}

	for i := range v.Sections {
		sec := &v.Sections[i]

		for j := range sec.Rows {
			r := &sec.Rows[j]
			val, ok := want[sec.Name+"\x00"+r.Key]

			if !r.Set {
				r.Builtin = r.Value

				continue
			}

			r.Builtin, r.Default = val, ok && val == r.Value
		}
	}
}

// liveView is loaded with its hash, pieces and live rows, and any other row whose value is the same, as disk, already
// marked, has them; loaded stays as it is.
func liveView(loaded, disk *web.ConfigView, live func(section, key string) bool) *web.ConfigView {
	out := *loaded
	out.Hash = disk.Hash
	out.Sections = slices.Clone(loaded.Sections)

	at := func(secs []web.ConfigSection, name string) int {
		return slices.IndexFunc(secs, func(s web.ConfigSection) bool { return s.Name == name })
	}

	for i := range out.Sections {
		sec := &out.Sections[i]
		sec.Pieces = nil

		if k := at(disk.Sections, sec.Name); k >= 0 {
			sec.Rows = liveRows(sec.Rows, disk.Sections[k].Rows, func(key string) bool { return live(sec.Name, key) })
			sec.Pieces = disk.Sections[k].Pieces
		}
	}

	for _, sec := range disk.Sections {
		if len(sec.Pieces) > 0 && at(out.Sections, sec.Name) < 0 {
			out.Sections = append(out.Sections, web.ConfigSection{Name: sec.Name, Rows: []web.ConfigRow{}, Pieces: sec.Pieces})
		}
	}

	return &out
}

// liveRows keeps loaded's order; a live row only disk has follows the one before it there.
func liveRows(loaded, disk []web.ConfigRow, live func(key string) bool) []web.ConfigRow {
	out := make([]web.ConfigRow, 0, len(loaded))

	for i := range loaded {
		r := &loaded[i]
		k := rowAt(disk, r.Key)

		switch {
		case k >= 0 && (live(r.Key) || disk[k].Value == r.Value):
			out = append(out, disk[k])
		case !live(r.Key):
			out = append(out, *r)
		}
	}

	next := 0

	for i := range disk {
		r := &disk[i]

		k := rowAt(out, r.Key)
		if k < 0 && live(r.Key) {
			out, k = slices.Insert(out, next, *r), next
		}

		if k >= 0 {
			next = k + 1
		}
	}

	return out
}

// effective are the feature sections of the config in effect: what the file sets over the defaults, the features, jobs
// and checks merged, and what patrol computed from them.
func effective(sh *shared, s *sections) map[string]any {
	c, secs := s.patrol, s.secs
	if secs == nil {
		return nil
	}

	secs.PutTuning(&c.Tuning)
	secs.Put("app", "log", sh.logger)
	secs.Put("app", "paths", sh.paths)
	secs.Put("app", "languages", guideRows(sh.text, s.profiles.Names()))
	secs.Put("claude", "profiles", profileRows(s.profiles))
	secs.Put("claude", "folders", folderRows(s.profiles))
	secs.Put("sessions", "", &c.Sessions)
	secs.Put("team", "agents", agentRows(*s.agents, c))
	secs.Put("team", "experts", &c.Experts)
	secs.Put("issues", "", inEffect(&c.Issues))
	secs.Put("issues", "limits", c.Flow.Issues)
	secs.Put("tasks", "make", &sh.gate.Make)
	secs.Put("tasks", "limits", c.Flow.Parts)
	secs.Put("tasks", "slots", &c.Leaders.Foreman.Slots)
	secs.Put("tasks", "part_parallel", &c.Leaders.Foreman.PartParallel)
	secs.Put("tasks", "stuck_after", &c.Leaders.Foreman.StuckAfter)
	secs.Put("reviews", "slots", &c.Leaders.Inspector.Slots)
	secs.Put("reviews", "stale_after", &c.Leaders.Inspector.StaleAfter)
	secs.Put("tasks", "steps", &c.Leaders.Foreman.Steps)
	secs.Put("reviews", "steps", &c.Leaders.Inspector.Steps)
	secs.Put("gitlab", "", s.gitlab)
	secs.Put("gitlab", "", s.team)
	secs.Put("rollouts", "release", &c.Release)
	secs.Put("rollouts", "kube", sh.kube)
	secs.Put("security", "gate", sh.gate)
	secs.Put("security", "sandbox", sh.security)
	secs.Put("repositories", "repos", sh.gate.Repositories)
	secs.Put("repositories", "worktree", s.worktree)
	secs.Put("kind", "", sh.kind)
	secs.Put("kind", "devkube", sh.devkube)
	secs.Put("page", "", &c.UI)
	secs.Put("docker", "", sh.docker)
	secs.Put("jira", "", s.jira)
	secs.Put("plugins", "", s.plugins)

	effectiveBlocks(secs, sh, s)

	out := map[string]any{}
	for _, name := range secs.Names() {
		out[name] = secs.Section(name)
	}

	return out
}

// inEffect is c with what the queue takes where the file is silent, so each such key has a row.
func inEffect(c *queue.Config) *queue.Config {
	out := *c
	out.Parallel, out.Budget = c.Slots(), c.BudgetPercent()

	steps := map[string]queue.Step{}
	maps.Copy(steps, c.Steps)

	land := steps[queue.StepLand]
	land.Batch = c.LandBatch()
	steps[queue.StepLand] = land

	for _, name := range []string{tracker.StepTriage, tracker.StepGroom} {
		slot, step := c.TakesSlot(name), steps[name]
		step.Slot = &slot
		steps[name] = step
	}

	out.Steps = steps

	return &out
}

// effectiveBlocks lays each feature's merged row, its jobs and its checks in effect over the common blocks of its section.
func effectiveBlocks(secs *patrol.Sections, sh *shared, s *sections) {
	built := patrol.DefaultFeatures(s.man)

	for _, name := range secs.Names() {
		c := secs.Common(name)
		if c == nil {
			continue
		}

		f := s.patrol.Features[name]
		*c = features.Common{Needs: f.Needs, Live: f.Live, Ready: f.Ready, Power: f.Power, What: f.What, Icon: f.Icon,
			Allow: c.Allow, Jobs: jobsOf(built[name].Jobs, s.patrol.Jobs)}
	}

	for _, check := range slices.Sorted(maps.Keys(*sh.checks)) {
		if c := secs.Common(checkHome(built, check)); c != nil {
			if c.Checks == nil {
				c.Checks = checks.Config{}
			}

			c.Checks[check] = (*sh.checks)[check]
		}
	}
}

// jobsOf are the rows in effect of the named jobs, nil for none.
func jobsOf(names []string, rows map[string]patrol.JobConfig) map[string]features.JobRow {
	var out map[string]features.JobRow

	for _, job := range names {
		if row, ok := rows[job]; ok {
			if out == nil {
				out = map[string]features.JobRow{}
			}

			out[job] = row
		}
	}

	return out
}

// checkHome is the feature whose section shows the check: the first that lists it, else app.
func checkHome(built features.Set, check string) string {
	for _, name := range slices.Sorted(maps.Keys(built)) {
		if f := built[name]; slices.Contains(f.Checks, check) || slices.Contains(f.Live, check) || slices.Contains(f.Ready, check) {
			return name
		}
	}

	return featureApp
}

// agentRows are the agents rows with the area and leader settings in effect, so a built-in value shows as a default.
func agentRows(am session.AgentModels, c *patrol.Config) session.AgentModels {
	out := make(session.AgentModels, len(am))

	for name := range am {
		var s agents.Settings

		row := am[name]

		if x, ok := c.Areas.Get(name); ok {
			s = x.Settings()
		}

		row.Settings = s
		out[name] = row
	}

	return out
}

// folderRows are the folders of p, never nil.
func folderRows(p *session.Profiles) []session.Folder {
	if p == nil || p.Folders == nil {
		return []session.Folder{}
	}

	return p.Folders
}

// routes are the profile each kind of session runs on, as session.Profiles.Route picks it, then each folder's.
func routes(p *session.Profiles, workAgents []string) []web.ProfileRoute {
	row := func(what, profile string) web.ProfileRoute {
		return web.ProfileRoute{Sessions: what, Profile: profile, Dir: p.Dir(profile)}
	}

	folders := folderRows(p)

	work, patrolHome := session.RouteWork, session.RoutePatrol
	if p != nil && p.Repos != "" {
		work = p.FolderProfile(p.Repos)
	}

	if p != nil && p.Root != "" {
		patrolHome = p.FolderProfile(p.Root)
	}

	out := []web.ProfileRoute{
		row("planner, chats, rollout checks, terminals", work),
		row("part and review steps", work),
		row("area runs of "+strings.Join(workAgents, ", "), work),
		row("issue steps and every other area run", patrolHome),
		{Sessions: "expert calls", Profile: "the caller's; without one, its agent's"},
	}

	out = slices.Grow(out, len(folders))

	for _, f := range folders {
		out = append(out, row("folder "+f.Name+" "+f.Path, f.Profile))
	}

	return out
}

// View flattens the feature sections into rows, each a leaf of its section as yaml encodes it.
func View(file string, data []byte, secs map[string]any, routes []web.ProfileRoute) *web.ConfigView {
	var doc yaml.Node

	_ = yaml.Unmarshal(data, &doc)

	v := &web.ConfigView{File: file, Routes: routes}

	for _, name := range slices.Sorted(maps.Keys(secs)) {
		var n yaml.Node

		if n.Encode(secs[name]) != nil {
			continue
		}

		addZeros(&n, name, secs[name])

		root := config.Section{Name: name, Type: reflect.TypeOf(secs[name]).Elem()}.Key()
		out := web.ConfigSection{Name: name, Rows: []web.ConfigRow{}}

		keep := func(key string) bool { return shownBlank(name, key) }
		secrets := secretPaths(reflect.TypeOf(secs[name]), "", 0)

		flatten(&n, "", keep, func(key, value string) {
			d := config.Doc(&root, key)
			if sub, ok := strings.CutPrefix(key, sectionLanguage+"."+guideKey+"."); ok && name == featureApp && guideDoc(sub) != "" {
				d = guideDoc(sub)
			}

			if value != "" && value != "[]" && underAny(key, secrets) {
				value = redacted
			}

			if key == allowKey {
				v.Allowed = append(v.Allowed, grantRows(name, value)...)
			}

			out.Rows = append(out.Rows, web.ConfigRow{Key: key, Value: value, Set: present(&doc, name, key), Doc: d})
		})

		if len(out.Rows) > 0 {
			v.Sections = append(v.Sections, out)
		}
	}

	return v
}

const maxSecretDepth = 8

// secretPaths are the yaml key paths of the fields of t, a struct or a pointer to one, tagged `secret:"true"`.
func secretPaths(t reflect.Type, prefix string, depth int) []string {
	for t != nil && t.Kind() == reflect.Pointer {
		t = t.Elem()
	}

	if t == nil || t.Kind() != reflect.Struct || depth > maxSecretDepth {
		return nil
	}

	var out []string

	for f := range t.Fields() {
		name, opts, _ := strings.Cut(f.Tag.Get("yaml"), ",")
		if name == "-" || !f.IsExported() {
			continue
		}

		key := prefix

		if !strings.Contains(opts, "inline") {
			if name == "" {
				name = strings.ToLower(f.Name)
			}

			key = strings.TrimPrefix(prefix+"."+name, ".")
		}

		if f.Tag.Get("secret") == "true" {
			out = append(out, key)

			continue
		}

		out = append(out, secretPaths(f.Type, key, depth+1)...)
	}

	return out
}

// underAny says key is one of paths or a key under one, a list item included.
func underAny(key string, paths []string) bool {
	return slices.ContainsFunc(paths, func(p string) bool {
		return key == p || strings.HasPrefix(key, p+".") || strings.HasPrefix(key, p+"[")
	})
}

// secretKeys are the `section.key` paths of the config values tagged `secret:"true"`.
func secretKeys() ([]string, error) {
	man, err := NewManifest()
	if err != nil {
		return nil, err
	}

	return manifestSecrets(man), nil
}

// manifestSecrets are the secretKeys of the sections of man.
func manifestSecrets(man *features.Manifest) []string {
	var out []string

	for name := range man.Builtin() {
		for _, p := range secretPaths(reflect.TypeOf(man.Section(name)), "", 0) {
			out = append(out, name+"."+p)
		}
	}

	return out
}

// holdsSecret says the value of key may hold one of secrets: it is one, or lies under or above one.
func holdsSecret(key string, secrets []string) bool {
	return underAny(key, secrets) ||
		slices.ContainsFunc(secrets, func(p string) bool { return strings.HasPrefix(p, key+".") })
}

// maskedValue stands for a secret; it is a value the validators of every secret key take.
const maskedValue = "redacted: redacted"

// errMask names no value: the parser's own error may quote one.
var errMask = errors.New("config.yml does not parse")

// maskSecrets is the config document data without comments and with maskedValue for every value at secrets.
func maskSecrets(data []byte, secrets []string) ([]byte, error) {
	doc, err := maskedDoc(data, secrets, maskedValue)
	if err != nil || len(doc.Content) == 0 {
		return nil, err
	}

	out, err := yaml.Marshal(doc)
	if err != nil {
		return nil, errMask
	}

	return out, nil
}

// maskedDoc is the document data without comments and with mask for every value at secrets, empty for an empty one.
func maskedDoc(data []byte, secrets []string, mask string) (*yaml.Node, error) {
	var (
		doc    yaml.Node
		cycles any
	)

	// Only a decode into a value refuses an anchor that holds itself, which the walk below would follow forever.
	if yaml.Unmarshal(data, &cycles) != nil || yaml.Unmarshal(data, &doc) != nil {
		return nil, errMask
	}

	if len(doc.Content) == 0 {
		return &doc, nil
	}

	dropComments(&doc)

	for _, p := range secrets {
		maskAt(doc.Content[0], strings.Split(p, "."), mask)
	}

	return &doc, nil
}

func dropComments(n *yaml.Node) {
	n.HeadComment, n.LineComment, n.FootComment = "", "", ""

	for _, c := range n.Content {
		dropComments(c)
	}
}

// mergeKey takes the keys of another mapping into its own.
const mergeKey = "<<"

// maskAt puts mask for what n holds at path, through aliases and merge keys.
func maskAt(n *yaml.Node, path []string, mask string) {
	switch {
	case n.Kind == yaml.AliasNode:
		maskAt(n.Alias, path, mask)
	case len(path) == 0:
		maskAll(n, mask)
	case n.Kind == yaml.SequenceNode: // the list of a merge key
		for _, c := range n.Content {
			maskAt(c, path, mask)
		}
	case n.Kind == yaml.MappingNode:
		for i := 0; i+1 < len(n.Content); i += 2 {
			switch n.Content[i].Value {
			case path[0]:
				maskAt(n.Content[i+1], path[1:], mask)
			case mergeKey:
				maskAt(n.Content[i+1], path, mask)
			}
		}
	}
}

func maskAll(n *yaml.Node, mask string) {
	switch n.Kind {
	case yaml.AliasNode:
		maskAll(n.Alias, mask)
	case yaml.ScalarNode:
		if n.Value != "" && n.Tag != "!!null" {
			n.SetString(mask)
			n.Style = 0
		}
	case yaml.MappingNode:
		for i := 1; i < len(n.Content); i += 2 {
			maskAll(n.Content[i], mask)
		}
	case yaml.SequenceNode, yaml.DocumentNode:
		for _, c := range n.Content {
			maskAll(c, mask)
		}
	}
}

const allowKey = "allow"

// grantRows are the dangerous capabilities among value, a flow list of capability names, as feature's grants.
func grantRows(feature, value string) []web.ConfigGrant {
	var out []web.ConfigGrant

	for name := range strings.SplitSeq(strings.Trim(value, "[]"), ",") {
		c := features.Capability(strings.TrimSpace(name))

		for _, info := range features.Capabilities() {
			if info.Name == c && info.Dangerous {
				out = append(out, web.ConfigGrant{Feature: feature, Capability: string(c), Does: info.Does})
			}
		}
	}

	return out
}

// flatten calls row for every leaf of n: a scalar, an empty mapping, or a list of scalars; a mapping of empty strings,
// such as an unbounded agent's floor, has none unless keep says its key is shown.
func flatten(n *yaml.Node, key string, keep func(key string) bool, row func(key, value string)) {
	switch {
	case n.Kind == yaml.MappingNode && len(n.Content) > 0:
		flattenMapping(n, key, keep, row)
	case n.Kind == yaml.SequenceNode && slicesHaveMappings(n):
		for i, c := range n.Content {
			flatten(c, key+"["+strconv.Itoa(i)+"]", keep, row)
		}
	case n.Kind == yaml.ScalarNode:
		row(key, config.Short(n.Value))
	default:
		n.Style = yaml.FlowStyle

		out, err := yaml.Marshal(n)
		if err == nil {
			row(key, strings.TrimSpace(string(out)))
		}
	}
}

func flattenMapping(n *yaml.Node, key string, keep func(key string) bool, row func(key, value string)) {
	if blank(n) && !keep(key) {
		return
	}

	for i := 0; i+1 < len(n.Content); i += 2 {
		flatten(n.Content[i+1], join(key, n.Content[i].Value), keep, row)
	}
}

const (
	guideKey        = "user_guide"
	sectionProfiles = "profiles"
	sectionLanguage = "languages"
	featureApp      = "app"
	featureClaude   = "claude"
	featureKind     = "kind"
)

// guideDoc describes a user guide key every config shows, "" for another.
func guideDoc(key string) string {
	switch key {
	case lang.GuideAll:
		return "the file every session gets"
	case session.RoutePatrol:
		return "the file the sessions of the patrol profile get"
	case session.RouteWork:
		return "the file the sessions of the work profile get"
	case "":
		return ""
	}

	return "the file the sessions of the " + key + " profile get"
}

// shownBlank says a mapping of empty values still shows its rows: a profile of a section and the user guide.
func shownBlank(feature, key string) bool {
	name, isProfile := strings.CutPrefix(key, sectionProfiles+".")

	return feature == featureClaude && isProfile && !strings.Contains(name, ".") ||
		feature == featureApp && key == sectionLanguage+"."+guideKey
}

// profileRows are the profiles of p, a route name the map lacks with claude's default dir.
func profileRows(p *session.Profiles) map[string]session.Profile {
	out := map[string]session.Profile{}

	for _, name := range p.Names() {
		out[name] = session.Profile{}
	}

	if p != nil {
		maps.Copy(out, p.Dirs)
	}

	return out
}

// guideRows is c with the user guide holding all and every profile, empty when unset.
func guideRows(c *lang.Config, profiles []string) *lang.Config {
	if c == nil {
		return nil
	}

	out := *c
	out.UserGuide = lang.UserGuide{}

	for _, key := range append([]string{lang.GuideAll}, profiles...) {
		out.UserGuide[key] = ""
	}

	maps.Copy(out.UserGuide, c.UserGuide)

	return &out
}

func blank(n *yaml.Node) bool {
	for i := 1; i < len(n.Content); i += 2 {
		if c := n.Content[i]; c.Kind != yaml.ScalarNode || c.Value != "" {
			return false
		}
	}

	return true
}

func slicesHaveMappings(n *yaml.Node) bool {
	for _, c := range n.Content {
		if c.Kind == yaml.MappingNode {
			return true
		}
	}

	return false
}

func join(key, sub string) string {
	if key == "" {
		return sub
	}

	return key + "." + sub
}

// present says the site's document names the key under section; a list index counts as its list.
func present(doc *yaml.Node, section, key string) bool {
	if len(doc.Content) == 0 {
		return false
	}

	n := lookup(doc.Content[0], section)

	for part := range strings.SplitSeq(key, ".") {
		if n == nil {
			return false
		}

		name, idx, indexed := strings.Cut(part, "[")
		if name != "" {
			n = lookup(n, name)
		}

		if n == nil || !indexed {
			continue
		}

		i, _ := strconv.Atoi(strings.TrimSuffix(idx, "]"))
		if n.Kind != yaml.SequenceNode || i >= len(n.Content) {
			return n != nil
		}

		n = n.Content[i]
	}

	return n != nil
}

func lookup(n *yaml.Node, key string) *yaml.Node {
	if n == nil || n.Kind != yaml.MappingNode {
		return nil
	}

	for i := 0; i+1 < len(n.Content); i += 2 {
		if n.Content[i].Value == key {
			return n.Content[i+1]
		}
	}

	return nil
}

// ConfigViewOf is the page's config view of the document y: every value in effect by feature, each marked set or default.
func ConfigViewOf(y *config.YAML) (*web.ConfigView, error) {
	sh, err := readShared(y, os.Stderr)
	if err != nil {
		return nil, err
	}

	s, err := readSections(y)
	if err != nil {
		return nil, err
	}

	v := View(y.Path, y.Data, effective(sh, s), nil)
	mark(v, y.Data, s.man)

	return v, nil
}
