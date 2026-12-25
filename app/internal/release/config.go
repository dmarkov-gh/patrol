package release

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"patrol/internal/rollouts"
)

const (
	refBranch = "branch"
	refTag    = "tag"
	choices   = "choices"
)

var (
	ErrConfig = errors.New("patrol config")
	ErrPick   = errors.New("rollout pick")
)

type (
	// Config is the part of patrol's config releases and rollouts read.
	Config struct {
		Labels          DeployLabels
		DeployJobs      DeployJobs
		Release         Tagging
		RolloutChecks   map[string][]string
		RolloutParallel int
		RolloutTimeout  time.Duration
		RolloutStuck    time.Duration
		// PipelineWait is how long after a merge its main pipeline may stay unstarted.
		PipelineWait time.Duration
		// MergeWait is how long a merged MR may lack its merge commit; NextTagsTTL how long a project's next tags stay read.
		MergeWait, NextTagsTTL time.Duration
		// MRsQuiet is the mrs job's quiet interval; RolloutPace the rollouts job's intervals.
		MRsQuiet    time.Duration
		RolloutPace Pace
	}

	Pace struct{ Every, Quiet time.Duration }

	// Settings is the release section.
	Settings struct {
		Tagging `yaml:",inline"`

		DeployJobs   DeployJobs    `yaml:"deploy_jobs"   doc:"CI job name prefixes that deploy to each env"`
		Labels       DeployLabels  `yaml:"labels"        doc:"the pod template labels that carry an app's version and commit"`
		PipelineWait time.Duration `yaml:"pipeline_wait" doc:"how long a merge's main pipeline may stay unstarted"`
		MergeWait    time.Duration `yaml:"merge_wait"    doc:"how long a merge waits for GitLab to show its merge commit before the tag"`
		NextTagsTTL  time.Duration `yaml:"next_tags_ttl" doc:"how long a project's next tags stay read before the board reads them again"`
		Rollout      Rollout       `yaml:"rollout"       doc:"the checks run after a deploy"`
	}

	// Rollout: tag and branch are preselected in the user's pick from choices; later is what a tap adds.
	Rollout struct {
		Checks   map[string][]string `yaml:"checks"   doc:"check offsets after a deploy, by tag, branch, choices and later"`
		Parallel int                 `yaml:"parallel" doc:"check sessions running at once"`
		Timeout  time.Duration       `yaml:"timeout"  doc:"a check session that runs longer ends"`
		Stuck    time.Duration       `yaml:"stuck"    doc:"a deploy not serving by then is flagged"`
		Keep     time.Duration       `yaml:"keep"     doc:"how long a finished rollout stays"`
	}

	DeployLabels struct {
		Version string `yaml:"version" doc:"the pod label holding the deployed version"`
		Commit  string `yaml:"commit"  doc:"the pod label holding the deployed commit; empty matches by tag only"`
	}

	// DeployJobs are the names of the pipeline jobs that deploy to the stage and the prod env, matched by prefix.
	DeployJobs struct {
		Stage string `yaml:"stage" doc:"the CI job name prefix that deploys to stage"`
		Prod  string `yaml:"prod"  doc:"the CI job name prefix that deploys to prod"`
	}

	// Tagging: a release tag is TagPrefix and a semver; a project in TagPrefixes has only its own prefix (For),
	// so its TagPrefix tags are not releases.
	Tagging struct {
		TagPrefix   string            `yaml:"tag_prefix"   doc:"the prefix of a release tag, before its semver"`
		TagPrefixes map[string]string `yaml:"tag_prefixes" doc:"release tag prefix by GitLab project path, replacing tag_prefix for all its tags"`
		TitleKey    string            `yaml:"title_key"    doc:"regexp whose first group is the task key of a commit or MR title"`

		version, ref, titleKey *regexp.Regexp
		projects               map[string]*Tagging
	}
)

// soon and settled are the checks right after a deploy and once it settled; day is the last offered.
const (
	soon    = "0m"
	settled = "30m"
	day     = "24h"
)

// DefaultSettings is what the release section decodes over.
//
//nolint:mnd // the section's defaults
func DefaultSettings() *Settings {
	return &Settings{
		TagPrefix: "v", TitleKey: `^\[([A-Z][A-Z0-9]+-\d+)\]`,
		Labels:       DeployLabels{Version: "app.kubernetes.io/version"},
		PipelineWait: pipelineWait, MergeWait: mergeWait, NextTagsTTL: nextTagsTTL,
		Rollout: Rollout{
			Checks: map[string][]string{refTag: {soon, settled}, refBranch: {soon, settled}, "later": {"6h", day},
				choices: {soon, settled, "1h", "4h", "12h", day}},
			Parallel: 2, Timeout: 10 * time.Minute, Stuck: 10 * time.Minute, Keep: 6 * time.Hour,
		},
	}
}

