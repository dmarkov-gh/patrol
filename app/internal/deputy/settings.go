package deputy

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"reflect"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

var (
	errTwice = errors.New("a key is written twice")
	errRest  = errors.New("text after the document")
)

func settingsPath(p string) bool {
	return strings.HasPrefix(p, ".claude/settings") ||
		p == "local/claude/settings.json" || p == "local.example/claude/settings.json"
}

// settingsRight is why a change of a settings file is the user's: a changed key past the ones that carry no right; ""
// when there is none.
func settingsRight(file *File) string {
	if file == nil || file.Added || file.Deleted {
		return "one side of the file is missing"
	}

	free := []string{"$schema", "language", "outputStyle", "attribution"}

	before, berr := readJSON(file.Before)
	after, aerr := readJSON(file.After)

	if err := errors.Join(berr, aerr); err != nil {
		return "it does not parse: " + err.Error()
	}

	for _, key := range changedKeys(before, after, "") {
		if !slices.Contains(free, key) {
			return "its key " + key + " may carry a right"
		}
	}

	return ""
}

// changedKeys are the top keys whose values differ, each after prefix.
func changedKeys(before, after map[string]any, prefix string) []string {
	keys := slices.Collect(maps.Keys(before))
	keys = append(keys, slices.Collect(maps.Keys(after))...)
	slices.Sort(keys)

	var out []string

	for _, key := range slices.Compact(keys) {
		b, inBefore := before[key]
		a, inAfter := after[key]

		if inBefore == inAfter && reflect.DeepEqual(b, a) {
			continue
		}

		out = append(out, prefix+key)
	}

	return out
}

// readYAML reads one YAML document of string keys; the decoder refuses a key written twice.
func readYAML(data []byte) (map[string]any, error) {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	doc := map[string]any{}

	if err := dec.Decode(&doc); err != nil {
		return nil, fmt.Errorf("yaml: %w", err)
	}

	if err := dec.Decode(new(any)); !errors.Is(err, io.EOF) {
		return nil, errRest
	}

	return doc, nil
}

// readJSON reads one JSON object, refusing a key written twice at any depth, which encoding/json takes the last of.
func readJSON(data []byte) (map[string]any, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()

	v, err := jsonValue(dec)
	if err != nil {
		return nil, err
	}

	if _, err = dec.Token(); !errors.Is(err, io.EOF) {
		return nil, errRest
	}

	doc, ok := v.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("json: %T is no object", v)
	}

	return doc, nil
}

func jsonValue(dec *json.Decoder) (any, error) {
	tok, err := dec.Token()
	if err != nil {
		return nil, fmt.Errorf("json: %w", err)
	}

	switch tok {
	case json.Delim('{'):
		return jsonObject(dec)
	case json.Delim('['):
		return jsonList(dec)
	}

	return tok, nil
}

func jsonObject(dec *json.Decoder) (any, error) {
	out := map[string]any{}

	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return nil, fmt.Errorf("json: %w", err)
		}

		key, _ := tok.(string)
		if _, twice := out[key]; twice {
			return nil, fmt.Errorf("%w: %s", errTwice, key)
		}

		if out[key], err = jsonValue(dec); err != nil {
			return nil, err
		}
	}

	return out, closed(dec)
}

func jsonList(dec *json.Decoder) (any, error) {
	out := []any{}

	for dec.More() {
		v, err := jsonValue(dec)
		if err != nil {
			return nil, err
		}

		out = append(out, v)
	}

	return out, closed(dec)
}

func closed(dec *json.Decoder) error {
	if _, err := dec.Token(); err != nil {
		return fmt.Errorf("json: %w", err)
	}

	return nil
}

// frontmatterWhy is why a change of a protected text is the user's: a frontmatter key past `description` differs, as
// an agent's tools do; "" when only the description and the body do.
func frontmatterWhy(file *File) string {
	if file == nil {
		return whyUnread
	}

	before, berr := frontmatter(file.Before)
	after, aerr := frontmatter(file.After)

	if err := errors.Join(berr, aerr); err != nil {
		return "its frontmatter does not parse: " + err.Error()
	}

	for _, key := range changedKeys(before, after, "frontmatter ") {
		if key != "frontmatter description" {
			return "its " + key + " may carry a right"
		}
	}

	return ""
}

// frontmatter are the keys above a text's body, none for a text that opens with no `---` line.
func frontmatter(data []byte) (map[string]any, error) {
	const fence = "---"

	text := string(data)
	if head := strings.TrimLeft(text, "\ufeff \t\r\n"); !strings.HasPrefix(head, fence) {
		return map[string]any{}, nil
	}

	rest, ok := strings.CutPrefix(text, fence+"\n")
	if !ok {
		return nil, errRest
	}

	head, _, ok := strings.Cut("\n"+rest, "\n"+fence+"\n")
	if !ok {
		return nil, errRest
	}

	if strings.TrimSpace(head) == "" {
		return map[string]any{}, nil
	}

	return readYAML([]byte(head))
}
