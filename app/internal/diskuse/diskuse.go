// Package diskuse measures the files patrol and claude leave on disk by class and checks them against budgets.
package diskuse

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"go.yaml.in/yaml/v3"

	"patrol/internal/proc"
)

// The class roots: the card dir, each checkout under the repos dir, each profile's transcripts dir, the user's caches dir.
const (
	RootWork        = "work"
	RootRun         = "run"
	RootRepos       = "repos"
	RootTranscripts = "transcripts"
	RootCaches      = "caches"
)

// The classes the prune jobs read their retention from.
const (
	ClassLaunch    = "launch"
	ClassAreaLogs  = "area-logs"
	ClassAreaShots = "area-shots"
	ClassAskLogs   = "ask-logs"
	ClassMake      = "make"
)

const blockSize = 512

type (
	// Size is a byte count that reads and prints as 500M or 3G (powers of 1024).
	Size int64

	// Class is a set of files under one root; the first class a path matches takes it.
	Class struct {
		Name       string        `yaml:"name"                  doc:"the class name"`
		Root       string        `yaml:"root"                  doc:"the root its globs are relative to: work, run, repos, transcripts or caches"`
		Globs      []string      `yaml:"globs"                 doc:"slash paths relative to the root, matched segment by segment"`
		Retention  time.Duration `yaml:"retention,omitempty"   doc:"the age from which a prune job removes an entry; 0 removes none"`
		Owner      string        `yaml:"owner"                 doc:"what writes these files"`
		Budget     Size          `yaml:"budget"                doc:"the size the class may grow to, such as 500M or 3G"`
		ReportOnly bool          `yaml:"report_only,omitempty" doc:"true measures the class only"`
		Clean      []string      `yaml:"clean,omitempty"       doc:"the command that empties the class once it is past its budget"`
		Trim       time.Duration `yaml:"trim,omitempty"        doc:"Go build cache: entries unused this long go once past budget; 2h at least"`
	}

	// Roots are where the classes' roots live: Checkouts and Transcripts are absolute dirs. Original, when set,
	// names the file a path may be a clone of, or "": a clone with the file's size and mtime adds no bytes. InUse, when
	// set, says a build holds a copy: an entry of class make for which it is true counts nothing.
	Roots struct {
		Work        string
		Run         string
		Checkouts   []string
		Transcripts []string
		Caches      string
		Original    func(path string) string
		InUse       func(path string) bool
	}

	// Free is a volume's bytes left to an unprivileged writer and its size.
	Free struct{ Avail, Total int64 }

	// Usage is what one class holds: allocated bytes, files, and the oldest mtime of its entries in Unix seconds (0: none).
	Usage struct {
		Class    string
		Bytes    int64
		Files    int64
		OldestAt int64
	}

	// Unmatched is an entry under the work root no class claims.
	Unmatched struct {
		Path  string
		Bytes int64
	}

	// Result is a scan: one Usage per class in the classes' order, and what no class claims.
	Result struct {
		Classes   []Usage
		Unmatched []Unmatched
		Claimed   map[string][]string // the full paths each class took, first match wins
	}

	// Entry is a path under a root dir, slash-separated, and its allocated bytes.
	Entry struct {
		Path  string
		Bytes int64
	}
)

var errSize = errors.New("size")

type unit struct {
	suffix string
	bytes  int64
}

func units() []unit {
	return []unit{{"T", 1 << 40}, {"G", 1 << 30}, {"M", 1 << 20}, {"K", 1 << 10}}
}

// ParseSize reads 3G, 500M, 12K or a plain byte count.
func ParseSize(s string) (Size, error) {
	s = strings.TrimSpace(s)

	mult := int64(1)

	for _, u := range units() {
		if rest, ok := strings.CutSuffix(s, u.suffix); ok {
			s, mult = rest, u.bytes

			break
		}
	}

	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n < 0 || n > math.MaxInt64/mult {
		return 0, fmt.Errorf("%w: %q is not a byte count like 500M or 3G", errSize, s)
	}

	return Size(n * mult), nil
}

// String prints the largest unit s reaches, with one decimal unless it divides evenly.
func (s Size) String() string {
	for _, u := range units() {
		if int64(s) >= u.bytes {
			if int64(s)%u.bytes == 0 {
				return strconv.FormatInt(int64(s)/u.bytes, 10) + u.suffix
			}

			return strconv.FormatFloat(float64(s)/float64(u.bytes), 'f', 1, 64) + u.suffix
		}
	}

	return strconv.FormatInt(int64(s), 10)
}

func (s *Size) UnmarshalYAML(n *yaml.Node) error {
	v, err := ParseSize(n.Value)
	if err != nil {
		return err
	}

	*s = v

	return nil
}

func (s Size) MarshalYAML() (any, error) { return s.String(), nil }

