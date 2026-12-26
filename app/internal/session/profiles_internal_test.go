package session

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"patrol/internal/paths"
	"patrol/internal/proc"
)

func TestSharingByAccount(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	login := func(name, uuid string) string {
		dir := filepath.Join(root, name)
		if err := os.MkdirAll(dir, 0o750); err != nil {
			t.Fatal(err)
		}

		if err := os.WriteFile(filepath.Join(dir, ".claude.json"), []byte(`{"oauthAccount":{"accountUuid":"`+uuid+`"}}`), 0o600); err != nil {
			t.Fatal(err)
		}

		return dir
	}

	p := &Profiles{Dirs: dirs(RoutePatrol, login("a", "same"), RouteWork, login("b", "same"))}
	if got := p.Sharing(RoutePatrol); !slices.Equal(got, []string{RoutePatrol, RouteWork}) {
		t.Errorf("Sharing with one account in two dirs = %v, want both", got)
	}

	login("b", "other")

	if got := p.Sharing(RoutePatrol); !slices.Equal(got, []string{RoutePatrol}) {
		t.Errorf("Sharing after a re-login = %v, want patrol alone", got)
	}

	same := &Profiles{Dirs: dirs(RoutePatrol, login("c", "x"), RouteWork, filepath.Join(root, "c"))}
	login("c", "y")

	if got := same.Sharing(RouteWork); !slices.Equal(got, []string{RouteWork, RoutePatrol}) {
		t.Errorf("Sharing of one dir = %v, want both", got)
	}

	three := &Profiles{Dirs: dirs(RoutePatrol, login("d", "p"), RouteWork, login("e", "w"), "extra", login("f", "w"))}
	if got := three.Sharing("extra"); !slices.Equal(got, []string{"extra", RouteWork}) {
		t.Errorf("Sharing of a third profile = %v, want extra and work", got)
	}
}

// dirs builds a profile map from name, config dir pairs.
func dirs(pairs ...string) map[string]Profile {
	out := map[string]Profile{}

	for i := 0; i+1 < len(pairs); i += 2 {
		out[pairs[i]] = Profile{ConfigDir: pairs[i+1]}
	}

	return out
}

func TestRoute(t *testing.T) {
	t.Parallel()

	p := &Profiles{WorkAgents: []string{"foreman", "inspector"}}

	for _, c := range []struct {
		name string
		s    Session
		want string
	}{
		{"planner", Session{Name: "AB-1", Kind: KindPlanner, Task: "AB-1"}, RouteWork},
		{"chat", Session{Name: "chat-1", Kind: KindChat}, RouteWork},
		{"chat with a patrol agent", Session{Name: "chat-agent-guard", Kind: KindChat}, RoutePatrol},
		{"chat with a work agent", Session{Name: "chat-agent-foreman", Kind: KindChat}, RouteWork},
		{"chat with an agent set to patrol", Session{Name: "chat-agent-foreman", Kind: KindChat, Profile: RoutePatrol}, RoutePatrol},
		{"rollout check", Session{Name: "rollout:svc:stage:v1", Kind: KindRollout}, RouteWork},
		{"part step", Session{Name: "item:4:coder:9", Kind: KindStep, Item: itemPart}, RouteWork},
		{"review step", Session{Name: "item:5:reviewer:2", Kind: KindStep, Item: itemReview}, RouteWork},
		{"issue step", Session{Name: "item:6:coder:3", Kind: KindStep, Item: itemIssue}, RoutePatrol},
		{"steward run", Session{Name: "area:steward:1", Kind: KindStep}, RoutePatrol},
		{"patrol area run", Session{Name: "area:guard:2", Kind: KindStep}, RoutePatrol},
		{"foreman run", Session{Name: "area:foreman:4", Kind: KindStep}, RouteWork},
		{"inspector run", Session{Name: "area:inspector:5", Kind: KindStep}, RouteWork},
		{"call without a caller", Session{Name: "ask:architect:6", Kind: KindStep}, RoutePatrol},
		{"call without a caller to a work area", Session{Name: "ask:foreman:7", Kind: KindStep}, RouteWork},
		{"call from a part step", Session{Name: "ask:architect:8", Kind: KindStep, Profile: RouteWork}, RouteWork},
		{"call from an issue step", Session{Name: "ask:foreman:9", Kind: KindStep, Profile: RoutePatrol}, RoutePatrol},
	} {
		if got := p.Route(&c.s); got != c.want {
			t.Errorf("%s: %s, want %s", c.name, got, c.want)
		}
	}

	var none *Profiles
	if got := none.Route(&Session{Name: "area:foreman:1", Kind: KindStep}); got != RoutePatrol || none.Dir(RouteWork) != "" {
		t.Errorf("no profiles: %s", got)
	}

	if got := none.Route(&Session{Name: "chat-agent-foreman", Kind: KindChat}); got != RoutePatrol {
		t.Errorf("an agent chat with no profiles: %s", got)
	}
}

