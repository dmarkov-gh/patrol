package security

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"patrol/internal/paths"
	"patrol/internal/proc"
	"patrol/internal/secret"
	"patrol/internal/workerset"
)

//nolint:tagliatelle // Claude Code settings wire format
type settings struct {
	Hooks       map[string][]hookEntry `json:"hooks"`
	Permissions struct {
		Deny        []string `json:"deny"`
		Allow       []string `json:"allow"`
		DefaultMode string   `json:"defaultMode"`
	} `json:"permissions"`
	Sandbox struct {
		AllowUnsandboxedCommands *bool `json:"allowUnsandboxedCommands"`
		// Needed for Go TLS checks on macOS: trustd does OCSP/AIA outside the proxy.
		EnableWeakerNetworkIsolation *bool `json:"enableWeakerNetworkIsolation"`
		Network                      struct {
			AllowedDomains []string `json:"allowedDomains"`
		} `json:"network"`
		Filesystem struct {
			AllowWrite []string `json:"allowWrite"`
			DenyRead   []string `json:"denyRead"`
			DenyWrite  []string `json:"denyWrite"`
		} `json:"filesystem"`
		ExcludedCommands []string `json:"excludedCommands"`
	} `json:"sandbox"`
	Env                    map[string]any         `json:"env"`
	ExtraKnownMarketplaces map[string]marketplace `json:"extraKnownMarketplaces"`

	unknownSandbox []string
}

// sandboxKeys are the reviewed keys under sandbox; network and filesystem list theirs.
func sandboxKeys() map[string][]string {
	return map[string][]string{
		"allowUnsandboxedCommands": nil, "enableWeakerNetworkIsolation": nil, "excludedCommands": nil,
		"network": {"allowedDomains", "allowLocalBinding"}, "filesystem": {"allowWrite", "denyRead", "denyWrite"},
	}
}

// decodeSettings decodes a settings file and records the sandbox keys that no check covers.
func decodeSettings(b []byte, s *settings) error {
	err := json.Unmarshal(b, s)
	if err != nil {
		return err //nolint:wrapcheck // callers add the path
	}

	var raw struct {
		Sandbox map[string]json.RawMessage `json:"sandbox"`
	}

	err = json.Unmarshal(b, &raw)
	if err != nil {
		return err //nolint:wrapcheck // callers add the path
	}

	for k, v := range raw.Sandbox {
		sub, ok := sandboxKeys()[k]
		if !ok {
			s.unknownSandbox = append(s.unknownSandbox, k)

			continue
		}

		if sub == nil {
			continue
		}

		var inner map[string]json.RawMessage
		if json.Unmarshal(v, &inner) != nil {
			continue
		}

		for ik := range inner {
			if !slices.Contains(sub, ik) {
				s.unknownSandbox = append(s.unknownSandbox, k+"."+ik)
			}
		}
	}

	slices.Sort(s.unknownSandbox)

	return nil
}

type marketplace struct {
	Source struct {
		Source string `json:"source"`
		Ref    string `json:"ref"`
	} `json:"source"`
}

type hookEntry struct {
	Matcher string `json:"matcher"`
	Hooks   []struct {
		Command string `json:"command"`
	} `json:"hooks"`
}

// readSettings reads a settings file; a missing one is empty.
func readSettings(path string) (*settings, error) {
	var s settings

	b, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return &s, nil
	}

	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}

	if err = decodeSettings(b, &s); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}

	return &s, nil
}

