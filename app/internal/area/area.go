// Package area is the registry of areas: the agent that knows one part of patrol, the jobs that watch it and its
// deep pass.
package area

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"patrol/internal/agents"
	"patrol/internal/features"
)

const (
	ScopePatrol = "patrol" // this repo only
	ScopeRepos  = "repos"  // a repo under REPOS, named by `--repo`
	ScopeAny    = "any"

	jobsRoot = "scripts/jobs/"
)

// DeepJob is the name of the Go job that queues a feature's deep pass; no script job takes it.
const DeepJob = "deep"

type (
	// Critter is how the page draws the area: a critter kind, and the name that picks its look.
	Critter struct {
		Kind string `json:"kind" yaml:"kind"`
		Name string `json:"name,omitempty" yaml:"name"`
	}

	// AgentJob is a script under scripts/jobs/FEATURE/ and how often it runs and how long it may take; its Area's agent is
	// the Expert of Feature.
	AgentJob struct {
		Feature, Name  string
		Every, Timeout time.Duration
	}

	// Area keeps the YAML tags of Name and Critter: tygo v0.2.21 drops a field tagged `yaml:"-"` from ui/src/api/area.ts.
	Area struct {
		Agent   string   `json:"agent" yaml:"agent"`
		Name    string   `json:"name" yaml:"name"` // the agent's display name
		Title   string   `json:"title" yaml:"title"`
		Critter Critter  `json:"critter" yaml:"critter"`
		Topics  []string `json:"topics" yaml:"topics"`
		Scope   string   `json:"scope" yaml:"scope"`
		// Paths are what the area owns, for the diff its deep pass reads; they trigger nothing.
		Paths []string `json:"paths,omitempty" yaml:"paths"`
		// Jobs are the script jobs of the features the agent is Expert of; none: the area has no job. Deep is the period
		// of its deep pass, the job `DeepFeature/deep`.
		Jobs        []AgentJob    `json:"-" yaml:"-"`
		Deep        time.Duration `json:"-" yaml:"deep"`
		DeepFeature string        `json:"-" yaml:"-"`
		// NoSubscriptions bars the area from setting or closing subscriptions.
		NoSubscriptions bool `json:"-" yaml:"-"`
		// Panels are the extra sections the agent's page shows; Rules, BriefDeep and Docs pick its run prompt.
		Panels    []string `json:"panels,omitempty" yaml:"panels"`
		Rules     string   `json:"-"                yaml:"-"`
		BriefDeep []string `json:"-"                yaml:"-"`
		Docs      []string `json:"-"                yaml:"-"`
	}

	// Areas are the registry in the page's order.
	Areas []Area
)

// MayInstruct reports whether the area may propose instructions: those name a repo under REPOS, which a patrol-scoped area has not.
func (x *Area) MayInstruct() bool { return x.Scope != ScopePatrol }

// BoundOutputs is a copy of outputs without those the row bars: subscribe when off, instructions unless it MayInstruct.
func (x *Area) BoundOutputs(outputs []string) []string {
	return slices.DeleteFunc(slices.Clone(outputs), func(o string) bool {
		return o == features.OutputSubscribe && x.NoSubscriptions || o == features.OutputInstructions && !x.MayInstruct()
	})
}

var (
	ErrAreas  = errors.New("areas")
	agentName = regexp.MustCompile(`^[a-z][a-z-]*$`)
	jobName   = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)
)

// Builtin are the areas of the agents registry, in its order.
func Builtin() Areas {
	var out Areas

	rows := agents.All()

	for i := range rows {
		r := &rows[i]
		if r.Area == nil {
			continue
		}

		out = append(out, Area{Agent: r.Name, Name: r.Nick, Title: r.Area.Title, Critter: Critter{Kind: r.Kind, Name: r.Tool},
			Topics: r.Area.Topics, Scope: r.Area.Scope, Paths: r.Area.Paths,
			NoSubscriptions: r.Subscriptions != nil && !*r.Subscriptions, Panels: r.Panels, Rules: r.Brief.Rules,
			BriefDeep: r.Brief.Deep, Docs: r.Brief.Docs})
	}

	return out
}

