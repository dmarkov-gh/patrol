package proc

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
)

// ErrConfigKey is a repo or worktree config key that can make git run a program.
var ErrConfigKey = errors.New("git config key not allowed")

// ErrCommonDir is a worktree whose git common dir is not its repo's, or an issue or part worktree CheckLane refuses.
var ErrCommonDir = errors.New("git common dir mismatch")

const (
	// dashC is git's config flag and taskpolicy's class flag.
	dashC = "-c"
	// dashZ ends git's records with NUL.
	dashZ = "-z"
)

// GitArgs prefixes args with the pins every host git call runs under, hooks from the trusted dir only among them.
func GitArgs(ctx context.Context, dir string, args ...string) []string {
	return append([]string{
		dashC, "core.fsmonitor=false",
		dashC, "core.hooksPath=" + From(ctx).trustedHooks(),
		dashC, "fetch.recurseSubmodules=false",
		dashC, "submodule.recurse=false",
		"-C", dir,
	}, args...)
}

// GitEnvVars is the environment every host git call adds: no prompts, replace refs, remote helpers or ext transport,
// and the C locale, so stderr matches English text.
func GitEnvVars() []string {
	return []string{
		"GIT_TERMINAL_PROMPT=0", "GIT_NO_REPLACE_OBJECTS=1", "GIT_ALLOW_PROTOCOL=file:git:http:https:ssh",
		"LC_ALL=C", "LANGUAGE=",
	}
}

// GitRepoVars are the variables that point git at a repo, index, object store or config file other than its dir's.
func GitRepoVars() []string {
	return []string{
		"GIT_DIR", "GIT_WORK_TREE", "GIT_IMPLICIT_WORK_TREE", "GIT_COMMON_DIR", "GIT_OBJECT_DIRECTORY",
		"GIT_ALTERNATE_OBJECT_DIRECTORIES", "GIT_INDEX_FILE", "GIT_SHALLOW_FILE", "GIT_GRAFT_FILE", "GIT_CONFIG",
	}
}

// GitEnviron is the process's environment without GitRepoVars, then GitEnvVars.
func GitEnviron() []string { return append(Environ(GitRepoVars()...), GitEnvVars()...) }

// hooksDir is the user's hooks dir, "" until read.
type hooksDir struct {
	sync.Mutex

	dir string
}

func (h *Host) trustedHooks() string {
	h.hooks.Lock()
	defer h.hooks.Unlock()

	if h.hooks.dir == "" {
		h.hooks.dir = readHooksDir()
	}

	return h.hooks.dir
}

// SetHooksDir overrides the trusted hooks dir of h until restore; for tests.
func (h *Host) SetHooksDir(dir string) (restore func()) {
	h.hooks.Lock()
	defer h.hooks.Unlock()

	was := h.hooks.dir
	h.hooks.dir = dir

	return func() {
		h.hooks.Lock()
		defer h.hooks.Unlock()

		h.hooks.dir = was
	}
}

// readHooksDir is the global core.hooksPath, else <init.templateDir>/hooks; a relative path or neither is the null
// device.
func readHooksDir() string {
	dir := globalPath("core.hooksPath")
	if dir == "" {
		if t := globalPath("init.templateDir"); t != "" {
			dir = filepath.Join(t, "hooks")
		}
	}

	if !filepath.IsAbs(dir) {
		return os.DevNull
	}

	return dir
}

// globalPath is a path key of the global config alone, ~ expanded; "" when unset.
func globalPath(key string) string {
	// No ctx: the answer outlives the call that reads it.
	cmd := exec.Command("git", "config", "--global", "--includes", "--type=path", "--get", key) //nolint:noctx // our keys
	// No repo to discover, so no includeIf matches one.
	cmd.Dir = string(filepath.Separator)
	cmd.Env = GitEnviron()

	out, err := cmd.Output()
	if err != nil {
		return ""
	}

	return strings.TrimRight(string(out), "\n")
}

// CheckConfig refuses a config key outside the allowlist, in dir or a repo populated at a gitlink of its index: a
// worker can write one that makes host git run a program. It runs CheckLane first, never cached.
func CheckConfig(ctx context.Context, dir string) error {
	return checkConfig(ctx, dir, CheckLane)
}

// checkConfig is CheckConfig with the lane check passed in.
func checkConfig(ctx context.Context, dir string, checkLane func(string) error) error {
	laneErr := checkLane(dir)

	// Checked after CheckLane: a worktree removed meanwhile is a missing dir, not a refusal.
	if _, err := os.Stat(dir); err != nil {
		return nil //nolint:nilerr // the real call reports a missing dir
	}

	if laneErr != nil {
		return laneErr
	}

	h := From(ctx)
	ctx = With(ctx, h)

	if err := checkOnce(ctx, &h.configPassed, dir, nil); err != nil {
		return err
	}

	return checkNested(ctx, dir)
}