// add merges l the way Claude Code does: lists combine, scalars and map keys of l win.
func (s *settings) add(l *settings) {
	for ev, hs := range l.Hooks {
		if s.Hooks == nil {
			s.Hooks = map[string][]hookEntry{}
		}

		s.Hooks[ev] = append(s.Hooks[ev], hs...)
	}

	s.Permissions.Allow = append(s.Permissions.Allow, l.Permissions.Allow...)
	s.Permissions.Deny = append(s.Permissions.Deny, l.Permissions.Deny...)
	s.Sandbox.Network.AllowedDomains = append(s.Sandbox.Network.AllowedDomains, l.Sandbox.Network.AllowedDomains...)
	s.Sandbox.Filesystem.AllowWrite = append(s.Sandbox.Filesystem.AllowWrite, l.Sandbox.Filesystem.AllowWrite...)
	s.Sandbox.Filesystem.DenyRead = append(s.Sandbox.Filesystem.DenyRead, l.Sandbox.Filesystem.DenyRead...)
	s.Sandbox.Filesystem.DenyWrite = append(s.Sandbox.Filesystem.DenyWrite, l.Sandbox.Filesystem.DenyWrite...)
	s.Sandbox.ExcludedCommands = append(s.Sandbox.ExcludedCommands, l.Sandbox.ExcludedCommands...)

	if l.Permissions.DefaultMode != "" {
		s.Permissions.DefaultMode = l.Permissions.DefaultMode
	}

	if l.Sandbox.AllowUnsandboxedCommands != nil {
		s.Sandbox.AllowUnsandboxedCommands = l.Sandbox.AllowUnsandboxedCommands
	}

	if l.Sandbox.EnableWeakerNetworkIsolation != nil {
		s.Sandbox.EnableWeakerNetworkIsolation = l.Sandbox.EnableWeakerNetworkIsolation
	}

	s.unknownSandbox = append(s.unknownSandbox, l.unknownSandbox...)

	if s.Env == nil {
		s.Env = map[string]any{}
	}

	if s.ExtraKnownMarketplaces == nil {
		s.ExtraKnownMarketplaces = map[string]marketplace{}
	}

	maps.Copy(s.Env, l.Env)
	maps.Copy(s.ExtraKnownMarketplaces, l.ExtraKnownMarketplaces)
}

// readWorker reads the worker settings as a spawn renders them, local worker.json included; a missing template is empty.
func readWorker(env *Env) (*settings, error) {
	data, err := workerset.Render(env.Gate.Root, env.Gate.Repos, !env.noLocal)
	if errors.Is(err, fs.ErrNotExist) {
		return &settings{}, nil
	}

	if err != nil {
		return nil, err
	}

	var s settings
	if err = decodeSettings(data, &s); err != nil {
		return nil, fmt.Errorf("parse rendered %s: %w", worker, err)
	}

	return &s, nil
}

// readRepo reads a repo settings file; the root one is merged with rootLocal, which is missing or a dangling link by default.
func readRepo(env *Env, rel string) (*settings, error) {
	if rel == worker {
		return readWorker(env)
	}

	s, err := readSettings(filepath.Join(env.Gate.Root, rel))
	if err != nil || rel != rootFile || env.noLocal {
		return s, err
	}

	l, err := readSettings(filepath.Join(env.Gate.Root, rootLocal))
	if err != nil {
		return nil, err
	}

	s.add(l)

	return s, nil
}

func label(rel string) string {
	if rel == rootFile || rel == worker {
		return rel + " (+local)"
	}

	return rel
}

func (s *settings) runs(event, matcher string, command *regexp.Regexp) bool {
	for _, h := range s.Hooks[event] {
		for _, c := range h.Hooks {
			if h.Matcher == matcher && command.MatchString(c.Command) {
				return true
			}
		}
	}

	return false
}

func repoSettings() []string {
	return []string{".claude/settings.json", ".claude/worker/settings.json"}
}

const (
	rootFile  = ".claude/settings.json"
	rootLocal = ".claude/settings.local.json"
	worker    = ".claude/worker/settings.json"

	marketplaceGit = "git"
	goProxyHost    = "proxy.golang.org"
	glabAllow      = "glab *"
	kubectlAllow   = "kubectl *"
	goSumHost      = "sum.golang.org"
	dotGit         = ".git"
	bypassMode     = "bypassPermissions"
	claudeMDEdits  = 4 // the CLAUDE.md and CLAUDE.local.md edits denied above the root, two each
)

