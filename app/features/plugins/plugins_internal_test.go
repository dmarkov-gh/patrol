package plugins

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"patrol/internal/checks"
	"patrol/internal/config"
	"patrol/internal/dashboard"
	"patrol/internal/dispatch"
	"patrol/internal/paths"
	"patrol/internal/proc"
	"patrol/internal/repotest"
	"patrol/internal/session"
	"patrol/internal/testkit"
	"patrol/sdk"
	"patrol/sdk/page"
)

// fakeHost is the core the module reads: the board and the checks are real, the rest is what the test counts.
type fakeHost struct {
	board *dashboard.Keeper
	reg   *checks.Registry

	mu      sync.Mutex
	ran     []string
	applied int
}

func (h *fakeHost) Store(string) *sdk.Store {
	return nil
}
func (h *fakeHost) CheckRegistry() *checks.Registry { return h.reg }
func (h *fakeHost) Board() *dashboard.Keeper        { return h.board }
func (h *fakeHost) Ready(string) bool               { return true }
func (h *fakeHost) Failf(context.Context, string, string, ...any) {
}
func (h *fakeHost) Dismiss(string) {}
func (h *fakeHost) Push(...string) {}

func (h *fakeHost) RunNow(ids ...string) {
	h.mu.Lock()
	defer h.mu.Unlock()

	h.ran = append(h.ran, ids...)
}

func (h *fakeHost) ApplyChecks(context.Context, time.Time) error {
	h.mu.Lock()
	defer h.mu.Unlock()

	h.applied++

	return nil
}

func (h *fakeHost) jobsRan() []string {
	h.mu.Lock()
	defer h.mu.Unlock()

	return slices.Clone(h.ran)
}

func noErr(t *testing.T, err error) {
	t.Helper()

	if err != nil {
		t.Fatal(err)
	}
}

// marketRig is a marketplace origin and the shallow clones of it that claude keeps in config dirs.
type marketRig struct {
	t      *testing.T
	origin string
}

func newMarketRig(t *testing.T, files map[string]string) *marketRig {
	t.Helper()

	r := &marketRig{t: t, origin: t.TempDir()}
	r.git(r.origin, "init", "-q")
	r.commit("first", files)

	return r
}

func (r *marketRig) git(dir string, args ...string) {
	r.t.Helper()

	_, err := proc.Git(r.t.Context(), dir, append([]string{"-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false"}, args...)...)
	noErr(r.t, err)
}

func (r *marketRig) commit(msg string, files map[string]string) {
	r.t.Helper()

	for name, body := range files {
		path := filepath.Join(r.origin, name)
		noErr(r.t, os.MkdirAll(filepath.Dir(path), 0o750))
		noErr(r.t, os.WriteFile(path, []byte(body), 0o600))
	}

	r.git(r.origin, "add", ".")
	r.git(r.origin, "commit", "-q", "-m", msg)
}

// clone makes the profile's clone of the marketplace name, as claude does: shallow, one branch.
func (r *marketRig) clone(configDir, name string) {
	r.t.Helper()

	parent := filepath.Join(configDir, "plugins", "marketplaces")
	noErr(r.t, os.MkdirAll(parent, 0o750))
	r.git(parent, "clone", "-q", "--depth", "1", "file://"+r.origin, name)
}

// source is the config entry of the marketplace acme, cloned from this origin; ref may be empty.
func (r *marketRig) source(ref string) Marketplace {
	return Marketplace{Name: "acme", URL: "file://" + r.origin, Ref: ref}
}

// market is the config entry of a marketplace that a test never clones.
func market(name string) Marketplace {
	return Marketplace{Name: name, URL: "file:///" + name + ".git"}
}

// marketFiles is a marketplace of the relative-source plugins rules and tools, both at 1.0.0.
func marketFiles() map[string]string {
	return map[string]string{
		".claude-plugin/marketplace.json": `{"name": "acme", "owner": {"name": "o"}, "plugins": [` +
			`{"name": "rules", "source": "./plugins/rules"}, {"name": "tools", "source": "./plugins/tools"}]}`,
		"plugins/rules/.claude-plugin/plugin.json": `{"name": "rules", "version": "1.0.0"}`,
		"plugins/tools/.claude-plugin/plugin.json": `{"name": "tools", "version": "1.0.0"}`,
		"README.md": "readme",
	}
}