// Scan measures every class. A cancelled ctx returns its error and no result.
func Scan(ctx context.Context, classes []Class, roots *Roots) (*Result, error) {
	sc := &scanner{classes: classes, usage: make([]Usage, len(classes)), seen: map[inode]bool{},
		res: &Result{Unmatched: []Unmatched{}, Claimed: map[string][]string{}}, original: roots.Original, inUse: roots.InUse}

	for i := range classes {
		sc.usage[i].Class = classes[i].Name
	}

	dirs := rootDirs(roots)

	for _, root := range []string{RootWork, RootRun, RootRepos, RootTranscripts, RootCaches} {
		for _, dir := range dirs[root] {
			if err := sc.walk(ctx, root, dir, ""); err != nil {
				return nil, err
			}
		}
	}

	sc.res.Classes = sc.usage

	return sc.res, nil
}

// Bytes sums the allocated bytes and the files under the paths, a hard link once; a missing path counts nothing and a
// cancelled ctx stops the sum.
func Bytes(ctx context.Context, paths ...string) (bytes, files int64) {
	sc := &scanner{seen: map[inode]bool{}}

	for _, p := range paths {
		b, f, err := sc.tree(ctx, p)
		if err != nil {
			break
		}

		bytes, files = bytes+b, files+f
	}

	return bytes, files
}

func rootDirs(roots *Roots) map[string][]string {
	dirs := map[string][]string{RootWork: {roots.Work}, RootRun: {roots.Run}, RootRepos: roots.Checkouts, RootTranscripts: roots.Transcripts}
	if roots.Caches != "" {
		dirs[RootCaches] = []string{roots.Caches}
	}

	return dirs
}

// Paths are the entries c's globs match under its root's dirs.
func Paths(c *Class, roots *Roots) []string {
	var out []string

	for _, dir := range rootDirs(roots)[c.Root] {
		for _, g := range c.Globs {
			found, _ := filepath.Glob(filepath.Join(dir, filepath.FromSlash(g)))
			out = append(out, found...)
		}
	}

	return out
}

// CleanPath is the placeholder of a Clean argument for the class's one matched path.
const CleanPath = "{path}"

var errCleanPath = errors.New("clean path")

// CleanArgv is c's Clean with CleanPath filled by c's one matched path, so the command cleans that dir whatever env
// patrol runs with; an argv without the placeholder is returned as is.
func CleanArgv(c *Class, roots *Roots) ([]string, error) {
	if !slices.ContainsFunc(c.Clean, func(a string) bool { return strings.Contains(a, CleanPath) }) {
		return c.Clean, nil
	}

	paths := Paths(c, roots)
	if len(paths) != 1 {
		return nil, fmt.Errorf("%w: class %s matches %d paths, want one", errCleanPath, c.Name, len(paths))
	}

	out := make([]string, len(c.Clean))
	for i, a := range c.Clean {
		out[i] = strings.ReplaceAll(a, CleanPath, paths[0])
	}

	return out, nil
}

var errPast = errors.New("past budget")

// Past says whether the allocated bytes under the paths pass budget; the walk stops once they do.
func Past(ctx context.Context, budget int64, paths ...string) bool {
	sc, sum := &scanner{seen: map[inode]bool{}}, int64(0)

	for _, p := range paths {
		err := filepath.WalkDir(p, func(_ string, d fs.DirEntry, werr error) error {
			if cerr := ctx.Err(); cerr != nil {
				return fmt.Errorf("past: %w", cerr)
			}

			if werr != nil {
				return nil //nolint:nilerr // a vanished or unreadable entry counts nothing
			}

			b, _ := sc.size(d)
			if sum += b; sum > budget {
				return errPast
			}

			return nil
		})
		if errors.Is(err, errPast) {
			return true
		}

		if err != nil {
			return false
		}
	}

	return false
}

// TrimGoCache removes the entries of the Go build caches at paths that were last used before now minus age: the
// -a and -d files, a -d dir whole, in the 00..ff subdirs only. It returns the allocated bytes it removed.
func TrimGoCache(ctx context.Context, age time.Duration, now time.Time, paths ...string) (removed int64, err error) {
	cutoff := now.Add(-age)
	sc := &scanner{seen: map[inode]bool{}}

	for _, root := range paths {
		for sub := range 256 {
			n, terr := sc.trimDir(ctx, filepath.Join(root, fmt.Sprintf("%02x", sub)), cutoff)
			removed += n
			err = errors.Join(err, terr)

			if ctx.Err() != nil {
				return removed, err
			}
		}
	}

	return removed, err
}

// FreeOf is the free space of the volume holding dir.
func FreeOf(dir string) (Free, error) {
	var st syscall.Statfs_t

	if err := syscall.Statfs(dir, &st); err != nil {
		return Free{}, fmt.Errorf("statfs %s: %w", dir, err)
	}

	bsize := int64(st.Bsize)

	return Free{Avail: int64(st.Bavail) * bsize, Total: int64(st.Blocks) * bsize}, nil //nolint:gosec // block counts fit int64
}

