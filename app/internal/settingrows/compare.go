package settingrows

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"

	"patrol/internal/config"
	"patrol/internal/web"
)

// markWaiting marks the rows of keys whose value file still has and returns the keys no row is of.
func markWaiting(rows []web.SettingChange, keys []string, file map[string]web.ConfigRow) (rest []string, waits bool) {
	for i := range rows {
		r := &rows[i]
		key := r.Feature + "." + r.Key

		at := slices.Index(keys, key)
		if at < 0 {
			continue
		}

		keys = slices.Delete(keys, at, at+1)

		if now, ok := file[key]; ok != r.Gone && now.Value == r.Value {
			r.Pending, waits = true, true
		}
	}

	return keys, waits
}

// Redacted is what a config view shows for a secret.
const Redacted = "<redacted>"

// settingDocs are two config.yml documents and one build's views of them, before nil when it refuses old. running is the
// running build's view of old; known says that build has a key, nil when the views are its own.
type settingDocs struct {
	old, data              []byte
	before, after, running *web.ConfigView
	known                  func(key string) bool
}

// ViewRows are v's rows by `section.key`.
func ViewRows(v *web.ConfigView) map[string]web.ConfigRow {
	out := map[string]web.ConfigRow{}
	if v == nil {
		return out
	}

	for _, sec := range v.Sections {
		for i := range sec.Rows {
			out[sec.Name+"."+sec.Rows[i].Key] = sec.Rows[i]
		}
	}

	return out
}

// known says this build has key, a `section.key` of another build's view.
func (r *SettingReads) known(key string) bool {
	got, _ := ProbeKey(func(doc []byte) error {
		_, err := r.View(doc)

		return err
	}, key)

	return got != KeyUnknown
}

// What a build says of a key it is asked about.
const (
	KeyLoads = iota
	KeyUnknown
	keyFails
)

// ProbeKey has load read a document that holds only key; a build's process gives its error as text.
func ProbeKey(load func(doc []byte) error, key string) (int, error) {
	var bare strings.Builder

	for i := 0; i < len(key); i++ {
		bare.WriteByte(key[i])

		if key[i] == '[' {
			if end := strings.IndexByte(key[i:], ']'); end > 0 {
				i += end - 1
			}
		}
	}

	n := &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!null", Value: "~"}

	for _, part := range slices.Backward(strings.Split(bare.String(), ".")) {
		field, lists, _ := strings.Cut(part, "[")

		for range strings.Count("["+lists, "]") {
			n = &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq", Content: []*yaml.Node{n}}
		}

		name := &yaml.Node{}
		name.SetString(field)

		n = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map", Content: []*yaml.Node{name, n}}
	}

	doc, err := yaml.Marshal(n)
	if err != nil {
		return keyFails, fmt.Errorf("probe %s: %w", key, err)
	}

	err = load(doc)

	switch {
	case err == nil:
		return KeyLoads, nil
	case errors.Is(err, config.ErrUnknownKey), errors.Is(err, config.ErrKeys),
		strings.Contains(err.Error(), config.ErrUnknownKey.Error()), strings.Contains(err.Error(), config.ErrKeys.Error()):
		return KeyUnknown, err
	}

	return keyFails, err
}

// changes are the keys d.data sets to another value, or no longer sets, and whether the documents differ in anything else.
func (r *SettingReads) changes(d *settingDocs) *web.ProposalChanges {
	base := cmp.Or(d.before, d.running, &web.ConfigView{})
	was, now, running := ViewRows(base), ViewRows(d.after), ViewRows(d.running)
	res := noRows("", "")

	add := func(feature string, row web.ConfigRow, old string, gone bool) {
		key := feature + "." + row.Key
		if r.Secret(key) || row.Value == Redacted || old == Redacted {
			return
		}

		had, ok := running[key]
		row.Edit = ""
		res.Rows = append(res.Rows, web.SettingChange{ConfigRow: row, Feature: feature, Was: had.Value, Gone: gone,
			New: !ok && !gone && d.known != nil && !d.known(key)})
	}

	for _, sec := range d.after.Sections {
		for i := range sec.Rows {
			row := sec.Rows[i]
			key := sec.Name + "." + row.Key
			old, had := was[key]

			if had && old.Value == row.Value || !old.Set && !row.Set || !had && holdsRows(was, key) {
				continue
			}

			add(sec.Name, row, old.Value, false)
		}
	}

	for _, sec := range base.Sections {
		for i := range sec.Rows {
			row := sec.Rows[i]
			key := sec.Name + "." + row.Key

			if _, has := now[key]; has || !row.Set || holdsRows(now, key) {
				continue
			}

			old := row.Value
			row.Value, row.Set, row.Default = "", false, false

			add(sec.Name, row, old, true)
		}
	}

	res.Other = differsElse(d.old, d.data, res.Rows)

	return res
}

