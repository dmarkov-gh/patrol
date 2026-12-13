package lane

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"patrol/internal/gate"
	"patrol/internal/proc"
)

// ResearchSource is the absolute folder of repo when it names `tasks/research/SLUG` or `_work/tasks/research/SLUG`.
func ResearchSource(work, repo string) (dir string, ok bool, err error) {
	rest, ok := strings.CutPrefix(strings.TrimPrefix(repo, "_work/"), "tasks/research/")
	if !ok {
		return "", false, nil
	}

	if !slug.MatchString(rest) {
		return "", true, fmt.Errorf("%w: %q is not a research slug", ErrUsage, rest)
	}

	return filepath.Join(work, "tasks", "research", rest), true, nil
}

// researchFile is one file of a research folder to copy.
type researchFile struct {
	path string
	exec bool
}

// ImportResearch copies the files under paths from the research folder src into dst, one `path size` line each; a refusal writes nothing.
func ImportResearch(g *gate.Config, src, dst string, paths []string) ([]string, error) {
	realSrc, err := filepath.EvalSymlinks(src)
	if err != nil {
		return nil, fmt.Errorf("%w: %s is unreadable: %w", ErrUsage, src, err)
	}

	realRoot, err := filepath.EvalSymlinks(filepath.Dir(src))
	if err != nil || realSrc != filepath.Join(realRoot, filepath.Base(src)) {
		return nil, fmt.Errorf("%w: %s leaves the research folder", ErrUsage, src)
	}

	var files []researchFile

	for _, p := range paths {
		got, gerr := listResearch(g, realSrc, p)
		if gerr != nil {
			return nil, gerr
		}

		for _, f := range got {
			if !slices.ContainsFunc(files, func(x researchFile) bool { return x.path == f.path }) {
				files = append(files, f)
			}
		}
	}

	for _, f := range files {
		if cerr := checkImportTarget(dst, f.path); cerr != nil {
			return nil, cerr
		}
	}

	return writeResearch(realSrc, dst, files)
}

// writeResearch copies the checked files of the resolved research folder src into dst and returns their `path size` lines.
func writeResearch(src, dst string, files []researchFile) ([]string, error) {
	root, err := openRealRoot(filepath.Dir(src))
	if err != nil {
		return nil, err
	}

	defer func() { _ = root.Close() }()

	lines := make([]string, 0, len(files))

	for _, f := range files {
		data, _, err := laneReadFile(root, filepath.Base(src)+"/"+f.path)
		if err != nil {
			return lines, err
		}

		if werr := writeBytes(dst, f.path, data, f.exec); werr != nil {
			return lines, werr
		}

		lines = append(lines, fmt.Sprintf("%s %d", f.path, len(data)))
	}

	return lines, nil
}

// listResearch lists the regular files under the folder-relative p, refusing a symlink or an escaping path.
func listResearch(g *gate.Config, root, p string) ([]researchFile, error) {
	cur, err := researchTarget(root, p)
	if err != nil {
		return nil, err
	}

	var files []researchFile

	err = filepath.WalkDir(cur, func(full string, d os.DirEntry, werr error) error {
		if werr != nil || d.IsDir() {
			return werr
		}

		f, ferr := researchEntry(g, root, full, d)
		if ferr == nil {
			files = append(files, f)
		}

		return ferr
	})
	if err != nil {
		return nil, fmt.Errorf("worktree: %w", err)
	}

	if len(files) == 0 {
		return nil, fmt.Errorf("%w: %s matches no file in %s", ErrUsage, p, root)
	}

	return files, nil
}

// researchTarget is the absolute path of the folder-relative p, none of whose components is a symlink.
func researchTarget(root, p string) (string, error) {
	rel := path.Clean(filepath.ToSlash(p))

	if p == "" || rel == "." || filepath.IsAbs(p) || !filepath.IsLocal(rel) {
		return "", fmt.Errorf("%w: %q is not a path inside the research folder", ErrUsage, p)
	}

	cur := root

	for c := range strings.SplitSeq(rel, "/") {
		cur = filepath.Join(cur, c)

		fi, err := os.Lstat(cur)
		if errors.Is(err, os.ErrNotExist) {
			return "", fmt.Errorf("%w: %s matches nothing in %s", ErrUsage, p, root)
		}

		if err != nil {
			return "", fmt.Errorf("worktree: %w", err)
		}

		if fi.Mode()&os.ModeSymlink != 0 {
			return "", fmt.Errorf("%w: %s is a symlink", ErrUsage, cur)
		}
	}

	return cur, nil
}

