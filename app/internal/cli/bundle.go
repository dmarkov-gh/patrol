package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"time"

	"patrol/internal/paths"
	"patrol/internal/patrol"
)

var errBundleMap = errors.New("chunk map")

// BundleCmd is `patrol bundle`.
type BundleCmd struct {
	Entry BundleEntryCmd `cmd:"" help:"prints the modules the page's entry loads statically, grouped by chunk, from the last build of DIR; read-only"`
}

// BundleEntryCmd is `patrol bundle entry`.
type BundleEntryCmd struct {
	From string `placeholder:"DIR" help:"the checkout whose last build is read (default: main's last build in the build tree)"`
}

type bundleChunk struct {
	File    string   `json:"file"`
	IsEntry bool     `json:"isEntry"` //nolint:tagliatelle // the bundler's name
	Imports []string `json:"imports"`
	Modules []string `json:"modules"`
}

// Run prints each chunk the entry reaches by static imports, its modules under it.
func (c *BundleEntryCmd) Run(k *Ctx) error {
	dir := c.From
	if dir == "" {
		dir = patrol.BuildTreeDir(filepath.Join(k.Root, paths.WorkDir))
	}

	dir, err := filepath.Abs(dir)
	if err != nil {
		return fmt.Errorf("bundle entry: %w", err)
	}

	return printEntry(os.Stdout, os.Stderr, dir)
}

func printEntry(out, warn io.Writer, dir string) error {
	chunks, built, err := readChunkMap(filepath.Join(dir, "app", "internal", "web", "dist", "chunks.json"))
	if err == nil {
		chunks, err = entryClosure(chunks)
	}

	if err != nil {
		return fmt.Errorf("bundle entry: %w; run `make ui-bundle` in %s", err, dir)
	}

	stale, err := newerThan(filepath.Join(dir, "ui", "src"), built)
	if err != nil {
		return fmt.Errorf("bundle entry: %w", err)
	}

	if stale {
		fmt.Fprintf(warn, "warning: the chunk map is older than ui/src; run `make ui-bundle` in %s\n", dir)
	}

	for _, chunk := range chunks {
		fmt.Fprintln(out, chunk.File)

		for _, m := range slices.Sorted(slices.Values(chunk.Modules)) {
			fmt.Fprintln(out, "  "+m)
		}
	}

	return nil
}

// readChunkMap reads the map the build's chunk-map plugin writes, and when it was written.
func readChunkMap(path string) ([]bundleChunk, time.Time, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, time.Time{}, fmt.Errorf("%w: %w", errBundleMap, err)
	}

	data, err := os.ReadFile(path)
	if err != nil {
		return nil, time.Time{}, fmt.Errorf("%w: %w", errBundleMap, err)
	}

	var chunks []bundleChunk
	if err = json.Unmarshal(data, &chunks); err != nil {
		return nil, time.Time{}, fmt.Errorf("%w %s: %w", errBundleMap, path, err)
	}

	return chunks, info.ModTime(), nil
}

// entryClosure is the entry chunks and every chunk they import statically, breadth first, each once.
func entryClosure(chunks []bundleChunk) ([]bundleChunk, error) {
	byFile := make(map[string]bundleChunk, len(chunks))

	var queue []string

	for _, c := range chunks {
		byFile[c.File] = c

		if c.IsEntry {
			queue = append(queue, c.File)
		}
	}

	if len(queue) == 0 {
		return nil, fmt.Errorf("%w: no entry chunk", errBundleMap)
	}

	var out []bundleChunk

	seen := map[string]bool{}

	for i := 0; i < len(queue); i++ {
		file := queue[i]
		if seen[file] {
			continue
		}

		seen[file] = true

		c, ok := byFile[file]
		if !ok {
			return nil, fmt.Errorf("%w: imported chunk %s is not in it", errBundleMap, file)
		}

		out = append(out, c)
		queue = append(queue, c.Imports...)
	}

	return out, nil
}

// newerThan says whether a file under dir changed after t; a missing dir has none.
func newerThan(dir string, t time.Time) (bool, error) {
	newer := false

	err := filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}

		info, err := d.Info()
		if err != nil {
			return fmt.Errorf("stat: %w", err)
		}

		if info.ModTime().After(t) {
			newer = true

			return fs.SkipAll
		}

		return nil
	})
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return false, fmt.Errorf("walk %s: %w", dir, err)
	}

	return newer, nil
}
