// Package repotest gives tests the repo root above app/; Path and RootOf key go test's cache on the dirs a test reads.
package repotest

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// TreeEnv holds the Makefile's hash of the whole tree outside app/.
const TreeEnv = "PATROL_TREE"

const (
	treePrefix = "PATROL_TREE_"
	rootKey    = treePrefix + "ROOT"
	claudeDir  = ".claude"
)

// bareRoot is the dir above the module holding the package dir, at any depth in it.
func bareRoot() string {
	for dir, depth := ".", 0; depth < 8; dir, depth = filepath.Join(dir, ".."), depth+1 {
		if _, ok := stat(filepath.Join(dir, "go.mod")); ok {
			return filepath.Join(dir, "..")
		}
	}

	return filepath.Join("..", "..", "..")
}

// stat stays out of go test's log, unlike os.Stat, which keys a result on the worktree's path and mtimes.
func stat(path string) (st syscall.Stat_t, ok bool) {
	ok = syscall.Stat(path, &st) == nil

	return st, ok
}

// RootOf is the repo root; it reads only the keys of the paths, so go test's cache, which never rechecks files outside
// app/, reruns the test when those change.
func RootOf(first string, rest ...string) string {
	for _, p := range append([]string{first}, rest...) {
		_ = os.Getenv(pathKey([]string{p}))
	}

	return bareRoot()
}

// TreeKey is the Makefile's env name for a top-level entry outside app/, or for a dir of .claude (".claude/agents"):
// its hash, or the shared one of the files directly in the root or in .claude.
func TreeKey(first string) string {
	if st, ok := stat(filepath.Join(bareRoot(), first)); ok && st.Mode&syscall.S_IFMT != syscall.S_IFDIR {
		if strings.HasPrefix(first, claudeDir+"/") {
			return treePrefix + "_claude"
		}

		return rootKey
	}

	name := []byte(first)
	for i, c := range name {
		if !isAlnum(c) {
			name[i] = '_'
		}
	}

	return treePrefix + string(name)
}

func isAlnum(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
}

func pathKey(elem []string) string {
	var segs []string

	for s := range strings.SplitSeq(filepath.ToSlash(filepath.Join(elem...)), "/") {
		if s != "" && s != "." {
			segs = append(segs, s)
		}
	}

	switch {
	case len(segs) == 0, segs[0] == claudeDir && len(segs) == 1:
		return TreeEnv
	case segs[0] == claudeDir:
		return TreeKey(claudeDir + "/" + segs[1])
	}

	return TreeKey(segs[0])
}

// Path is a path under the repo root; it reads only the key of the dir of elem it falls in.
func Path(elem ...string) string {
	_ = os.Getenv(pathKey(elem))

	return filepath.Join(append([]string{bareRoot()}, elem...)...)
}
