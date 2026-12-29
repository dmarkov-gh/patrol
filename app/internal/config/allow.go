package config

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Kind is how a key's value parses.
type Kind uint8

// The kinds of value, the zero Kind for text and the like.
const (
	KindInt Kind = iota + 1
	KindFloat
	KindDuration
	KindBool
)

const (
	trueValue    = "true"
	zeroValue    = "0"
	zeroDuration = "0s" // yaml reads no duration from a bare 0
)

// AllowedKey is a dotted config.yml key the user edits on the page and an agent may recommend a value of, with its doc
// and the feature it belongs to.
type AllowedKey struct {
	Kind

	Key, Doc, Feature string
	Zero              string // Key.Zero
}

var (
	ErrNotAllowed = errors.New("not a key patrol takes a recommendation of")
	ErrValue      = errors.New("bad value")
)

// Settable are the number, duration and bool keys of the section s, the root keys of skip left out, a map only through
// entries, each a path such as steps.code.parallel. The security and remote sections have none.
func Settable(s Section, skip, entries []string) []AllowedKey {
	// What these two hold guards the Mac and the board from an agent.
	if s.Name == "security" || s.Name == "remote" {
		return nil
	}

	root := s.Key()

	var out []AllowedKey

	add := func(path string, k Key) {
		if k.Kind != 0 {
			out = append(out, AllowedKey{Kind: k.Kind, Key: s.Name + "." + path, Doc: k.Doc, Feature: s.Name, Zero: k.Zero})
		}
	}

	var walk func(prefix string, keys []Key)

	walk = func(prefix string, keys []Key) {
		for _, k := range keys {
			switch {
			case prefix == "" && slices.Contains(skip, k.Name), k.Entry:
			case k.Keys != nil:
				walk(prefix+k.Name+".", k.Keys)
			default:
				add(prefix+k.Name, k)
			}
		}
	}

	walk("", root.Keys)

	for _, path := range entries {
		if k, ok := entryKey(&root, path); ok {
			add(path, k)
		}
	}

	return out
}

// entryKey is the key of the map entry path MAP.NAME.LEAF under root.
func entryKey(root *Key, path string) (Key, bool) {
	parts := strings.Split(path, ".")
	cur := *root

	for i, name := range parts {
		if i > 0 && cur.Entry && i == len(parts)-2 {
			continue // the entry's name
		}

		at := slices.IndexFunc(cur.Keys, func(k Key) bool { return k.Name == name })
		if at < 0 {
			return Key{}, false
		}

		cur = cur.Keys[at]
	}

	return cur, true
}

// Canonical is value in the one form patrol writes it for the key; it refuses one that does not parse as the key's kind
// and a number or duration not above 0.
func (a AllowedKey) Canonical(value string) (string, error) {
	out, ok := a.parse(strings.TrimSpace(value))
	if !ok {
		return "", fmt.Errorf("%w: %s takes %s, not %q", ErrValue, a.Key, a.form(), value)
	}

	return out, nil
}

// Typed is Canonical for a value the user types, which may also be 0 for a key that declares what 0 means; a duration's
// 0 is written 0s.
func (a AllowedKey) Typed(value string) (string, error) {
	zero := strings.TrimSpace(value)

	switch {
	case a.Zero == "":
	case a.Kind == KindDuration:
		if d, err := time.ParseDuration(zero); err == nil && d == 0 {
			return zeroDuration, nil
		}
	case zero == zeroValue:
		return zeroValue, nil
	}

	return a.Canonical(value)
}

// Name is the kind's name for the page's field, "" for no kind.
func (k Kind) Name() string {
	switch k {
	case KindInt:
		return "int"
	case KindFloat:
		return "float"
	case KindDuration:
		return "duration"
	case KindBool:
		return "bool"
	}

	return ""
}

func (k Kind) form() string {
	switch k {
	case KindInt:
		return "a whole number above 0"
	case KindFloat:
		return "a number above 0"
	case KindDuration:
		return "a duration above 0"
	case KindBool:
		return "true or false"
	}

	return "no value"
}

func (k Kind) parse(value string) (string, bool) {
	switch k {
	case KindInt:
		n, err := strconv.Atoi(value)

		return strconv.Itoa(n), err == nil && n > 0
	case KindFloat:
		f, err := strconv.ParseFloat(value, 64)

		return strconv.FormatFloat(f, 'f', -1, 64), err == nil && f > 0 && !math.IsInf(f, 0)
	case KindDuration:
		d, err := time.ParseDuration(value)

		return Short(d.String()), err == nil && d > 0
	case KindBool:
		return value, value == trueValue || value == "false"
	}

	return "", false
}

// Scalar is value in the form patrol writes a number, duration or bool in, for a key of unknown kind.
func Scalar(value string) (string, error) {
	value = strings.TrimSpace(value)

	for _, k := range []Kind{KindBool, KindInt, KindFloat, KindDuration} {
		if out, ok := k.parse(value); ok {
			return out, nil
		}
	}

	return "", fmt.Errorf("%w: %q is no number or duration above 0, nor true or false", ErrValue, value)
}

// Short drops a duration's zero minutes and seconds: 24h, not 24h0m0s.
func Short(v string) string {
	if _, err := time.ParseDuration(v); err != nil || v == "0s" {
		return v
	}

	if strings.HasSuffix(v, "m0s") {
		v = strings.TrimSuffix(v, "0s")
	}

	if strings.HasSuffix(v, "h0m") {
		v = strings.TrimSuffix(v, "0m")
	}

	return v
}