// Settings is the agent's effective row: its deep pass, jobs and subscriptions as they stand.
func (x *Area) Settings() agents.Settings {
	on := !x.NoSubscriptions
	s := agents.Settings{Deep: &x.Deep, Subscriptions: &on}

	if len(x.Jobs) > 0 {
		s.Jobs = make(map[string]agents.JobOverride, len(x.Jobs))
	}

	for i := range x.Jobs {
		j := &x.Jobs[i]
		s.Jobs[j.Name] = agents.JobOverride{Every: &j.Every, Timeout: &j.Timeout}
	}

	return s
}

// WithFeatures is a with each feature's script jobs and deep pass given to the area of its Expert; a feature whose Expert
// has no area, and a second deep pass of one agent, are refused.
func (a Areas) WithFeatures(set features.Set) (Areas, error) {
	out := slices.Clone(a)
	for i := range out {
		out[i].Jobs, out[i].Deep, out[i].DeepFeature = nil, 0, ""
	}

	for _, name := range slices.Sorted(maps.Keys(set)) {
		f := set[name]
		if len(f.Scripts) == 0 && f.Deep == 0 {
			continue
		}

		i := slices.IndexFunc(out, func(x Area) bool { return x.Agent == f.Expert })
		if i < 0 {
			return nil, fmt.Errorf("%w: feature %s runs jobs for its expert %q, which has no area", ErrAreas, name, f.Expert)
		}

		x := &out[i]
		for _, sc := range f.Scripts {
			x.Jobs = append(x.Jobs, AgentJob{Feature: name, Name: sc.Name, Every: sc.Every, Timeout: sc.Timeout})
		}

		if f.Deep > 0 {
			if x.DeepFeature != "" {
				return nil, fmt.Errorf("%w: %s has a deep pass in %s and %s", ErrAreas, x.Agent, x.DeepFeature, name)
			}

			x.Deep, x.DeepFeature = f.Deep, name
		}
	}

	return out, nil
}

// Dir is the jobs dir of the feature, relative to the repo root.
func Dir(feature string) string { return jobsRoot + feature }

// ID is the id of the job in job_run and the journal.
func (j *AgentJob) ID() string { return features.ScriptID(j.Feature, j.Name) }

// Path is the script, relative to the repo root.
func (j *AgentJob) Path() string { return Dir(j.Feature) + "/" + j.Name }

// DeepJobID is the id of the agent's deep job, "" when it has no deep pass.
func (x *Area) DeepJobID() string {
	if x.Deep == 0 || x.DeepFeature == "" {
		return ""
	}

	return features.ScriptID(x.DeepFeature, DeepJob)
}

// JobsFeature is the feature a new job of the agent goes to: the one holding its deep pass, else its first job's.
func (x *Area) JobsFeature() string {
	if x.DeepFeature != "" {
		return x.DeepFeature
	}

	if len(x.Jobs) > 0 {
		return x.Jobs[0].Feature
	}

	return "FEATURE"
}

// JobIDs are the ids of the agent's jobs, in name order.
func (x *Area) JobIDs() []string {
	out := make([]string, 0, len(x.Jobs))
	for i := range x.Jobs {
		out = append(out, x.Jobs[i].ID())
	}

	return out
}

// Every is the shortest interval of the agent's jobs, 0 for none.
func (x *Area) Every() time.Duration {
	var least time.Duration

	for _, j := range x.Jobs {
		if least == 0 || j.Every < least {
			least = j.Every
		}
	}

	return least
}

// Get is the area of the agent called name.
func (a Areas) Get(name string) (Area, bool) {
	i := slices.IndexFunc(a, func(x Area) bool { return x.Agent == name })
	if i < 0 {
		return Area{}, false
	}

	return a[i], true
}

func (a Areas) Agents() []string {
	out := make([]string, 0, len(a))
	for i := range a {
		out = append(out, a[i].Agent)
	}

	return out
}

// Check is what needs no files: names, scope, uniqueness, intervals and paths inside the repo.
func (a Areas) Check() error {
	seen := map[string]bool{}

	for i := range a {
		x := &a[i]
		if seen[x.Agent] {
			return fmt.Errorf("%w: %s is listed twice", ErrAreas, x.Agent)
		}

		seen[x.Agent] = true

		if err := x.check(); err != nil {
			return err
		}
	}

	return nil
}

