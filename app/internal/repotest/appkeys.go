package repotest

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// The env scripts/appkeys sets: when it began to read, in Unix microseconds, the module root it read, and a key per dir.
const (
	appKeysStamp = "PATROL_APPDIRS"
	appKeysRoot  = "PATROL_APPDIRS_ROOT"
	appKeyPrefix = "PATROL_APPDIR_"
)

// appKeys are the content keys of one module's dirs; names holds each dir's key name, empty for a dir without a usable key.
type appKeys struct {
	roots  []string
	stamp  int64
	lookup func(string) (string, bool)
	names  map[string]string
}

// newAppKeys is nil when the env has no keys of the module pkgDir is in.
func newAppKeys(pkgDir string, lookup func(string) (string, bool)) *appKeys {
	value, _ := lookup(appKeysStamp)

	stamp, err := strconv.ParseInt(value, 10, 64)
	if err != nil {
		return nil
	}

	root, ok := moduleRoot(pkgDir)
	if !ok {
		return nil
	}

	keyed, _ := lookup(appKeysRoot)
	if !sameDir(root, keyed) {
		return nil
	}

	roots, err := spellings(root)
	if err != nil {
		return nil
	}

	return &appKeys{roots: roots, stamp: stamp, lookup: lookup, names: map[string]string{}}
}

func moduleRoot(dir string) (string, bool) {
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir, true
		}

		parent := filepath.Dir(dir)
		if parent == dir {
			return "", false
		}

		dir = parent
	}
}

func sameDir(a, b string) bool {
	infoA, errA := os.Stat(a)
	infoB, errB := os.Stat(b)

	return errA == nil && errB == nil && os.SameFile(infoA, infoB)
}

// cover names the key of the dir whose listing holds the absolute path: the path itself when it is a dir, else its
// nearest existing ancestor.
func (k *appKeys) cover(path string) (name string, ok bool) {
	rel, ok := k.rel(path)
	if !ok {
		return "", false
	}

	for {
		info, err := os.Stat(filepath.Join(k.roots[0], rel))
		if err == nil && info.IsDir() {
			break
		}

		if err != nil && !errors.Is(err, fs.ErrNotExist) || rel == "." {
			return "", false
		}

		rel = filepath.Dir(rel)
	}

	name, seen := k.names[rel]
	if !seen {
		name = k.usable(rel)
		k.names[rel] = name
	}

	return name, name != ""
}

// builtDir is the page's built bundle: untracked, so without a key, and its mtimes differ in every worktree.
const builtDir = "internal/web/dist"

// coverBuilt keys a dir of the built bundle as the listing that holds the bundle; a file in it stays keyed by path.
func (k *appKeys) coverBuilt(path string) (name string, ok bool) {
	rel, ok := k.rel(path)
	if !ok || rel != builtDir && !strings.HasPrefix(rel, builtDir+"/") {
		return "", false
	}

	if info, err := os.Stat(path); err != nil || !info.IsDir() {
		return "", false
	}

	return k.cover(filepath.Join(k.roots[0], filepath.Dir(builtDir)))
}

func (k *appKeys) rel(path string) (string, bool) {
	for _, root := range k.roots {
		if rel, err := filepath.Rel(root, path); err == nil && filepath.IsLocal(rel) {
			return rel, true
		}
	}

	return "", false
}

// usable is the key name of the dir at rel, empty without a key or with an entry changed since the keys were made.
func (k *appKeys) usable(rel string) string {
	name := appKeyName(rel)
	if _, ok := k.lookup(name); !ok {
		return ""
	}

	dir := filepath.Join(k.roots[0], rel)

	info, err := os.Stat(dir)
	if err != nil || !k.older(info) {
		return ""
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		return ""
	}

	for _, e := range entries {
		if e.IsDir() {
			continue
		}

		if info, err := e.Info(); err != nil || !k.older(info) {
			return ""
		}
	}

	return name
}

func (k *appKeys) older(info fs.FileInfo) bool { return info.ModTime().UnixMicro() < k.stamp }

// appKeyName is the env name scripts/appkeys gives the module-relative dir.
func appKeyName(rel string) string {
	var b strings.Builder

	b.WriteString(appKeyPrefix)

	for _, c := range []byte(filepath.ToSlash(rel)) {
		if isAlnum(c) {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, "_%02x", c)
		}
	}

	return b.String()
}
