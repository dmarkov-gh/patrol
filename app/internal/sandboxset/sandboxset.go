// Package sandboxset builds the --settings JSON that gives a patrol-launched session the sandbox loosening of the repo's settings files.
package sandboxset

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"patrol/internal/agents"
	"patrol/internal/config"
	"patrol/internal/kube"
	"patrol/internal/paths"
	"patrol/internal/proc"
	"patrol/internal/roles"
	"patrol/internal/tracker"
)

// Settings is the --settings JSON of a session at root: the repo's sandbox loosening, the write lock, the issue
// worktrees locked, an Edit deny on repos and plugins, when non-nil, as `enabledPlugins`.
func Settings(tb *roles.Table, root, repos string, plugins map[string]bool) (string, error) {
	return build(tb, root, repos, true, "", "", plugins, lanes(root))
}

func lanes(root string) string { return filepath.Join(root, "_work", "issues", "lanes") }

// SettingsFor is Settings for the named session; one with a Writer is denied all of root and repos but what writable
// gives it.
func SettingsFor(tb *roles.Table, root, repos, session string, plugins map[string]bool) (string, error) {
	deny := []string{lanes(root)}

	if w := Writer(session); w != "" {
		deny = denyBeside(root, writable(tb, root, w)...)
		if filepath.IsAbs(repos) {
			deny = append(deny, repos)
		}
	}

	return build(tb, root, repos, true, session, "", plugins, deny...)
}

// writable are the absolute paths under root an agent chat or area run of writer may write: its folder and its Writes files.
func writable(tb *roles.Table, root, writer string) []string {
	writes := tb.WritesOf(writer)
	out := make([]string, 0, len(writes)+1)
	out = append(out, filepath.Join(root, AgentDir(writer)))

	for _, f := range writes {
		out = append(out, filepath.Join(root, f))
	}

	return out
}

// AskSettings is Settings for an expert call, every entry of root and repos denied.
func AskSettings(tb *roles.Table, root, repos string, plugins map[string]bool) (string, error) {
	entries, err := os.ReadDir(root)
	if err != nil {
		return "", fmt.Errorf("sandbox settings: %w", err)
	}

	deny := []string{lanes(root)}
	for _, e := range entries {
		deny = append(deny, filepath.Join(root, e.Name()))
	}

	if filepath.IsAbs(repos) {
		deny = append(deny, repos)
	}

	return build(tb, root, repos, true, "", "", plugins, deny...)
}

// JudgeSettings is AskSettings for an approver the deputy asks: it also reads no worktree, agent folder, task card, state
// file or transcript, whose words reach it as marked data alone, loads no instruction file under _work, where agents write,
// and keeps no auto memory.
func JudgeSettings(tb *roles.Table, root, repos string, transcripts []string, plugins map[string]bool) (string, error) {
	raw, err := AskSettings(tb, root, repos, plugins)
	if err != nil {
		return "", err
	}

	var doc map[string]any
	if err = json.Unmarshal([]byte(raw), &doc); err != nil {
		return "", fmt.Errorf("sandbox settings: %w", err)
	}

	permissions, _ := doc["permissions"].(map[string]any)
	box, _ := doc["sandbox"].(map[string]any)
	filesystem, _ := box["filesystem"].(map[string]any)

	if permissions == nil || filesystem == nil {
		return "", fmt.Errorf("%w: they carry no deny lists", errSettings)
	}

	deny, denyRead := list(doc, "permissions", "deny"), list(doc, "sandbox", "filesystem", "denyRead")

	hidden := []string{filepath.Join(root, "_work", "issues"), filepath.Join(root, AgentsDir), filepath.Join(root, "_work", "tasks"),
		filepath.Join(root, TasksDir)}
	for _, p := range append(hidden, transcripts...) {
		deny = append(deny, "Read(/"+p+")", "Read(/"+p+"/**)")
		denyRead = append(denyRead, p)
	}

	permissions["deny"], filesystem["denyRead"], doc["autoMemoryEnabled"] = deny, denyRead, false
	doc["claudeMdExcludes"] = append(list(doc, "claudeMdExcludes"), judgeExcludes(root)...)

	data, err := json.Marshal(doc)
	if err != nil {
		return "", fmt.Errorf("sandbox settings: %w", err)
	}

	return string(data), nil
}

