package cli

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"patrol/internal/proc"
	"patrol/internal/tracker"
)

var errNoPackage = errors.New("no such package")

// listedPackage is what goDeps asks `go list -json` for.
//
//nolint:tagliatelle // go list's keys
type listedPackage struct {
	ImportPath      string   `json:"ImportPath"`
	Dir             string   `json:"Dir"`
	EmbedFiles      []string `json:"EmbedFiles"`
	TestEmbedFiles  []string `json:"TestEmbedFiles"`
	XTestEmbedFiles []string `json:"XTestEmbedFiles"`
	Module          *struct {
		Dir  string `json:"Dir"`
		Main bool   `json:"Main"`
	} `json:"Module"`
}

// goDeps is the main module's packages that pkg's tests depend on, pkg among them, and pkg's full import path; pkg is
// a full import path or a `./` dir under app/.
func goDeps(ctx context.Context, root, pkg string) (full string, deps []tracker.DepPackage, err error) {
	caches, err := proc.HostCacheVars(proc.BuildCaches)
	if err != nil {
		return "", nil, fmt.Errorf("deps of %s: %w", pkg, err)
	}

	env := append(append(os.Environ(), "GOWORK=off"), caches...)

	out, err := proc.OutputEnv(ctx, env, "go", goListArgs(root, pkg)...)
	if err != nil {
		return "", nil, fmt.Errorf("deps of %s: %w", pkg, err)
	}

	return parseDeps(out, pkg)
}

func goListArgs(root, pkg string) []string {
	return []string{"list", "-C", filepath.Join(root, "app"), proc.TestTags, "-deps", "-test",
		"-json=ImportPath,Dir,Module,EmbedFiles,TestEmbedFiles,XTestEmbedFiles", pkg}
}

// parseDeps is goDeps on the output of go list.
func parseDeps(out []byte, pkg string) (full string, deps []tracker.DepPackage, err error) {
	listed, err := mainPackages(out)
	if err != nil {
		return "", nil, fmt.Errorf("deps of %s: %w", pkg, err)
	}

	name := strings.TrimPrefix(pkg, "./")

	for _, p := range slices.Sorted(maps.Keys(listed)) {
		if p == name || strings.HasSuffix(p, "/"+name) {
			full = p

			break
		}
	}

	if full == "" {
		return "", nil, fmt.Errorf("%w: %s", errNoPackage, pkg)
	}

	// The asked package's external test package shares its dir.
	delete(listed, full+"_test")

	for _, path := range slices.Sorted(maps.Keys(listed)) {
		p := listed[path]

		dir, err := filepath.Rel(filepath.Dir(p.Module.Dir), p.Dir)
		if err != nil {
			return "", nil, fmt.Errorf("deps of %s: %w", pkg, err)
		}

		embeds := p.EmbedFiles
		if path == full {
			embeds = slices.Concat(embeds, p.TestEmbedFiles, p.XTestEmbedFiles)
		}

		d := tracker.DepPackage{Pkg: path, Dir: filepath.ToSlash(dir)}
		for _, f := range embeds {
			d.Embeds = append(d.Embeds, d.Dir+"/"+filepath.ToSlash(f))
		}

		deps = append(deps, d)
	}

	return full, deps, nil
}

// mainPackages is the main module's packages of a `go list -deps -test -json` output by import path, test variants
// folded into their package and the test binary left out.
func mainPackages(out []byte) (map[string]*listedPackage, error) {
	listed := map[string]*listedPackage{}

	for dec := json.NewDecoder(bytes.NewReader(out)); ; {
		var p listedPackage

		err := dec.Decode(&p)
		if errors.Is(err, io.EOF) {
			return listed, nil
		}

		if err != nil {
			return nil, fmt.Errorf("go list: %w", err)
		}

		path, _, _ := strings.Cut(p.ImportPath, " [")
		if p.Module == nil || !p.Module.Main || strings.HasSuffix(path, ".test") {
			continue
		}

		if have := listed[path]; have != nil {
			p.EmbedFiles = union(have.EmbedFiles, p.EmbedFiles)
			p.TestEmbedFiles = union(have.TestEmbedFiles, p.TestEmbedFiles)
			p.XTestEmbedFiles = union(have.XTestEmbedFiles, p.XTestEmbedFiles)
		}

		listed[path] = &p
	}
}

