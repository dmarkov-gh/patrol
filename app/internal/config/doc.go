package config

import (
	"encoding"
	"reflect"
	"slices"
	"strings"
	"time"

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
	Optional    bool   // an example may leave it out
	Live        bool   // the field is tagged live:"true": an edit acts without a reload
	Kind        Kind   // of a number, duration or bool value, else 0
	Zero        string // what 0 means for the key, "" when it takes no 0: the field's zero tag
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

		k := keyOf(name, f.Type, f.Tag.Get("doc"), inEntry)
		k.Zero = f.Tag.Get("zero")

		if f.Tag.Get("secret") == trueValue {
			k.Kind, k.Keys, k.Zero = 0, nil, ""
		}

		k.Live = f.Tag.Get("live") == trueValue

		out = append(out, k)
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
	default:
		k.Kind = kindOf(t)
	}

	return k
}

// kindOf is the kind of a leaf of type t.
func kindOf(t reflect.Type) Kind {
	if t == reflect.TypeFor[time.Duration]() {
		return KindDuration
	}

	switch k := t.Kind(); {
	case k == reflect.Bool:
		return KindBool
	case k >= reflect.Int && k <= reflect.Uint64:
		return KindInt
	case k == reflect.Float32 || k == reflect.Float64:
		return KindFloat
	}

	return 0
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
func Shape(k *Key) string {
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
func Doc(root *Key, path string) string {
	k, _ := at(root, path)

	return k.Doc
}

// Live says an edit of the row key path under root acts without a reload; an entry with no key of its own, or a map of
// none, is live when one of its keys is.
func Live(root *Key, path string) bool {
	k, ok := at(root, path)

	return ok && (k.Live || k.Entry && slices.ContainsFunc(k.Keys, func(c Key) bool { return c.Live }))
}

// at is the key the row key path names under root, a map's own for the name of its entry; ok is false for none.
func at(root *Key, path string) (k Key, ok bool) {
	cur, name := *root, root.Entry && !root.List

	for seg := range strings.SplitSeq(path, ".") {
		field, _, _ := strings.Cut(seg, "[")

		switch {
		case field == "":
		case name:
			name = false
		case len(cur.Keys) == 0:
			return cur, true
		default:
			i := slices.IndexFunc(cur.Keys, func(k Key) bool { return k.Name == field })
			if i < 0 {
				return Key{}, false
			}

			cur = cur.Keys[i]
			name = cur.Entry && !cur.List
		}
	}

	return cur, true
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