// marketClaude is a claude that logs its CLAUDE_CONFIG_DIR and arguments, then updates the named clone; add clones the
// source as addName, or prints addFail and fails when it is not empty. ctx names it; the log's path comes second.
func marketClaude(t *testing.T, addName, addFail string) (ctx context.Context, logPath string) {
	t.Helper()

	logPath = filepath.Join(t.TempDir(), "log")
	script := "#!/bin/sh\n" +
		"log='" + logPath + "'\nadd_name='" + addName + "'\nadd_fail='" + addFail + "'\n" +
		"echo \"${CLAUDE_CONFIG_DIR-unset} $*\" >> \"$log\"\n" +
		"dir=\"${CLAUDE_CONFIG_DIR:-$HOME/.claude}/plugins/marketplaces\"\n" +
		"if [ \"$3\" = add ]; then\n" +
		"  [ -z \"$add_fail\" ] || { echo \"$add_fail\" >&2; exit 1; }\n" +
		"  mkdir -p \"$dir\"\n" +
		"  exec git clone -q --depth 1 \"${4%%#*}\" \"$dir/$add_name\"\n" +
		"fi\n" +
		"git -C \"$dir/$4\" fetch -q origin\n" +
		"git -C \"$dir/$4\" merge -q --ff-only origin/HEAD\n"

	return testkit.FakeBin(t.Context(), t, "claude", script), logPath
}

// pluginRig is the module on the real scripts/marketplace, listing marketplaces over the given profiles.
func pluginRig(t *testing.T, profiles *session.Profiles, marketplaces ...Marketplace) (*Plugins, *fakeHost) {
	t.Helper()

	root, err := filepath.Abs(repotest.RootOf("scripts/marketplace"))
	noErr(t, err)

	cfg, err := config.ReadOptional(&config.YAML{Strict: true, Data: []byte("checks: {plugins: {type: job}}\n")}, "checks", new(checks.Config))
	noErr(t, err)

	h := &fakeHost{board: dashboard.NewKeeper("", nil, nil), reg: checks.NewRegistry(cfg, root)}
	p := New(h, &Config{Marketplaces: marketplaces},
		Deps{Root: root, Sessions: session.NewWith(&paths.Paths{}, nil, nil, nil, profiles)})

	return p, h
}

// pluginsCheck is the plugins check's state and output in the registry.
func pluginsCheck(h *fakeHost) (state checks.State, out string) {
	list := h.reg.Statuses()
	for i := range list {
		if list[i].Name == dispatch.CheckPlugins {
			return list[i].State, list[i].Output
		}
	}

	return "", ""
}

func sharedProfiles(dir string) *session.Profiles {
	return &session.Profiles{Dirs: map[string]session.Profile{"patrol": {ConfigDir: dir}, "work": {ConfigDir: dir}}}
}

func published(h *fakeHost) []page.PluginVersion {
	var got []page.PluginVersion

	h.board.View(func(n *dashboard.Board) { got = slices.Clone(n.Plugins) })

	return got
}

func wantPublished(t *testing.T, h *fakeHost, want ...page.PluginVersion) {
	t.Helper()

	if got := published(h); !slices.Equal(got, want) {
		t.Errorf("published plugins %+v, want %+v", got, want)
	}
}

// atAcme is a plugin of the marketplace acme in a profile.
func atAcme(profile, plugin, version, latest string) page.PluginVersion {
	return page.PluginVersion{Marketplace: "acme", Profile: profile, Plugin: plugin, Version: version, Latest: latest}
}

func bump(plugin, version string) map[string]string {
	return map[string]string{"plugins/" + plugin + "/.claude-plugin/plugin.json": `{"name": "` + plugin + `", "version": "` + version + `"}`}
}

// runCommand runs the module's plugins command.
func runCommand(ctx context.Context, t *testing.T, p *Plugins) error {
	t.Helper()

	m := p.Module()
	if len(m.Commands) != 1 || m.Commands[0].Name != dispatch.CmdPlugins {
		t.Fatalf("commands %+v, want the plugins command", m.Commands)
	}

	quit, err := m.Commands[0].Run(ctx, "")
	if quit {
		t.Error("the plugins command quits")
	}

	return err
}

