package config

import (
	"bytes"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

const (
	indent  = 2
	pairLen = 2 // a mapping holds its key and value nodes side by side
	tagMap  = "!!map"
)

var ErrMoved = errors.New("config keys moved")

// Moved maps the dotted old path of each renamed key to its new path; a key joins it when its field moves.
func Moved() map[string]string { return map[string]string{} }

// Pending is the old paths of moved that data still holds, sorted.
func Pending(data []byte, moved map[string]string) ([]string, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("config: %w", err)
	}

	var out []string

	for _, old := range slices.Sorted(maps.Keys(moved)) {
		if _, i := pair(&doc, old); i >= 0 {
			out = append(out, old)
		}
	}

	return out, nil
}

// CheckMoved refuses a document of y that still holds a key of moved, naming the command that rewrites it.
func CheckMoved(y *YAML, moved map[string]string) error {
	old, err := Pending(y.Data, moved)
	if err != nil || len(old) == 0 {
		return err
	}

	lines := make([]string, len(old))
	for i, k := range old {
		lines[i] = k + " is now " + moved[k]
	}

	return fmt.Errorf("%w: %s; run `scripts/patrol config migrate` for a proposal that rewrites them", ErrMoved, strings.Join(lines, ", "))
}

// Migrate is data with each key of moved at its new path, and the old paths it moved; comments stay with their key.
func Migrate(data []byte, moved map[string]string) (out []byte, done []string, err error) {
	var doc yaml.Node
	if err = yaml.Unmarshal(data, &doc); err != nil {
		return nil, nil, fmt.Errorf("config: %w", err)
	}

	for _, old := range slices.Sorted(maps.Keys(moved)) {
		parent, i := pair(&doc, old)
		if i < 0 {
			continue
		}

		key, val := parent.Content[i], parent.Content[i+1]
		parent.Content = slices.Delete(parent.Content, i, i+pairLen)

		if err = put(&doc, moved[old], key, val); err != nil {
			return nil, nil, fmt.Errorf("%w: %s to %s: %w", ErrMoved, old, moved[old], err)
		}

		done = append(done, old)
	}

	var buf bytes.Buffer

	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(indent)

	if err = errors.Join(enc.Encode(&doc), enc.Close()); err != nil {
		return nil, nil, fmt.Errorf("config: %w", err)
	}

	return buf.Bytes(), done, nil
}

// pair is the mapping holding the key at the dotted path and that key's index in its Content; -1 when absent.
func pair(doc *yaml.Node, path string) (parent *yaml.Node, i int) {
	node := root(doc)
	keys := strings.Split(path, ".")

	for n, k := range keys {
		if node.Kind != yaml.MappingNode {
			return nil, -1
		}

		i := index(node, k)
		if i < 0 {
			return nil, -1
		}

		if n == len(keys)-1 {
			return node, i
		}

		node = node.Content[i+1]
	}

	return nil, -1
}

// put places key and val at the dotted path, making the mappings above it.
func put(doc *yaml.Node, path string, key, val *yaml.Node) error {
	node := root(doc)
	keys := strings.Split(path, ".")

	if node.Kind != yaml.MappingNode {
		node.Kind, node.Tag, node.Content = yaml.MappingNode, tagMap, nil
	}

	for _, k := range keys[:len(keys)-1] {
		i := index(node, k)
		if i < 0 {
			node.Content = append(node.Content,
				&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: k},
				&yaml.Node{Kind: yaml.MappingNode, Tag: tagMap})
			i = len(node.Content) - pairLen
		}

		if node = node.Content[i+1]; node.Kind != yaml.MappingNode {
			return fmt.Errorf("%s is not a mapping", k)
		}
	}

	last := keys[len(keys)-1]
	if index(node, last) >= 0 {
		return fmt.Errorf("%s is already set", path)
	}

	key.Value = last
	node.Content = append(node.Content, key, val)

	return nil
}

func root(doc *yaml.Node) *yaml.Node {
	if doc.Kind == yaml.DocumentNode && len(doc.Content) == 1 {
		return doc.Content[0]
	}

	return doc
}

func index(m *yaml.Node, key string) int {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return i
		}
	}

	return -1
}
