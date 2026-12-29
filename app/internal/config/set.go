package config

import (
	"bytes"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"
)

// ErrEdit is a config.yml patrol cannot change in one key.
var ErrEdit = errors.New("cannot edit the key in config.yml")

const nullTag = "!!null"

// SetValue is data with key set to the number, duration or bool value and every other byte kept: its scalar is replaced,
// or the lines of an absent key are added. A value already there returns data as it is. A 0 or 0s is written as it is:
// the caller checks the key takes it.
func SetValue(data []byte, key, value string) ([]byte, error) {
	if zero := strings.TrimSpace(value); zero == zeroValue || zero == zeroDuration {
		return set(data, key, zero)
	}

	value, err := Scalar(value)
	if err != nil {
		return nil, err
	}

	return set(data, key, value)
}

// SetEntry is SetValue for a key of a map entry: an entry the file lacks also gets the built-in values, which the
// file's entry would replace.
func SetEntry(data []byte, key, value string, builtin map[string]string) ([]byte, error) {
	at := strings.LastIndexByte(key, '.')
	if at < 0 || len(builtin) == 0 || holds(data, key[:at]) {
		return SetValue(data, key, value)
	}

	out, err := SetValue(data, key, value)

	for _, name := range slices.Sorted(maps.Keys(builtin)) {
		if err != nil || name == key[at+1:] {
			continue
		}

		out, err = set(out, key[:at+1]+name, builtin[name])
	}

	return out, err
}

// EntryDefaults are the scalar values section holds in its map entry at the dotted path entry, nil for no such entry.
func EntryDefaults(section any, entry string) map[string]string {
	var doc yaml.Node
	if doc.Encode(section) != nil {
		return nil
	}

	n, ok := nodeAt(&doc, entry)
	if !ok || n.Kind != yaml.MappingNode {
		return nil
	}

	out := map[string]string{}

	for i := 0; i+1 < len(n.Content); i += 2 {
		if v := n.Content[i+1]; v.Kind == yaml.ScalarNode && v.Tag != nullTag {
			out[n.Content[i].Value] = v.Value
		}
	}

	return out
}

// nodeAt is the node at the dotted path under the mapping n.
func nodeAt(n *yaml.Node, path string) (*yaml.Node, bool) {
	for name := range strings.SplitSeq(path, ".") {
		if _, n = entry(n, name); n == nil {
			return nil, false
		}
	}

	return n, true
}

// holds says data writes a value, not null, at path.
func holds(data []byte, path string) bool {
	var doc yaml.Node
	if yaml.Unmarshal(data, &doc) != nil || len(doc.Content) == 0 {
		return false
	}

	n, ok := nodeAt(doc.Content[0], path)

	return ok && (n.Kind != yaml.ScalarNode || n.Tag != nullTag)
}

func set(data []byte, key, value string) ([]byte, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrEdit, err)
	}

	path := strings.Split(key, ".")

	var (
		out []byte
		err error
	)

	switch {
	case len(doc.Content) == 0:
		out = insertLines(data, len(data), lines(path, value, 0))
	case doc.Content[0].Kind != yaml.MappingNode:
		return nil, fmt.Errorf("%w: it holds no mapping", ErrEdit)
	default:
		if out, err = setAt(data, doc.Content[0], path, key, value); err != nil {
			return nil, err
		}
	}

	if bytes.Equal(out, data) {
		return data, nil
	}

	return out, onlyKeyChanged(data, out, path, value)
}

// setAt walks path down the mapping n of data and edits the bytes where it ends or first misses.
func setAt(data []byte, n *yaml.Node, path []string, key, value string) ([]byte, error) {
	var owner *yaml.Node // the key node of n

	for i, name := range path {
		if err := noAnchor(n, key); err != nil {
			return nil, err
		}

		if n.Kind == yaml.ScalarNode && n.Tag == nullTag && n.Value == "" && owner != nil {
			return addUnder(data, owner, path[i:], value)
		}

		if n.Kind != yaml.MappingNode {
			return nil, fmt.Errorf("%w: %s is under a value that is no mapping", ErrEdit, key)
		}

		k, v := entry(n, name)
		if k == nil {
			return addTo(data, n, path[i:], value)
		}

		owner, n = k, v
	}

	return replace(data, n, key, value)
}