func TestFolderProfileNested(t *testing.T) {
	t.Parallel()

	p := &Profiles{
		Dirs: dirs(RoutePatrol, "/p", RouteWork, "/w", "extra", "/x"), Root: "/root", Repos: "/r", WorkAgents: []string{"foreman"},
	}
	part := &Session{Name: "item:4:coder:1", Kind: KindStep, Item: itemPart, Cwd: "/r/grp/svc/.claude/worktrees/a"}

	for _, c := range []struct {
		path, want string
	}{
		{"/r", RouteWork}, {"/r/grp/svc", RouteWork}, {"/r2/x", RoutePatrol}, {"/root/_work", RoutePatrol},
	} {
		if got := p.FolderProfile(c.path); got != c.want {
			t.Errorf("no folders, %s: %s, want %s", c.path, got, c.want)
		}
	}

	if err := p.SetFolders([]Folder{
		{Path: "/r/grp", Name: "group", Profile: RoutePatrol},
		{Path: "/r/grp/svc", Name: "svc", Profile: RouteWork},
		{Path: "/r/grp/svc2", Name: "svc2", Profile: "extra"},
		{Path: "../r/own", Name: "own", Profile: "extra"},
	}); err != nil {
		t.Fatal(err)
	}

	for _, c := range []struct {
		path, want string
	}{
		{"/r/grp/other", RoutePatrol}, {"/r/grp/svc", RouteWork}, {"/r/grp/svc/a/b", RouteWork},
		{"/r/grp/svc2/a", "extra"}, {"/r/grp/svc3", RoutePatrol}, {"/r/own/x", "extra"}, {"/r/else", RouteWork},
	} {
		if got := p.FolderProfile(c.path); got != c.want {
			t.Errorf("%s: %s, want %s", c.path, got, c.want)
		}
	}

	if got := p.Route(part); got != RouteWork {
		t.Errorf("part under the nested svc entry: %s", got)
	}

	if err := p.SetFolders([]Folder{{Path: "/r/grp/svc", Name: "svc", Profile: "extra"}}); err != nil {
		t.Fatal(err)
	}

	if got := p.Route(part); got != "extra" {
		t.Errorf("part after its entry moved: %s", got)
	}
}

func TestFolderProfileHomes(t *testing.T) {
	t.Parallel()

	p := &Profiles{Dirs: dirs(RoutePatrol, "/p", RouteWork, "/w"), Root: "/root", Repos: "/r", WorkAgents: []string{"foreman"}}
	planner := &Session{Name: "AB-1", Kind: KindPlanner}
	agent := &Session{Name: "area:foreman:1", Kind: KindStep}

	if err := p.SetFolders([]Folder{{Path: "/r", Name: "all", Profile: RoutePatrol}, {Path: "/root", Name: "me", Profile: RouteWork}}); err != nil {
		t.Fatal(err)
	}

	if p.Route(planner) != RoutePatrol || p.Route(agent) != RoutePatrol || p.AgentProfile("guard") != RouteWork {
		t.Errorf("planner %s, work agent %s, patrol agent %s", p.Route(planner), p.Route(agent), p.AgentProfile("guard"))
	}

	var empty Profiles
	if got := empty.Route(planner); got != RouteWork {
		t.Errorf("empty Repos and Root: planner %s", got)
	}
}

