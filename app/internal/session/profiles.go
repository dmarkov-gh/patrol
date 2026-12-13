package session

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"patrol/internal/usage"
)

type (
	// Profile is a claude config dir.
	Profile struct {
		ConfigDir string `yaml:"config_dir" doc:"the claude config dir; empty is claude's default"`
	}

	// Profiles is the profiles section: profile name to config dir.
	Profiles struct {
		Dirs map[string]Profile `yaml:",inline"`
		// WorkAgents are the areas whose runs, and calls without a caller, run on the work profile.
		WorkAgents []string `yaml:"-"`
		// Folders map a home path to a profile; the longest prefix wins.
		Folders []Folder `yaml:"-"`
		// Root is this repo's root and Repos the dir of the work repos.
		Root  string `yaml:"-"`
		Repos string `yaml:"-"`
	}

	// Folder is a row of the folders section: a path and the profile its sessions run on.
	Folder struct {
		Path    string `yaml:"path" doc:"absolute, under ~, or relative to this repo's root"`
		Name    string `yaml:"name" doc:"what the folder holds"`
		Profile string `yaml:"profile" doc:"the profile of the sessions whose home is under the path"`
	}
)

// The profile names the two routes look up; a route without its profile runs on claude's default config dir.
const (
	RoutePatrol = "patrol"
	RouteWork   = "work"
)

// The item kinds of step sessions, and the name prefixes of area runs and expert calls.
const (
	itemIssue  = "issue"
	itemPart   = "part"
	itemReview = "review"
	areaPrefix = "area"
	askPrefix  = "ask"
)

var (
	ErrProfiles  = errors.New("profiles config")
	ErrNotObject = errors.New("not a JSON object")
)

func (p *Profiles) Validate() error {
	for _, name := range slices.Sorted(maps.Keys(p.Dirs)) {
		d := p.Dirs[name].ConfigDir
		if d != "" && !filepath.IsAbs(d) && d != "~" && !strings.HasPrefix(d, "~/") {
			return fmt.Errorf("%w: %s.config_dir %q is neither absolute nor under ~", ErrProfiles, name, d)
		}
	}

	return nil
}

// Names are the route names, then the other profile names sorted.
func (p *Profiles) Names() []string {
	out := []string{RoutePatrol, RouteWork}

	if p == nil {
		return out
	}

	for _, name := range slices.Sorted(maps.Keys(p.Dirs)) {
		if name != RoutePatrol && name != RouteWork {
			out = append(out, name)
		}
	}

	return out
}

// Known says whether name is a route name or a profile of the map.
func (p *Profiles) Known(name string) bool {
	if name == RoutePatrol || name == RouteWork {
		return true
	}

	if p == nil {
		return false
	}

	_, ok := p.Dirs[name]

	return ok
}

// SetFolders validates f and keeps it: each profile known, each path set and unique once normalized.
func (p *Profiles) SetFolders(f []Folder) error {
	seen := map[string]bool{}

	for _, e := range f {
		if e.Path == "" {
			return fmt.Errorf("%w: a folder has no path", ErrProfiles)
		}

		if !p.Known(e.Profile) {
			return fmt.Errorf("%w: folder %q names the unknown profile %q", ErrProfiles, e.Path, e.Profile)
		}

		n := folderPath(p.Root, e.Path)
		if seen[n] {
			return fmt.Errorf("%w: folder %q is listed twice", ErrProfiles, e.Path)
		}

		seen[n] = true
	}

	p.Folders = f

	return nil
}

func folderPath(root, path string) string {
	path = expand(path)
	if !filepath.IsAbs(path) {
		path = filepath.Join(root, path)
	}

	return filepath.Clean(path)
}

func within(path, dir string) bool {
	return dir != "" && (path == dir || strings.HasPrefix(path, strings.TrimSuffix(dir, "/")+"/"))
}

// FolderProfile is the profile of the folder entry with the longest prefix of path; without one, work under Repos and
// patrol elsewhere.
func (p *Profiles) FolderProfile(path string) string {
	path = filepath.Clean(path)

	var (
		best    string
		bestLen = -1
	)

	if p != nil {
		for _, e := range p.Folders {
			if dir := folderPath(p.Root, e.Path); within(path, dir) && len(dir) > bestLen {
				best, bestLen = e.Profile, len(dir)
			}
		}
	}

	switch {
	case bestLen >= 0:
		return best
	case within(path, reposDir(p)):
		return RouteWork
	}

	return RoutePatrol
}

// Without a configured Repos or Root their homes are placeholder paths, so the built-in routes still tell them apart.
const (
	unsetRepos = "/\x00repos"
	unsetRoot  = "/\x00root"
)

func reposDir(p *Profiles) string {
	if p == nil || p.Repos == "" {
		return unsetRepos
	}

	return p.Repos
}

