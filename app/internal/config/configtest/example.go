// Package configtest checks config.example.yml against the keys the code declares; only tests import it.
package configtest

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"

	"patrol/internal/config"
)

// ErrExample is a way the example config differs from the code.
var ErrExample = errors.New("example")

func problem(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrExample, fmt.Sprintf(format, args...))
}

// CheckExampleKeys reports every way the example differs from the code's keys: missing, extra, without a doc tag or a
// comment that starts with it, and a map or list key without its Shape line above it.
func CheckExampleKeys(data []byte, keys []config.Key) error {
	var doc yaml.Node

	if err := yaml.Unmarshal(data, &doc); err != nil {
		return fmt.Errorf("example: %w", err)
	}

	if len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
		return problem("not a mapping")
	}

	return errors.Join(checkMapping(nil, "", doc.Content[0], keys, true)...)
}

func checkMapping(errs []error, path string, n *yaml.Node, keys []config.Key, top bool) []error {
	got := make([]string, 0, len(n.Content))
	for i := 0; i+1 < len(n.Content); i += 2 {
		got = append(got, n.Content[i].Value)
	}

	want := make([]string, len(keys))
	for i, k := range keys {
		want[i] = k.Name

		if !k.Optional && !slices.Contains(got, k.Name) {
			errs = append(errs, problem("%s is missing", join(path, k.Name)))
		}
	}

	for _, name := range got {
		if !slices.Contains(want, name) {
			errs = append(errs, problem("%s is not read by the code", join(path, name)))
		}
	}

	for i := 0; i+1 < len(n.Content); i += 2 {
		j := slices.IndexFunc(keys, func(k config.Key) bool { return k.Name == n.Content[i].Value })
		if j >= 0 {
			errs = checkKey(errs, join(path, keys[j].Name), n.Content[i], n.Content[i+1], &keys[j], top)
		}
	}

	return errs
}

func checkKey(errs []error, path string, kn, vn *yaml.Node, k *config.Key, top bool) []error {
	if top {
		errs = checkDocs(errs, path, k.Keys)
	} else {
		errs = checkComment(errs, path, kn, vn, k)
	}

	switch {
	case k.Entry:
		if !hasShape(kn.HeadComment, config.Shape(k)) {
			errs = append(errs, problem("%s: no comment line above it starts with # %s", path, config.Shape(k)))
		}
	case len(k.Keys) > 0 && vn.Kind == yaml.MappingNode:
		errs = checkMapping(errs, path, vn, k.Keys, false)
	case len(k.Keys) > 0:
		errs = append(errs, problem("%s is not a mapping", path))
	}

	return errs
}

// checkDocs reports each key under keys, entries' too, that has no doc tag.
func checkDocs(errs []error, path string, keys []config.Key) []error {
	for _, k := range keys {
		if k.Doc == "" {
			errs = append(errs, problem("%s has no doc tag in code", join(path, k.Name)))
		}

		errs = checkDocs(errs, join(path, k.Name), k.Keys)
	}

	return errs
}

func checkComment(errs []error, path string, kn, vn *yaml.Node, k *config.Key) []error {
	if k.Doc == "" {
		return errs
	}

	c := kn.LineComment
	if c == "" {
		c = vn.LineComment
	}

	c = strings.TrimSpace(strings.TrimPrefix(c, "#"))

	switch {
	case c == "":
		errs = append(errs, problem("%s has no comment", path))
	case !strings.HasPrefix(c, k.Doc):
		errs = append(errs, problem("%s: its comment does not start with %q", path, k.Doc))
	}

	return errs
}

func hasShape(head, shape string) bool {
	return slices.ContainsFunc(strings.Split(head, "\n"), func(l string) bool { return strings.HasPrefix(l, "# "+shape) })
}

func join(path, key string) string {
	if path == "" {
		return key
	}

	return path + "." + key
}