// researchEntry checks the file full below root and returns it, refusing a non-regular, .git or protected one.
func researchEntry(g *gate.Config, root, full string, d os.DirEntry) (researchFile, error) {
	fi, err := d.Info()
	if err != nil {
		return researchFile{}, fmt.Errorf("worktree: %w", err)
	}

	r, err := filepath.Rel(root, full)
	if err != nil {
		return researchFile{}, fmt.Errorf("worktree: %w", err)
	}

	name := filepath.ToSlash(r)

	if !fi.Mode().IsRegular() {
		return researchFile{}, fmt.Errorf("%w: %s is not a regular file", ErrUsage, name)
	}

	dotGit := func(c string) bool { return strings.EqualFold(c, ".git") }

	if g.ProtectedPath(name) || slices.ContainsFunc(strings.Split(name, "/"), dotGit) {
		return researchFile{}, fmt.Errorf("%w: %s is a protected path", ErrUsage, name)
	}

	return researchFile{path: name, exec: fi.Mode().Perm()&0o111 != 0}, nil
}

// importEntry is one blob of the source's HEAD to copy.
type importEntry struct {
	path, oid string
	exec      bool
}

// ImportFiles copies the files under paths from HEAD of src into dst, one `path size` line each; a refusal writes nothing.
func ImportFiles(ctx context.Context, g *gate.Config, src, dst string, paths []string) ([]string, error) {
	if err := checkImportSource(ctx, src, dst); err != nil {
		return nil, err
	}

	var entries []importEntry

	for _, p := range paths {
		got, err := listImport(ctx, g, src, p)
		if err != nil {
			return nil, err
		}

		for _, e := range got {
			if !slices.ContainsFunc(entries, func(x importEntry) bool { return x.path == e.path }) {
				entries = append(entries, e)
			}
		}
	}

	for _, e := range entries {
		if err := checkImportTarget(dst, e.path); err != nil {
			return nil, err
		}
	}

	lines := make([]string, 0, len(entries))

	for _, e := range entries {
		size, err := writeImport(ctx, src, dst, e)
		if err != nil {
			return lines, err
		}

		lines = append(lines, fmt.Sprintf("%s %d", e.path, size))
	}

	return lines, nil
}

// checkImportSource refuses a source that is not a plain checkout other than dst, on its default branch and clean.
func checkImportSource(ctx context.Context, src, dst string) error {
	if fi, err := os.Lstat(filepath.Join(src, ".git")); err != nil || !fi.IsDir() {
		return fmt.Errorf("%w: %s is not a plain checkout with its own .git directory", ErrUsage, src)
	}

	if resolved, err := filepath.EvalSymlinks(src); err != nil || resolved == dst {
		return fmt.Errorf("%w: %s is the worktree itself or unreadable", ErrUsage, src)
	}

	def, err := proc.Git(ctx, src, "symbolic-ref", "--short", "-q", "refs/remotes/origin/HEAD")
	if err != nil {
		return fmt.Errorf("%w: %s has no origin default branch", ErrUsage, src)
	}

	def = strings.TrimPrefix(def, "origin/")

	head, err := proc.Git(ctx, src, "symbolic-ref", "--short", "-q", "HEAD")
	if err != nil {
		head = "DETACHED"
	}

	if head != def {
		return fmt.Errorf("%w: %s is off default: %s (default %s)", ErrUsage, src, head, def)
	}

	status, err := proc.Git(ctx, src, "status", "--porcelain")
	if err != nil {
		return err
	}

	if status != "" {
		first, _, _ := strings.Cut(status, "\n")

		return fmt.Errorf("%w: %s is dirty: %s", ErrUsage, src, first)
	}

	return nil
}

// gitRaw runs git in src and returns its stdout untouched: proc.Git trims it, which a blob must not suffer.
func gitRaw(ctx context.Context, src string, args ...string) ([]byte, error) {
	if err := proc.CheckConfig(ctx, src); err != nil {
		return nil, fmt.Errorf("git config of %s: %w", src, err)
	}

	return proc.OutputEnv(ctx, slices.Concat(proc.GitEnviron(), proc.GitEnvFrom(ctx)), "git", proc.GitArgs(ctx, src, args...)...)
}