// Percent is the free share in whole percent, 0 for an unread volume.
func (f Free) Percent() int {
	if f.Total <= 0 {
		return 0
	}

	return int(f.Avail * 100 / f.Total)
}

// ErrLowDisk is a run refused while the volume's free share is below disk_free_stop.
var ErrLowDisk = errors.New("low disk")

// Refuse is ErrLowDisk when the volume of dir has less than stop percent free; an unread volume passes.
func Refuse(dir string, stop int) error {
	f, err := FreeOf(dir)
	if err != nil || f.Percent() >= stop {
		return nil //nolint:nilerr // a volume statfs cannot read gates nothing
	}

	return fmt.Errorf("%w: %d%% free, below store.disk_free_stop %d%%", ErrLowDisk, f.Percent(), stop)
}

// cachesLock is the flock a make or devkube build shares and a cache clean takes alone.
func cachesLock(run string, how int) (release func(), ok bool, err error) {
	lock := filepath.Join(run, "caches.lock")
	if err = os.MkdirAll(filepath.Dir(lock), 0o750); err != nil {
		return nil, false, fmt.Errorf("caches lock: %w", err)
	}

	f, err := os.OpenFile(lock, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, false, fmt.Errorf("caches lock: %w", err)
	}

	if ferr := syscall.Flock(int(f.Fd()), how); ferr != nil {
		_ = f.Close()

		if errors.Is(ferr, syscall.EWOULDBLOCK) {
			return nil, false, nil
		}

		return nil, false, fmt.Errorf("caches lock: %w", ferr)
	}

	return func() { proc.UnlockClose(f) }, true, nil
}

// ShareCaches holds the caches against a clean for a build; while a clean runs it calls waiting and blocks until it ends.
func ShareCaches(run string, waiting func()) (release func(), err error) {
	release, ok, err := cachesLock(run, syscall.LOCK_SH|syscall.LOCK_NB)
	if err != nil || ok {
		return release, err
	}

	if waiting != nil {
		waiting()
	}

	release, _, err = cachesLock(run, syscall.LOCK_SH)

	return release, err
}

// TryCleanCaches takes the caches for a clean; ok is false while a build shares them.
func TryCleanCaches(run string) (release func(), ok bool, err error) {
	return cachesLock(run, syscall.LOCK_EX|syscall.LOCK_NB)
}

type (
	inode struct{ dev, ino uint64 }

	scanner struct {
		classes []Class
		usage   []Usage
		seen    map[inode]bool
		res     *Result

		original func(path string) string
		inUse    func(path string) bool
	}
)

// walk reads dir, at rel under a root, and claims each entry.
func (sc *scanner) walk(ctx context.Context, root, dir, rel string) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("scan: %w", err)
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil //nolint:nilerr // a vanished or unreadable dir is skipped
	}

	for _, e := range entries {
		if eerr := sc.entry(ctx, root, filepath.Join(dir, e.Name()), path.Join(rel, e.Name()), e.IsDir()); eerr != nil {
			return eerr
		}
	}

	return nil
}

// entry descends a dir some longer glob may match below, its own blocks not counted; otherwise the first class with a
// matching glob takes the entry and its tree, and under the work root an unclaimed entry is listed.
func (sc *scanner) entry(ctx context.Context, root, full, rel string, isDir bool) error {
	if isDir && sc.deeper(root, rel) {
		return sc.walk(ctx, root, full, rel)
	}

	if i := sc.claim(root, rel); i >= 0 {
		return sc.take(ctx, i, full)
	}

	if root != RootWork && root != RootRun {
		return nil
	}

	bytes, _, err := sc.tree(ctx, full)
	if err != nil {
		return err
	}

	if bytes > 0 {
		sc.res.Unmatched = append(sc.res.Unmatched, Unmatched{Path: rel, Bytes: bytes})
	}

	return nil
}

// deeper: some glob of root with more segments than rel matches rel on its leading segments.
func (sc *scanner) deeper(root, rel string) bool {
	segs := strings.Split(rel, "/")

	for i := range sc.classes {
		if sc.classes[i].Root != root {
			continue
		}

		for _, g := range sc.classes[i].Globs {
			parts := strings.Split(g, "/")
			if len(parts) > len(segs) && matchAll(parts[:len(segs)], segs) {
				return true
			}
		}
	}

	return false
}

func matchAll(globs, segs []string) bool {
	for i := range globs {
		if ok, _ := path.Match(globs[i], segs[i]); !ok {
			return false
		}
	}

	return true
}

