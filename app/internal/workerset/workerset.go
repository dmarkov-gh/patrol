// Package workerset renders .claude/worker/settings.json for one checkout, with local/claude/worker.json merged over it.
package workerset

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"

	"patrol/internal/paths"
)

var ErrRender = errors.New("worker settings")

// safeRoot goes unquoted into hook commands and permission rules.
var safeRoot = regexp.MustCompile(`^/[A-Za-z0-9._/+@-]*$`)

// SafeRoot reports whether root may go unquoted into hook commands and permission rules.
func SafeRoot(root string) bool { return safeRoot.MatchString(root) }

// localAllowed lists the only keys local/claude/worker.json may add to; each holds a list.
func localAllowed() []string {
	return []string{
		"permissions.allow", "permissions.deny", "permissions.ask",
		"sandbox.network.allowedDomains", "sandbox.excludedCommands",
		"sandbox.filesystem.denyRead", "sandbox.filesystem.denyWrite",
	}
}

// Render fills the {{ROOT}}, {{ROOT_PARENT}} and {{REPOS}} placeholders of the template, then merges
// local/claude/worker.json when withLocal and it exists.
func Render(root, repos string, withLocal bool) ([]byte, error) {
	return render(root, repos, withLocal, nil)
}

// render is Render with a non-nil plugins laid over the document as `enabledPlugins`.
func render(root, repos string, withLocal bool, plugins map[string]bool) ([]byte, error) {
	if !SafeRoot(root) {
		return nil, fmt.Errorf("%w: root %q has characters outside [A-Za-z0-9._/+@_-]", ErrRender, root)
	}

	tmpl, err := os.ReadFile(filepath.Join(root, ".claude", "worker", "settings.json"))
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrRender, err)
	}

	quoted, err := json.Marshal(repos)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrRender, err)
	}

	text := strings.NewReplacer(
		"{{ROOT_PARENT}}", filepath.Dir(root), "{{ROOT}}", root, "{{REPOS}}", string(quoted[1:len(quoted)-1]),
	).Replace(string(tmpl))

	if strings.Contains(text, "{{") {
		return nil, fmt.Errorf("%w: unfilled placeholder in .claude/worker/settings.json", ErrRender)
	}

	doc, err := decode([]byte(text))
	if err != nil {
		return nil, fmt.Errorf("%w: .claude/worker/settings.json: %w", ErrRender, err)
	}

	if withLocal {
		if doc, err = mergeLocal(root, doc); err != nil {
			return nil, err
		}
	}

	if plugins != nil {
		doc = merge(doc, map[string]any{"enabledPlugins": anyMap(plugins)})
	}

	var out bytes.Buffer

	enc := json.NewEncoder(&out)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)

	if err := enc.Encode(doc); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrRender, err)
	}

	return out.Bytes(), nil
}

func anyMap(m map[string]bool) map[string]any {
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = v
	}

	return out
}

// mergeLocal lays local/claude/worker.json, when it exists, over doc.
func mergeLocal(root string, doc any) (any, error) {
	extra, err := os.ReadFile(filepath.Join(root, paths.LocalDir, "claude", "worker.json"))
	if errors.Is(err, fs.ErrNotExist) {
		return doc, nil
	}

	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrRender, err)
	}

	over, err := decode(extra)
	if err != nil {
		return nil, fmt.Errorf("%w: worker.json: %w", ErrRender, err)
	}

	if err := checkLocal(over, ""); err != nil {
		return nil, fmt.Errorf("%w: worker.json: %w", ErrRender, err)
	}

	return merge(doc, over), nil
}

// roleRe is the shape of a role that may name a file under bin/.
var roleRe = regexp.MustCompile(`^[a-z0-9-]+$`)

// Write renders for a session, plugins as in render, and replaces bin/worker-settings-<role>.json; it returns that path.
func Write(root, repos, role string, plugins map[string]bool) (string, error) {
	if !roleRe.MatchString(role) {
		return "", fmt.Errorf("%w: role %q has characters outside [a-z0-9-]", ErrRender, role)
	}

	data, err := render(root, repos, true, plugins)
	if err != nil {
		return "", err
	}

	dir := filepath.Join(root, "bin")
	if merr := os.MkdirAll(dir, 0o755); merr != nil {
		return "", fmt.Errorf("%w: %w", ErrRender, merr)
	}

	name := "worker-settings-" + role + ".json"

	tmp, err := os.CreateTemp(dir, name+".tmp-*")
	if err != nil {
		return "", fmt.Errorf("%w: %w", ErrRender, err)
	}

	defer os.Remove(tmp.Name())

	_, err = tmp.Write(data)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}

	if err != nil {
		return "", fmt.Errorf("%w: %w", ErrRender, err)
	}

	dst := filepath.Join(dir, name)
	if err := os.Rename(tmp.Name(), dst); err != nil {
		return "", fmt.Errorf("%w: %w", ErrRender, err)
	}

	return dst, nil
}

func decode(data []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()

	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, fmt.Errorf("decode: %w", err)
	}

	return v, nil
}

var errLocalKey = errors.New("key not allowed")

// checkLocal fails on the first key of v outside localAllowed, or an allowed one that is not a list.
func checkLocal(v any, path string) error {
	m, ok := v.(map[string]any)
	if !ok {
		return fmt.Errorf("%w: %q is not an object", errLocalKey, path)
	}

	for k, x := range m {
		full := k
		if path != "" {
			full = path + "." + k
		}

		if slices.Contains(localAllowed(), full) {
			if _, ok := x.([]any); !ok {
				return fmt.Errorf("%w: %q is not a list", errLocalKey, full)
			}

			continue
		}

		if !slices.ContainsFunc(localAllowed(), func(a string) bool { return strings.HasPrefix(a, full+".") }) {
			return fmt.Errorf("%w: %q", errLocalKey, full)
		}

		if err := checkLocal(x, full); err != nil {
			return err
		}
	}

	return nil
}

// merge lays over on base: maps recurse, null is skipped, lists append what is missing, a different kind over a
// map or list is ignored, anything else replaces.
func merge(base, over any) any {
	switch {
	case base == nil:
		return over
	case over == nil:
		return base
	}

	switch b := base.(type) {
	case map[string]any:
		o, ok := over.(map[string]any)
		if !ok {
			return base
		}

		return mergeMap(b, o)
	case []any:
		o, ok := over.([]any)
		if !ok {
			return base
		}

		return mergeList(b, o)
	}

	return over
}

func mergeMap(b, o map[string]any) map[string]any {
	for k, v := range o {
		if v != nil {
			b[k] = merge(b[k], v)
		}
	}

	return b
}

func mergeList(b, o []any) []any {
	for _, v := range o {
		if !containsValue(b, v) {
			b = append(b, v)
		}
	}

	return b
}

func containsValue(list []any, v any) bool {
	for _, x := range list {
		if reflect.DeepEqual(x, v) {
			return true
		}
	}

	return false
}