// listImport lists the regular blobs of HEAD under the checkout-relative p.
func listImport(ctx context.Context, g *gate.Config, src, p string) ([]importEntry, error) {
	rel := path.Clean(filepath.ToSlash(p))

	if p == "" || rel == "." || filepath.IsAbs(p) || !filepath.IsLocal(rel) {
		return nil, fmt.Errorf("%w: %q is not a path inside the checkout", ErrUsage, p)
	}

	out, err := gitRaw(ctx, src, "ls-tree", "-r", "-z", "HEAD", "--", ":(literal)"+rel)
	if err != nil {
		return nil, err
	}

	var entries []importEntry

	for rec := range strings.SplitSeq(string(out), "\x00") {
		if rec == "" {
			continue
		}

		e, eerr := importEntryOf(g, rec)
		if eerr != nil {
			return nil, eerr
		}

		entries = append(entries, e)
	}

	if len(entries) == 0 {
		return nil, fmt.Errorf("%w: %s matches nothing in HEAD of %s", ErrUsage, p, src)
	}

	return entries, nil
}

// importEntryOf reads one `<mode> SP <type> SP <oid> TAB <path>` record of ls-tree -z and refuses what is not a copyable file.
func importEntryOf(g *gate.Config, rec string) (importEntry, error) {
	meta, name, ok := strings.Cut(rec, "\t")
	f := strings.Fields(meta)

	if !ok || len(f) != 3 {
		return importEntry{}, fmt.Errorf("ls-tree: unreadable entry %q", rec)
	}

	if f[0] != "100644" && f[0] != "100755" {
		return importEntry{}, fmt.Errorf("%w: %s is mode %s (%s), only regular files are copied", ErrUsage, name, f[0], f[1])
	}

	dotGit := func(c string) bool { return strings.EqualFold(c, ".git") }

	if g.ProtectedPath(name) || slices.ContainsFunc(strings.Split(name, "/"), dotGit) {
		return importEntry{}, fmt.Errorf("%w: %s is a protected path", ErrUsage, name)
	}

	return importEntry{path: name, oid: f[2], exec: f[0] == "100755"}, nil
}

// checkImportTarget refuses a destination with a symlink among its existing components or a target that is no regular file.
func checkImportTarget(dst, rel string) error {
	cur := dst
	parts := strings.Split(rel, "/")

	for i, c := range parts {
		cur = filepath.Join(cur, c)

		fi, err := os.Lstat(cur)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}

		if err != nil {
			return fmt.Errorf("worktree: %w", err)
		}

		switch {
		case fi.Mode()&os.ModeSymlink != 0:
			return fmt.Errorf("%w: %s is a symlink in the worktree", ErrUsage, cur)
		case i < len(parts)-1 && !fi.IsDir():
			return fmt.Errorf("%w: %s is not a directory in the worktree", ErrUsage, cur)
		case i == len(parts)-1 && !fi.Mode().IsRegular():
			return fmt.Errorf("%w: %s is not a regular file in the worktree", ErrUsage, cur)
		}
	}

	return nil
}

const (
	modeFile os.FileMode = 0o644
	modeExec os.FileMode = 0o755
)

// writeImport writes one blob to its place in dst and returns its size.
func writeImport(ctx context.Context, src, dst string, e importEntry) (int, error) {
	data, err := gitRaw(ctx, src, "cat-file", "blob", e.oid)
	if err != nil {
		return 0, err
	}

	return len(data), writeBytes(dst, e.path, data, e.exec)
}

// writeBytes writes data to the worktree-relative rel in dst through a temp file.
func writeBytes(dst, rel string, data []byte, executable bool) error {
	root, err := openRealRoot(dst)
	if err != nil {
		return err
	}

	defer func() { _ = root.Close() }()

	return writeIn(root, rel, data, executable)
}

// writeIn is writeBytes below an open root.
func writeIn(root *os.Root, rel string, data []byte, executable bool) error {
	dir, err := laneParent(root, rel, true)
	if err != nil {
		return err
	}

	if dir != root {
		defer func() { _ = dir.Close() }()
	}

	mode := modeFile
	if executable {
		mode = modeExec
	}

	if err := fmtWrite(dir, path.Base(rel), data, mode); err != nil {
		return fmt.Errorf("worktree: %s: %w", rel, err)
	}

	return nil
}
