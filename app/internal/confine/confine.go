// Package confine runs worktree code under a macOS sandbox profile: what it may read, write and reach is listed, the rest
// is denied, and a command that cannot be confined does not start.
package confine

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

const (
	sandboxExec = "/usr/bin/sandbox-exec"
	// programArg is where the wrapped program stands in a confined command's argv.
	programArg = 3
	tmpMode    = 0o700
	tmpDirKey  = "TMPDIR"
)

// ErrConfine is a command that was not started, as it cannot be confined.
var ErrConfine = errors.New("not run: it cannot be confined")

type (
	// Box is what every confined run is denied to read: absolute paths, each with all under it, and anchored expressions.
	Box struct {
		Deny     []string
		DenyExpr []string
	}

	// Run is what one command may do on top of reading what its Box leaves open.
	Run struct {
		// Tree is the worktree that holds every Write root; it may be empty when there are none.
		Tree string
		// Write are the writable roots, Lock the paths no root opens.
		Write, Lock []string
		// Read are single files read in spite of the Box.
		Read []string
		// Cache is a writable dir outside Tree, empty for none; Tmp is the run's own TMPDIR, made when missing.
		Cache, Tmp string
		// Listen and Dial are the loopback ports it serves on and connects to.
		Listen, Dial []int
		// Registry opens port 443 of any host and the DNS socket; Watch the file events.
		Registry, Watch bool
		// Env names the variables it keeps beside the basic ones.
		Env []string
	}
)

// Wrap has cmd, not started yet, run confined: sandbox-exec execs the program in place, so the pid, the group and the
// inherited files stay the program's. A variable appended to cmd.Env later reaches it too.
func (b *Box) Wrap(cmd *exec.Cmd, r *Run) error {
	if cmd.Err != nil {
		return fmt.Errorf("%w: %w", ErrConfine, cmd.Err)
	}

	text, tmp, err := b.prepare(cmd, r)
	if err != nil {
		err = fmt.Errorf("%s %w: %w", filepath.Base(cmd.Path), ErrConfine, err)
		// A set Err fails Start.
		cmd.Err = err

		return err
	}

	cmd.Env = append(keep(cmd.Environ(), r.Env), tmpDirKey+"="+tmp)

	args := []string{sandboxExec, "-p", text, cmd.Path}
	if len(cmd.Args) > 1 {
		args = append(args, cmd.Args[1:]...)
	}

	cmd.Path, cmd.Args = sandboxExec, args

	return nil
}

var (
	errNoBox    = errors.New("no deny list")
	errRelative = errors.New("not an absolute path")
	errLink     = errors.New("is a symlink")
	errOutside  = errors.New("resolves outside its tree")
	errNoTmp    = errors.New("no temp dir")
)

// prepare is the profile of r and its real temp dir.
func (b *Box) prepare(cmd *exec.Cmd, r *Run) (text, tmp string, err error) {
	switch {
	case b == nil:
		return "", "", errNoBox
	case !filepath.IsAbs(cmd.Path):
		return "", "", fmt.Errorf("%s: %w", cmd.Path, errRelative)
	case r.Tmp == "":
		return "", "", errNoTmp
	}

	rs := rules{expr: b.DenyExpr, listen: r.Listen, dial: r.Dial, registry: r.Registry, watch: r.Watch}

	for _, w := range r.Write {
		if ierr := Inside(r.Tree, w); ierr != nil {
			return "", "", ierr
		}

		rs.write = append(rs.write, resolve(w))
	}

	if err = os.MkdirAll(r.Tmp, tmpMode); err != nil {
		return "", "", fmt.Errorf("temp dir: %w", err)
	}

	for _, dir := range []string{r.Tmp, r.Cache} {
		if dir == "" {
			continue
		}

		if lerr := notLink(dir); lerr != nil {
			return "", "", lerr
		}

		rs.write = append(rs.write, resolve(dir))
	}

	for _, p := range r.Read {
		// The name itself, not what it links to.
		rs.read = append(rs.read, named(p))
	}

	rs.deny, rs.lock = spellings(b.Deny), spellings(r.Lock)

	text, err = rs.profile()

	return text, resolve(r.Tmp), err
}

// Refused says stderr is of a sandbox-exec that did not start its program.
func Refused(stderr string) bool { return strings.HasPrefix(stderr, "sandbox-exec: ") }

// Name is the base name of the program cmd runs, confined or not.
func Name(cmd *exec.Cmd) string {
	if cmd.Path == sandboxExec && len(cmd.Args) > programArg {
		return filepath.Base(cmd.Args[programArg])
	}

	return filepath.Base(cmd.Path)
}

// Inside refuses a tree that is a symlink and a path that resolves outside it; neither path has to exist.
func Inside(tree, path string) error {
	if !filepath.IsAbs(tree) {
		return fmt.Errorf("tree %q: %w", tree, errRelative)
	}

	if err := notLink(tree); err != nil {
		return err
	}

	// A link that leads nowhere resolves to itself, yet a write goes through it.
	for p := filepath.Clean(path); len(p) > len(tree); p = filepath.Dir(p) {
		if _, err := os.Stat(p); err != nil && notLink(p) != nil {
			return fmt.Errorf("%s: %w", path, errOutside)
		}
	}

	rel, err := filepath.Rel(resolve(tree), resolve(path))
	if err != nil || rel == "." || !filepath.IsLocal(rel) {
		return fmt.Errorf("%s: %w", path, errOutside)
	}

	return nil
}

func notLink(path string) error {
	fi, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}

	if err != nil {
		return fmt.Errorf("confine: %w", err)
	}

	if fi.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("%s %w", path, errLink)
	}

	return nil
}

// resolve is path with the symlinks of its longest existing part resolved: the kernel matches a profile on real paths.
func resolve(path string) string {
	dir, rest := filepath.Clean(path), ""

	for {
		if found, err := filepath.EvalSymlinks(dir); err == nil {
			return filepath.Join(found, rest)
		}

		parent := filepath.Dir(dir)
		if parent == dir {
			return filepath.Clean(path)
		}

		rest, dir = filepath.Join(filepath.Base(dir), rest), parent
	}
}

// named is path in its real dir, a link at path itself kept.
func named(path string) string {
	return filepath.Join(resolve(filepath.Dir(path)), filepath.Base(path))
}

// spellings are each path by its name in its real dir and by what it resolves to.
func spellings(paths []string) []string {
	var out []string

	for _, p := range paths {
		for _, s := range []string{named(p), resolve(p)} {
			if !slices.Contains(out, s) {
				out = append(out, s)
			}
		}
	}

	return out
}

// keep are the variables of env a confined run gets: the basic ones and those extra names.
func keep(env, extra []string) []string {
	basic := []string{"PATH", "HOME", "USER", "LOGNAME", "LANG", "TZ"}

	return slices.DeleteFunc(slices.Clone(env), func(kv string) bool {
		k, _, _ := strings.Cut(kv, "=")

		return !slices.Contains(basic, k) && !strings.HasPrefix(k, "LC_") && !slices.Contains(extra, k)
	})
}
