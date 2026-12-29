package issueflow

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"patrol/internal/engine"
	"patrol/internal/issueflow/checks"
	"patrol/internal/issueflow/land"
	"patrol/internal/proc"
)

const (
	localPrefix     = land.LocalPrefix
	localGitTimeout = 30 * time.Second // the default of issues.local_git_timeout
	dotGit          = ".git"
	diffDiffers     = 1 // `git diff --no-index` exits 1 when the files differ
	execBits        = 0o111
	filePerm        = 0o644
	exePerm         = 0o755
	LocalSHAPrefix  = engine.LocalSHAPrefix
)

var (
	ErrNoLocalRepo = land.ErrNoLocalRepo
	// ErrStale is a land of what no check judged: it waits for the next tick.
	ErrStale = land.ErrStale
)

type (
	// LocalMovedError is a live local/ file committed since the coder read it.
	LocalMovedError = land.LocalMovedError
	// ConfigError is a config.yml proposal the land refused: the new build rejects it, or config.yml changed since.
	ConfigError = land.ConfigError
	// NamesError is a commit the names check refused; Lines is the check's output, which holds no name.
	NamesError = land.NamesError
	// LocalDirtyError is a live local/ file with an uncommitted edit; only the user can clear it.
	LocalDirtyError = land.LocalDirtyError
	localEdit       = land.LocalEdit
)

func (r *Runner) localDir() string { return land.LocalDir(r.paths) }

func (r *Runner) hasLocalRepo() bool {
	_, err := os.Stat(filepath.Join(r.localDir(), dotGit))

	return err == nil
}

// proposedLocalDir holds the issue's proposed local/ files as syncProposed wrote them from the store.
func (r *Runner) proposedLocalDir(id int64) string { return ProposedLocalDir(r.paths.Work, id) }

// ProposedLocalDir is the dir of issue id's proposed local/ files under the work dir.
func ProposedLocalDir(work string, id int64) string { return land.ProposedLocalDir(work, id) }

// proposedLocal lists the regular files agents proposed under local/, paths relative to it.
func (r *Runner) proposedLocal(id int64) ([]string, error) {
	root := r.proposedLocalDir(id)

	var rels []string

	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}

		if !d.Type().IsRegular() {
			return nil
		}

		rel, rerr := filepath.Rel(root, p)
		if rerr != nil {
			return fmt.Errorf("rel %s: %w", p, rerr)
		}

		rels = append(rels, filepath.ToSlash(rel))

		return nil
	})
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("proposed local files of #%d: %w", id, err)
	}

	return rels, nil
}

// localEdits are the proposed local/ files that differ from the live repo's HEAD, with their patches.
func (r *Runner) localEdits(ctx context.Context, id int64) ([]localEdit, error) {
	rels, err := r.proposedLocal(id)
	if err != nil {
		return nil, err
	}

	var out []localEdit

	for _, rel := range rels {
		blob, old, herr := r.headBlob(ctx, rel)
		if herr != nil {
			return nil, herr
		}

		src := filepath.Join(r.proposedLocalDir(id), filepath.FromSlash(rel))

		data, rerr := os.ReadFile(src)
		if rerr != nil {
			return nil, fmt.Errorf("read proposed %s: %w", localPrefix+rel, rerr)
		}

		if blob != "" && bytes.Equal(old, data) {
			continue
		}

		fi, serr := os.Stat(src)
		if serr != nil {
			return nil, fmt.Errorf("stat proposed %s: %w", localPrefix+rel, serr)
		}

		executable := fi.Mode()&execBits != 0

		patch, perr := r.localDiff(ctx, rel, blob != "", executable, old, data)
		if perr != nil {
			return nil, perr
		}

		out = append(out, localEdit{Rel: rel, Patch: patch, Blob: blob, Exec: executable})
	}

	return out, nil
}

// LocalPatch is the issue's proposed local/ files against the live local repo's HEAD, "" for none.
func (r *Runner) LocalPatch(ctx context.Context, id int64) (string, error) {
	edits, err := r.localEdits(ctx, id)
	if err != nil {
		return "", err
	}

	var b strings.Builder

	for k := range edits {
		b.WriteString(edits[k].Patch)
	}

	return b.String(), nil
}

func localNames(edits []localEdit) []string { return land.LocalNames(edits) }

// headBlob is the live repo's blob of rel at HEAD and its content; empty when HEAD has none or there is no repo.
func (r *Runner) headBlob(ctx context.Context, rel string) (blob string, data []byte, err error) {
	return r.blobAt(ctx, "HEAD", rel)
}

func (r *Runner) blobAt(ctx context.Context, commit, rel string) (blob string, data []byte, err error) {
	if !r.hasLocalRepo() {
		return "", nil, nil
	}

	blob, err = proc.Git(ctx, r.localDir(), "rev-parse", "--verify", "--quiet", commit+":"+rel)
	if err != nil {
		if proc.ExitCode(err) == 1 {
			return "", nil, nil
		}

		return "", nil, err
	}

	data, err = r.rawGit(ctx, r.localDir(), 0, "cat-file", "blob", blob)

	return blob, data, err
}

