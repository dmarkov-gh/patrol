package land

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"patrol/internal/paths"
	"patrol/internal/proc"
	"patrol/internal/tracker"
)

const (
	// LocalPrefix starts a changed name inside local/.
	LocalPrefix = paths.LocalDir + "/"
	dotGit      = ".git"
	filePerm    = 0o644
	exePerm     = 0o755
)

var ErrNoLocalRepo = errors.New("a local/ change needs the local repo and its commit hook")

// LocalMovedError is a live local/ file committed since the coder read it.
type LocalMovedError struct{ Files []string }

func (e *LocalMovedError) Error() string {
	return "the live local/ file changed since the coder read it: " + strings.Join(e.Files, ", ")
}

// ConfigError is a config.yml proposal the land refused: the new build rejects it, or config.yml changed since.
type ConfigError struct{ Err error }

func (e *ConfigError) Error() string { return "config.yml: " + e.Err.Error() }

func (e *ConfigError) Unwrap() error { return e.Err }

// NamesError is a commit the names check refused; Lines is the check's output, which holds no name.
type NamesError struct{ Lines string }

func (e *NamesError) Error() string { return "local-names: " + e.Lines }

// LocalDirtyError is a live local/ file with an uncommitted edit; only the user can clear it.
type LocalDirtyError struct{ Files []string }

func (e *LocalDirtyError) Error() string {
	return "the live local/ file has an uncommitted edit: " + strings.Join(e.Files, ", ")
}

// LocalEdit is a proposed local/ file that differs from the live repo's HEAD.
type LocalEdit struct {
	Rel   string // the path inside local/
	Patch string
	Blob  string // the blob of Rel at the live HEAD, empty for a new file
	Exec  bool   // the proposed file has an executable bit
}

// LocalDir is the live local repo.
func LocalDir(p *paths.Paths) string { return cmp.Or(p.Local, filepath.Join(p.Root, paths.LocalDir)) }

// ProposedLocalDir is the dir of issue id's proposed local/ files under the work dir.
func ProposedLocalDir(work string, id int64) string {
	return filepath.Join(tracker.ItemDir(work, id), paths.LocalDir)
}

// LocalNames are the changed names the local edits add to the lane's, as `local/<rel>`.
func LocalNames(edits []LocalEdit) []string {
	names := make([]string, 0, len(edits))
	for k := range edits {
		names = append(names, LocalPrefix+edits[k].Rel)
	}

	return names
}

// CheckLocalRel refuses a proposed path inside a .git dir, where a hook would run at the next commit.
func CheckLocalRel(rel string) error {
	if slices.Contains(strings.Split(rel, "/"), dotGit) {
		return fmt.Errorf("%w: proposed %s is inside a .git dir", tracker.ErrInvalid, LocalPrefix+rel)
	}

	return nil
}

// Literal is rel as a git pathspec that matches only that path, whatever glob characters it holds.
func Literal(rel string) string { return ":(literal)" + rel }

// FileMode is the mode git records for a new file.
func FileMode(executable bool) os.FileMode {
	if executable {
		return exePerm
	}

	return filePerm
}

// RawGit is git's stdout untrimmed within timeout; exit status okExit counts as success.
func RawGit(ctx context.Context, timeout time.Duration, dir string, okExit int, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	cmd, cancelCmd := proc.GitCmd(ctx, dir, nil, args...)
	defer cancelCmd()

	var stderr bytes.Buffer

	cmd.Stderr = &stderr

	out, err := cmd.Output()
	if ee, ok := errors.AsType[*exec.ExitError](err); ok && okExit > 0 && ee.ExitCode() == okExit {
		err = nil
	}

	if err != nil {
		return nil, proc.Report(proc.Failing(ctx, "git-"+args[0]),
			fmt.Errorf("git %s: %w: %s", args[0], err, strings.TrimSpace(stderr.String())))
	}

	return out, nil
}

func (r *Land) localDir() string { return LocalDir(r.paths) }

func (r *Land) localLandedPath(id int64) string {
	return filepath.Join(r.ItemDir(id), "local-landed")
}

// landLocal commits the proposed files CheckLocal accepts into the live local repo and returns the short commit id, noted
// for the landed diff, "" for none. A failure leaves the live files as they were.
func (r *Land) landLocal(ctx context.Context, id int64, edits []LocalEdit, subject string) (string, error) {
	for k := range edits {
		if err := CheckLocalRel(edits[k].Rel); err != nil {
			return "", err
		}
	}

	written := make([]LocalEdit, 0, len(edits))
	rels := make([]string, 0, len(edits))

	for k := range edits {
		data, err := os.ReadFile(filepath.Join(ProposedLocalDir(r.paths.Work, id), filepath.FromSlash(edits[k].Rel)))
		if err != nil {
			r.restoreLive(ctx, written)

			return "", fmt.Errorf("read proposed %s: %w", LocalPrefix+edits[k].Rel, err)
		}

		if cerr := r.lands.CheckLocal(edits[k].Rel, data); cerr != nil {
			r.Sayf("steward: #%d leaves %s unwritten: %v", id, LocalPrefix+edits[k].Rel, cerr)

			continue
		}

		if werr := r.writeLive(edits[k].Rel, data, edits[k].Exec); werr != nil {
			r.restoreLive(ctx, written)

			return "", werr
		}

		written = append(written, edits[k])
		rels = append(rels, edits[k].Rel)
	}

	if len(written) == 0 {
		return "", nil
	}

	if err := r.lands.CommitLocal(ctx, rels, subject); err != nil {
		r.restoreLive(ctx, written)

		return "", fmt.Errorf("commit %s: %w", strings.Join(LocalNames(written), ", "), err)
	}

	sha, err := proc.Git(ctx, r.localDir(), "rev-parse", "--short", "HEAD")
	if err != nil {
		return "", err
	}

	return sha, r.NoteLocalLanded(id, sha)
}