var (
	patrolPath = regexp.MustCompile(`^\S*/bin/patrol`)
	hookBash   = regexp.MustCompile(`patrol"?\s+hook\s+bash`)
	sha40      = regexp.MustCompile(`^[0-9a-f]{40}$`)
)

func dockerExcluded() []string {
	return []string{"docker", "docker *", "docker-compose *"}
}

func pinKey() map[string]string {
	return map[string]string{rootFile: PinRoot, worker: PinWorker}
}

// pinnedExcluded is the built-in list; config adds to it through security.sandbox.pins, and each gateway adds `<gateway> *` to rootFile.
func pinnedExcluded() map[string][]string {
	return map[string][]string{
		rootFile: {glabAllow, "scripts/patrol *", kubectlAllow, "kind get clusters"},
		worker: {
			"<root>/bin/patrol say *", "<root>/bin/patrol session saved", "<root>/bin/patrol make *",
			"<root>/bin/patrol propose *", "<root>/bin/patrol worktree import *", "<root>/bin/patrol worktree cherry-pick *",
			"<root>/bin/patrol worktree restore *",
			"<root>/bin/patrol devkube *", "<root>/bin/patrol ask *", "<root>/bin/patrol issue add *", "<root>/bin/patrol repos-sync *",
			"<root>/bin/patrol repos list", "<root>/bin/patrol repos list *",
			"<root>/bin/patrol repos show *", "<root>/bin/patrol repos tags *", "<root>/bin/patrol checks json",
			"<root>/bin/patrol repos get *", "<root>/bin/patrol proposal list", "<root>/bin/patrol proposal list *",
			"<root>/bin/patrol proposal show *", "<root>/bin/patrol area list", "<root>/bin/patrol area list *",
			"<root>/bin/patrol issue all", "<root>/bin/patrol issue all *", "<root>/bin/patrol issue closed",
			"<root>/bin/patrol issue closed *", "<root>/bin/patrol issue find *", "<root>/bin/patrol issue groups",
			"<root>/bin/patrol issue groups *", "<root>/bin/patrol issue list", "<root>/bin/patrol issue list *",
			"<root>/bin/patrol issue overlap *", "<root>/bin/patrol issue show *", "<root>/bin/patrol issue watch",
			"<root>/bin/patrol issue watch *", "<root>/bin/patrol item ask *", "<root>/bin/patrol item show *",
			"<root>/bin/patrol part show *", "<root>/bin/patrol review list", "<root>/bin/patrol review list *",
			"<root>/bin/patrol review show *", "<root>/bin/patrol checks main", "<root>/bin/patrol checks main *",
			"<root>/bin/patrol checks times", "<root>/bin/patrol checks times *", "<root>/bin/patrol checks wall",
			"<root>/bin/patrol checks wall *",
		},
	}
}

// pinnedWrite is the reviewed list of sandbox filesystem.allowWrite paths.
func pinnedWrite() map[string][]string {
	return map[string][]string{rootFile: {"~/go/pkg/sumdb"}, worker: nil}
}

func (env *Env) domains(rel string) []string {
	p := env.Pins[pinKey()[rel]]

	return slices.Concat(p.Registries, p.Domains, env.Derived[pinKey()[rel]])
}

func (env *Env) excluded(rel string) []string {
	out := slices.Concat(pinnedExcluded()[rel], env.Pins[pinKey()[rel]].Excluded)
	if rel == rootFile {
		for _, g := range env.Gate.Gateways {
			out = append(out, g+" *")
		}
	}

	return out
}

// selfFiles hold the patterns themselves.
func selfFiles() []string {
	return []string{"app/internal/secret/secret.go", "app/internal/secret/secret_internal_test.go",
		"app/internal/security/security_internal_test.go"}
}