func (s *Settings) Initialize() error { return s.Compile() }

func (s *Settings) Validate() error {
	r := s.Rollout
	if r.Parallel <= 0 || r.Timeout <= 0 || r.Stuck <= 0 || r.Keep <= 0 || s.PipelineWait <= 0 || s.MergeWait <= 0 || s.NextTagsTTL <= 0 {
		return fmt.Errorf("%w: pipeline_wait, merge_wait, next_tags_ttl and rollout.parallel, timeout, stuck and keep must be above 0", ErrConfig)
	}

	return s.validateChecks()
}

// Config is what the releases read of s; Tagging is copied, so it must be compiled first.
func (s *Settings) Config() *Config {
	return &Config{Labels: s.Labels, DeployJobs: s.DeployJobs, Release: s.Tagging, RolloutChecks: s.Rollout.Checks,
		RolloutParallel: s.Rollout.Parallel, RolloutTimeout: s.Rollout.Timeout, RolloutStuck: s.Rollout.Stuck,
		PipelineWait: s.PipelineWait, MergeWait: s.MergeWait, NextTagsTTL: s.NextTagsTTL}
}

func (s *Settings) validateChecks() error {
	r, c := s.Rollout, s.Config()
	for _, kind := range []string{refTag, refBranch, choices} {
		if _, err := c.Offsets(kind); err != nil || len(r.Checks[kind]) == 0 {
			return fmt.Errorf("%w: rollouts.release.rollout.checks.%s: %v", ErrConfig, kind, r.Checks[kind])
		}
	}

	if len(slices.Compact(slices.Sorted(slices.Values(r.Checks[choices])))) != len(r.Checks[choices]) {
		return fmt.Errorf("%w: rollouts.release.rollout.checks.%s repeats a check: %v", ErrConfig, choices, r.Checks[choices])
	}

	for _, kind := range []string{refTag, refBranch} {
		for _, name := range r.Checks[kind] {
			if !slices.Contains(r.Checks[choices], name) {
				return fmt.Errorf("%w: rollouts.release.rollout.checks.%s has %s, which rollouts.release.rollout.checks.%s does not offer",
					ErrConfig, kind, name, choices)
			}
		}
	}

	_, err := c.Offsets("later")

	return err
}

// PickOffsets are the checks the user picked, by name, in time order: each must be offered once.
func (c *Config) PickOffsets(names []string) ([]rollouts.Offset, error) {
	if len(names) == 0 {
		return nil, fmt.Errorf("%w: pick at least one check", ErrPick)
	}

	offered, err := c.Offsets(choices)
	if err != nil {
		return nil, err
	}

	var out []rollouts.Offset

	for _, name := range names {
		i := slices.IndexFunc(offered, func(o rollouts.Offset) bool { return o.Name == name })

		switch {
		case i < 0:
			return nil, fmt.Errorf("%w: %s is not offered (%s)", ErrPick, name, strings.Join(c.RolloutChecks[choices], ", "))
		case slices.ContainsFunc(out, func(o rollouts.Offset) bool { return o.Name == name }):
			return nil, fmt.Errorf("%w: %s is picked twice", ErrPick, name)
		}

		out = append(out, offered[i])
	}

	slices.SortStableFunc(out, func(a, b rollouts.Offset) int { return cmp.Compare(a.After, b.After) })

	return out, nil
}

// LaterOffsets are the checks of a tag a tap adds; none when misconfigured, which patrol's Validate rejects.
func (c *Config) LaterOffsets() []rollouts.Offset {
	out, _ := c.Offsets("later")

	return out
}

// Offsets are the checks of kind: tag, branch or later.
func (c *Config) Offsets(kind string) ([]rollouts.Offset, error) {
	out := make([]rollouts.Offset, 0, len(c.RolloutChecks[kind]))

	for _, name := range c.RolloutChecks[kind] {
		d, err := time.ParseDuration(name)
		if err != nil {
			return nil, fmt.Errorf("%w: rollout check %q: %w", ErrConfig, name, err)
		}

		out = append(out, rollouts.Offset{Name: name, After: d})
	}

	return out, nil
}

func (c *Config) rolloutChecks(repo, ref string) []string {
	return c.RolloutChecks[c.refKind(repo, ref)]
}

// refKind: a release tag of repo's project is the ref of a release, as the CI rules match it; any other ref is an MR branch.
func (c *Config) refKind(repo, ref string) string {
	if c.Release.For(repo).IsTag(ref) {
		return refTag
	}

	return refBranch
}

