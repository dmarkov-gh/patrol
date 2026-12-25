package patrol

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"patrol/internal/preview"
	build "patrol/internal/version"
)

var errNoBuildRev = errors.New("preview binary: this build names no commit")

func (p *Patrol) runningRev() string {
	if p.buildRev != "" {
		return p.buildRev
	}

	rev, _ := build.Base()

	return rev
}

// previewBinary is the root's binary with the preview's fixtures, of the running build's commit and not HEAD, as a dump
// it serves must fit its types; a missing or other one is built first.
func (p *Patrol) previewBinary(ctx context.Context) (string, error) {
	rev := p.runningRev()
	if rev == "" {
		return "", errNoBuildRev
	}

	bin := preview.FixtureBin(p.paths.Root)
	if builtFrom(bin, rev) {
		return bin, nil
	}

	p.buildMu.Lock()
	defer p.buildMu.Unlock()

	return p.buildFixture(ctx, bin, rev)
}

// baseBinary is the fixture binary of rev that serves main's page beside a lane's; the caller holds buildMu.
func (p *Patrol) baseBinary(ctx context.Context, rev string) (string, error) {
	return p.buildFixture(ctx, preview.BaseBin(p.paths.Root), rev)
}

// landedBaseBinary is the fixture binary of rev that serves the page before a land; the caller holds buildMu.
func (p *Patrol) landedBaseBinary(ctx context.Context, rev string) (string, error) {
	return p.buildFixture(ctx, preview.LandedBaseBin(p.paths.Root), rev)
}

// buildFixture builds rev to bin unless bin is of rev already; the caller holds buildMu.
func (p *Patrol) buildFixture(ctx context.Context, bin, rev string) (string, error) {
	if builtFrom(bin, rev) {
		return bin, nil
	}

	bctx, cancel := context.WithTimeout(ctx, p.cfg.BuildTimeout)
	defer cancel()

	if err := p.buildPreviewBinary(bctx, bin, rev); err != nil {
		return "", fmt.Errorf("preview binary of %s: %w", shortRev(rev), err)
	}

	return bin, nil
}

func builtFrom(bin, rev string) bool {
	got, err := build.FileBase(bin)

	return err == nil && got == rev
}

// buildPreviewBinary builds rev with the fixtures in the build tree and renames it to bin; the caller holds buildMu.
func (p *Patrol) buildPreviewBinary(ctx context.Context, bin, rev string) error {
	tree, err := p.buildTree(ctx, rev)
	if err != nil {
		return err
	}

	if serr := p.buildSources(ctx, tree); serr != nil {
		return serr
	}

	tmp := bin + ".tmp"
	defer func() { _ = os.Remove(tmp) }()

	if gerr := goTree(ctx, tree, preview.FixtureBuildArgs(filepath.Join(tree, appDir), tmp)...); gerr != nil {
		return gerr
	}

	return os.Rename(tmp, bin) //nolint:wrapcheck // previewBinary wraps it
}

// warmPreviewBinary builds a due preview binary, which sessions and the user's `preview serve` never build themselves.
func (p *Patrol) warmPreviewBinary(ctx context.Context) {
	if p.runningRev() == "" {
		return
	}

	if _, err := p.previewBinary(ctx); err != nil && ctx.Err() == nil {
		p.board.Sayf("%v", err)
	}
}