// holdsRows says rows has a key under key.
func holdsRows(rows map[string]web.ConfigRow, key string) bool {
	for k := range rows {
		if k != key && Within(k, key) {
			return true
		}
	}

	return false
}

// Within says key is parent or lies under it.
func Within(key, parent string) bool {
	rest, ok := strings.CutPrefix(key, parent)

	return ok && (rest == "" || rest[0] == '.' || rest[0] == '[')
}

type (
	// docEntry is a key or list item of a config document; value is its text and how it is written.
	docEntry struct{ path, value string }

	docText struct {
		entries  []docEntry
		comments []string
	}
)

// differsElse says the documents differ in something rows do not show: a comment, the order, a style or another value.
func differsElse(old, data []byte, rows []web.SettingChange) bool {
	if bytes.Equal(old, data) {
		return false
	}

	if len(rows) == 0 {
		return true
	}

	a, aok := textOf(old)
	b, bok := textOf(data)

	return !aok || !bok || !slices.Equal(a.comments, b.comments) ||
		!slices.Equal(unshown(a.entries, b.entries, rows), unshown(b.entries, a.entries, rows))
}

// unshown are entries without what rows show: of an entry on a row's path its value, or all of it when other lacks it.
func unshown(entries, other []docEntry, rows []web.SettingChange) []docEntry {
	has := map[string]bool{}
	for _, e := range other {
		has[e.path] = true
	}

	onRow := func(path string) bool {
		for i := range rows {
			if key := rows[i].Feature + "." + rows[i].Key; Within(path, key) || Within(key, path) {
				return true
			}
		}

		return false
	}

	var out []docEntry

	for _, e := range entries {
		if onRow(e.path) {
			if !has[e.path] {
				continue
			}

			e.value = ""
		}

		out = append(out, e)
	}

	return out
}

func textOf(data []byte) (docText, bool) {
	var (
		doc yaml.Node
		out docText
	)

	if yaml.Unmarshal(data, &doc) != nil {
		return out, false
	}

	out.walk(&doc, "")

	return out, true
}

func (t *docText) comment(texts ...string) {
	for _, s := range texts {
		for line := range strings.Lines(s) {
			if line = strings.TrimSpace(line); line != "" {
				t.comments = append(t.comments, line)
			}
		}
	}
}

func (t *docText) walk(n *yaml.Node, path string) {
	t.comment(n.HeadComment, n.LineComment)

	if path != "" {
		t.entries = append(t.entries, docEntry{path, fmt.Sprintf("%d %d %s %s %s", n.Kind, n.Style, n.Tag, n.Anchor, n.Value)})
	}

	switch n.Kind {
	case yaml.DocumentNode:
		for _, c := range n.Content {
			t.walk(c, path)
		}
	case yaml.MappingNode:
		for i := 0; i+1 < len(n.Content); i += 2 {
			key := n.Content[i]
			t.comment(key.HeadComment, key.LineComment)
			t.walk(n.Content[i+1], strings.TrimPrefix(path+"."+key.Value, "."))
			t.comment(key.FootComment)
		}
	case yaml.SequenceNode:
		for i, c := range n.Content {
			t.walk(c, path+"["+strconv.Itoa(i)+"]")
		}
	case yaml.ScalarNode, yaml.AliasNode:
	}

	t.comment(n.FootComment)
}