func union(a, b []string) []string {
	return slices.Compact(slices.Sorted(slices.Values(slices.Concat(a, b))))
}

// stepFiles is each step's changed files: those it recorded, else those of the commits its item or batch members
// landed as, else unknown.
func stepFiles(ctx context.Context, s *tracker.Store, root string, steps []tracker.Step) ([]tracker.StepFiles, error) {
	out := make([]tracker.StepFiles, len(steps))

	for i := range steps {
		o := &steps[i].Output
		if len(o.Changed) > 0 {
			out[i] = tracker.StepFiles{Files: o.Changed, Source: tracker.FilesRecorded}

			continue
		}

		ids := []int64{steps[i].Item}
		if o.Batch != nil {
			ids = o.Batch.Members
		}

		files, ok, err := landedFiles(ctx, s, root, ids)
		if err != nil {
			return nil, err
		}

		if ok {
			out[i] = tracker.StepFiles{Files: files, Source: tracker.FilesLanded}
		}
	}

	return out, nil
}

// landedFiles is the union of the files of the commits the items landed as; false when any has none git can read.
func landedFiles(ctx context.Context, s *tracker.Store, root string, ids []int64) (files []string, ok bool, err error) {
	for _, id := range ids {
		item, err := s.Get(ctx, id)
		if errors.Is(err, tracker.ErrNoItem) {
			return nil, false, nil
		}

		if err != nil {
			return nil, false, fmt.Errorf("landed files: %w", err)
		}

		if item.SHA == "" {
			return nil, false, nil
		}

		out, err := proc.Git(ctx, root, "diff-tree", "--no-commit-id", "--name-only", "--no-renames", "-r", "-z", "--root", item.SHA)
		if err != nil {
			if ctx.Err() != nil {
				return nil, false, fmt.Errorf("landed files: %w", err)
			}

			return nil, false, nil
		}

		files = union(files, strings.FieldsFunc(out, func(r rune) bool { return r == 0 }))
	}

	return files, len(ids) > 0, nil
}

// triggerReport ranks pkg's test deps over steps and returns pkg's full import path.
func triggerReport(ctx context.Context, s *tracker.Store, root, pkg string, steps []tracker.Step) (string, *tracker.TriggerReport, error) {
	full, deps, err := goDeps(ctx, root, pkg)
	if err != nil {
		return "", nil, err
	}

	files, err := stepFiles(ctx, s, root, steps)
	if err != nil {
		return "", nil, err
	}

	r, err := tracker.RankTriggers(steps, full, files, deps)
	if err != nil {
		return "", nil, fmt.Errorf("triggers of %s: %w", full, err)
	}

	return full, &r, nil
}

func triggerText(l *tracker.TriggerLine) string {
	list := func(v []string) string { return cmp.Or(strings.Join(v, " "), "none") }

	reran := "reran: no"
	if l.Reran {
		reran = "reran: yes"
	}

	return fmt.Sprintf("    changed: %s; files: %s; %s; triggers: %s",
		list(l.Changed), cmp.Or(l.Source, unknownLabel), reran, list(l.Triggers))
}

func printTriggers(w io.Writer, pkg string, r *tracker.TriggerReport) {
	_, _ = fmt.Fprintf(w, "\n%s reran in %d of %d steps; own change %d, unexplained %d, unknown files %d\n",
		pkg, r.Reran, r.Steps, r.Own, r.Unexplained, r.Unknown)
	_, _ = fmt.Fprintln(w, "reruns each dep triggered:")

	if len(r.Ranks) == 0 {
		_, _ = fmt.Fprintln(w, "  no data yet")
	}

	for _, k := range r.Ranks {
		_, _ = fmt.Fprintf(w, "  %d %s\n", k.Count, k.Pkg)
	}
}