// claim is the index of the first class of root with a glob matching rel, -1 for none.
func (sc *scanner) claim(root, rel string) int {
	for i := range sc.classes {
		if sc.classes[i].Root != root {
			continue
		}

		for _, g := range sc.classes[i].Globs {
			if ok, _ := path.Match(g, rel); ok {
				return i
			}
		}
	}

	return -1
}

// take adds the entry at full, with its tree, to class i; its age is its own mtime.
func (sc *scanner) take(ctx context.Context, i int, full string) error {
	// The lock files beside the make copies are no copy: nothing sweeps them.
	if sc.classes[i].Name == ClassMake && filepath.Base(full) == ".locks" {
		return nil
	}

	if sc.inUse != nil && sc.classes[i].Name == ClassMake && sc.inUse(full) {
		return nil
	}

	bytes, files, err := sc.tree(ctx, full)
	if err != nil {
		return err
	}

	if sc.res != nil {
		sc.res.Claimed[sc.classes[i].Name] = append(sc.res.Claimed[sc.classes[i].Name], full)
	}

	u := &sc.usage[i]
	u.Bytes += bytes
	u.Files += files
	u.noteAge(full)

	return nil
}

// noteAge lowers OldestAt to the mtime of full.
func (u *Usage) noteAge(full string) {
	if info, err := os.Lstat(full); err == nil {
		if at := info.ModTime().Unix(); u.OldestAt == 0 || at < u.OldestAt {
			u.OldestAt = at
		}
	}
}

// trimDir removes the -a and -d entries of dir last used before cutoff and returns the bytes it removed.
func (sc *scanner) trimDir(ctx context.Context, dir string, cutoff time.Time) (removed int64, err error) {
	entries, rerr := os.ReadDir(dir)
	if rerr != nil {
		return 0, nil //nolint:nilerr // a subdir that is not there holds nothing
	}

	for _, e := range entries {
		if cerr := ctx.Err(); cerr != nil {
			return removed, fmt.Errorf("trim: %w", cerr)
		}

		name := e.Name()
		if !strings.HasSuffix(name, "-a") && !strings.HasSuffix(name, "-d") {
			continue
		}

		info, ierr := e.Info()
		if ierr != nil || !info.ModTime().Before(cutoff) {
			continue
		}

		full := filepath.Join(dir, name)
		bytes, _, _ := sc.tree(ctx, full)

		if rerr = os.RemoveAll(full); rerr != nil {
			err = errors.Join(err, rerr)

			continue
		}

		removed += bytes
	}

	return removed, err
}

// tree sums the allocated bytes and the files under full, itself included; no symlink is followed and a hard-linked
// inode counts once.
func (sc *scanner) tree(ctx context.Context, full string) (bytes, files int64, err error) {
	werr := filepath.WalkDir(full, func(p string, d fs.DirEntry, werr error) error {
		if cerr := ctx.Err(); cerr != nil {
			return fmt.Errorf("scan: %w", cerr)
		}

		if werr != nil {
			if d != nil && d.IsDir() {
				return fs.SkipDir
			}

			return nil
		}

		b, f := sc.size(d)
		if f > 0 && sc.isClone(p, d) {
			b = 0
		}

		bytes, files = bytes+b, files+f

		return nil
	})
	if werr != nil && ctx.Err() != nil {
		return 0, 0, fmt.Errorf("scan: %w", werr)
	}

	return bytes, files, nil
}

// isClone says the regular file at p has the size and mtime of the regular file Roots.Original names for it.
func (sc *scanner) isClone(p string, d fs.DirEntry) bool {
	if sc.original == nil || !d.Type().IsRegular() {
		return false
	}

	orig := sc.original(p)
	if orig == "" {
		return false
	}

	info, err := d.Info()
	if err != nil {
		return false
	}

	src, err := os.Lstat(orig)

	return err == nil && src.Mode().IsRegular() && src.Size() == info.Size() && src.ModTime().Equal(info.ModTime())
}

// size is the allocated bytes of one entry and 1 for a file; a vanished entry and a link seen before count nothing.
func (sc *scanner) size(d fs.DirEntry) (bytes, files int64) {
	info, err := d.Info()
	if err != nil {
		return 0, 0
	}

	blocks, key, linked, ok := statOf(info)
	if !ok || linked && sc.seen[key] {
		return 0, 0
	}

	if linked {
		sc.seen[key] = true
	}

	if d.IsDir() {
		return blocks * blockSize, 0
	}

	return blocks * blockSize, 1
}

// statOf is the allocated 512-byte blocks of info, its inode, and whether the inode is a file linked more than once.
func statOf(info fs.FileInfo) (blocks int64, key inode, linked, ok bool) {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, inode{}, false, false
	}

	linked = !info.IsDir() && uint64(st.Nlink) > 1
	key = inode{uint64(st.Dev), st.Ino} //nolint:gosec // Dev is signed on darwin

	return st.Blocks, key, linked, true
}
