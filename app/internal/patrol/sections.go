package patrol

import (
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"time"

	"patrol/internal/checks"
	"patrol/internal/config"
	"patrol/internal/features"
	"patrol/internal/flow"
	"patrol/internal/leader"
	"patrol/internal/localfeatures"
	"patrol/internal/queue"
	"patrol/internal/session"
	"patrol/internal/web"
)

// Sections are the feature sections of a config file, each decoded into the Section its feature declares.
type Sections struct {
	man    *features.Manifest
	by     map[string]any
	locals []localfeatures.Row
}

// localSection is a local feature's section: the common blocks, enable, the source dir and the feature's own keys.
type localSection struct {
	features.Common `yaml:",inline"`

	Options map[string]any `yaml:",inline"`
	Enable  bool           `yaml:"enable" doc:"whether the build compiles the local feature in and patrol runs it"`
	Path    string         `yaml:"path,omitempty" doc:"the dir of the feature's source, absolute or ~/, instead of local/features/NAME"`
}

// commonOnly is the section of a feature that declares no keys of its own.
type commonOnly struct {
	features.Common `yaml:",inline"`
}

// ReadSections decodes each feature's section of p strictly, every error reported at once; a root key that is no
// built-in feature is a local feature when it sets enable.
func ReadSections(man *features.Manifest, p config.Parser) (*Sections, error) {
	s := &Sections{man: man, by: map[string]any{}}
	builtin := man.Builtin()

	errs := s.readBuiltin(p, builtin)

	for _, name := range config.Roots(p) {
		if _, ok := builtin[name]; !ok {
			errs = append(errs, s.readLocal(p, name))
		}
	}

	return s, joinErrors(errs)
}

// fixedKeys refuses the keys of the feature's section that its declaration owns.
func fixedKeys(p config.Parser, name string, sec any) error {
	own := yamlFields(reflect.ValueOf(sec))

	keys, err := config.FeatureKeys(p, name)
	if err != nil {
		return nil //nolint:nilerr // an absent section holds no key
	}

	for _, k := range slices.Sorted(maps.Keys(keys)) {
		if _, mine := own[k]; !mine && slices.Contains(features.FixedFields(), k) {
			return fmt.Errorf("%w: %s.%s is fixed: the declaration of %s owns it", config.ErrKeys, name, k, name)
		}
	}

	return nil
}

// fixedOption is the first option of a local feature that names a field its declaration owns, "" for none.
func fixedOption(opts map[string]any) string {
	for _, k := range slices.Sorted(maps.Keys(opts)) {
		if slices.Contains(features.FixedFields(), k) {
			return k
		}
	}

	return ""
}

// isLocal says the root key name sets enable.
func isLocal(p config.Parser, name string) bool {
	keys, err := config.FeatureKeys(p, name)

	return err == nil && keys["enable"] != nil
}

// Section is the section of the feature name, nil for one the file has not got.
func (s *Sections) Section(name string) any { return s.by[name] }

// Features are the built-in features with each section's blocks merged in, the local ones added.
func (s *Sections) Features(base features.Set) (features.Set, error) {
	out := features.Set{}
	maps.Copy(out, base)

	var errs []error

	commons := s.commons()

	for _, name := range slices.Sorted(maps.Keys(commons)) {
		c := *commons[name]
		if _, local := s.by[name].(*localSection); local {
			c.Allow = nil // it goes with the row to joinLocal
		}

		if err := out.Apply(name, &c); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", name, err))
		}
	}

	return out, joinErrors(errs)
}

// Jobs are the job rows of every section, each a job of the feature that holds it.
func (s *Sections) Jobs() (map[string]JobConfig, error) {
	out := map[string]JobConfig{}
	owned := s.man.Builtin()

	var errs []error

	commons := s.commons()

	for _, name := range slices.Sorted(maps.Keys(commons)) {
		for _, job := range slices.Sorted(maps.Keys(commons[name].Jobs)) {
			if f, ok := owned[name]; ok && !slices.Contains(f.Jobs, job) {
				errs = append(errs, fmt.Errorf("%w: %s.jobs.%s is not a job of %s", config.ErrKeys, name, job, name))

				continue
			}

			out[job] = commons[name].Jobs[job]
		}
	}

	return out, joinErrors(errs)
}