func (x *Area) unnamed() bool { return x.Name == "" || x.Title == "" || x.Critter.Kind == "" }

func (x *Area) check() error {
	switch {
	case !agentName.MatchString(x.Agent) || x.unnamed():
		return fmt.Errorf("%w: %q needs a lowercase agent name, a display name, a title and a critter kind", ErrAreas, x.Agent)
	case x.Scope != ScopePatrol && x.Scope != ScopeRepos && x.Scope != ScopeAny:
		return fmt.Errorf("%w: %s: scope %q is not patrol, repos or any", ErrAreas, x.Agent, x.Scope)
	case x.Deep < 0:
		return fmt.Errorf("%w: %s: deep takes a positive interval or none", ErrAreas, x.Agent)
	}

	if i := slices.IndexFunc(x.Paths, func(p string) bool { return !cleanLocal(p) }); i >= 0 {
		return fmt.Errorf("%w: %s: path %q is not a clean path inside the repo", ErrAreas, x.Agent, x.Paths[i])
	}

	return x.checkJobs()
}

func (x *Area) checkJobs() error {
	for _, j := range x.Jobs {
		if !jobName.MatchString(j.Name) || !jobName.MatchString(j.Feature) || j.Every <= 0 || j.Timeout <= 0 {
			return fmt.Errorf("%w: %s: job %q needs a name of lowercase letters, digits and dashes, and every and timeout above 0",
				ErrAreas, x.Agent, j.Name)
		}

		if j.Name == DeepJob {
			return fmt.Errorf("%w: %s: job %q is the name of the deep job", ErrAreas, x.Agent, j.Name)
		}
	}

	return nil
}

func cleanLocal(p string) bool {
	p = strings.TrimSuffix(p, "/")

	return p != "" && filepath.IsLocal(p) && path.Clean(p) == p
}

// CheckFiles is what needs the repo at root: each agent file and owned path exists, and the jobs of a feature are its
// jobs dir's executables, no more and no fewer.
func (a Areas) CheckFiles(root string) error {
	listed := map[string][]string{}

	for i := range a {
		x := &a[i]

		if _, err := os.Stat(filepath.Join(root, ".claude", "agents", x.Agent+".md")); err != nil {
			return fmt.Errorf("%w: %s: %w", ErrAreas, x.Agent, err)
		}

		for _, p := range x.Paths {
			if _, err := os.Stat(filepath.Join(root, p)); err != nil {
				return fmt.Errorf("%w: %s path: %w", ErrAreas, x.Agent, err)
			}
		}

		for k := range x.Jobs {
			j := &x.Jobs[k]

			if !slices.Contains(JobNames(root, j.Feature), j.Name) {
				return fmt.Errorf("%w: %s lists the job %s, but %s holds no such executable", ErrAreas, x.Agent, j.ID(), Dir(j.Feature))
			}

			listed[j.Feature] = append(listed[j.Feature], j.Name)
		}
	}

	return checkExecutables(root, listed)
}

// checkExecutables refuses an executable under the jobs root that no feature lists.
func checkExecutables(root string, listed map[string][]string) error {
	dirs, err := os.ReadDir(filepath.Join(root, jobsRoot))
	if err != nil {
		return nil //nolint:nilerr // a root without jobs has none to list
	}

	for _, d := range dirs {
		if !d.IsDir() {
			continue
		}

		for _, name := range JobNames(root, d.Name()) {
			if !slices.Contains(listed[d.Name()], name) {
				return fmt.Errorf("%w: %s/%s is an executable, but no feature lists such a job", ErrAreas, Dir(d.Name()), name)
			}
		}
	}

	return nil
}

// JobNames are the executable file names of the feature's jobs dir, sorted; a hidden file is not one.
func JobNames(root, feature string) []string {
	list, err := os.ReadDir(filepath.Join(root, Dir(feature)))
	if err != nil {
		return nil
	}

	var out []string

	for _, e := range list {
		if e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}

		if info, ierr := e.Info(); ierr == nil && info.Mode()&0o111 != 0 {
			out = append(out, e.Name())
		}
	}

	return out
}