// judgeExcludes match the instruction files under root's _work: Claude Code loads a folder's own on a Read of a file in it.
func judgeExcludes(root string) []string {
	all := filepath.Join(root, "_work", "**")

	return []string{filepath.Join(all, "CLAUDE.md"), filepath.Join(all, "CLAUDE.local.md"), filepath.Join(all, "AGENTS.md"),
		filepath.Join(all, ".claude", "**")}
}

var errSettings = errors.New("sandbox settings")

// StepSettings is Settings for a step session of agent role on item: REPOS is denied, and all of root but
// shared items, the issue entries, AgentDir(role)/runs and, for the coder, the item's worktree.
func StepSettings(tb *roles.Table, root, repos, role string, item int64, plugins map[string]bool) (string, error) {
	issues := filepath.Join(root, "_work", "issues")
	id := strconv.FormatInt(item, 10)
	// The ask file, even absent, keeps issues from being denied whole.
	keep := []string{filepath.Join(root, "_work", paths.SharedName, "items"), filepath.Join(root, AgentDir(role), "runs"),
		filepath.Join(issues, "ask-"+id+".md")}

	entries, _ := os.ReadDir(issues)
	for _, e := range entries {
		if paths.IssueEntry(e.Name()) {
			keep = append(keep, filepath.Join(issues, e.Name()))
		}
	}

	var deny []string

	if role == tracker.RoleCoder {
		keep = append(keep, filepath.Join(lanes(root), "i"+id))
	} else {
		deny = []string{lanes(root)}
	}

	deny = append(deny, denyBeside(root, keep...)...)
	if filepath.IsAbs(repos) {
		deny = append(deny, repos)
	}

	return build(tb, root, repos, true, "", role, plugins, deny...)
}

// SketchSettings is SettingsFor for an agent's sketch chat: it writes only the sketch's ui dir, its lock files apart,
// and the agent's folder.
func SketchSettings(tb *roles.Table, root, repos, session, sketch string, plugins map[string]bool) (string, error) {
	keep := []string{sketch, filepath.Join(root, AgentDir(Writer(session)))}

	return build(tb, root, repos, true, session, "", plugins, append(UILockFiles(sketch), denyBeside(root, keep...)...)...)
}

// WorktreeChatSettings is SettingsFor for an agent's worktree chat: it writes the worktree tree, but its git link,
// settings, MCP config and local dir, and the agent's folder.
func WorktreeChatSettings(tb *roles.Table, root, repos, session, tree string, plugins map[string]bool) (string, error) {
	deny := denyBeside(root, tree, filepath.Join(root, AgentDir(Writer(session))))
	for _, f := range TreeLocks() {
		deny = append(deny, filepath.Join(tree, f))
	}

	return build(tb, root, repos, true, session, "", plugins, deny...)
}

// TreeLocks are the files of a worktree chat's tree, tree-relative, that it may not write.
func TreeLocks() []string {
	return []string{dotGit, ".claude/settings.json", ".claude/settings.local.json", mcpJSON, "local"}
}

// ReposChatSettings is SettingsFor for the repos chat: of REPOS it writes only its trees but their RepoTreeLocks, of
// root only the agent's folder; it runs after the trees exist, as the deny lists what is beside them.
func ReposChatSettings(tb *roles.Table, root, repos, session string, trees []string, plugins map[string]bool) (string, error) {
	deny := denyBeside(root, filepath.Join(root, AgentDir(Writer(session))))
	if filepath.IsAbs(repos) {
		deny = append(deny, denyBeside(repos, trees...)...)
	}

	for _, tree := range trees {
		for _, f := range RepoTreeLocks() {
			deny = append(deny, filepath.Join(tree, f))
		}
	}

	return build(tb, root, "", true, session, "", plugins, deny...)
}

// RepoTreeLocks are the files of a repos chat's tree, tree-relative, that it may not write.
func RepoTreeLocks() []string { return []string{dotGit, dotClaude, mcpJSON} }

const (
	dotGit    = ".git"
	dotClaude = ".claude"
	mcpJSON   = ".mcp.json"
)

