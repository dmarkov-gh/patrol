package patrol

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"patrol/internal/checkout"
	"patrol/internal/localfeatures"
	"patrol/internal/proc"
	build "patrol/internal/version"
)

const buildDirMode = 0o750

// BuildTreeDir is the worktree of the root repo that start and reload build from, apart from the checkout the user edits.
func BuildTreeDir(work string) string { return filepath.Join(work, "issues", "build") }

func (p *Patrol) buildTreeDir() string { return BuildTreeDir(p.paths.Work) }

// hasGit tells dir holds its own .git; git -C on a dir without one would act on the _work repo around it.
func hasGit(dir string) bool {
	_, err := os.Lstat(filepath.Join(dir, ".git"))

	return err == nil
}

// buildTree brings the build tree to head with the root's config.yml and the local features' sources beside it; the
// caller holds buildMu.
func (p *Patrol) buildTree(ctx context.Context, head string) (dir string, err error) {
	dir = p.buildTreeDir()

	if !hasGit(dir) || resetTree(ctx, dir, head) != nil {
		err = p.addTree(ctx, dir, head)
	}

	if err == nil {
		err = mirrorFile(filepath.Join(p.paths.Root, "config.yml"), filepath.Join(dir, "config.yml"))
	}

	if err == nil {
		err = p.mirrorLocals(dir)
	}

	if err != nil {
		return "", fmt.Errorf("build tree: %w", err)
	}

	return dir, nil
}

// mirrorLocals mirrors the root's local/features and each enabled row's external source into local/features of tree; the
// rows are those of tree's config.yml, as p.cfg is the config of the last start.
func (p *Patrol) mirrorLocals(tree string) error {
	// A config that does not parse has no rows; the new binary's config check refuses it.
	rows, _ := localfeatures.ReadRows(filepath.Join(tree, "config.yml"), p.manifest.Names())

	dir := filepath.FromSlash(localfeatures.Dir)
	external := map[string]bool{}

	for i := range rows {
		if rows[i].External() {
			external[rows[i].Name] = true
		}
	}

	if err := mirrorTree(filepath.Join(p.paths.Root, dir), filepath.Join(tree, dir), external); err != nil {
		return err
	}

	for i := range rows {
		row := &rows[i]
		if !row.External() {
			continue
		}

		src, out := row.Source(p.paths.Root), filepath.Join(tree, dir, row.Name)

		var err error
		if fi, serr := os.Stat(src); row.Enable && serr == nil && fi.IsDir() {
			err = mirrorTree(src, out, nil)
		} else {
			err = removeAll(out)
		}

		if err != nil {
			return err
		}
	}

	return nil
}

// resetTree checks head out in dir and drops untracked files; ignored ones, the page's modules and dist, stay.
func resetTree(ctx context.Context, dir, head string) error {
	if _, err := proc.Git(ctx, dir, "checkout", "--detach", "--force", head); err != nil {
		return err
	}

	_, err := proc.Git(ctx, dir, "clean", "-fdq")

	return err
}

// addTree makes dir a fresh worktree at head, removing whatever was there.
func (p *Patrol) addTree(ctx context.Context, dir, head string) error {
	if err := os.RemoveAll(dir); err != nil {
		return fmt.Errorf("remove %s: %w", dir, err)
	}

	if err := checkout.Prune(ctx, p.paths.Root); err != nil {
		return err
	}

	if err := os.MkdirAll(filepath.Dir(dir), buildDirMode); err != nil {
		return fmt.Errorf("make %s: %w", dir, err)
	}

	return checkout.Add(ctx, p.paths.Root, dir, checkout.Detached, "", head)
}

// mirrorFile makes dst a regular copy of src with its mtime, writing only changed bytes; a missing src removes dst.
func mirrorFile(src, dst string) error {
	fi, err := os.Stat(src)
	if errors.Is(err, os.ErrNotExist) {
		return removeAll(dst)
	}

	if err != nil {
		return fmt.Errorf("mirror %s: %w", src, err)
	}

	return copyRegular(src, dst, fi)
}