// localDiff is the patch from the old content (none for a new file) to data, both labelled `local/<rel>`; a new
// executable file shows its mode.
func (r *Runner) localDiff(ctx context.Context, rel string, exists, executable bool, old, data []byte) (string, error) {
	tmp, err := os.MkdirTemp("", "local-diff-")
	if err != nil {
		return "", fmt.Errorf("local diff: %w", err)
	}

	defer func() { _ = os.RemoveAll(tmp) }()

	from, to := os.DevNull, filepath.Join("b", localPrefix, filepath.FromSlash(rel))

	if exists {
		from = filepath.Join("a", localPrefix, filepath.FromSlash(rel))
		if werr := writeTemp(tmp, from, old, false); werr != nil {
			return "", werr
		}
	}

	if werr := writeTemp(tmp, to, data, executable && !exists); werr != nil {
		return "", werr
	}

	out, err := r.rawGit(ctx, tmp, diffDiffers, "diff", "--no-index", "--no-color", "--no-ext-diff", "--no-prefix", "--", from, to)

	return string(out), err
}

func writeTemp(dir, rel string, data []byte, executable bool) error {
	p := filepath.Join(dir, rel)

	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return fmt.Errorf("local diff: %w", err)
	}

	if err := os.WriteFile(p, data, 0o600); err != nil { //nolint:gosec // p is under our own temp dir
		return fmt.Errorf("local diff: %w", err)
	}

	// Mode 0o644 is what git records for a plain file, so the patch shows no odd mode.
	mode := land.FileMode(executable)

	if err := os.Chmod(p, mode); err != nil {
		return fmt.Errorf("local diff: %w", err)
	}

	return nil
}

// rawGit is git's stdout untrimmed; exit status okExit counts as success.
func (r *Runner) rawGit(ctx context.Context, dir string, okExit int, args ...string) ([]byte, error) {
	return land.RawGit(ctx, r.tun.LocalGitTimeout, dir, okExit, args...)
}

func (r *Runner) localBasePath(id int64) string { return filepath.Join(r.ItemDir(id), "local-base") }

// recordLocalBase notes the live local repo's HEAD as the coder starts, the state it reads local/ files in.
func (r *Runner) recordLocalBase(ctx context.Context, id int64) error {
	head := ""

	if r.hasLocalRepo() {
		sha, err := proc.Git(ctx, r.localDir(), "rev-parse", "--verify", "--quiet", "HEAD")
		if err != nil && proc.ExitCode(err) != 1 {
			return err
		}

		head = sha
	}

	if err := os.MkdirAll(r.ItemDir(id), 0o755); err != nil {
		return fmt.Errorf("issue dir: %w", err)
	}

	if err := os.WriteFile(r.localBasePath(id), []byte(head), 0o600); err != nil {
		return fmt.Errorf("local base: %w", err)
	}

	return nil
}

// localBase is the live HEAD the coder read last, "" when none was noted.
func (r *Runner) localBase(id int64) string {
	b, err := os.ReadFile(r.localBasePath(id))
	if err != nil {
		return ""
	}

	return strings.TrimSpace(string(b))
}

// checkLocalLive refuses a land over a live local/ file that has an uncommitted edit or a commit since the coder read it.
func (r *Runner) checkLocalLive(ctx context.Context, id int64, edits []localEdit) error {
	base := r.localBase(id)

	var moved, dirty []string

	for k := range edits {
		e := &edits[k]

		if r.hasLocalRepo() {
			st, err := proc.Git(ctx, r.localDir(), "status", "--porcelain", "--", literal(e.Rel))
			if err != nil {
				return err
			}

			if st != "" {
				dirty = append(dirty, localPrefix+e.Rel)

				continue
			}
		}

		if base == "" {
			continue
		}

		was, _, err := r.blobAt(ctx, base, e.Rel)
		if err != nil {
			return err
		}

		if was != e.Blob {
			moved = append(moved, localPrefix+e.Rel)
		}
	}

	if len(dirty) > 0 {
		return &LocalDirtyError{Files: dirty}
	}

	if len(moved) > 0 {
		return &LocalMovedError{Files: moved}
	}

	return nil
}

// literal is rel as a git pathspec that matches only that path, whatever glob characters it holds.
func literal(rel string) string { return land.Literal(rel) }

// LandedLocalPatch is the local/ commits the issue's land made, "" for none.
func (r *Runner) LandedLocalPatch(ctx context.Context, id int64) (string, error) {
	return r.land.LandedLocalPatch(ctx, id)
}

// localChecks are the whitespace checks of the changed local/ files: the live file against the proposed one.
func (r *Runner) localChecks(id int64, edits []localEdit) ([]checks.Cmd, error) {
	var out []checks.Cmd

	for k := range edits {
		live := filepath.Join(r.localDir(), filepath.FromSlash(edits[k].Rel))

		if edits[k].Blob == "" {
			empty := filepath.Join(r.ItemDir(id), "empty")
			if err := os.MkdirAll(filepath.Dir(empty), 0o755); err != nil {
				return nil, fmt.Errorf("issue dir: %w", err)
			}

			if err := os.WriteFile(empty, nil, 0o600); err != nil {
				return nil, fmt.Errorf("empty file: %w", err)
			}

			live = empty
		}

		proposed := filepath.Join(r.proposedLocalDir(id), filepath.FromSlash(edits[k].Rel))
		out = append(out, checks.Cmd{Argv: []string{"git", "diff", "--no-index", "--check", live, proposed}, Pass: []int{diffDiffers}})
	}

	return out, nil
}
