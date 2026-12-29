package app

import (
	"bytes"
	"reflect"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"

	"patrol/internal/config"
	"patrol/internal/features"
	"patrol/internal/web"
)

const redacted = "<redacted>"

// pieceWalk collects the pieces of one section.
type pieceWalk struct {
	section string
	root    config.Key
	formed  []string // the Settings keys, by `section.key`
	lines   []string // of the file, nil where a piece is written anew
	out     []web.ConfigPiece
}

// configPieces are what the config.yml data sets besides the keys of Settings, by section, each at the highest key with
// no key of Settings under it; none of a document that does not parse.
func configPieces(data []byte, man *features.Manifest) map[string][]web.ConfigPiece {
	secrets := manifestSecrets(man)

	doc, err := maskedDoc(data, secrets, redacted)
	if err != nil || len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
		return nil
	}

	settings := man.Settings()
	formed := make([]string, len(settings))

	for i := range settings {
		formed[i] = settings[i].Key
	}

	text := strings.ReplaceAll(string(data), "\r\n", "\n")
	lines := strings.Split(text, "\n")
	// yaml counts these as line ends too, so its line numbers would name other lines, a secret's among them.
	numbered := !strings.ContainsAny(text, "\r\u0085\u2028\u2029")
	root, out := doc.Content[0], map[string][]web.ConfigPiece{}

	for i := 0; i+1 < len(root.Content); i += 2 {
		k, v := root.Content[i], root.Content[i+1]
		w := pieceWalk{section: k.Value, formed: formed}

		if sec := man.Section(k.Value); sec != nil {
			w.root = config.Section{Name: k.Value, Type: reflect.TypeOf(sec).Elem()}.Key()
		}

		if numbered && !holdsSecret(k.Value, secrets) && !shares(v) {
			w.lines = lines
		}

		switch v.Kind {
		case yaml.MappingNode:
			w.walk(root, v, "", endOf(root, i, len(lines)+1))
		case yaml.AliasNode:
			w.add(root, i, "", 0)
		case yaml.DocumentNode, yaml.SequenceNode, yaml.ScalarNode:
		}

		out[k.Value] = w.out
	}

	return out
}

// walk adds the pieces of the mapping n at path, which ends before the line end; parent holds it.
func (w *pieceWalk) walk(parent, n *yaml.Node, path string, end int) {
	if parent.Style&yaml.FlowStyle != 0 || n.Style&yaml.FlowStyle != 0 {
		w.lines = nil
	}

	lines := w.lines

	for i := 0; i+1 < len(n.Content); i += 2 {
		v, key := n.Content[i+1], join(path, n.Content[i].Value)
		full := w.section + "." + key
		below := slices.ContainsFunc(w.formed, func(f string) bool { return strings.HasPrefix(f, full+".") })

		switch {
		case slices.Contains(w.formed, full):
		case below && v.Kind == yaml.MappingNode:
			w.walk(n, v, key, endOf(n, i, end))
			w.lines = lines
		default:
			w.add(n, i, key, endOf(n, i, end))
		}
	}
}

// add adds the i-th key of n as the piece key, which ends before the line end.
func (w *pieceWalk) add(n *yaml.Node, i int, key string, end int) {
	k, v := n.Content[i], n.Content[i+1]
	p := web.ConfigPiece{Key: key, Line: k.Line, Own: w.lines != nil}

	if key != "" {
		p.Doc = config.Doc(&w.root, key)
	}

	if p.Own {
		p.Text = ownLines(w.lines, k, max(k.Line, lastLine(v)), end)
	} else {
		p.Text = written(k, v)
	}

	if p.Text != "" {
		w.out = append(w.out, p)
	}
}

// endOf is the line of the key after the i-th one of n, else end.
func endOf(n *yaml.Node, i, end int) int {
	if i+2 < len(n.Content) {
		return n.Content[i+2].Line
	}

	return end
}

// shares says n holds an anchor or an alias, whose text may be a value of another key.
func shares(n *yaml.Node) bool {
	return n.Anchor != "" || n.Kind == yaml.AliasNode || slices.ContainsFunc(n.Content, shares)
}

func lastLine(n *yaml.Node) int {
	last := n.Line
	for _, c := range n.Content {
		last = max(last, lastLine(c))
	}

	return last
}

// ownLines are the lines of the block key k, whose last value starts on last, up to end, less k's indent; the comments of
// the key after it stay out.
func ownLines(lines []string, k *yaml.Node, last, end int) string {
	indent := k.Column - 1

	for at := last + 1; at < end && at <= len(lines); at++ {
		text := strings.TrimLeft(lines[at-1], " ")
		deep := len(lines[at-1]) - len(text)

		if strings.TrimSpace(text) == "" {
			continue
		}

		if deep > indent || deep == indent && strings.HasPrefix(text, "-") || strings.IndexByte("]}", text[0]) >= 0 {
			last = at
		}
	}

	out := make([]string, 0, last-k.Line+1)

	for _, line := range lines[k.Line-1 : min(last, len(lines))] {
		cut := min(indent, len(line)-len(strings.TrimLeft(line, " ")))
		out = append(out, strings.TrimRight(line[cut:], " \t"))
	}

	return strings.Join(out, "\n")
}

// written is the mapping of k to v encoded anew, "" when yaml cannot.
func written(k, v *yaml.Node) string {
	const indent = 2

	var b bytes.Buffer

	enc := yaml.NewEncoder(&b)
	enc.SetIndent(indent)

	if enc.Encode(&yaml.Node{Kind: yaml.MappingNode, Content: []*yaml.Node{k, v}}) != nil || enc.Close() != nil {
		return ""
	}

	return strings.TrimRight(b.String(), "\n")
}