// Unlocked is Settings without the lock, for the user's own session (`patrol claude`).
func Unlocked(root string) (string, error) { return build(nil, root, "", false, "", "", nil) }

func builtinPlugins() []string {
	return []string{"cc-plugin-sec-default@builtin", "cc-plugin-agents-md@builtin", "cc-plugin-privacy@builtin",
		"cc-plugin-plugin-authoring@builtin"}
}

// Installed are the plugin ids a launch can load, sorted: the builtin ones and those the config dirs and repo settings name.
func Installed(root string, dirs []string) []string {
	if len(dirs) == 0 {
		if home, err := os.UserHomeDir(); err == nil {
			dirs = []string{filepath.Join(home, ".claude")}
		}
	}

	ids := builtinPlugins()

	for _, d := range dirs {
		ids = add(ids, keysAt(readOr(filepath.Join(d, "plugins", "installed_plugins.json")), "plugins"))
		ids = add(ids, keysAt(readOr(filepath.Join(d, "settings.json")), "enabledPlugins"))
	}

	for _, p := range []string{
		filepath.Join(root, ".claude", "settings.json"),
		filepath.Join(root, ".claude", "settings.local.json"),
		filepath.Join(root, "local", "claude", "settings.json"),
	} {
		ids = add(ids, keysAt(readOr(p), "enabledPlugins"))
	}

	slices.Sort(ids)

	return ids
}

// readOr is the JSON object at path; a missing or malformed file is empty.
func readOr(path string) map[string]any {
	doc, err := read(path, true)
	if err != nil {
		return nil
	}

	return doc
}

func keysAt(doc map[string]any, key string) []string {
	m, _ := doc[key].(map[string]any)

	return slices.Sorted(maps.Keys(m))
}

// AgentsDir holds one folder per agent, root-relative.
const AgentsDir = "_work/team"

// AgentDir is the folder of an agent, root-relative.
func AgentDir(agent string) string { return AgentsDir + "/" + agent }

// PlansDir is the folder of an agent's plans, root-relative.
func PlansDir(agent string) string { return AgentDir(agent) + "/plans" }

// RunDir is the folder of one run of an agent, root-relative; run is a slug patrol picks.
func RunDir(agent, run string) string { return AgentDir(agent) + "/runs/" + run }

// ChatBrief is the brief file of the agent's chat run, root-relative.
func ChatBrief(agent string, run int64) string {
	return AgentDir(agent) + "/files/chat-brief-" + strconv.FormatInt(run, 10) + ".md"
}

// lockDirs and lockFiles are root-relative, read-only to a patrol-launched session: patrol's code, and what host builds
// and runs load (root HEAD, git hooks, node_modules, package.json, tsconfig.json). Agents' folders are locked but the writer's.
func lockDirs(tb *roles.Table, root, writer, runner string) []string {
	dirs := []string{dotGit, "scripts", "app", "tools", "bin", "cmux", "local.example", dotClaude, ".github", "ui/src",
		"_work/.git", "local/.git", "_work/issues/build", "_work/issues/batch", "_work/issues/main", ".run", "node_modules",
		"ui/node_modules", "_work/node_modules", "_work/issues/node_modules"}

	dirs = append(dirs, docsLocks(root, tb.WritesOf(writer))...)

	if runner != "" {
		return append(dirs, runnerLocks(root, runner)...)
	}

	if writer == "" {
		return append(dirs, AgentsDir)
	}

	rows := agents.All()
	for i := range rows {
		if rows[i].Name != writer {
			dirs = append(dirs, AgentDir(rows[i].Name))
		}
	}

	return dirs
}

// docsLocks are docs, or with grants the entries of docs on disk that lead to none of the granted files.
func docsLocks(root string, grants []string) []string {
	if len(grants) == 0 {
		return []string{"docs"}
	}

	var out []string

	var walk func(dir string)

	walk = func(dir string) {
		entries, _ := os.ReadDir(filepath.Join(root, dir))
		for _, e := range entries {
			p := dir + "/" + e.Name()

			switch {
			case slices.Contains(grants, p):
			case e.IsDir() && slices.ContainsFunc(grants, func(g string) bool { return strings.HasPrefix(g, p+"/") }):
				walk(p)
			default:
				out = append(out, p)
			}
		}
	}

	walk("docs")

	return out
}