// Checks are the built-in checks with the rows of every section laid over them by name.
func (s *Sections) Checks() (*checks.Config, error) {
	out := DefaultChecks(s.man)
	seen := map[string]string{}

	var errs []error

	commons := s.commons()

	for _, name := range slices.Sorted(maps.Keys(commons)) {
		for _, check := range slices.Sorted(maps.Keys(commons[name].Checks)) {
			if first, dup := seen[check]; dup {
				errs = append(errs, fmt.Errorf("%w: checks.%s is set by %s and by %s", config.ErrKeys, check, first, name))

				continue
			}

			seen[check] = name
			(*out)[check] = commons[name].Checks[check]
		}
	}

	s.setCheckTargets(out, seen)

	if err := joinErrors(errs); err != nil {
		return out, err
	}

	if err := out.ValidateWith(s.Tuning().ChecksTimeout); err != nil {
		return out, fmt.Errorf("config checks: %w", err)
	}

	return out, nil
}

// Session is the sessions section's settings.
func (s *Sections) Session() *session.Config {
	if c := inlineOf[session.Config](s.by["sessions"]); c != nil {
		return c
	}

	return session.DefaultConfig()
}

// Web is the page section's settings.
func (s *Sections) Web() *web.Config {
	c := inlineOf[web.Config](s.by["page"])
	if c == nil {
		c = web.DefaultConfig()
	}

	c.Manifest = s.man

	return c
}

// ReadWeb reads the page section of p.
func ReadWeb(man *features.Manifest, p config.Parser) (*web.Config, error) {
	secs, err := ReadSections(man, p)
	if err != nil {
		return nil, err
	}

	return secs.Web(), nil
}

// ReadChecks is the checks of p's sections.
func ReadChecks(man *features.Manifest, p config.Parser) (*checks.Config, error) {
	s, err := ReadSections(man, p)
	if err != nil {
		return nil, err
	}

	return s.Checks()
}

// Tuning is the defaults with the tuning keys of every section laid over them.
func (s *Sections) Tuning() *Tuning {
	t := DefaultTuning()
	dst := reflect.ValueOf(t).Elem()

	for _, sec := range s.by {
		for name, field := range yamlFields(reflect.ValueOf(sec)) {
			if d := byYAML(dst, name); d.IsValid() && d.Type() == field.Type() {
				d.Set(field)
			}
		}
	}

	return t
}

func joinErrors(errs []error) error { return errors.Join(errs...) }

// Names are the features whose sections were read, sorted.
func (s *Sections) Names() []string { return slices.Sorted(maps.Keys(s.by)) }

// Put lays v over the field of the section of the feature name that yaml knows as key; an empty key is the inline
// struct of v's type. A pointer v gives its value.
func (s *Sections) Put(name, key string, v any) {
	sec, ok := s.by[name]
	if !ok || v == nil {
		return
	}

	val := valueOf(v)
	if !val.IsValid() {
		return
	}

	if key == "" {
		putInline(sec, val)

		return
	}

	if f, found := yamlFields(reflect.ValueOf(sec))[key]; found {
		putField(f, val)
	}
}

// PutTuning lays the tuning keys of t over every section that declares them.
func (s *Sections) PutTuning(t *Tuning) {
	src := reflect.ValueOf(t).Elem()

	for _, sec := range s.by {
		for name, field := range yamlFields(reflect.ValueOf(sec)) {
			if d := byYAML(src, name); d.IsValid() && d.Type() == field.Type() {
				field.Set(d)
			}
		}
	}
}

// Common is the blocks of the section of the feature name, nil for one without.
func (s *Sections) Common(name string) *features.Common { return commonOf(s.by[name]) }

