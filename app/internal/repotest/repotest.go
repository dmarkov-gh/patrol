// Package repotest gives tests the repo root above app/; Path and RootOf key go test's cache on the dirs a test reads.
package repotest

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// TreeEnv holds the Makefile's hash of the whole tree outside app/.
const TreeEnv = "PATROL_TREE"

const (
	treePrefix = "PATROL_TREE_"
	rootKey    = treePrefix + "ROOT"
	claudeDir  = ".claude"
)

func bareRoot() string { return filepath.Join("..", "..", "..") }

// RootOf is the repo root from a package dir of app/internal; it reads only the keys of paths, so go test's cache,
// which never rechecks files outside app/, reruns the test when those change.
func RootOf(paths ...string) string {
	for _, p := range paths {
		_ = os.Getenv(pathKey([]string{p}))
	}

	return bareRoot()
}

// RootExcept is the repo root; it reads every key but those of the skipped top dirs.
func RootExcept(skip ...string) string {
	for _, name := range keysExcept(os.Environ(), skip) {
		_ = os.Getenv(name)
	}

	return bareRoot()
}

func keysExcept(environ, skip []string) []string {
	skipped := make([]string, len(skip))
	for i, s := range skip {
		skipped[i] = TreeKey(s)
	}

	var names []string

	for _, kv := range environ {
		name, _, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(name, treePrefix) && !slices.Contains(skipped, name) {
			names = append(names, name)
		}
	}

	return names
}

// TreeKey is the Makefile's env name for a top-level entry outside app/, or for a dir of .claude (".claude/agents"):
// its hash, or the shared one of the files directly in the root or in .claude.
func TreeKey(first string) string {
	if info, err := os.Stat(filepath.Join(bareRoot(), first)); err == nil && !info.IsDir() {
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
