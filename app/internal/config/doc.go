package config

import (
	"encoding"
	"reflect"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

// Section is a top-level config key and the Go type its value decodes into.
type Section struct {
	Name string
	Type reflect.Type
}

// Key is a config key the code reads: its description from the field's doc tag, and the keys under it.
// A map or list of structs is an Entry whose Keys are those of one element.
type Key struct {
	Name, Doc   string
	Keys        []Key
	Entry, List bool
	Optional    bool // an example may leave it out
}

// Key is the section as a key without a description.
func (s Section) Key() Key { return keyOf(s.Name, s.Type, "", false) }

// Keys are the keys of struct type t in declaration order; inline fields are flattened, `-` and unexported fields skipped.
func Keys(t reflect.Type) []Key { return keysIn(t, false) }

// keysIn: inEntry says t is an entry's element, where a struct with a doc and fields without one is a leaf.
func keysIn(t reflect.Type, inEntry bool) []Key {
	t = deref(t)
	if t.Kind() != reflect.Struct || marshals(t) {
		return nil
	}

	var out []Key

	for f := range t.Fields() {
		name, opts, _ := strings.Cut(f.Tag.Get("yaml"), ",")
		if name == "-" || !f.IsExported() {
			continue
		}

		if strings.Contains(opts, "inline") {
			out = append(out, keysIn(f.Type, inEntry)...)

			continue
		}

		if name == "" {
			name = strings.ToLower(f.Name)
		}

		out = append(out, keyOf(name, f.Type, f.Tag.Get("doc"), inEntry))
	}

	return out
}

func keyOf(name string, t reflect.Type, doc string, inEntry bool) Key {
	k := Key{Name: name, Doc: doc}

	t = deref(t)

	switch {
	case marshals(t):
	case t.Kind() == reflect.Struct:
		k.Keys = keysIn(t, inEntry)
		if inEntry && doc != "" && !slices.ContainsFunc(k.Keys, func(c Key) bool { return c.Doc != "" }) {
			k.Keys = nil
		}
	case t.Kind() == reflect.Map || t.Kind() == reflect.Slice:
		if e := deref(t.Elem()); e.Kind() == reflect.Struct && !marshals(e) {
			k.Entry, k.List, k.Keys = true, t.Kind() == reflect.Slice, keysIn(e, true)
		}
	}

	return k
}

func deref(t reflect.Type) reflect.Type {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}

	return t
}

// marshals says the type encodes itself, so yaml shows it as one value.
func marshals(t reflect.Type) bool {
	p, ym, tm := reflect.PointerTo(t), reflect.TypeFor[yaml.Marshaler](), reflect.TypeFor[encoding.TextMarshaler]()

	return t.Implements(ym) || p.Implements(ym) || t.Implements(tm) || p.Implements(tm)
}

// Shape is the entry form of a map or list key: the names of its entry's keys.
func Shape(k Key) string {
	names := make([]string, len(k.Keys))
	for i, c := range k.Keys {
		names[i] = c.Name
	}

	body := "{" + strings.Join(names, ", ") + "}"
	if k.List {
		return "- " + body
	}

	return "NAME: " + body
}

// Doc is the description of the row key path under root, a section's key; a map entry's name and a list index
// step over to the entry, and a key under a leaf has the leaf's.
func Doc(root Key, path string) string {
	cur, doc, name := root, "", root.Entry && !root.List

	for seg := range strings.SplitSeq(path, ".") {
		field, _, _ := strings.Cut(seg, "[")

		switch {
		case field == "":
		case name:
			name = false
		case len(cur.Keys) == 0:
			return doc
		default:
			i := slices.IndexFunc(cur.Keys, func(k Key) bool { return k.Name == field })
			if i < 0 {
				return ""
			}

			cur, doc = cur.Keys[i], cur.Keys[i].Doc
			name = cur.Entry && !cur.List
		}
	}

	return doc
}

// Commented is data with every line that is neither blank nor a comment turned into a comment, so it holds no key.
func Commented(data []byte) []byte {
	lines := strings.Split(string(data), "\n")

	for i, l := range lines {
		if t := strings.TrimSpace(l); t != "" && !strings.HasPrefix(t, "#") {
			lines[i] = "# " + l
		}
	}

	return []byte(strings.Join(lines, "\n"))
}
