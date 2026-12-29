package preview

import (
	"errors"
	"fmt"
	"hash/fnv"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"patrol/internal/confine"
	"patrol/internal/sandboxset"
)

const (
	noColor     = "NO_COLOR"
	urlEnv      = "PATROL_URL"
	npmCacheKey = "npm_config_cache"

	noGit        = "--allow-git=none"
	noGitProgram = "--git=/usr/bin/false"
)

var errNoNpmCache = errors.New("no npm cache of the host")

// treeOf is the lane worktree, a sketch's too, that path lies in; empty for main's checkout, a build tree or a base.
func (s *Host) treeOf(path string) string {
	if s.paths == nil {
		return ""
	}

	lanes := filepath.Join(s.paths.Work, "issues", "lanes")
	if tree := laneOf(lanes, path); tree != "" {
		return tree
	}

	reallanes, lerr := filepath.EvalSymlinks(lanes)
	realpath, perr := filepath.EvalSymlinks(path)

	if lerr != nil || perr != nil {
		return ""
	}

	return laneOf(reallanes, realpath)
}

func laneOf(lanes, path string) string {
	rel, err := filepath.Rel(lanes, path)
	if err != nil || rel == "." || !filepath.IsLocal(rel) {
		return ""
	}

	name, _, _ := strings.Cut(rel, string(filepath.Separator))

	return filepath.Join(lanes, name)
}

// laneTmp is the temp dir of the lane's confined commands; the hash keeps two checkouts' lanes of one name apart.
func laneTmp(work, lane string) string {
	h := fnv.New32a()
	_, _ = h.Write([]byte(work))

	return filepath.Join(os.TempDir(), fmt.Sprintf("patrol-lane-%s-%08x", lane, h.Sum32()))
}

// rights are what every confined command of tree gets: its temp dir, and no write to what grants a later session rights.
func (s *Host) rights(tree string) *confine.Run {
	lock := sandboxset.UILockFiles(filepath.Join(tree, "ui"))
	for _, f := range sandboxset.TreeLocks() {
		lock = append(lock, filepath.Join(tree, f))
	}

	return &confine.Run{Tree: tree, Lock: lock, Tmp: laneTmp(s.paths.Work, filepath.Base(tree))}
}

func (s *Host) confined(cmd *exec.Cmd, run *confine.Run) error {
	if s.wrap != nil {
		return s.wrap(cmd, run)
	}

	var dirs []string
	if s.sessions != nil {
		dirs = s.sessions.ConfigDirs()
	}

	box, err := sandboxset.Box(s.paths.Root, dirs)
	if err != nil {
		return fmt.Errorf("%w: %w", confine.ErrConfine, err)
	}

	return box.Wrap(cmd, run)
}

// confineNpm confines an npm command of tree, which writes its node_modules, without the user's npm config; an empty
// cache keeps npm's in the temp dir.
func (s *Host) confineNpm(cmd *exec.Cmd, tree, cache string, grant func(*confine.Run)) error {
	run := s.rights(tree)
	run.Write = []string{filepath.Join(tree, "ui", "node_modules")}
	run.Cache = cache

	if cache == "" {
		cache = filepath.Join(run.Tmp, "npm")
	}

	run.Env = []string{noColor, urlEnv, devOriginEnv, localPagesSkip}

	// npm refuses one file as both configs.
	for k, v := range map[string]string{npmCacheKey: cache, "npm_config_userconfig": os.DevNull,
		"npm_config_globalconfig": filepath.Join(run.Tmp, "no-npmrc"), "npm_config_update_notifier": "false"} {
		cmd.Env = append(cmd.Environ(), k+"="+v)
		run.Env = append(run.Env, k)
	}

	grant(run)

	return s.confined(cmd, run)
}

// confineInstall confines `npm ci` of tree, which alone reaches the registry and writes the host's npm cache.
func (s *Host) confineInstall(cmd *exec.Cmd, tree string, caches []string) error {
	cache := ""

	for _, kv := range caches {
		if v, ok := strings.CutPrefix(kv, npmCacheKey+"="); ok {
			cache = v
		}
	}

	if cache == "" {
		return errNoNpmCache
	}

	return s.confineNpm(cmd, tree, cache, func(r *confine.Run) { r.Registry = true })
}

func (s *Host) confineBundle(cmd *exec.Cmd, tree string) error {
	return s.confineNpm(cmd, tree, "", func(r *confine.Run) { r.Write = append(r.Write, filepath.Join(tree, distDir)) })
}

// confineVite confines `npm run dev` of tree, which serves on devAddr and connects to the preview at addr.
func (s *Host) confineVite(cmd *exec.Cmd, tree, devAddr, addr string) error {
	listen, err := portOf(devAddr)
	if err != nil {
		return err
	}

	dial, err := portOf(addr)
	if err != nil {
		return err
	}

	return s.confineNpm(cmd, tree, "", func(r *confine.Run) {
		r.Listen, r.Dial, r.Watch = []int{listen}, []int{dial}, true
	})
}

// confineServe confines the lane binary that serves tree's page on addr.
func (s *Host) confineServe(cmd *exec.Cmd, tree, addr string) error {
	port, err := portOf(addr)
	if err != nil {
		return err
	}

	run := s.rights(tree)
	run.Listen, run.Read = []int{port}, []string{previewEpoch(s.paths.Work)}

	return s.confined(cmd, run)
}

// refused writes why a preview did not start to its log and returns it.
func refused(logPath string, err error) error {
	if merr := os.MkdirAll(filepath.Dir(logPath), newDirMode); merr != nil {
		return errors.Join(err, merr)
	}

	return errors.Join(err, os.WriteFile(logPath, []byte("patrol: "+err.Error()+"\n"), newFileMode))
}

func portOf(addr string) (int, error) {
	_, p, err := net.SplitHostPort(addr)
	if err != nil {
		return 0, fmt.Errorf("preview address: %w", err)
	}

	n, err := strconv.Atoi(p)
	if err != nil {
		return 0, fmt.Errorf("preview address %s: %w", addr, err)
	}

	return n, nil
}

// insideLane refuses a lane whose files at rels resolve outside it: the unconfined host would write through the link.
func insideLane(tree string, rels ...string) error {
	for _, rel := range rels {
		if err := confine.Inside(tree, filepath.Join(tree, rel)); err != nil {
			return fmt.Errorf("%w: %w", ErrLane, err)
		}
	}

	return nil
}