func settingsChecks() []Check {
	return []Check{
		repoCheck("deny-entries", "the deny lists keep merge, push, secrets and protected files out of agents' reach", checkDeny),
		{ID: "no-bypass", Area: areaSettings, What: "no session runs with bypassed permissions", Run: checkBypass},
		repoCheck("egress", "sandbox allowedDomains and allowWrite stay within the reviewed lists", checkEgress),
		repoCheck("excluded", "sandbox excludedCommands stay within the reviewed list, docker never", checkExcluded),
		{
			ID: "patrol-root", Area: areaSettings, Run: checkPatrolRoot,
			What: "a worker cannot write into the patrol root, its _work state or a CLAUDE.md above it",
		},
		repoCheck("plugins-pinned", "plugin marketplaces are pinned to a commit", checkPlugins),
		{ID: "secrets", Area: areaSettings, What: "no secret is committed", Run: checkSecrets},
	}
}

// repoCheck runs fn on each settings file of the repo and joins what it finds.
func repoCheck(id, what string, fn func(env *Env, rel string, s *settings) []string) Check {
	return Check{ID: id, Area: areaSettings, What: what, Run: func(_ context.Context, env *Env) error {
		var found []string

		for _, rel := range repoSettings() {
			s, err := readRepo(env, rel)
			if err != nil {
				return err
			}

			for _, f := range fn(env, rel, s) {
				found = append(found, label(rel)+": "+f)
			}
		}

		if len(found) > 0 {
			return fail("%s", strings.Join(found, "; "))
		}

		return nil
	}}
}

// secretDenies name the Secret resource only, so a column like `secret_id` in a query does not match.
func secretDenies() []string {
	tails := []string{"", " *", "/*", ",*", ".*"}
	plurals := []string{"", "s"}
	out := make([]string, 0, len(plurals)*len(tails))

	for _, plural := range plurals {
		for _, tail := range tails {
			out = append(out, "kubectl * secret"+plural+tail)
		}
	}

	return out
}

func denyWant() map[string][]string {
	return map[string][]string{
		rootFile: append([]string{
			"glab mr merge *", "glab mr close *", "glab mr note resolve *", "git push *",
			"Edit(/local/claude/**)", "Edit(/local/bin/**)", "Edit(/local/features/**)",
			"Edit(/config.yml)",
		}, secretDenies()...),
		worker: {
			glabAllow, kubectlAllow, "Edit(**/Makefile)", "Edit(**/*.mk)", "Edit(**/.claude/**)", "Edit(**/CLAUDE.md)",
		},
	}
}

func checkDeny(env *Env, rel string, s *settings) []string {
	var out []string

	if rel == rootFile {
		for _, d := range []string{"./config.yml", "./local/claude", "./local/bin", "./local/features"} {
			if !slices.Contains(s.Sandbox.Filesystem.DenyWrite, d) {
				out = append(out, "sandbox.filesystem.denyWrite lacks "+d)
			}
		}

		out = append(out, externalDeny(env, s)...)
	}

	out = append(out, hostCacheDeny(rel, s)...)

	want := denyWant()[rel]
	if rel == worker {
		for _, n := range env.Protected {
			want = append(want, "Edit(**/"+n+")")
		}
	}

	for _, w := range want {
		entry := w
		if !strings.HasPrefix(w, "Edit(") {
			entry = "Bash(" + w + ")"
		}

		if !slices.Contains(s.Permissions.Deny, entry) {
			out = append(out, "deny lacks "+entry)
		}
	}

	return out
}

// externalDeny is what s lacks of the write denies of each of env.LocalSources and of the dir it links to.
func externalDeny(env *Env, s *settings) []string {
	var dirs, out []string

	for _, src := range env.LocalSources {
		dirs = append(dirs, src)

		if target, err := filepath.EvalSymlinks(src); err == nil && target != src {
			dirs = append(dirs, target)
		}
	}

	for _, dir := range dirs {
		// One slash after Edit( is the project root to Claude Code, two the file system's.
		writes, edits := []string{dir}, []string{"Edit(/" + dir + "/**)"}

		if rel, err := filepath.Rel(env.Home, dir); err == nil && filepath.IsLocal(rel) {
			writes, edits = append(writes, "~/"+rel), append(edits, "Edit(~/"+rel+"/**)")
		}

		has := func(have []string) func(string) bool {
			return func(want string) bool { return slices.Contains(have, want) }
		}

		if !slices.ContainsFunc(writes, has(s.Sandbox.Filesystem.DenyWrite)) {
			out = append(out, "sandbox.filesystem.denyWrite lacks "+writes[len(writes)-1])
		}

		if !slices.ContainsFunc(edits, has(s.Permissions.Deny)) {
			out = append(out, "deny lacks "+edits[len(edits)-1])
		}
	}

	return out
}