// noAnchor refuses a node on the path of key that another place of the file shares.
func noAnchor(n *yaml.Node, key string) error {
	if n.Anchor != "" || n.Kind == yaml.AliasNode {
		return fmt.Errorf("%w: an anchor or alias on the path of %s", ErrEdit, key)
	}

	return nil
}

func entry(n *yaml.Node, name string) (key, value *yaml.Node) {
	for i := 0; i+1 < len(n.Content); i += 2 {
		if n.Content[i].Value == name {
			return n.Content[i], n.Content[i+1]
		}
	}

	return nil, nil
}

// offset is the byte offset of the node's line and column, which count from 1 in characters.
func offset(data []byte, n *yaml.Node) int {
	at := 0

	for range n.Line - 1 {
		i := bytes.IndexByte(data[at:], '\n')
		if i < 0 {
			return len(data)
		}

		at += i + 1
	}

	for range n.Column - 1 {
		if at >= len(data) {
			break
		}

		_, size := utf8.DecodeRune(data[at:])
		at += size
	}

	return at
}

func splice(data []byte, from, to int, with string) []byte {
	return slices.Concat(data[:from], []byte(with), data[to:])
}

func replace(data []byte, n *yaml.Node, key, value string) ([]byte, error) {
	from, to, err := scalarAt(data, n, key)
	if err != nil {
		return nil, err
	}

	if was, err := Scalar(n.Value); err == nil && was == value {
		return data, nil
	}

	return splice(data, from, to, value), nil
}

// scalarAt is where data holds the value n of key, which must be a scalar on one line.
func scalarAt(data []byte, n *yaml.Node, key string) (from, to int, err error) {
	if n.Kind != yaml.ScalarNode || n.Anchor != "" || n.Value == "" {
		return 0, 0, fmt.Errorf("%w: %s is no plain value", ErrEdit, key)
	}

	token := n.Value

	switch n.Style {
	case 0:
	case yaml.DoubleQuotedStyle:
		token = `"` + token + `"`
	case yaml.SingleQuotedStyle:
		token = "'" + token + "'"
	case yaml.TaggedStyle, yaml.LiteralStyle, yaml.FoldedStyle, yaml.FlowStyle:
		return 0, 0, fmt.Errorf("%w: %s is written in a style patrol does not edit", ErrEdit, key)
	default:
		return 0, 0, fmt.Errorf("%w: %s is written in a style patrol does not edit", ErrEdit, key)
	}

	at := offset(data, n)
	if !bytes.HasPrefix(data[at:], []byte(token)) {
		return 0, 0, fmt.Errorf("%w: %s is not on one line as written", ErrEdit, key)
	}

	return at, at + len(token), nil
}

// lines are the block lines of path ending in value, the first at indent.
func lines(path []string, value string, indent int) string {
	var b strings.Builder

	for i, name := range path {
		b.WriteString(strings.Repeat(" ", indent+2*i) + name + ":")

		if i == len(path)-1 {
			b.WriteString(" " + value)
		}

		b.WriteString("\n")
	}

	return b.String()
}

// inline is path ending in value as one flow entry.
func inline(path []string, value string) string {
	out := path[len(path)-1] + ": " + value
	for _, name := range slices.Backward(path[:len(path)-1]) {
		out = name + ": {" + out + "}"
	}

	return out
}

// addUnder adds path below the key node whose value is empty.
func addUnder(data []byte, key *yaml.Node, path []string, value string) ([]byte, error) {
	at := lineEnd(data, offset(data, key))

	return insertLines(data, at, lines(path, value, key.Column+1)), nil
}

