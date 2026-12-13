// Package localfeatures is the contract of a local feature: a Go module local/features/NAME, a member of the build's
// go.work that imports only patrol/sdk, whose init registers a Factory.
package localfeatures

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"go.yaml.in/yaml/v3"

	"patrol/internal/features"
)

const (
	// Dir holds, under the patrol root, the sources of the local features whose rows have no path.
	Dir = "local/features"

	homePrefix = "~/"
	enableKey  = "enable"
	pathKey    = "path"
	allowKey   = "allow"
)

// ErrRow is a local feature the config refuses.
var ErrRow = errors.New("local feature")

type (
	// Row is a local feature as config.yml names it: its root key, enable, its path as written, the capabilities it is
	// allowed and its own keys.
	Row struct {
		Enable  bool
		Name    string
		Path    string
		Allow   []features.Capability
		Options map[string]any
	}

	// Host is what a Factory may use of patrol; DB is nil and Hold a no-op while the config is checked. A Hold why keeps it not ready.
	Host interface {
		features.Host
		Root() string
		Hold(why string)
	}

	// Pace is how often a job runs and how long a run may last.
	Pace struct{ Every, Timeout time.Duration }

	// Feature is what a Factory returns: the manifest entry, the module with its runs set in process and the pace of
	// each job by job id.
	Feature struct {
		Entry  features.Feature
		Module features.Module
		Paces  map[string]Pace
	}

	// Factory makes the feature from its row's options, or refuses them.
	Factory func(opts *yaml.Node, host Host) (*Feature, error)
)

// ReadRows are the local features the config.yml at file sets, sorted by name: each root key with enable that Check
// accepts. A missing file has none.
func ReadRows(file string, builtin []string) ([]Row, error) {
	data, err := os.ReadFile(file)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}

	if err != nil {
		return nil, fmt.Errorf("local features: %w", err)
	}

	var doc map[string]map[string]any
	if err = yaml.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("local features of %s: %w", file, err)
	}

	var rows []Row

	for _, name := range slices.Sorted(maps.Keys(doc)) {
		if _, set := doc[name][enableKey]; !set {
			continue
		}

		if row := readRow(name, doc[name]); row.Check(builtin) == nil {
			rows = append(rows, row)
		}
	}

	return rows, nil
}

func readRow(name string, sec map[string]any) Row {
	enable, _ := sec[enableKey].(bool)
	row := Row{Enable: enable, Name: name}

	if p := sec[pathKey]; p != nil {
		row.Path = fmt.Sprint(p)
	}

	if allow, ok := sec[allowKey].([]any); ok {
		for _, c := range allow {
			row.Allow = append(row.Allow, features.Capability(fmt.Sprint(c)))
		}
	}

	for k, v := range sec {
		if slices.Contains(commonKeys(), k) {
			continue
		}

		if row.Options == nil {
			row.Options = map[string]any{}
		}

		row.Options[k] = v
	}

	return row
}

// commonKeys are the keys of a local feature's section that are no option of it.
func commonKeys() []string {
	return []string{enableKey, pathKey, "needs", "live", "ready", "power", "what", "icon", allowKey, "jobs", "checks"}
}

// External says the source is outside Dir.
func (r *Row) External() bool { return r.Path != "" }

// Source is the feature's source dir: the row's path with ~/ expanded, else Dir/NAME under root.
func (r *Row) Source(root string) string {
	if !r.External() {
		return filepath.Join(root, filepath.FromSlash(Dir), r.Name)
	}

	if rest, ok := strings.CutPrefix(r.Path, homePrefix); ok {
		home, _ := os.UserHomeDir()

		return filepath.Join(home, rest)
	}

	return filepath.Clean(r.Path)
}

// Node is the row's options as a YAML mapping node.
func (r *Row) Node() (*yaml.Node, error) {
	var n yaml.Node

	if err := n.Encode(r.Options); err != nil {
		return nil, fmt.Errorf("%w %s: options: %w", ErrRow, r.Name, err)
	}

	return &n, nil
}

// Check refuses a name that is no lowercase word, a name of builtin and a path that is neither absolute nor under ~/ or
// that holds a .. element.
func (r *Row) Check(builtin []string) error {
	if !features.ValidLocalName(r.Name) {
		return fmt.Errorf("%w: %q is no lowercase word", ErrRow, r.Name)
	}

	if slices.Contains(builtin, r.Name) {
		return fmt.Errorf("%w: %q is a built-in feature", ErrRow, r.Name)
	}

	if !r.External() {
		return nil
	}

	if !filepath.IsAbs(r.Path) && !strings.HasPrefix(r.Path, homePrefix) || slices.Contains(strings.Split(r.Path, "/"), "..") {
		return fmt.Errorf("%w: %s: path %q must be absolute or under ~/, with no .. in it", ErrRow, r.Name, r.Path)
	}

	return nil
}

// CheckRows refuses a row Check refuses and a name listed twice, enabled or not.
func CheckRows(rows []Row, builtin []string) error {
	seen := map[string]bool{}

	for i := range rows {
		if err := rows[i].Check(builtin); err != nil {
			return err
		}

		if seen[rows[i].Name] {
			return fmt.Errorf("%w: %q is listed twice", ErrRow, rows[i].Name)
		}

		seen[rows[i].Name] = true
	}

	return nil
}

//nolint:gochecknoglobals // the site contract: local features register from init and zz_local.go marks features off
var (
	mu        sync.Mutex
	factories = map[string]Factory{}
	off       = map[string]string{}
)

// Register adds a feature's factory; a feature calls it from its init. It panics on a name registered twice.
func Register(name string, f Factory) {
	mu.Lock()
	defer mu.Unlock()

	if _, dup := factories[name]; dup {
		panic(fmt.Sprintf("localfeatures: %s registered twice", name))
	}

	factories[name] = f
}

// Registered are the factories by feature name.
func Registered() map[string]Factory {
	mu.Lock()
	defer mu.Unlock()

	return maps.Clone(factories)
}

// MarkOff records why a feature the build tried is not in the binary; the generated zz_local.go calls it.
func MarkOff(name, why string) {
	mu.Lock()
	defer mu.Unlock()

	off[name] = why
}

// Off are the whys of the features left out of the build, by name.
func Off() map[string]string {
	mu.Lock()
	defer mu.Unlock()

	return maps.Clone(off)
}