// runnerLocks are the agents' folders but runner's runs; notes.md, files and plans stay locked though absent.
func runnerLocks(root, runner string) []string {
	others := otherAgents(root, runner)
	out := make([]string, 0, len(others))

	for _, name := range others {
		out = append(out, AgentDir(name))
	}

	own := []string{"notes.md", "files", "plans"}

	entries, _ := os.ReadDir(filepath.Join(root, AgentDir(runner)))
	for _, e := range entries {
		if e.Name() != "runs" {
			own = add(own, []string{e.Name()})
		}
	}

	for _, name := range own {
		out = append(out, AgentDir(runner)+"/"+name)
	}

	return out
}

// otherAgents are the registry's agents and the folders on disk under AgentsDir, runner left out.
func otherAgents(root, runner string) []string {
	var names []string

	rows := agents.All()
	for i := range rows {
		names = add(names, []string{rows[i].Name})
	}

	entries, _ := os.ReadDir(filepath.Join(root, AgentsDir))
	for _, e := range entries {
		names = add(names, []string{e.Name()})
	}

	return slices.DeleteFunc(names, func(n string) bool { return n == runner })
}

// Writer is the agent of an agent run `area:AGENT:N` or an agent chat `chat-agent-AGENT`; "" for any other session.
func Writer(session string) string {
	s, ok := tracker.ParseSession(session)
	if !ok {
		return ""
	}

	switch {
	case s.Kind == tracker.SessionAgentChat && agents.Of(s.Agent).Model != "":
		return s.Agent
	case s.Kind == tracker.SessionArea && agents.Of(s.Agent).Area != nil:
		return s.Agent
	}

	return ""
}

// Writes is the folder, root-relative, the session alone writes; "" for none.
func Writes(session string) string {
	if w := Writer(session); w != "" {
		return AgentDir(w)
	}

	return ""
}

func lockFiles() []string {
	return []string{"ui/index.html", "ui/package.json", "ui/package-lock.json", "ui/vite.config.ts", "ui/tsconfig.json",
		"ui/eslint.config.js", "CLAUDE.md", "Makefile", "README.md", "LICENSE", ".gitignore", "package.json", "tsconfig.json",
		"_work/package.json", "_work/tsconfig.json", "_work/issues/package.json", "_work/issues/tsconfig.json"}
}

// UILockFiles are the lock files of the ui dir ui, absolute.
func UILockFiles(ui string) []string {
	var out []string

	for _, f := range lockFiles() {
		if rel, ok := strings.CutPrefix(f, "ui/"); ok {
			out = append(out, filepath.Join(ui, rel))
		}
	}

	return out
}

// denyBeside are the absolute paths at each dir from root down to each absolute keep path that lead to none of them.
// An entry created after launch stays open to a script, the gate refusing its tool and literal shell writes
// (a sandbox denyWrite outranks any allow inside it).
func denyBeside(root string, keep ...string) []string {
	on := map[string]bool{}
	dirs := []string{}

	for _, k := range keep {
		on[k] = true

		if rel, err := filepath.Rel(root, k); err != nil || !filepath.IsLocal(rel) {
			continue
		}

		for d := filepath.Dir(k); ; d = filepath.Dir(d) {
			if !on[d] {
				dirs = append(dirs, d)
			}

			on[d] = true

			if d == root {
				break
			}
		}
	}

	var out []string

	for _, d := range dirs {
		entries, _ := os.ReadDir(d)
		for _, e := range entries {
			if p := filepath.Join(d, e.Name()); !on[p] {
				out = append(out, p)
			}
		}
	}

	return out
}

// TasksDir holds patrol.db and the logs, root-relative.
const TasksDir = ".run"

// TasksReadable are the files of TasksDir a locked session reads: the logs.
func TasksReadable() []string {
	return []string{"patrol.log", "patrol.log.1", "patrol.log.2", "patrol.log.3", "patrol.log.4"}
}