// restoreLive puts the live files back to the HEAD state after a failed land; they were clean before it.
func (r *Land) restoreLive(ctx context.Context, edits []LocalEdit) {
	for k := range edits {
		e := &edits[k]

		if e.Blob != "" {
			_, _ = proc.Git(ctx, r.localDir(), "checkout", "--quiet", "HEAD", "--", Literal(e.Rel))

			continue
		}

		_, _ = proc.Git(ctx, r.localDir(), "reset", "--quiet", "--", Literal(e.Rel))
		_ = os.Remove(filepath.Join(r.localDir(), filepath.FromSlash(e.Rel)))
	}
}

// writeLive puts data at rel in the live local repo, refusing a symlink or a path that leaves it before any dir is
// made; a new file is executable when executable, one already there keeps its mode.
func (r *Land) writeLive(rel string, data []byte, executable bool) error {
	if err := CheckLocalRel(rel); err != nil {
		return err
	}

	dst := filepath.Join(r.localDir(), filepath.FromSlash(rel))

	if err := r.makeDirInside(filepath.Dir(dst), rel); err != nil {
		return err
	}

	mode := FileMode(executable)

	switch fi, lerr := os.Lstat(dst); {
	case lerr != nil:
	case fi.Mode()&fs.ModeSymlink != 0:
		return fmt.Errorf("%w: %s is a link", tracker.ErrInvalid, LocalPrefix+rel)
	default:
		mode = fi.Mode().Perm()
	}

	if err := os.WriteFile(dst, data, mode); err != nil { //nolint:gosec // dst is checked to stay inside the local repo
		return fmt.Errorf("write %s: %w", LocalPrefix+rel, err)
	}

	if err := os.Chmod(dst, mode); err != nil {
		return fmt.Errorf("chmod %s: %w", LocalPrefix+rel, err)
	}

	return nil
}

// makeDirInside makes dir in the live local repo once its nearest existing ancestor is known to stay inside.
func (r *Land) makeDirInside(dir, rel string) error {
	base, err := filepath.EvalSymlinks(r.localDir())
	if err != nil {
		return fmt.Errorf("local dir: %w", err)
	}

	if ierr := insideLocal(base, nearestDir(dir), rel); ierr != nil {
		return ierr
	}

	if merr := os.MkdirAll(dir, 0o750); merr != nil {
		return fmt.Errorf("mkdir for %s: %w", LocalPrefix+rel, merr)
	}

	return insideLocal(base, dir, rel)
}

// nearestDir is dir or its nearest ancestor that exists, a link counting as existing.
func nearestDir(dir string) string {
	for {
		if _, err := os.Lstat(dir); err == nil {
			return dir
		}

		up := filepath.Dir(dir)
		if up == dir {
			return dir
		}

		dir = up
	}
}

// insideLocal refuses a dir whose real path leaves the local repo at base, or that cannot be resolved.
func insideLocal(base, dir, rel string) error {
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return fmt.Errorf("%w: resolve %s: %w", tracker.ErrInvalid, LocalPrefix+rel, err)
	}

	sep := string(filepath.Separator)
	if !strings.HasPrefix(resolved+sep, base+sep) {
		return fmt.Errorf("%w: %s leaves local/", tracker.ErrInvalid, LocalPrefix+rel)
	}

	return nil
}

// mainLanded is the full patrol commit an earlier land of the issue stored, which a retry after a failed local/ step no
// longer sees; "" for none.
func (r *Land) mainLanded(ctx context.Context, id int64) (string, error) {
	li, _, err := r.t.LandIntent(ctx, id)

	return li.SHA, err
}

// NoteLocalLanded appends a local commit the land made to the issue's list.
func (r *Land) NoteLocalLanded(id int64, sha string) error {
	f, err := os.OpenFile(r.localLandedPath(id), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("local landed: %w", err)
	}

	_, err = f.WriteString(sha + "\n")

	return errors.Join(err, f.Close())
}

// LandedLocalPatch is the local/ commits the issue's land made, "" for none.
func (r *Land) LandedLocalPatch(ctx context.Context, id int64) (string, error) {
	data, err := os.ReadFile(r.localLandedPath(id))
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}

	if err != nil {
		return "", fmt.Errorf("local landed: %w", err)
	}

	var b strings.Builder

	for sha := range strings.FieldsSeq(string(data)) {
		out, gerr := RawGit(ctx, r.tun.LocalGitTimeout, r.localDir(), 0, "show", "--no-color", "--no-ext-diff", "--format=",
			"--src-prefix=a/"+LocalPrefix, "--dst-prefix=b/"+LocalPrefix, sha)
		if gerr != nil {
			return "", gerr
		}

		b.Write(out)
	}

	return b.String(), nil
}