func TestPluginsJobReadmeCommit(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	r := newMarketRig(t, marketFiles())
	r.clone(dir, "acme")
	r.commit("docs", map[string]string{"README.md": "changed"})

	p, h := pluginRig(t, sharedProfiles(dir), market("acme"))
	noErr(t, p.refresh(t.Context()))
	wantPublished(t, h, atAcme("patrol", "rules", "1.0.0", "1.0.0"), atAcme("patrol", "tools", "1.0.0", "1.0.0"))

	if state, _ := pluginsCheck(h); state != checks.Up {
		t.Errorf("nothing behind: plugins check %q, want up", state)
	}
}

func TestPluginsJobBump(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	r := newMarketRig(t, marketFiles())
	r.clone(dir, "acme")
	r.commit("bump rules", bump("rules", "1.1.0"))

	p, h := pluginRig(t, sharedProfiles(dir), market("acme"))
	noErr(t, p.refresh(t.Context()))
	wantPublished(t, h, atAcme("patrol", "rules", "1.0.0", "1.1.0"), atAcme("patrol", "tools", "1.0.0", "1.0.0"))

	state, out := pluginsCheck(h)
	if state != checks.Down || out != "rules 1.0.0 -> 1.1.0 (acme, patrol)" {
		t.Errorf("plugins check %q %q, want down naming plugin, marketplace, profile and versions", state, out)
	}

	if h.applied != 1 {
		t.Errorf("the checks applied %d times, want once", h.applied)
	}

	noErr(t, os.RemoveAll(r.origin))

	if err := p.refresh(t.Context()); err == nil {
		t.Fatal("a fetch from a removed origin succeeded")
	}

	wantPublished(t, h, atAcme("patrol", "rules", "1.0.0", "1.1.0"), atAcme("patrol", "tools", "1.0.0", "1.0.0"))
}

func TestPluginsJobNonRelativeSource(t *testing.T) {
	t.Parallel()

	list := func(a, b, c, d string) map[string]string {
		return map[string]string{".claude-plugin/marketplace.json": `{"name": "acme", "owner": {"name": "o"}, "plugins": [` +
			`{"name": "withversion", "source": {"source": "github", "repo": "x/a"}, "version": "` + a + `"},` +
			`{"name": "withsha", "source": {"source": "git", "url": "https://x.example/b.git", "sha": "` + b + `"}},` +
			`{"name": "withref", "source": {"source": "git", "url": "https://x.example/c.git", "ref": "` + c + `"}},` +
			`{"name": "withnone", "description": "` + d + `", "source": {"source": "git", "url": "https://x.example/d.git"}}]}`}
	}

	dir := t.TempDir()
	r := newMarketRig(t, list("1.0", "aaa", "v1", "old"))
	r.clone(dir, "acme")
	r.commit("bump all", list("2.0", "bbb", "v2", "new"))

	p, h := pluginRig(t, sharedProfiles(dir), market("acme"))
	noErr(t, p.refresh(t.Context()))
	wantPublished(t, h, atAcme("patrol", "withversion", "1.0", "2.0"), atAcme("patrol", "withsha", "aaa", "bbb"),
		atAcme("patrol", "withref", "v1", "v2"), atAcme("patrol", "withnone", "", ""))
}

func TestPluginsJobMissingCloneAdded(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	ctx, logPath := marketClaude(t, "acme", "")
	r := newMarketRig(t, marketFiles())

	p, h := pluginRig(t, sharedProfiles(dir), r.source("main"))
	noErr(t, p.refresh(ctx))
	wantPublished(t, h, atAcme("patrol", "rules", "1.0.0", "1.0.0"), atAcme("patrol", "tools", "1.0.0", "1.0.0"))

	want := dir + " plugin marketplace add file://" + r.origin + "#main\n"

	if log, _ := os.ReadFile(logPath); string(log) != want {
		t.Fatalf("claude calls %q, want %q", log, want)
	}

	r.commit("bump rules", bump("rules", "1.1.0"))
	noErr(t, p.refresh(ctx))
	wantPublished(t, h, atAcme("patrol", "rules", "1.0.0", "1.1.0"), atAcme("patrol", "tools", "1.0.0", "1.0.0"))

	if log, _ := os.ReadFile(logPath); string(log) != want {
		t.Errorf("claude calls %q, want the one add", log)
	}
}