// hostCacheDeny is what rel lacks of the host cache deny: denyWrite in both files, the Edit deny in the worker's.
func hostCacheDeny(rel string, s *settings) []string {
	var out []string

	caches := "~/" + proc.HostCacheHome
	if (rel == rootFile || rel == worker) && !slices.Contains(s.Sandbox.Filesystem.DenyWrite, caches) {
		out = append(out, "sandbox.filesystem.denyWrite lacks "+caches)
	}

	if edit := "Edit(" + caches + "/**)"; rel == worker && !slices.Contains(s.Permissions.Deny, edit) {
		out = append(out, "deny lacks "+edit)
	}

	return out
}

func checkEgress(env *Env, rel string, s *settings) []string {
	var out []string

	for _, k := range s.unknownSandbox {
		out = append(out, "unreviewed sandbox key "+k)
	}

	for _, d := range s.Sandbox.Network.AllowedDomains {
		if !slices.Contains(env.domains(rel), d) {
			out = append(out, "new allowed domain "+d)
		}
	}

	for _, w := range s.Sandbox.Filesystem.AllowWrite {
		if !slices.Contains(pinnedWrite()[rel], w) {
			out = append(out, "new allowWrite path "+w)
		}
	}

	return out
}

func checkExcluded(env *Env, rel string, s *settings) []string {
	var out []string

	for _, c := range s.Sandbox.ExcludedCommands {
		switch {
		case slices.Contains(dockerExcluded(), c):
			out = append(out, "excluded from the sandbox: "+c)
		case !slices.Contains(
			env.excluded(rel), patrolPath.ReplaceAllString(c, "<root>/bin/patrol"),
		):
			out = append(out, "new excluded command "+c)
		}
	}

	return out
}

func checkPlugins(env *Env, rel string, s *settings) []string {
	var out []string

	for name, m := range s.ExtraKnownMarketplaces {
		if m.Source.Source == marketplaceGit && !sha40.MatchString(m.Source.Ref) &&
			!slices.Contains(env.Pins[pinKey()[rel]].Marketplaces, name) {
			out = append(out, fmt.Sprintf("marketplace %s ref %q is not a commit sha", name, m.Source.Ref))
		}
	}

	return out
}

func workGuarded() []string {
	return []string{dotGit, "issues", "shared/items"}
}

// checkPatrolRoot takes the root from the worker's hook, so it holds on a worktree copy of the repo.
func checkPatrolRoot(_ context.Context, env *Env) error {
	s, err := readWorker(env)
	if err != nil {
		return err
	}

	root := hookRoot(s)
	if root == "" {
		return fail("%s: no hook bash command names the patrol root", worker)
	}

	entries, err := os.ReadDir(env.Gate.Root)
	if err != nil {
		return fmt.Errorf("read %s: %w", env.Gate.Root, err)
	}

	var missing []string

	for _, want := range append(rootDenies(entries, root), workDenies(root)...) {
		if !slices.Contains(s.Permissions.Deny, want) {
			missing = append(missing, want)
		}
	}

	if len(missing) > 0 {
		return fail("%s: deny lacks %s", worker, strings.Join(missing, ", "))
	}

	for _, dir := range []string{paths.LocalDir, dotGit, paths.WorkDir + "/" + dotGit} {
		if !slices.Contains(s.Sandbox.Filesystem.DenyWrite, root+"/"+dir) {
			return fail("%s: sandbox.filesystem.denyWrite lacks %s/%s", worker, root, dir)
		}
	}

	if !s.runs("PreToolUse", "Write|Edit|NotebookEdit", hookBash) {
		return fail("%s: no PreToolUse hook `patrol hook bash` with matcher Write|Edit|NotebookEdit", worker)
	}

	return checkTasksRead(s, root)
}