func removeAll(paths ...string) error {
	for _, path := range paths {
		if err := os.RemoveAll(path); err != nil {
			return fmt.Errorf("mirror: %w", err)
		}
	}

	return nil
}

// copyRegular writes src's bytes to dst unless dst is a regular file holding them, then sets src's mtime.
func copyRegular(src, dst string, fi fs.FileInfo) error {
	data, err := os.ReadFile(src)
	if err != nil {
		return fmt.Errorf("mirror %s: %w", src, err)
	}

	perm := fi.Mode().Perm()

	cur, lerr := os.Lstat(dst)
	switch {
	case lerr != nil || !sameFile(dst, cur, data, perm):
		if werr := replaceFile(dst, cur, data, perm); werr != nil {
			return werr
		}
	case cur.ModTime().Equal(fi.ModTime()):
		return nil
	}

	if err = os.Chtimes(dst, fi.ModTime(), fi.ModTime()); err != nil {
		return fmt.Errorf("mirror %s: %w", dst, err)
	}

	return nil
}

// sameFile tells the file cur at dst is a regular file with data and perm.
func sameFile(dst string, cur fs.FileInfo, data []byte, perm fs.FileMode) bool {
	if !cur.Mode().IsRegular() || cur.Mode().Perm() != perm {
		return false
	}

	old, err := os.ReadFile(dst)

	return err == nil && bytes.Equal(old, data)
}

// replaceFile writes data to dst through a temp file; a link left at dst would write through into the root.
func replaceFile(dst string, cur fs.FileInfo, data []byte, perm fs.FileMode) error {
	var err error

	if cur != nil && !cur.Mode().IsRegular() {
		err = os.RemoveAll(dst)
	}

	if err == nil {
		err = os.MkdirAll(filepath.Dir(dst), buildDirMode)
	}

	var tmp *os.File

	if err == nil {
		tmp, err = os.CreateTemp(filepath.Dir(dst), ".mirror-*")
	}

	if err != nil {
		return fmt.Errorf("mirror %s: %w", dst, err)
	}

	defer os.Remove(tmp.Name())

	_, err = tmp.Write(data)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}

	if err == nil {
		err = os.Chmod(tmp.Name(), perm)
	}

	if err == nil {
		err = os.Rename(tmp.Name(), dst)
	}

	if err != nil {
		return fmt.Errorf("mirror %s: %w", dst, err)
	}

	return nil
}

// mirrorTree mirrors src to out, deleting what src lacks; the entries of src and out that skip names are left alone. A
// link at out or its parent is replaced, else the copy would write through it.
func mirrorTree(src, out string, skip map[string]bool) error {
	for _, dir := range []string{filepath.Dir(out), out} {
		if fi, err := os.Lstat(dir); err == nil && !fi.IsDir() {
			if err = os.Remove(dir); err != nil {
				return fmt.Errorf("mirror %s: %w", dir, err)
			}
		}
	}

	from, err := filepath.EvalSymlinks(src)
	if errors.Is(err, os.ErrNotExist) {
		if len(skip) == 0 {
			return removeAll(out)
		}

		return prune(out, map[string]bool{".": true}, skip)
	}

	if err != nil {
		return fmt.Errorf("mirror %s: %w", src, err)
	}

	keep, err := copyUnder(from, out, skip)
	if err != nil {
		return fmt.Errorf("mirror %s: %w", src, err)
	}

	return prune(out, keep, skip)
}

// skipped is what a walk returns for an entry it leaves alone.
func skipped(d fs.DirEntry) error {
	if d.IsDir() {
		return filepath.SkipDir
	}

	return nil
}

