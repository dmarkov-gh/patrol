package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"

	"patrol/internal/web"
)

// PreviewSelfDiff is `preview selfdiff`.
type PreviewSelfDiff struct {
	Only   bool     `help:"compare only the ROUTE arguments, not the built-in list"`
	Routes []string `arg:"" optional:"" placeholder:"ROUTE" help:"more routes, each starting with ? or #/"`
}

// Run compares a fixture page it serves itself with itself, as `preview diff` does.
func (c *PreviewSelfDiff) Run(k *Ctx) error {
	if !hasFixtures {
		return runSelfInFixtureBin(k.Root)
	}

	page, err := pageAddr(k.Parser)
	if err != nil {
		return err
	}

	return c.selfCompare(k.Context, k.Root, page, k.Page, os.Stdout)
}

func (c *PreviewSelfDiff) selfCompare(ctx context.Context, root, page string, ui fs.FS, out io.Writer) error {
	diff := PreviewDiff{Only: c.Only, Routes: c.Routes}
	if _, err := diff.routes(); err != nil {
		return err
	}

	return withFixtures(ctx, root, ui, func(pageURL string) error {
		diff.Before, diff.After = pageURL, pageURL

		return diff.compare(ctx, page, out)
	})
}

// PreviewSelfShift is `preview selfshift`.
type PreviewSelfShift struct {
	Routes []string `arg:"" placeholder:"ROUTE" help:"routes to read, each starting with ? or #/"`
}

// Run reads a fixture page it serves itself, as `preview shift` does.
func (c *PreviewSelfShift) Run(k *Ctx) error {
	if !hasFixtures {
		return runSelfInFixtureBin(k.Root)
	}

	page, err := pageAddr(k.Parser)
	if err != nil {
		return err
	}

	return c.selfRead(k.Context, k.Root, page, k.Page, os.Stdout)
}

func (c *PreviewSelfShift) selfRead(ctx context.Context, root, page string, ui fs.FS, out io.Writer) error {
	return withFixtures(ctx, root, ui, func(pageURL string) error {
		return (&PreviewShift{Page: pageURL, Routes: c.Routes}).read(ctx, page, out)
	})
}

// withFixtures serves the fixture page on a free loopback port while use runs.
func withFixtures(ctx context.Context, root string, ui fs.FS, use func(pageURL string) error) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	ln, err := (&net.ListenConfig{}).Listen(ctx, "tcp", "127.0.0.1:0")
	if err != nil {
		return fmt.Errorf("preview: listen: %w", err)
	}

	view, desk, err := fixtureBoard()
	if err != nil {
		return errors.Join(err, ln.Close())
	}

	// web.New keeps port 0 as the page's port and URL.
	srv, err := previewServer(root, &web.Config{Addr: ln.Addr().String(), Open: true, Page: ui}, view, desk)
	if err != nil {
		return errors.Join(err, ln.Close())
	}

	served := make(chan error, 1)

	go func() { served <- srv.Serve(ctx, ln) }()

	err = use(srv.DashboardURL())

	cancel()

	return errors.Join(err, <-served)
}