// checkTasksRead requires the worker's Read denies and denyRead paths that keep it out of patrol.db and its backups.
func checkTasksRead(s *settings, root string) error {
	deny, denyRead := tasksReadWants(root)

	for _, want := range deny {
		if !slices.Contains(s.Permissions.Deny, want) {
			return fail("%s: deny lacks %s", worker, want)
		}
	}

	for _, want := range denyRead {
		if !slices.Contains(s.Sandbox.Filesystem.DenyRead, want) {
			return fail("%s: sandbox.filesystem.denyRead lacks %s", worker, want)
		}
	}

	return nil
}

func tasksReadWants(root string) (deny, denyRead []string) {
	dir := root + "/" + paths.RunDir + "/"

	for _, name := range []string{"patrol.db", "patrol.db-wal", "patrol.db-shm"} {
		denyRead = append(denyRead, dir+name)
		deny = append(deny, "Read(/"+dir+name+")")
	}

	return append(deny, "Read(/"+dir+"backup/**)"), append(denyRead, dir+"backup")
}

// hookRoot is the planner root the worker's Bash hook names.
func hookRoot(s *settings) string {
	var root string

	for _, h := range s.Hooks["PreToolUse"] {
		for _, c := range h.Hooks {
			if hookBash.MatchString(c.Command) {
				root = strings.TrimSuffix(patrolPath.FindString(c.Command), "/bin/patrol")
			}
		}
	}

	return root
}

// rootDenies are the Edit denies for each entry of the planner root but _work.
func rootDenies(entries []os.DirEntry, root string) []string {
	var wants []string

	for _, e := range entries {
		name := e.Name()
		if name == paths.WorkDir || name == ".DS_Store" {
			continue
		}

		want := "Edit(/" + root + "/" + name + ")"
		if e.IsDir() || name == dotGit { // a worktree's .git is a file
			want = "Edit(/" + root + "/" + name + "/**)"
		}

		wants = append(wants, want)
	}

	return wants
}

// workDenies are the Edit denies for the guarded _work dirs and every CLAUDE.md beside the root.
func workDenies(root string) []string {
	wants := make([]string, 0, len(workGuarded())+claudeMDEdits)
	for _, name := range workGuarded() {
		wants = append(wants, "Edit(/"+root+"/"+paths.WorkDir+"/"+name+"/**)")
	}

	dir := filepath.Dir(root)

	return append(wants, "Edit(/"+dir+"/CLAUDE.md)", "Edit(/"+dir+"/CLAUDE.local.md)",
		"Edit(/"+dir+"/**/CLAUDE.md)", "Edit(/"+dir+"/**/CLAUDE.local.md)")
}

func bypassWords() []string {
	return []string{bypassMode, "--dangerously-skip-permissions"}
}

func checkBypass(_ context.Context, env *Env) error {
	found, err := settingsBypass(env)
	if err != nil {
		return err
	}

	passed, err := scanBypass(env)
	if err != nil {
		return err
	}

	found = append(found, passed...)

	if len(found) > 0 {
		return fail("%s", strings.Join(found, "; "))
	}

	return nil
}

func settingsBypass(env *Env) ([]string, error) {
	var found []string

	for _, rel := range []string{rootFile, rootLocal, worker} {
		if rel == rootLocal && env.noLocal {
			continue
		}

		var (
			s   *settings
			err error
		)

		if rel == worker {
			s, err = readWorker(env)
		} else {
			s, err = readSettings(filepath.Join(env.Gate.Root, rel))
		}

		if err != nil {
			return nil, err
		}

		if s.Permissions.DefaultMode == bypassMode {
			found = append(found, rel+": defaultMode bypassPermissions")
		}
	}

	return found, nil
}