// IsTag tells a release ref; an uncompiled Release takes vX.Y.Z.
func (r *Tagging) IsTag(ref string) bool {
	if r.ref == nil {
		return regexp.MustCompile(`^v\d+\.\d+\.\d+`).MatchString(ref)
	}

	return r.ref.MatchString(ref)
}

// Version is the major, minor and patch of a release tag; nil for another ref.
func (r *Tagging) Version(tag string) []int {
	re := r.version
	if re == nil {
		re = regexp.MustCompile(`^v(\d+)\.(\d+)\.(\d+)$`)
	}

	m := re.FindStringSubmatch(tag)
	if m == nil {
		return nil
	}

	out := make([]int, 0, versionParts)

	for _, s := range m[1:] {
		n, _ := strconv.Atoi(s)
		out = append(out, n)
	}

	return out
}

// Tag formats a version as a release tag.
func (r *Tagging) Tag(v []int) string {
	return fmt.Sprintf("%s%d.%d.%d", cmp.Or(r.TagPrefix, "v"), v[0], v[1], v[2])
}

// Next bumps the patch, or the minor, of a release tag.
func (r *Tagging) Next(tag string, minor bool) string {
	v := r.Version(tag)
	if minor {
		return r.Tag([]int{v[0], v[1] + 1, 0})
	}

	return r.Tag([]int{v[0], v[1], v[2] + 1})
}

// Versions keeps the release tags, highest first.
func (r *Tagging) Versions(tags []string) []string {
	out := slices.DeleteFunc(slices.Clone(tags), func(t string) bool { return r.Version(t) == nil })

	slices.SortFunc(out, func(a, b string) int { return slices.Compare(r.Version(b), r.Version(a)) })

	return out
}

// Key is the issue key of a commit or MR title, "" when it carries none.
func (r *Tagging) Key(title string) string {
	re := r.titleKey
	if re == nil {
		re = regexp.MustCompile(`^\[([A-Z][A-Z0-9]+-\d+)\]`)
	}

	if m := re.FindStringSubmatch(title); len(m) > 1 {
		return m[1]
	}

	return ""
}

// For is the Tagging of the project where names: a GitLab project path, a repo path under REPOS or an MR URL.
// The longest tag_prefixes key equal to it or its `/`-bounded suffix wins; no key matching gives r.
func (r *Tagging) For(where string) *Tagging {
	where, _, _ = strings.Cut(where, "/-/")
	where = strings.TrimSuffix(where, "/")
	best, out := -1, r

	for key, t := range r.projects {
		if len(key) > best && (where == key || strings.HasSuffix(where, "/"+key)) {
			best, out = len(key), t
		}
	}

	return out
}

func (r *Tagging) Compile() error {
	if !validPrefix(r.TagPrefix) {
		return fmt.Errorf("%w: rollouts.release.tag_prefix %q must be a non-empty ref part", ErrConfig, r.TagPrefix)
	}

	key, err := regexp.Compile(r.TitleKey)
	if err != nil || key.NumSubexp() < 1 {
		return fmt.Errorf("%w: rollouts.release.title_key %q must be a regexp with a group", ErrConfig, r.TitleKey)
	}

	r.titleKey = key
	r.compilePrefix()
	r.projects = nil

	for _, path := range slices.Sorted(maps.Keys(r.TagPrefixes)) {
		prefix := r.TagPrefixes[path]
		if path == "" || strings.HasPrefix(path, "/") || strings.HasSuffix(path, "/") || !validPrefix(prefix) {
			return fmt.Errorf("%w: rollouts.release.tag_prefixes.%s %q must be a project path and a non-empty ref part", ErrConfig, path, prefix)
		}

		t := &Tagging{TagPrefix: prefix, TitleKey: r.TitleKey, titleKey: key}
		t.compilePrefix()

		if r.projects == nil {
			r.projects = map[string]*Tagging{}
		}

		r.projects[path] = t
	}

	return nil
}

func (r *Tagging) compilePrefix() {
	p := regexp.QuoteMeta(r.TagPrefix)
	r.version = regexp.MustCompile(`^` + p + `(\d+)\.(\d+)\.(\d+)$`)
	r.ref = regexp.MustCompile(`^` + p + `\d+\.\d+\.\d+`)
}

// validPrefix: a tag prefix may hold `/` between its parts, as external/go/v does.
func validPrefix(p string) bool {
	return p != "" && !strings.ContainsFunc(p, unicode.IsSpace) && !strings.HasPrefix(p, "/") && !strings.HasSuffix(p, "/") &&
		!strings.Contains(p, "//")
}