// addTo adds path to the mapping n, which lacks its first name.
func addTo(data []byte, n *yaml.Node, path []string, value string) ([]byte, error) {
	if n.Style&yaml.FlowStyle != 0 {
		return addFlow(data, offset(data, n), inline(path, value))
	}

	if len(n.Content) == 0 {
		return nil, fmt.Errorf("%w: an empty block mapping", ErrEdit)
	}

	indent := n.Content[0].Column - 1
	start := offset(data, n.Content[0])
	end := lineEnd(data, start)

	for at := end; at < len(data); at = lineEnd(data, at) {
		line := string(data[at:lineEnd(data, at)])
		text := strings.TrimLeft(line, " ")

		if strings.TrimSpace(text) == "" || strings.HasPrefix(text, "#") {
			continue
		}

		if len(line)-len(text) < indent {
			break
		}

		end = lineEnd(data, at)
	}

	return insertLines(data, end, lines(path, value, indent)), nil
}

// lineEnd is the offset after the newline of the line holding at.
func lineEnd(data []byte, at int) int {
	if i := bytes.IndexByte(data[at:], '\n'); i >= 0 {
		return at + i + 1
	}

	return len(data)
}

func insertLines(data []byte, at int, text string) []byte {
	if at > 0 && data[at-1] != '\n' {
		text = "\n" + text
	}

	return splice(data, at, at, text)
}

// addFlow adds entry after the last one of the flow mapping opening at from.
func addFlow(data []byte, from int, entry string) ([]byte, error) {
	depth, last := 0, from
	prev := byte(0)

	for i := from; i < len(data); i++ {
		c := data[i]

		switch {
		case c == ' ' || c == '\t' || c == '\r' || c == '\n':
			continue
		case c == '#' && (data[i-1] == ' ' || data[i-1] == '\t' || data[i-1] == '\n'):
			i = lineEnd(data, i) - 1

			continue
		case (c == '"' || c == '\'') && strings.IndexByte("{[,:", prev) >= 0:
			i = quoteEnd(data, i)
		case c == '{' || c == '[':
			depth++
		case c == '}' || c == ']':
			depth--
		}

		if depth == 0 {
			switch data[last] {
			case '{':
			case ',':
				entry = " " + entry
			default:
				entry = ", " + entry
			}

			return splice(data, last+1, last+1, entry), nil
		}

		last, prev = min(i, len(data)-1), c
	}

	return nil, fmt.Errorf("%w: a flow mapping without its end", ErrEdit)
}

// quoteEnd is the offset of the quote closing the one at i.
func quoteEnd(data []byte, i int) int {
	q := data[i]

	for j := i + 1; j < len(data); j++ {
		switch {
		case q == '"' && data[j] == '\\':
			j++
		case q == '\'' && data[j] == q && j+1 < len(data) && data[j+1] == q:
			j++
		case data[j] == q:
			return j
		}
	}

	return len(data)
}

// onlyKeyChanged refuses new when it differs from old in anything but the key at path holding value.
func onlyKeyChanged(old, cur []byte, path []string, value string) error {
	var now map[string]any

	var v any

	was := map[string]any{} // a document of comments decodes into nothing

	err := errors.Join(yaml.Unmarshal(old, &was), yaml.Unmarshal(cur, &now), yaml.Unmarshal([]byte(value), &v))
	if err != nil {
		return fmt.Errorf("%w: %w", ErrEdit, err)
	}

	m := was
	for _, name := range path[:len(path)-1] {
		child, ok := m[name].(map[string]any)
		if !ok {
			child = map[string]any{}
			m[name] = child
		}

		m = child
	}

	m[path[len(path)-1]] = v

	if !reflect.DeepEqual(was, now) {
		return fmt.Errorf("%w: something besides %s would change", ErrEdit, strings.Join(path, "."))
	}

	return nil
}