func TestPluginsJobAddFails(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	ctx, _ := marketClaude(t, "", "network down")

	r := newMarketRig(t, marketFiles())
	r.clone(dir, "acme")
	r.commit("bump rules", bump("rules", "1.1.0"))

	p, h := pluginRig(t, sharedProfiles(dir), market("absent"), r.source(""))

	err := p.refresh(ctx)
	if err == nil || !strings.Contains(err.Error(), "marketplace absent, profile patrol") ||
		!strings.Contains(err.Error(), filepath.Join(dir, "plugins", "marketplaces", "absent")) ||
		!strings.Contains(err.Error(), "network down") {
		t.Fatalf("got %v, want the marketplace, the profile, the clone path and claude's output", err)
	}

	if _, ok := errors.AsType[net.Error](err); ok {
		t.Errorf("a missing clone is a network error: %v", err)
	}

	wantPublished(t, h, atAcme("patrol", "rules", "1.0.0", "1.1.0"), atAcme("patrol", "tools", "1.0.0", "1.0.0"))
}

func TestPluginsJobTwoMarketplacesTwoProfiles(t *testing.T) {
	t.Parallel()

	patrolDir, workDir := t.TempDir(), t.TempDir()
	acme, beta := newMarketRig(t, marketFiles()), newMarketRig(t, marketFiles())

	for _, dir := range []string{patrolDir, workDir} {
		acme.clone(dir, "acme")
		beta.clone(dir, "beta")
	}

	acme.commit("bump both", map[string]string{"plugins/rules/.claude-plugin/plugin.json": `{"name": "rules", "version": "1.1.0"}`,
		"plugins/tools/.claude-plugin/plugin.json": `{"name": "tools", "version": "1.1.0"}`})
	beta.commit("bump tools", bump("tools", "3.0.0"))

	profiles := &session.Profiles{Dirs: map[string]session.Profile{"patrol": {ConfigDir: patrolDir}, "work": {ConfigDir: workDir}}}
	p, h := pluginRig(t, profiles, market("acme"), market("beta"))
	noErr(t, p.refresh(t.Context()))
	wantPublished(t, h,
		atAcme("patrol", "rules", "1.0.0", "1.1.0"),
		atAcme("patrol", "tools", "1.0.0", "1.1.0"),
		atAcme("work", "rules", "1.0.0", "1.1.0"),
		atAcme("work", "tools", "1.0.0", "1.1.0"),
		page.PluginVersion{Marketplace: "beta", Profile: "patrol", Plugin: "rules", Version: "1.0.0", Latest: "1.0.0"},
		page.PluginVersion{Marketplace: "beta", Profile: "patrol", Plugin: "tools", Version: "1.0.0", Latest: "3.0.0"},
		page.PluginVersion{Marketplace: "beta", Profile: "work", Plugin: "rules", Version: "1.0.0", Latest: "1.0.0"},
		page.PluginVersion{Marketplace: "beta", Profile: "work", Plugin: "tools", Version: "1.0.0", Latest: "3.0.0"})
}

func TestPluginsJobDefaultProfileDir(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	dir := filepath.Join(home, ".claude")
	r := newMarketRig(t, marketFiles())
	r.clone(dir, "acme")
	r.commit("bump rules", bump("rules", "1.1.0"))

	want := []page.PluginVersion{atAcme("patrol", "rules", "1.0.0", "1.1.0"), atAcme("patrol", "tools", "1.0.0", "1.0.0")}

	for name, profiles := range map[string]*session.Profiles{
		"both empty":     {},
		"empty, default": {Dirs: map[string]session.Profile{"work": {ConfigDir: "~/.claude"}}},
	} {
		p, h := pluginRig(t, profiles, market("acme"))
		noErr(t, p.refresh(t.Context()))

		if got := published(h); !slices.Equal(got, want) {
			t.Errorf("%s: published plugins %+v, want one profile for the shared dir", name, got)
		}
	}
}