func TestFoldersValidate(t *testing.T) {
	t.Parallel()

	p := &Profiles{Dirs: dirs(RoutePatrol, "", "extra", "/x"), Root: "/root"}

	for name, f := range map[string][]Folder{
		"unknown profile": {{Path: "/a", Profile: "nope"}},
		"duplicate path":  {{Path: "/a", Profile: RoutePatrol}, {Path: "/a/", Profile: "extra"}},
		"duplicate rel":   {{Path: "/root/a", Profile: RoutePatrol}, {Path: "a", Profile: "extra"}},
		"empty path":      {{Profile: RoutePatrol}},
	} {
		if err := p.SetFolders(f); !errors.Is(err, ErrProfiles) {
			t.Errorf("%s: %v", name, err)
		}
	}

	if err := p.SetFolders([]Folder{{Path: "~/a", Profile: "extra"}, {Path: "/b", Profile: RouteWork}, {Path: "c", Profile: RoutePatrol}}); err != nil {
		t.Error(err)
	}
}

func TestRouteDefaultDir(t *testing.T) {
	t.Parallel()

	issue := &Session{Name: "item:1:coder:1", Kind: KindStep, Item: itemIssue}
	part := &Session{Name: "item:2:coder:1", Kind: KindStep, Item: itemPart}

	only := &Profiles{Dirs: dirs("alpha", "/a")}
	for _, s := range []*Session{issue, part} {
		if got := only.Dir(only.Route(s)); got != "" {
			t.Errorf("%s with no route profile: dir %q, want claude's default", s.Name, got)
		}
	}

	work := &Profiles{Dirs: dirs(RouteWork, "/w")}
	if got := work.Dir(work.Route(issue)); got != "" {
		t.Errorf("issue step without a patrol profile: dir %q, want claude's default", got)
	}

	if got := work.Dir(work.Route(part)); got != "/w" {
		t.Errorf("part step: dir %q, want /w", got)
	}

	patrol := &Profiles{Dirs: dirs(RoutePatrol, "/p")}
	if got := patrol.Dir(patrol.Route(part)); got != "" {
		t.Errorf("part step without a work profile: dir %q, want claude's default", got)
	}
}

func TestThreeProfiles(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	cfg := map[string]string{
		RoutePatrol: filepath.Join(root, "p"), RouteWork: filepath.Join(root, "w"), "extra": filepath.Join(root, "x"),
	}
	p := &Profiles{Dirs: dirs(RoutePatrol, cfg[RoutePatrol], RouteWork, cfg[RouteWork], "extra", cfg["extra"])}

	if err := p.Validate(); err != nil {
		t.Fatal(err)
	}

	if got := p.Names(); !slices.Equal(got, []string{RoutePatrol, RouteWork, "extra"}) {
		t.Errorf("names %v", got)
	}

	m := &Sessions{transcripts: t.TempDir(), profiles: p}

	for name, dir := range cfg {
		s := &Session{Name: "item:1:coder:1", Kind: KindStep, Item: itemIssue, Cwd: "/x", ClaudeID: "id", Profile: name}

		if got := m.Transcript(s); got != filepath.Join(dir, "projects", "-x", "id.jsonl") {
			t.Errorf("%s transcript %q", name, got)
		}

		if env := strings.Join(m.sessionEnv(s), " "); !strings.Contains(env, "CLAUDE_CONFIG_DIR="+dir) {
			t.Errorf("%s env %q", name, env)
		}
	}

	if got := m.TranscriptDirs(); len(got) != 3 {
		t.Errorf("transcript dirs %v", got)
	}
}

func TestStaleProfileRoutesAnew(t *testing.T) {
	t.Parallel()

	p := &Profiles{Dirs: dirs("extra", "/x")}
	issue := Session{Name: "item:1:coder:1", Kind: KindStep, Item: itemIssue}

	stale := issue
	stale.Profile = "gone"

	if got := p.Route(&stale); got != RoutePatrol {
		t.Errorf("stored profile gone: %s, want patrol", got)
	}

	route := issue
	route.Profile = RouteWork

	if got := p.Route(&route); got != RouteWork {
		t.Errorf("stored work without a work row: %s, want work", got)
	}

	known := issue
	known.Profile = "extra"

	if got := p.Route(&known); got != "extra" {
		t.Errorf("stored profile in the map: %s, want extra", got)
	}
}