// copyUnder copies the regular files under from, .git, node_modules and the entries skip names left out, to out and
// returns the paths it covered, relative to from.
func copyUnder(from, out string, skip map[string]bool) (map[string]bool, error) {
	keep := map[string]bool{".": true}

	err := filepath.WalkDir(from, func(path string, d fs.DirEntry, werr error) error {
		if werr != nil {
			return werr
		}

		rel, _ := filepath.Rel(from, path)

		switch {
		case skip[rel]:
			return skipped(d)
		case d.IsDir() && (d.Name() == ".git" || d.Name() == "node_modules"):
			return filepath.SkipDir
		case d.IsDir():
			keep[rel] = true

			return nil
		case !d.Type().IsRegular():
			return nil
		}

		fi, err := d.Info()
		if err != nil {
			return fmt.Errorf("stat %s: %w", path, err)
		}

		keep[rel] = true

		return copyRegular(path, filepath.Join(out, rel), fi)
	})

	return keep, err //nolint:wrapcheck // mirrorTree wraps it
}

// prune removes what under dir neither keep nor skip names, by path relative to dir; it looks into no entry of skip.
func prune(dir string, keep, skip map[string]bool) error {
	var gone []string

	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, werr error) error {
		if werr != nil {
			return werr
		}

		rel, _ := filepath.Rel(dir, path)
		if skip[rel] {
			return skipped(d)
		}

		if keep[rel] && (d.IsDir() || d.Type().IsRegular()) {
			return nil
		}

		gone = append(gone, path)

		if d.IsDir() {
			return filepath.SkipDir
		}

		return nil
	})
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("mirror %s: %w", dir, err)
	}

	return removeAll(gone...)
}

// goTree runs go on the build tree's sources in the go.work localgen wrote there, else without one.
func goTree(ctx context.Context, tree string, args ...string) error {
	work := filepath.Join(tree, "go.work")
	if _, err := os.Stat(work); err != nil {
		work = wordOff
	}

	return proc.GoWork(ctx, work, args...)
}

// buildSources writes what the binary embeds beside the tree's sources: the go.work and zz_local.go of the local
// features, and the page.
func (p *Patrol) buildSources(ctx context.Context, tree string) error {
	if err := proc.Go(ctx, "run", "-C", filepath.Join(tree, appDir), "./cmd/localgen", tree); err != nil {
		return err
	}

	return p.previews.RefreshUI(ctx, tree)
}

// warmBuildTree makes a missing build tree at HEAD and builds it once to a discarded output, so the first reload finds
// the page's modules and a filled Go cache; it holds buildMu, never the main lock, and writes nothing under bin/.
func (p *Patrol) warmBuildTree(ctx context.Context) {
	if hasGit(p.buildTreeDir()) {
		return
	}

	p.buildMu.Lock()
	defer p.buildMu.Unlock()

	if hasGit(p.buildTreeDir()) {
		return
	}

	wctx, cancel := context.WithTimeout(ctx, p.cfg.WarmTimeout)
	defer cancel()

	if err := p.warm(wctx); err != nil && ctx.Err() == nil {
		p.board.Sayf("build tree warm failed: %v", err)
	}
}

func (p *Patrol) warm(ctx context.Context) error {
	head, err := proc.Git(ctx, p.paths.Root, "rev-parse", "HEAD")
	if err != nil {
		return err
	}

	tree, err := p.buildTree(ctx, strings.TrimSpace(head))
	if err != nil {
		return err
	}

	if err := p.buildSources(ctx, tree); err != nil {
		return err
	}

	return goTree(ctx, tree, "build", "-C", filepath.Join(tree, appDir), "-o", os.DevNull, "./cmd/patrol")
}

// sidebarSource is the checkout the sidebar is installed from: the build tree when it holds the running build's commit,
// else the root. The caller holds buildMu.
func (p *Patrol) sidebarSource(ctx context.Context) string {
	dir := p.buildTreeDir()

	if !hasGit(dir) {
		return p.paths.Root
	}

	rev := p.buildRev
	if rev == "" {
		rev, _ = build.Base()
	}

	head, err := proc.Git(ctx, dir, "rev-parse", "HEAD")
	if err != nil || rev == "" || strings.TrimSpace(head) != rev {
		return p.paths.Root
	}

	return dir
}
