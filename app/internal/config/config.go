// Package config decodes sections of patrol's YAML config.
package config

import (
	"bytes"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

var (
	ErrNotFound = errors.New("config section not found")
	ErrNoParser = errors.New("config parser is nil")
	// ErrUnknownKey is a key no field decodes.
	ErrUnknownKey = errors.New("unknown key")
)

// Parser fills target from the section at path, keys joined by ":" as in "release:rollout".
type Parser interface {
	Parse(target any, path string) error
}

// YAML is a Parser over one document; Strict refuses a key without a struct field.
type YAML struct {
	Data   []byte
	Strict bool
	Path   string // the file Data was read from, "" for none
}

func (y *YAML) Parse(target any, path string) error {
	var doc yaml.Node

	if err := yaml.Unmarshal(y.Data, &doc); err != nil {
		return fmt.Errorf("config: %w", err)
	}

	node, err := sectionNode(&doc, path)
	if err != nil {
		return fmt.Errorf("config %s: %w", path, err)
	}

	if y.Strict {
		if err = unknownKey(node, reflect.TypeOf(target), strings.ReplaceAll(path, ":", ".")); err != nil {
			return fmt.Errorf("config %s: %w", path, err)
		}
	}

	if err = decode(node, target, y.Strict); err != nil {
		return fmt.Errorf("config %s: %w", path, err)
	}

	return nil
}

// sectionNode is the node at path, a mapping or a list; the whole document for "".
func sectionNode(doc *yaml.Node, path string) (*yaml.Node, error) {
	if path == "" {
		return doc, nil
	}

	if doc.Kind == 0 {
		return nil, ErrNotFound
	}

	node, err := find(doc, strings.Split(path, ":"))
	if err != nil {
		return nil, err
	}

	if node.Kind == yaml.ScalarNode && node.Tag == "!!null" {
		return nil, ErrNotFound
	}

	if node.Kind != yaml.MappingNode && node.Kind != yaml.SequenceNode {
		return nil, errors.New("not a mapping or a list")
	}

	return node, nil
}

// decode goes through a Decoder when strict: yaml.Node.Decode cannot refuse unknown keys.
func decode(node *yaml.Node, target any, strict bool) error {
	if !strict {
		if err := node.Decode(target); err != nil {
			return fmt.Errorf("decode: %w", err)
		}

		return nil
	}

	data, err := yaml.Marshal(node)
	if err != nil {
		return fmt.Errorf("encode: %w", err)
	}

	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)

	if err = dec.Decode(target); err != nil {
		return fmt.Errorf("decode strict: %w", err)
	}

	return nil
}

func find(node *yaml.Node, keys []string) (*yaml.Node, error) {
	if node.Kind == yaml.DocumentNode && len(node.Content) == 1 {
		node = node.Content[0]
	}

	for _, key := range keys {
		if node.Kind != yaml.MappingNode {
			return nil, fmt.Errorf("%s: parent is not a mapping", key)
		}

		var next *yaml.Node

		for i := 0; i+1 < len(node.Content) && next == nil; i += 2 {
			if k := node.Content[i]; k.Kind == yaml.ScalarNode && k.Value == key {
				next = node.Content[i+1]
			}
		}

		if next == nil {
			return nil, ErrNotFound
		}

		node = next
	}

	return node, nil
}

// ReadOptional parses the section at path into cfg, then validates it; an absent section keeps the defaults.
func ReadOptional[T any](p Parser, path string, cfg *T) (*T, error) {
	return read(p, path, cfg, true)
}

// ParseSection is ReadOptional for a section declared as any: a pointer to its feature's Section.
func ParseSection(p Parser, name string, cfg any) error { return readAny(p, name, cfg, true) }

// Roots are the root keys of the document of p.
func Roots(p Parser) []string {
	y, ok := p.(*YAML)
	if !ok {
		return nil
	}

	var m map[string]yaml.Node
	if yaml.Unmarshal(y.Data, &m) != nil {
		return nil
	}

	return slices.Sorted(maps.Keys(m))
}

// FeatureKeys is the section of the feature name as a mapping, ErrNotFound while the file has none.
func FeatureKeys(p Parser, name string) (map[string]any, error) {
	if p == nil {
		return nil, ErrNoParser
	}

	set := map[string]any{}
	err := p.Parse(&set, name)

	return set, err
}

func read[T any](p Parser, path string, cfg *T, optional bool) (*T, error) {
	if err := readAny(p, path, cfg, optional); err != nil {
		return nil, err
	}

	return cfg, nil
}

func readAny(p Parser, path string, cfg any, optional bool) error {
	if p == nil {
		return ErrNoParser
	}

	if err := p.Parse(cfg, path); err != nil && (!optional || !errors.Is(err, ErrNotFound)) {
		return err
	}

	if c, ok := cfg.(interface{ Initialize() error }); ok {
		if err := c.Initialize(); err != nil {
			return fmt.Errorf("config %s: initialize: %w", path, err)
		}
	}

	if c, ok := cfg.(interface{ Validate() error }); ok {
		if err := c.Validate(); err != nil {
			return fmt.Errorf("config %s: %w", path, err)
		}
	}

	return nil
}

// unknownKey names the first mapping key of node that t has no field for, by its full key path.
func unknownKey(node *yaml.Node, t reflect.Type, path string) error {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}

	switch {
	case t.Kind() == reflect.Struct && node.Kind == yaml.MappingNode:
		return structKeys(node, t, path)
	case t.Kind() == reflect.Map && node.Kind == yaml.MappingNode,
		(t.Kind() == reflect.Slice || t.Kind() == reflect.Array) && node.Kind == yaml.SequenceNode:
		return elemKeys(node, t.Elem(), path)
	}

	return nil
}

// elemKeys checks the values of a mapping or the items of a list against elem.
func elemKeys(node *yaml.Node, elem reflect.Type, path string) error {
	if node.Kind == yaml.SequenceNode {
		for i, n := range node.Content {
			if err := unknownKey(n, elem, fmt.Sprintf("%s[%d]", path, i)); err != nil {
				return err
			}
		}

		return nil
	}

	for i := 0; i+1 < len(node.Content); i += 2 {
		if err := unknownKey(node.Content[i+1], elem, join(path, node.Content[i].Value)); err != nil {
			return err
		}
	}

	return nil
}

func structKeys(node *yaml.Node, t reflect.Type, path string) error {
	for i := 0; i+1 < len(node.Content); i += 2 {
		k := node.Content[i].Value

		ft, ok := field(t, k)
		if !ok {
			return fmt.Errorf("%w %s", ErrUnknownKey, join(path, k))
		}

		if err := unknownKey(node.Content[i+1], ft, join(path, k)); err != nil {
			return err
		}
	}

	return nil
}

// field is the type of t's field yaml decodes key into, inline fields included.
func field(t reflect.Type, key string) (reflect.Type, bool) {
	for f := range t.Fields() {
		name, opts, _ := strings.Cut(f.Tag.Get("yaml"), ",")

		if strings.Contains(opts, "inline") {
			if f.Type.Kind() == reflect.Map {
				return f.Type.Elem(), true
			}

			if ft, ok := field(f.Type, key); ok {
				return ft, true
			}

			continue
		}

		if name == "-" || !f.IsExported() {
			continue
		}

		if name == "" {
			name = strings.ToLower(f.Name)
		}

		if name == key {
			return f.Type, true
		}
	}

	return nil, false
}

func join(path, key string) string {
	if path == "" {
		return key
	}

	return path + "." + key
}