// checkOnce is listConfig, its pass cached in passed under dir's own key and, with a nil extra, its shared key.
func checkOnce(ctx context.Context, passed *sync.Map, dir string, extra func(key, value string) bool) error {
	own, shared := configKeys(dir)
	if extra != nil {
		shared = ""
	}

	for _, key := range []string{own, shared} {
		if _, ok := passed.Load(key); ok && key != "" {
			return nil
		}
	}

	if err := listConfig(ctx, dir, extra); err != nil {
		return err
	}

	// A config rewritten while git read it is not cached: the keys must name what git saw.
	if again, _ := configKeys(dir); own == "" || again != own {
		return nil
	}

	passed.Store(own, struct{}{})

	if shared != "" {
		passed.Store(shared, struct{}{})
	}

	return nil
}

// sharedKeyPrefix starts every shared key; no own key, which starts with its dir, can.
const sharedKeyPrefix = "\x00shared\x00"

// configKeys is CheckConfig's answer's basis: own names dir, its .git, commondir and config files with stamps, shared
// the config bytes alone; both "" unless git takes dir's plain .git as its gitdir, which leaves every check to git.
func configKeys(dir string) (own, shared string) {
	// Joined, never cleaned: git follows a symlink before "..".
	dotGit := dir + "/.git"

	fi, err := lstat(dotGit)
	if err != nil || fi.Mode()&os.ModeSymlink != 0 {
		return "", ""
	}

	h := sha256.New()
	gitDir := dotGit

	if !fi.IsDir() {
		data, _, ok := hashPart(h, dotGit)
		rest, found := strings.CutPrefix(trimEOL(data), "gitdir: ")

		if !ok || !found || rest == "" {
			return "", ""
		}

		gitDir = joinUnder(dir, rest)
	}

	data, exists, ok := hashPart(h, gitDir+"/commondir")
	if !ok || exists && len(data) == 0 {
		return "", ""
	}

	common := gitDir
	if exists {
		common = joinUnder(gitDir, trimEOL(data))
	}

	if !gitAccepts(gitDir, common) {
		return "", ""
	}

	s := sha256.New()

	for _, f := range []struct{ slot, name string }{
		{"common", common + "/config"}, {"own worktree", gitDir + "/config.worktree"},
		{"common worktree", common + "/config.worktree"},
	} {
		data, exists, ok = hashPart(h, f.name)

		switch {
		case !ok:
			return "", ""
		case exists:
			fmt.Fprintf(s, "%s\x00%d\x00", f.slot, len(data))
			_, _ = s.Write(data)
		default:
			fmt.Fprintf(s, "%s\x00-\x00", f.slot)
		}
	}

	return dir + "\x00" + hex.EncodeToString(h.Sum(nil)), sharedKeyPrefix + hex.EncodeToString(s.Sum(nil))
}

// trimEOL drops the trailing CR and LF git drops from a .git or commondir file.
func trimEOL(data []byte) string { return strings.TrimRight(string(data), "\r\n") }

// joinUnder is git's join of a relative .git or commondir path to its base: plain concatenation.
func joinUnder(base, p string) string {
	if strings.HasPrefix(p, "/") {
		return p
	}

	return base + "/" + p
}

// gitAccepts is git's test of a gitdir; false sends git up to a parent repo or into an error.
func gitAccepts(gitDir, common string) bool {
	if !validHead(gitDir + "/HEAD") {
		return false
	}

	for _, d := range []string{common + "/objects", common + "/refs"} {
		fi, err := lstat(d)
		if err != nil || !fi.IsDir() || fi.Mode().Perm()&0o100 == 0 {
			return false
		}
	}

	return true
}

// validHead is a regular HEAD file naming a ref under refs/ or a full object id.
func validHead(name string) bool {
	fi, err := lstat(name)
	if err != nil || !fi.Mode().IsRegular() {
		return false
	}

	data, err := readFile(name)
	if err != nil {
		return false
	}

	head := strings.TrimRight(string(data), "\n")
	if strings.HasPrefix(head, "ref: refs/") {
		return true
	}

	return (len(head) == shaLen || len(head) == sha256Len) && strings.Trim(head, "0123456789abcdef") == ""
}

const sha256Len = 64

// IndexStamp names the bytes of dir's index file, which a rewrite may leave equal; false when dir has no plain .git of
// its own.
func IndexStamp(dir string) (string, bool) {
	gitDir, _, ok := gitDirs(dir)
	if !ok {
		return "", false
	}

	name := filepath.Join(gitDir, "index")

	fi, err := lstat(name)
	if err != nil || !fi.Mode().IsRegular() {
		return "", false
	}

	data, err := readFile(name)
	if err != nil {
		return "", false
	}

	sum := sha256.Sum256(data)

	return gitDir + "\x00" + hex.EncodeToString(sum[:]), true
}