func TestProfilesValidate(t *testing.T) {
	t.Parallel()

	for _, p := range []Profiles{
		{Dirs: dirs(RouteWork, "rel")}, {Dirs: dirs(RoutePatrol, "~x")}, {Dirs: dirs("extra", "rel")},
	} {
		if err := p.Validate(); !errors.Is(err, ErrProfiles) {
			t.Errorf("%+v: %v", p, err)
		}
	}

	ok := Profiles{Dirs: dirs(RouteWork, "~/.claude-second", RoutePatrol, "/abs")}
	if err := ok.Validate(); err != nil {
		t.Error(err)
	}

	if err := (&Profiles{}).Validate(); err != nil {
		t.Errorf("default dirs: %v", err)
	}

	home, _ := os.UserHomeDir()
	if got := ok.ConfigDirs(); len(got) != 2 || got[0] != "/abs" || got[1] != filepath.Join(home, ".claude-second") {
		t.Errorf("config dirs %v", got)
	}
}

func TestScriptProfile(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	cfg := filepath.Join(dir, "cfg dir")
	m := &Sessions{paths: &paths.Paths{Root: dir, Work: filepath.Join(dir, "_work"), Run: filepath.Join(dir, ".run")}}

	run := func(name, configDir string) string {
		t.Helper()

		file, err := m.script(name, configDir, dir, []string{"printenv", "CLAUDE_CONFIG_DIR"})
		if err != nil {
			t.Fatal(err)
		}

		data, _ := os.ReadFile(file)
		body := strings.SplitN(string(data), "\n", 2)[1]
		cmd := exec.CommandContext(t.Context(), "zsh", "-c", body)

		cmd.Env = append(os.Environ(), "CLAUDE_CONFIG_DIR=/preset")
		out, _ := cmd.Output()

		return strings.TrimSpace(string(out))
	}

	if got := run("w", cfg); got != cfg {
		t.Errorf("profile dir: %q", got)
	}

	if got := run("planner", ""); got != "" {
		t.Errorf("default profile: %q", got)
	}
}