// tasksDeny are the Read-denied paths of TasksDir: all but TasksReadable; the database, backup, devkube-auth and
// remote-lan, which holds the LAN certificate's key, even if absent.
func tasksDeny(root string) []string {
	dir := filepath.Join(root, TasksDir)
	open := TasksReadable()
	out := []string{}

	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if !slices.Contains(open, e.Name()) {
			out = append(out, filepath.Join(dir, e.Name()))
		}
	}

	for _, name := range []string{"patrol.db", "patrol.db-wal", "patrol.db-shm", "backup", "devkube-auth", "remote-lan"} {
		if p := filepath.Join(dir, name); !slices.Contains(out, p) {
			out = append(out, p)
		}
	}

	return out
}

// LockDeny is the lock's Edit deny rules, as every session but a worker gets them.
func LockDeny(tb *roles.Table, root, repos, session string) []string {
	deny, _ := lock(tb, root, repos, session, "")

	return deny
}

// lock is the Edit deny rules and the sandbox denyWrite paths of the lock, both absolute; repos gets the Edit deny
// alone here, as the commands the planner runs in a worktree write there.
func lock(tb *roles.Table, root, repos, session, runner string) (deny, write []string) {
	if repos != "" {
		deny = append(deny, "Edit(/"+repos+"/**)")
	}

	for _, d := range lockDirs(tb, root, Writer(session), runner) {
		p := filepath.Join(root, d)
		deny = append(deny, "Edit(/"+p+"/**)")
		write = append(write, p)

		if runner != "" && strings.HasPrefix(d, AgentsDir+"/") {
			deny = append(deny, "Edit(/"+p+")")
		}
	}

	for _, f := range lockFiles() {
		p := filepath.Join(root, f)
		deny = append(deny, "Edit(/"+p+")")
		write = append(write, p)
	}

	return deny, write
}

// merged is what the two settings files give once combined: lists united, the two switches last file wins.
type merged struct {
	excluded, write, domains, dirs, autoEnv, autoAllow []string
	weaker, bind                                       bool
}

func (m *merged) take(doc map[string]any) {
	if v, ok := boolAt(doc, "sandbox", "enableWeakerNetworkIsolation"); ok {
		m.weaker = v
	}

	if v, ok := boolAt(doc, "sandbox", "network", "allowLocalBinding"); ok {
		m.bind = v
	}

	m.excluded = add(m.excluded, list(doc, "sandbox", "excludedCommands"))
	extra := list(doc, "permissions", "additionalDirectories")
	m.dirs = add(m.dirs, extra)
	m.write = add(add(m.write, list(doc, "sandbox", "filesystem", "allowWrite")), extra)
	m.domains = add(m.domains, list(doc, "sandbox", "network", "allowedDomains"))
	m.autoEnv = add(m.autoEnv, list(doc, "autoMode", "environment"))
	m.autoAllow = add(m.autoAllow, list(doc, "autoMode", "allow"))
}

// settings is the --settings document; Claude Code reads autoMode only from flag, user and policy settings.
func (m *merged) settings(tb *roles.Table, root, repos string, locked bool, session, runner string,
	plugins map[string]bool, extra []string,
) map[string]any {
	filesystem := map[string]any{"allowWrite": m.write}
	permissions := map[string]any{"additionalDirectories": m.dirs}

	if locked {
		deny, denyWrite := lock(tb, root, repos, session, runner)

		for _, p := range extra {
			deny = append(deny, "Edit(/"+p+")", "Edit(/"+p+"/**)")
			denyWrite = append(denyWrite, p)
		}

		denyRead := tasksDeny(root)
		for _, p := range denyRead {
			deny = append(deny, "Read(/"+p+")", "Read(/"+p+"/**)")
		}

		permissions["deny"] = deny
		filesystem["denyWrite"] = denyWrite
		filesystem["denyRead"] = denyRead
	}

	network := map[string]any{"allowedDomains": m.domains}
	if m.bind {
		network["allowLocalBinding"] = true
	}

	sandbox := map[string]any{"excludedCommands": m.excluded, "filesystem": filesystem, "network": network}
	if m.weaker {
		sandbox["enableWeakerNetworkIsolation"] = true
	}

	out := map[string]any{"permissions": permissions, "sandbox": sandbox}
	if plugins != nil {
		out["enabledPlugins"] = plugins
	}

	if auto := autoMode(m.autoEnv, m.autoAllow); len(auto) > 0 {
		out["autoMode"] = auto
	}

	return out
}