func absUnder(base, p string) string {
	if filepath.IsAbs(p) {
		return p
	}

	return filepath.Join(base, p)
}

// hashPart writes the file's name, inode, ctime and bytes to w and returns the bytes and whether it exists; false ok
// is one that cannot be read or a platform without a ctime.
func hashPart(w io.Writer, name string) (data []byte, exists, ok bool) {
	fi, err := lstat(name)
	if errors.Is(err, fs.ErrNotExist) {
		fmt.Fprintf(w, "%s\x00-\x00", name)

		return nil, false, true
	}

	if err != nil || !fi.Mode().IsRegular() {
		return nil, false, false
	}

	stamp, ok := fileStamp(fi)
	if !ok {
		return nil, false, false
	}

	data, err = readFile(name)
	if err != nil {
		return nil, false, false
	}

	fmt.Fprintf(w, "%s\x00%s\x00%d\x00", name, stamp, len(data))
	_, _ = w.Write(data)

	return data, true, true
}

// listConfig refuses a local or worktree key of dir's config that neither the allowlist nor a non-nil extra lets by.
func listConfig(ctx context.Context, dir string, extra func(key, value string) bool) error {
	args := []string{"config", "--list", "--show-scope", dashZ}
	countGit(dir, args)

	list := GitArgs(ctx, dir, args...)
	cmd := exec.CommandContext(ctx, lookPath("git"), list...) //nolint:gosec,nolintlint // our args

	cmd.Env = GitEnviron()

	clamp(ctx, cmd)

	out, err := cmd.Output()
	if err != nil {
		return fmt.Errorf("git config --list in %s: %w", dir, err)
	}

	// Entries alternate: scope, then "key\nvalue".
	parts := strings.Split(string(out), "\x00")

	for i := 0; i+1 < len(parts); i += 2 {
		scope := parts[i]
		if scope != "local" && scope != scopeWorktree {
			continue
		}

		key, value, _ := strings.Cut(parts[i+1], "\n")
		// git itself writes only core.sparsecheckout* to worktree scope, so any key there is refused.
		if scope == scopeWorktree || !allowedKey(key, value) && (extra == nil || !extra(key, value)) {
			return fmt.Errorf("%w: %s (%s config of %s)", ErrConfigKey, key, scope, dir)
		}
	}

	return nil
}

const (
	scopeWorktree = "worktree"
	keyURL        = "url"
	keyRemote     = "remote"
)

// lfsFilter gives the stock git-lfs filter values; any other filter.lfs.* value runs a program of the worker's choice.
func lfsFilter(key string) (want string, ok bool) {
	switch key {
	case "filter.lfs.clean":
		return "git-lfs clean -- %f", true
	case "filter.lfs.smudge":
		return "git-lfs smudge -- %f", true
	case "filter.lfs.process":
		return "git-lfs filter-process", true
	case "filter.lfs.required":
		return "true", true
	}

	return "", false
}

func allowedKey(key, value string) bool {
	if want, ok := lfsFilter(key); ok {
		return value == want
	}

	switch key {
	case "core.repositoryformatversion", "core.filemode", "core.bare", "core.logallrefupdates", "core.ignorecase",
		"core.precomposeunicode", "core.sparsecheckout", "core.sparsecheckoutcone", "user.name", "user.email",
		"extensions.worktreeconfig", "pull.rebase", "remote.pushdefault", "extensions.partialclone",
		"lfs.repositoryformatversion":
		return true
	}

	first := strings.Index(key, ".")
	last := strings.LastIndex(key, ".")

	if first < 0 || first == last {
		return false
	}

	var leaves []string

	switch key[:first] {
	case keyRemote:
		leaves = []string{
			keyURL, "fetch", "pushurl", "prune", "tagopt", "promisor", "partialclonefilter",
			"glab-resolved-base", "glab-resolved-head",
		}
	case "branch":
		leaves = []string{keyRemote, "merge", "rebase", "description", "pushremote", "vscode-merge-base"}
	case "submodule":
		leaves = []string{"active", keyURL}
	}

	return slices.Contains(leaves, key[last+1:])
}

// CheckCommonDir refuses a worktree whose git common dir is not commonDir: a worker can repoint its .git file or
// commondir at a gitdir it controls, and host git then runs that gitdir's hooks and config.
func CheckCommonDir(ctx context.Context, wtDir, commonDir string) error {
	got, err := Git(ctx, wtDir, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return err
	}

	a, err := filepath.EvalSymlinks(got)
	if err != nil {
		return fmt.Errorf("resolve %s: %w", got, err)
	}

	b, err := filepath.EvalSymlinks(commonDir)
	if err != nil {
		return fmt.Errorf("resolve %s: %w", commonDir, err)
	}

	if a != b {
		return fmt.Errorf("%w: %s is %s, want %s", ErrCommonDir, wtDir, a, b)
	}

	return nil
}