// setCheckTargets lays the targets that sections set on their checks over the built-in ones; a check row of the same
// name, which seen lists, wins.
func (s *Sections) setCheckTargets(out *checks.Config, seen map[string]string) {
	for _, name := range slices.Sorted(maps.Keys(s.by)) {
		t, ok := s.by[name].(interface{ CheckTargets() map[string]string })
		if !ok {
			continue
		}

		for check, target := range t.CheckTargets() {
			if c, found := (*out)[check]; found && seen[check] == "" && target != "" {
				c.Target = target
				(*out)[check] = c
			}
		}
	}
}

// commons are the common blocks of every section read, by feature name.
func (s *Sections) commons() map[string]*features.Common {
	out := map[string]*features.Common{}

	for name, sec := range s.by {
		if c := commonOf(sec); c != nil {
			out[name] = c
		}
	}

	return out
}

// queue is the issues section's queue settings.
func (s *Sections) queue() *queue.Config {
	if q := inlineOf[queue.Config](s.by["issues"]); q != nil {
		return q
	}

	return queue.Default()
}

// flow is the limits of the issues and tasks sections.
func (s *Sections) flow() *flow.Config {
	c := flow.DefaultConfig()

	if l, ok := fieldOf[flow.IssueLimits](s.by["issues"], "limits"); ok {
		c.Issues = l
	}

	if l, ok := fieldOf[flow.PartLimits](s.by["tasks"], "limits"); ok {
		c.Parts = l
	}

	return c
}

// leaderRows are the leaders' limits the tasks and reviews sections set.
func (s *Sections) leaderRows() *leader.Rows {
	var r leader.Rows

	r.Foreman.Slots, _ = fieldOf[*int](s.by["tasks"], "slots")
	r.Foreman.PartParallel, _ = fieldOf[*int](s.by["tasks"], "part_parallel")
	r.Foreman.StuckAfter, _ = fieldOf[*time.Duration](s.by["tasks"], "stuck_after")
	r.Inspector.Slots, _ = fieldOf[*int](s.by["reviews"], "slots")
	r.Inspector.StaleAfter, _ = fieldOf[*time.Duration](s.by["reviews"], "stale_after")
	r.Foreman.Steps, _ = fieldOf[map[string]leader.StepLimit](s.by["tasks"], "steps")
	r.Inspector.Steps, _ = fieldOf[map[string]leader.StepLimit](s.by["reviews"], "steps")

	return &r
}

// readBuiltin reads the section of each built-in feature, laying the tuning defaults under it.
func (s *Sections) readBuiltin(p config.Parser, builtin features.Set) []error {
	defaults := DefaultTuning()

	var errs []error

	for _, name := range slices.Sorted(maps.Keys(builtin)) {
		sec := s.man.Section(name)
		if sec == nil {
			sec = new(commonOnly)
		}

		fillTuning(sec, defaults)

		if err := fixedKeys(p, name, sec); err != nil {
			errs = append(errs, err)

			continue
		}

		if err := config.ParseSection(p, name, sec); err != nil && !errors.Is(err, config.ErrNotFound) {
			errs = append(errs, err)

			continue
		}

		s.by[name] = sec
	}

	return errs
}

// readLocal reads the root key name as a local feature; it is no feature without enable.
func (s *Sections) readLocal(p config.Parser, name string) error {
	sec := new(localSection)

	if !isLocal(p, name) {
		return fmt.Errorf("%w: unknown key %s: no feature of that name, and a local feature sets enable", config.ErrKeys, name)
	}

	if err := config.ParseSection(p, name, sec); err != nil {
		return err
	}

	if k := fixedOption(sec.Options); k != "" {
		return fmt.Errorf("%w: %s.%s is fixed: the declaration of a feature owns it", config.ErrKeys, name, k)
	}

	s.by[name] = sec
	s.locals = append(s.locals,
		localfeatures.Row{Enable: sec.Enable, Name: name, Path: sec.Path, Options: sec.Options, Allow: sec.Allow})

	return nil
}
