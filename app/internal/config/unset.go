package config

import (
	"errors"
	"fmt"
	"reflect"
	"strings"

	"go.yaml.in/yaml/v3"
)

// Unset is data without key and the parents its removal empties, every other byte kept, comment lines included. A map
// entry whose other keys hold just their built-in values, as SetEntry writes them, goes whole.
func Unset(data []byte, key string, builtin map[string]string) ([]byte, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrEdit, err)
	}

	path := strings.Split(key, ".")

	keys, maps, err := pathNodes(data, &doc, path, key)
	if err != nil {
		return nil, err
	}

	at := len(path) - 1
	if at > 0 && onlyBuiltin(maps[at], path[at], builtin) {
		at--
	}

	for at > 0 && len(maps[at].Content) == 2 {
		at--
	}

	if maps[at].Style&yaml.FlowStyle != 0 {
		return nil, fmt.Errorf("%w: %s stands in a flow mapping with other keys", ErrEdit, key)
	}

	gone := map[int]bool{}
	_, value := entry(maps[at], path[at])
	keyLines(keys[at], value, gone)

	out := dropLines(data, gone)

	return out, onlyPathGone(data, out, path[:at+1])
}

// pathNodes are the key node of each name of path and the mapping that holds it; the value of key is on one line.
func pathNodes(data []byte, doc *yaml.Node, path []string, key string) (keys, maps []*yaml.Node, err error) {
	if len(doc.Content) == 0 {
		return nil, nil, fmt.Errorf("%w: the file does not hold %s", ErrEdit, key)
	}

	n := doc.Content[0]

	for _, name := range path {
		err = noAnchor(n, key)
		if err != nil {
			return nil, nil, err
		}

		k, v := entry(n, name)
		if n.Kind != yaml.MappingNode || k == nil {
			return nil, nil, fmt.Errorf("%w: the file does not hold %s", ErrEdit, key)
		}

		keys, maps, n = append(keys, k), append(maps, n), v
	}

	_, _, err = scalarAt(data, n, key)

	return keys, maps, err
}

// onlyBuiltin says the keys of the map entry n besides name are the built-in ones, each at its built-in value.
func onlyBuiltin(n *yaml.Node, name string, builtin map[string]string) bool {
	want := len(builtin)
	if _, ok := builtin[name]; ok {
		want--
	}

	others := 0

	for i := 0; i+1 < len(n.Content); i += 2 {
		k, v := n.Content[i].Value, n.Content[i+1]
		if k == name {
			continue
		}

		if was, ok := builtin[k]; !ok || v.Kind != yaml.ScalarNode || v.Value != was {
			return false
		}

		others++
	}

	return others > 0 && others == want
}

// keyLines adds to gone the line of key and, under a block mapping, those of its keys.
func keyLines(key, value *yaml.Node, gone map[int]bool) {
	gone[key.Line] = true

	if value.Kind != yaml.MappingNode || value.Style&yaml.FlowStyle != 0 {
		return
	}

	for i := 0; i+1 < len(value.Content); i += 2 {
		keyLines(value.Content[i], value.Content[i+1], gone)
	}
}

// dropLines is data without the lines gone, which count from 1.
func dropLines(data []byte, gone map[int]bool) []byte {
	out := make([]byte, 0, len(data))

	for at, line := 0, 1; at < len(data); line++ {
		end := lineEnd(data, at)
		if !gone[line] {
			out = append(out, data[at:end]...)
		}

		at = end
	}

	return out
}

// onlyPathGone refuses cur when it differs from old in anything but the missing value at path.
func onlyPathGone(old, cur []byte, path []string) error {
	was, now := map[string]any{}, map[string]any{}

	if err := errors.Join(yaml.Unmarshal(old, &was), yaml.Unmarshal(cur, &now)); err != nil {
		return fmt.Errorf("%w: %w", ErrEdit, err)
	}

	m := was

	for _, name := range path[:len(path)-1] {
		child, ok := m[name].(map[string]any)
		if !ok {
			return fmt.Errorf("%w: %s is under a value that is no mapping", ErrEdit, strings.Join(path, "."))
		}

		m = child
	}

	delete(m, path[len(path)-1])

	if len(was)+len(now) > 0 && !reflect.DeepEqual(was, now) {
		return fmt.Errorf("%w: something besides %s would change", ErrEdit, strings.Join(path, "."))
	}

	return nil
}

// ByHand tells which line of config.yml to write for key, or to remove with no value.
func ByHand(key, value string) string {
	at := strings.LastIndexByte(key, '.')

	line, under := key[at+1:], ""
	if at > 0 {
		under = " under " + key[:at]
	}

	if value == "" {
		return "remove by hand" + under + ": `" + line + "`"
	}

	return "write by hand" + under + ": `" + line + ": " + value + "`"
}