func TestPluginsJobEmptyList(t *testing.T) {
	t.Parallel()

	p, h := pluginRig(t, &session.Profiles{})
	h.board.Update(func(n *dashboard.Board) {
		n.Plugins = []page.PluginVersion{{Marketplace: "acme", Plugin: "rules"}}
	})

	noErr(t, p.refresh(t.Context()))
	wantPublished(t, h)
}

func TestPluginsCommand(t *testing.T) {
	home, workDir := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)

	ctx, logPath := marketClaude(t, "", "")
	r := newMarketRig(t, marketFiles())

	for _, dir := range []string{filepath.Join(home, ".claude"), workDir} {
		r.clone(dir, "acme")
	}

	r.commit("bump rules", bump("rules", "1.1.0"))

	p, h := pluginRig(t, &session.Profiles{Dirs: map[string]session.Profile{"work": {ConfigDir: workDir}}}, r.source("main"))
	noErr(t, p.refresh(ctx))

	if got := published(h); len(got) != 4 {
		t.Fatalf("before the update: %+v, want both plugins in each profile", got)
	}

	noErr(t, runCommand(ctx, t, p))

	log, err := os.ReadFile(logPath)
	noErr(t, err)

	if want := "unset plugin marketplace update acme\n" + workDir + " plugin marketplace update acme\n"; string(log) != want {
		t.Errorf("claude calls %q, want %q", log, want)
	}

	if got := h.jobsRan(); !slices.Equal(got, []string{JobPlugins}) {
		t.Errorf("the command ran jobs %v, want the plugins job", got)
	}

	noErr(t, p.refresh(ctx))

	if state, out := pluginsCheck(h); state != checks.Up {
		t.Errorf("after the update: plugins check %q %q, want up", state, out)
	}
}

func TestPluginsCommandEmptyList(t *testing.T) {
	t.Parallel()

	ctx, logPath := marketClaude(t, "", "")
	p, h := pluginRig(t, &session.Profiles{})

	if err := runCommand(ctx, t, p); err == nil || !strings.Contains(err.Error(), "plugins.marketplaces") {
		t.Errorf("got %v, want an error naming plugins.marketplaces", err)
	}

	if _, err := os.Stat(logPath); err == nil {
		t.Error("claude was called")
	}

	if got := h.jobsRan(); !slices.Equal(got, []string{JobPlugins}) {
		t.Errorf("a refused command ran jobs %v, want the plugins job", got)
	}
}

func TestPluginsCommandJoinsErrors(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	ctx, logPath := marketClaude(t, "", "network down")
	r := newMarketRig(t, marketFiles())
	r.clone(dir, "acme")

	p, _ := pluginRig(t, sharedProfiles(dir), market("absent"), market("acme"))

	err := runCommand(ctx, t, p)
	if err == nil || !strings.Contains(err.Error(), "marketplace absent, profile patrol") {
		t.Fatalf("got %v, want the failed pair named", err)
	}

	log, _ := os.ReadFile(logPath)
	if want := dir + " plugin marketplace add file:///absent.git\n" + dir + " plugin marketplace update acme\n"; string(log) != want {
		t.Errorf("claude calls %q, want %q", log, want)
	}
}

func TestPluginsCommandAddsMissingClone(t *testing.T) {
	t.Parallel()

	patrolDir, workDir := t.TempDir(), t.TempDir()
	ctx, logPath := marketClaude(t, "acme", "")
	r := newMarketRig(t, marketFiles())
	r.clone(workDir, "acme")

	profiles := &session.Profiles{Dirs: map[string]session.Profile{"patrol": {ConfigDir: patrolDir}, "work": {ConfigDir: workDir}}}
	p, _ := pluginRig(t, profiles, r.source("main"))
	noErr(t, runCommand(ctx, t, p))

	log, err := os.ReadFile(logPath)
	noErr(t, err)

	want := patrolDir + " plugin marketplace add file://" + r.origin + "#main\n" + workDir + " plugin marketplace update acme\n"
	if string(log) != want {
		t.Errorf("claude calls %q, want %q", log, want)
	}

	if _, err := os.Stat(filepath.Join(patrolDir, "plugins", "marketplaces", "acme")); err != nil {
		t.Errorf("the added clone: %v", err)
	}
}