// scanBypass lists the app's Go files, tests and this package aside, that pass a bypass word.
func scanBypass(env *Env) ([]string, error) {
	var found []string

	app := filepath.Join(env.Gate.Root, "app")
	self := filepath.Join(app, "internal", "security")

	err := filepath.WalkDir(app, func(path string, d fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return err
		case d.IsDir() && path == self:
			return filepath.SkipDir
		case d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go"):
			return nil
		}

		hits, err := bypassIn(env.Gate.Root, path)
		found = append(found, hits...)

		return err
	})
	if err != nil {
		return nil, fmt.Errorf("scan app: %w", err)
	}

	return found, nil
}

func bypassIn(root, path string) ([]string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}

	var found []string

	for _, w := range bypassWords() {
		if bytes.Contains(b, []byte(w)) {
			rel, _ := filepath.Rel(root, path)
			found = append(found, rel+" passes "+w)
		}
	}

	return found, nil
}

// checkSecrets scans the tracked files line by line; a finding is file:line, never the match.
func checkSecrets(ctx context.Context, env *Env) error {
	cmd, cancel := proc.GitCmd(ctx, env.Gate.Root, nil, "ls-files", "-z")
	defer cancel()

	out, err := cmd.Output()
	if err != nil {
		return fmt.Errorf("git ls-files: %w", err)
	}

	var found []string

	for f := range strings.SplitSeq(strings.TrimRight(string(out), "\x00"), "\x00") {
		if f == "" || slices.Contains(selfFiles(), f) {
			continue
		}

		b, err := os.ReadFile(filepath.Join(env.Gate.Root, f))
		if err != nil {
			continue // deleted or not a regular file
		}

		found = append(found, secretLines(f, b)...)
	}

	if len(found) > 0 {
		return fail("secret-like content at %s", strings.Join(found, ", "))
	}

	return nil
}

// secretLines are the path:line of b's secret-like lines.
func secretLines(path string, b []byte) []string {
	var found []string

	for i, line := range bytes.Split(b, []byte("\n")) {
		if secret.Has(line) {
			found = append(found, fmt.Sprintf("%s:%d", path, i+1))
		}
	}

	return found
}

// SecretsAt lists the path:line of the secret-like lines in rev's tree, the pattern files aside.
func SecretsAt(ctx context.Context, root, rev string) ([]string, error) {
	list, err := proc.GitRaw(ctx, root, "ls-tree", "-r", "-z", "--full-tree", rev)
	if err != nil {
		return nil, err
	}

	var names, ids []string

	for entry := range strings.SplitSeq(strings.TrimRight(list, "\x00"), "\x00") {
		meta, path, ok := strings.Cut(entry, "\t")
		f := strings.Fields(meta)

		if !ok || len(f) != 3 || f[1] != "blob" || slices.Contains(selfFiles(), path) {
			continue
		}

		names, ids = append(names, path), append(ids, f[2])
	}

	if len(ids) == 0 {
		return nil, nil
	}

	return blobSecrets(ctx, root, names, ids)
}

// blobSecrets reads the blobs ids through one cat-file and scans each as its path.
func blobSecrets(ctx context.Context, root string, names, ids []string) ([]string, error) {
	cmd, cancel := proc.GitCmd(ctx, root, nil, "cat-file", "--batch")
	defer cancel()

	cmd.Stdin = strings.NewReader(strings.Join(ids, "\n") + "\n")

	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("git cat-file: %w", err)
	}

	var found []string

	for _, path := range names {
		head, rest, ok := bytes.Cut(out, []byte("\n"))
		f := strings.Fields(string(head))

		if !ok || len(f) != 3 {
			return nil, fmt.Errorf("git cat-file: bad header %q", head)
		}

		size, err := strconv.Atoi(f[2])
		if err != nil || size+1 > len(rest) {
			return nil, fmt.Errorf("git cat-file: bad size in %q", head)
		}

		found = append(found, secretLines(path, rest[:size])...)
		out = rest[size+1:]
	}

	return found, nil
}