func build(tb *roles.Table, root, repos string, locked bool, session, runner string, plugins map[string]bool,
	extra ...string,
) (string, error) {
	m := &merged{excluded: []string{}, write: []string{}, domains: []string{}, dirs: []string{}}

	for _, p := range []struct {
		path     string
		optional bool
	}{
		{filepath.Join(root, ".claude", "settings.json"), false},
		{filepath.Join(root, "local", "claude", "settings.json"), true},
	} {
		doc, err := read(p.path, p.optional)
		if err != nil {
			return "", err
		}

		m.take(doc)
	}

	kubeEnv, kubeAllow, err := kubeAutoMode(root)
	if err != nil {
		return "", err
	}

	m.autoEnv, m.autoAllow = withDefaults(m.autoEnv, kubeEnv), withDefaults(m.autoAllow, kubeAllow)

	if locked {
		// The host cache root is denied write whatever allowWrite grants.
		caches, cerr := proc.HostCacheRoot()
		if cerr != nil {
			return "", fmt.Errorf("sandbox settings: %w", cerr)
		}

		extra = append(slices.Clone(extra), caches)
	}

	out := m.settings(tb, root, repos, locked, session, runner, plugins, extra)

	data, err := json.Marshal(out)
	if err != nil {
		return "", fmt.Errorf("sandbox settings: %w", err)
	}

	return string(data), nil
}

// boolAt is the bool at keys in doc; ok is false when it is missing or not a bool.
func boolAt(doc map[string]any, keys ...string) (v, ok bool) {
	var cur any = doc

	for _, k := range keys {
		m, isMap := cur.(map[string]any)
		if !isMap {
			return false, false
		}

		cur = m[k]
	}

	v, ok = cur.(bool)

	return v, ok
}

// list is the string list at keys in doc; anything else is empty.
func list(doc map[string]any, keys ...string) []string {
	var v any = doc

	for _, k := range keys {
		m, ok := v.(map[string]any)
		if !ok {
			return nil
		}

		v = m[k]
	}

	var out []string

	items, _ := v.([]any)
	for _, it := range items {
		if s, ok := it.(string); ok {
			out = append(out, s)
		}
	}

	return out
}

func read(path string, optional bool) (map[string]any, error) {
	data, err := os.ReadFile(path)
	if optional && errors.Is(err, fs.ErrNotExist) {
		return map[string]any{}, nil
	}

	if err != nil {
		return nil, fmt.Errorf("sandbox settings: %w", err)
	}

	var f map[string]any

	err = json.Unmarshal(data, &f)
	if err != nil {
		return nil, fmt.Errorf("sandbox settings %s: %w", path, err)
	}

	return f, nil
}

func add(dst, src []string) []string {
	for _, v := range src {
		if !slices.Contains(dst, v) {
			dst = append(dst, v)
		}
	}

	return dst
}

// kubeAutoMode are the classifier lines of the site config's kube clusters; a missing config or section gives none.
func kubeAutoMode(root string) (env, allow []string, err error) {
	data, err := os.ReadFile(config.File(root))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil, nil
	}

	if err != nil {
		return nil, nil, fmt.Errorf("sandbox settings: %w", err)
	}

	k := new(kube.Config)

	err = (&config.YAML{Data: data}).Parse(k, "rollouts:kube")
	if errors.Is(err, config.ErrNotFound) {
		return nil, nil, nil
	}

	if err != nil {
		return nil, nil, fmt.Errorf("sandbox settings: %w", err)
	}

	env, allow = k.AutoMode()

	return env, allow, nil
}

// withDefaults appends extra to list, with $defaults first when extra adds anything and list lacks it.
func withDefaults(list, extra []string) []string {
	if len(extra) == 0 {
		return list
	}

	if !slices.Contains(list, "$defaults") {
		list = append([]string{"$defaults"}, list...)
	}

	return add(list, extra)
}

func autoMode(env, allow []string) map[string]any {
	auto := map[string]any{}
	if len(env) > 0 {
		auto["environment"] = env
	}

	if len(allow) > 0 {
		auto["allow"] = allow
	}

	return auto
}