func TestIDArgsResume(t *testing.T) {
	t.Parallel()

	cfg, def := t.TempDir(), t.TempDir()
	m := &Sessions{transcripts: def, profiles: &Profiles{Dirs: dirs(RoutePatrol, cfg)}}

	// the log sits in the default dir, as before a profile change
	s := &Session{Kind: KindPlanner, Cwd: "/x", ClaudeID: "old"}
	if err := os.MkdirAll(filepath.Dir(m.Transcript(s)), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(m.Transcript(s), nil, 0o600); err != nil {
		t.Fatal(err)
	}

	if got, lost := idArgs(s, m.Transcript(s), nil); len(got) != 2 || got[0] != "--resume" || got[1] != "old" || lost {
		t.Errorf("log present: %v, lost %t", got, lost)
	}
}

func TestIDArgsLost(t *testing.T) {
	t.Parallel()

	m := &Sessions{transcripts: t.TempDir()}

	s := &Session{Name: "item:1:coder:1", Kind: KindStep, Item: itemIssue, Cwd: "/x", ClaudeID: "old"}
	got, lost := idArgs(s, m.Transcript(s), nil)

	if len(got) != 2 || got[0] != "--session-id" || got[1] == "old" || s.ClaudeID != got[1] || !lost {
		t.Errorf("log missing: %v, id %q, lost %t", got, s.ClaudeID, lost)
	}

	s = &Session{Name: "item:2:coder:1", Kind: KindStep, Item: itemIssue, Cwd: "/x"}
	if got, lost = idArgs(s, m.Transcript(s), nil); len(got) != 2 || got[0] != "--session-id" || lost {
		t.Errorf("new session: %v, lost %t", got, lost)
	}
}

type lostCall struct{ name, id, path string }

func lostHook(m *Sessions) *[]lostCall {
	var calls []lostCall

	m.OnLost = func(_ context.Context, s *Session, oldID, path string) {
		calls = append(calls, lostCall{s.Name, oldID, path})
	}

	return &calls
}

func TestLostConversationHook(t *testing.T) {
	t.Parallel()

	cfg := t.TempDir()
	m := &Sessions{transcripts: t.TempDir(), profiles: &Profiles{Dirs: dirs(RoutePatrol, cfg)}}
	calls := lostHook(m)

	s := &Session{Name: "item:1:coder:1", Kind: KindStep, Item: itemIssue, Cwd: "/x", ClaudeID: "old"}
	want := lostCall{"item:1:coder:1", "old", filepath.Join(cfg, "projects", "-x", "old.jsonl")}
	args := m.resumeArgs(t.Context(), s, nil)

	if len(*calls) != 1 || (*calls)[0] != want || len(args) != 2 || args[0] != "--session-id" || args[1] == "old" {
		t.Fatalf("stored id without a log: %+v, %v", *calls, args)
	}

	*calls = nil

	m.resumeArgs(t.Context(), &Session{Name: "item:2:coder:1", Kind: KindStep, Item: itemIssue, Cwd: "/x"}, nil)

	if len(*calls) != 0 {
		t.Errorf("a new session is not a lost one: %+v", *calls)
	}
}

func TestFoundConversationIsNotLost(t *testing.T) {
	t.Parallel()

	m := &Sessions{transcripts: t.TempDir()}
	calls := lostHook(m)

	s := &Session{Name: "item:3:coder:1", Kind: KindStep, Item: itemIssue, Cwd: "/x", ClaudeID: "kept"}
	log := m.Transcript(s)

	if err := os.MkdirAll(filepath.Dir(log), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(log, nil, 0o600); err != nil {
		t.Fatal(err)
	}

	if args := m.resumeArgs(t.Context(), s, nil); len(*calls) != 0 || args[0] != "--resume" {
		t.Errorf("a found conversation: %+v, %v", *calls, args)
	}
}

func TestForkScriptEnv(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	patrolDir, workDir := filepath.Join(dir, "patrol cfg"), filepath.Join(dir, "work cfg")
	m := &Sessions{
		paths:    &paths.Paths{Root: dir, Work: filepath.Join(dir, "_work"), Run: filepath.Join(dir, ".run")},
		profiles: &Profiles{Dirs: dirs(RoutePatrol, patrolDir, RouteWork, workDir)},
	}

	run := func(profile string) string {
		t.Helper()

		file, err := m.ForkScript("rollout:svc:stage:v1:fork", profile, dir, []string{"printenv", Env}, "printenv CLAUDE_CONFIG_DIR")
		if err != nil {
			t.Fatal(err)
		}

		data, _ := os.ReadFile(file)
		if strings.Contains(string(data), "session started") {
			t.Errorf("the script takes over a session: %q", data)
		}

		cmd := exec.CommandContext(t.Context(), "zsh", file)
		cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "CLAUDE_CONFIG_DIR=/preset"}
		out, _ := cmd.Output()

		return strings.TrimSpace(string(out))
	}

	for profile, want := range map[string]string{RoutePatrol: patrolDir, RouteWork: workDir, "": ""} {
		want = strings.TrimSpace(want + "\nrollout:svc:stage:v1:fork")
		if got := run(profile); got != want {
			t.Errorf("profile %q: config dir %q, want %q", profile, got, want)
		}
	}
}

func TestTranscriptAndEnvByProfile(t *testing.T) {
	t.Parallel()

	work, def := t.TempDir(), t.TempDir()
	m := &Sessions{transcripts: def, profiles: &Profiles{Dirs: dirs(RouteWork, work)}}

	for item, want := range map[string]bool{itemIssue: false, itemPart: true, itemReview: true} {
		s := &Session{Name: "item:1:coder:1", Kind: KindStep, Item: item, Cwd: "/x", ClaudeID: "id"}
		if got := m.Transcript(s); strings.HasPrefix(got, work) != want {
			t.Errorf("%s step transcript %q", item, got)
		}

		if env := strings.Join(m.sessionEnv(s), " "); strings.Contains(env, "CLAUDE_CONFIG_DIR="+work) != want {
			t.Errorf("%s step env %q", item, env)
		}
	}

	if got, want := m.Transcript(&Session{Kind: KindPlanner, Cwd: "/x", ClaudeID: "id"}), filepath.Join(work, "projects", "-x", "id.jsonl"); got != want {
		t.Errorf("planner transcript %q, want %q", got, want)
	}
}

func TestSessionEnvUnsigned(t *testing.T) { //nolint:paralleltest // t.Setenv
	for _, e := range proc.Unsigned() {
		k, v, _ := strings.Cut(e, "=")
		t.Setenv(k, v)
	}

	m := &Sessions{transcripts: t.TempDir(), profiles: &Profiles{}}

	for _, c := range []struct {
		name string
		s    Session
		want bool
	}{
		{"issue step", Session{Name: "item:1:coder:1", Kind: KindStep, Item: itemIssue}, true},
		{"part step", Session{Name: "item:2:coder:1", Kind: KindStep, Item: itemPart, Repo: "r"}, true},
		{"review step", Session{Name: "item:3:reviewer:1", Kind: KindStep, Item: itemReview}, false},
		{"area step", Session{Name: "area:steward:1", Kind: KindStep}, false},
	} {
		env := m.sessionEnv(&c.s)

		for _, e := range proc.Unsigned() {
			if slices.Contains(env, e) != c.want {
				t.Errorf("%s: %q in env = %v, want %v", c.name, e, !c.want, c.want)
			}
		}
	}
}

func TestSessionEnvDropsHostCaches(t *testing.T) {
	m := &Sessions{transcripts: t.TempDir(), profiles: &Profiles{}}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("GOCACHE", filepath.Join(home, proc.HostCacheHome, string(proc.BuildCaches), "go-build"))
	t.Setenv("GOPATH", "/shared/go")

	env := m.sessionEnv(&Session{Name: "item:1:coder:1", Kind: KindStep})

	if slices.ContainsFunc(env, func(kv string) bool { return strings.HasPrefix(kv, "GOCACHE=") }) {
		t.Errorf("env %v keeps the host GOCACHE", env)
	}

	if !slices.Contains(env, "GOPATH=/shared/go") {
		t.Errorf("env %v lost GOPATH", env)
	}

	if !slices.Contains(env, "GOFLAGS=-trimpath") {
		t.Errorf("env %v lacks GOFLAGS=-trimpath", env)
	}
}

func TestSessionEnvCPUs(t *testing.T) {
	m := &Sessions{transcripts: t.TempDir(), profiles: &Profiles{}}

	for _, c := range []struct {
		name     string
		maxProcs string
		cpus     int
		want     []string
	}{
		{"a share", "", 6, []string{"PATROL_CPUS=6", "GOMAXPROCS=6"}},
		{"a preset GOMAXPROCS", "8", 6, []string{"GOMAXPROCS=8", "PATROL_CPUS=6"}},
		{"no share", "8", 0, []string{"PATROL_CPUS=3", "GOMAXPROCS=8"}},
		{"no share, nothing inherited", "", 0, []string{"PATROL_CPUS=3"}},
	} {
		t.Setenv("PATROL_CPUS", "3")
		t.Setenv("GOMAXPROCS", c.maxProcs)

		if c.maxProcs == "" {
			if err := os.Unsetenv("GOMAXPROCS"); err != nil {
				t.Fatal(err)
			}
		}

		var got []string

		for _, kv := range m.sessionEnv(&Session{Name: "item:1:coder:1", Kind: KindStep, CPUs: c.cpus}) {
			if strings.HasPrefix(kv, "PATROL_CPUS=") || strings.HasPrefix(kv, "GOMAXPROCS=") {
				got = append(got, kv)
			}
		}

		slices.Sort(got)
		slices.Sort(c.want)

		if !slices.Equal(got, c.want) {
			t.Errorf("%s: env holds %v, want %v", c.name, got, c.want)
		}
	}

	t.Setenv("PATROL_MEMORY_GIB", "8")

	for limit, want := range map[int]string{4: "PATROL_MEMORY_GIB=4", 0: "PATROL_MEMORY_GIB=8"} {
		env := m.sessionEnv(&Session{Name: "item:1:coder:1", Kind: KindStep, Memory: limit})
		got := slices.DeleteFunc(env, func(kv string) bool { return !strings.HasPrefix(kv, "PATROL_MEMORY_GIB=") })

		if !slices.Equal(got, []string{want}) {
			t.Errorf("memory %d: env holds %v, want %s", limit, got, want)
		}
	}
}

func TestProfileStored(t *testing.T) {
	t.Parallel()

	m := newSessions(t)
	m.profiles = &Profiles{WorkAgents: []string{"foreman"}}

	for name, want := range map[string]string{"area:foreman:1": RouteWork, "item:2:coder:3": RoutePatrol} {
		s := &Session{Name: name, Kind: KindStep, State: StateEnded}
		if name == "item:2:coder:3" {
			s.Item = itemIssue
		}

		if err := m.Put(t.Context(), s); err != nil {
			t.Fatal(err)
		}

		if got := m.ProfileOf(t.Context(), name); got != want {
			t.Errorf("%s: stored %q, want %q", name, got, want)
		}
	}

	if got := m.ProfileOf(t.Context(), "nobody"); got != "" {
		t.Errorf("unknown caller: %q", got)
	}
}

func TestProfilesNamed(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	var none *Profiles

	for _, c := range []struct {
		name string
		p    *Profiles
		want []NamedProfile
	}{
		{"both set", &Profiles{Dirs: dirs(RoutePatrol, "/a", RouteWork, "/w")},
			[]NamedProfile{{RoutePatrol, "/a"}, {RouteWork, "/w"}}},
		{"patrol empty", &Profiles{Dirs: dirs(RouteWork, "/w")},
			[]NamedProfile{{RoutePatrol, ""}, {RouteWork, "/w"}}},
		{"work empty", &Profiles{Dirs: dirs(RoutePatrol, "/a")},
			[]NamedProfile{{RoutePatrol, "/a"}, {RouteWork, ""}}},
		{"both empty", &Profiles{}, []NamedProfile{{RoutePatrol, ""}}},
		{"same dir", &Profiles{Dirs: dirs(RoutePatrol, "/a", RouteWork, "/a")},
			[]NamedProfile{{RoutePatrol, "/a"}}},
		{"empty and default dir", &Profiles{Dirs: dirs(RouteWork, "~/.claude")}, []NamedProfile{{RoutePatrol, ""}}},
		{"default dir and empty", &Profiles{Dirs: dirs(RoutePatrol, home+"/.claude")},
			[]NamedProfile{{RoutePatrol, home + "/.claude"}}},
		{"third profile", &Profiles{Dirs: dirs(RoutePatrol, "/a", "extra", "/x")},
			[]NamedProfile{{RoutePatrol, "/a"}, {RouteWork, ""}, {"extra", "/x"}}},
		{"nil receiver", none, []NamedProfile{{RoutePatrol, ""}}},
	} {
		got := c.p.Named()
		if len(got) != len(c.want) {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)

			continue
		}

		for i := range got {
			if got[i] != c.want[i] {
				t.Errorf("%s: %v, want %v", c.name, got, c.want)
			}
		}
	}
}

func TestTranscriptDirs(t *testing.T) {
	t.Parallel()

	m := &Sessions{transcripts: "/default/projects", profiles: &Profiles{}}
	if got := m.TranscriptDirs(); len(got) != 1 || got[0] != "/default/projects" {
		t.Errorf("default profiles: %v", got)
	}

	m.profiles = &Profiles{Dirs: dirs(RouteWork, "/abs", RoutePatrol, "/abs")}
	if got := m.TranscriptDirs(); len(got) != 1 || got[0] != "/abs/projects" {
		t.Errorf("shared dir: %v", got)
	}

	m.profiles = &Profiles{Dirs: dirs(RouteWork, "/abs")}
	if got := m.TranscriptDirs(); len(got) != 2 || got[0] != "/default/projects" || got[1] != "/abs/projects" {
		t.Errorf("two profiles: %v", got)
	}
}