func rootDir(p *Profiles) string {
	if p == nil || p.Root == "" {
		return unsetRoot
	}

	return p.Root
}

// Route is the profile s runs on: its own once set and known; else the profile of its home folder.
func (p *Profiles) Route(s *Session) string {
	if s.Profile != "" && p.Known(s.Profile) {
		return s.Profile
	}

	return routeAnew(p, s)
}

func routeAnew(p *Profiles, s *Session) string {
	return p.FolderProfile(homeOf(p, s))
}

// homeOf is the path s runs from: a part or review step's worktree, Repos for the planner, chats, rollouts, shells and
// the agents of WorkAgents, Root for the rest.
func homeOf(p *Profiles, s *Session) string {
	if agent, ok := AgentChatOf(s.Name); ok && s.Kind == KindChat {
		return agentHome(p, agent)
	}

	if s.Kind != KindStep {
		return reposDir(p)
	}

	return stepHome(p, s)
}

func stepHome(p *Profiles, s *Session) string {
	switch s.Item {
	case itemPart, itemReview:
		if s.Cwd != "" && p != nil && p.Repos != "" {
			return s.Cwd
		}

		return reposDir(p)
	case itemIssue:
		return rootDir(p)
	}

	if parts := strings.Split(s.Name, ":"); len(parts) == 3 && (parts[0] == areaPrefix || parts[0] == askPrefix) {
		return agentHome(p, parts[1])
	}

	return rootDir(p)
}

func agentHome(p *Profiles, agent string) string {
	if p != nil && slices.Contains(p.WorkAgents, agent) {
		return reposDir(p)
	}

	return rootDir(p)
}

// Dir is the config dir of profile, "" for claude's default and for a name the map lacks.
func (p *Profiles) Dir(profile string) string {
	if p == nil {
		return ""
	}

	return expand(p.Dirs[profile].ConfigDir)
}

// ConfigDirs are the config dirs the profiles set.
func (p *Profiles) ConfigDirs() []string {
	var out []string

	for _, name := range p.Names() {
		if d := p.Dir(name); d != "" && !slices.Contains(out, d) {
			out = append(out, d)
		}
	}

	return out
}

// NamedProfile is a profile and its config dir; an empty Dir is claude's default.
type NamedProfile struct{ Name, Dir string }

// Named are the patrol and work profiles with their dirs, the work one dropped when it resolves to the same dir as the
// patrol one; an empty dir counts as ~/.claude and stays empty.
func (p *Profiles) Named() []NamedProfile {
	var (
		out  []NamedProfile
		seen []string
	)

	home, _ := os.UserHomeDir()

	for _, name := range p.Names() {
		dir := p.Dir(name)

		resolved := dir
		if resolved == "" {
			resolved = filepath.Join(home, ".claude")
		}

		if slices.Contains(seen, resolved) {
			continue
		}

		seen = append(seen, resolved)
		out = append(out, NamedProfile{Name: name, Dir: dir})
	}

	return out
}

// AgentProfile is the profile of an agent's area run and chat: that of Repos for one of WorkAgents, else of Root.
func (p *Profiles) AgentProfile(agent string) string {
	return p.FolderProfile(agentHome(p, agent))
}

// Account is the account the profile's config dir is logged into now.
func (p *Profiles) Account(profile string) string { return usage.ReadAccount(p.Dir(profile)) }

// Sharing lists the profiles logged into the account of profile, itself included.
func (p *Profiles) Sharing(profile string) []string {
	want := p.Account(profile)
	out := []string{profile}

	for _, name := range p.Names() {
		if name != profile && p.Account(name) == want {
			out = append(out, name)
		}
	}

	return out
}

func expand(path string) string {
	if path == "~" || strings.HasPrefix(path, "~/") {
		home, _ := os.UserHomeDir()

		return filepath.Join(home, strings.TrimPrefix(path, "~"))
	}

	return path
}

// AgentProfile is the profile of an agent's area run, call and chat.
func (m *Sessions) AgentProfile(agent string) string { return m.profiles.AgentProfile(agent) }

// FolderProfile is the profile of the folder path lies in.
func (m *Sessions) FolderProfile(path string) string { return m.profiles.FolderProfile(path) }

// ProfileNames are the names of every profile, the route names first.
func (m *Sessions) ProfileNames() []string {
	if m == nil {
		return (*Profiles)(nil).Names()
	}

	return m.profiles.Names()
}

// Account is the account the profile's config dir is logged into now.
func (m *Sessions) Account(profile string) string { return m.profiles.Account(profile) }

// Sharing lists the profiles that run on the same account as profile.
func (m *Sessions) Sharing(profile string) []string { return m.profiles.Sharing(profile) }

// configDir is the claude config dir of s, routing s first when it has no profile yet.
func (m *Sessions) configDir(s *Session) string {
	s.Profile = m.profiles.Route(s)

	return m.profiles.Dir(s.Profile)
}
