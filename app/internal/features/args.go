package features

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"patrol/internal/tracker"
)

// ArgKind is the type of one field of a page command's arguments, which fixes its JSON type, its shape and how the
// line Run parses renders it.
type ArgKind string

const (
	ArgID        ArgKind = "id"        // a number
	ArgIDs       ArgKind = "ids"       // numbers, space-joined
	ArgItem      ArgKind = "item"      // an item's number or a task key
	ArgName      ArgKind = "name"      // a session, agent, job or check name
	ArgTask      ArgKind = "task"      // a task key
	ArgMR        ArgKind = "mr"        // an MR's URL
	ArgEnum      ArgKind = "enum"      // one of Values
	ArgFlag      ArgKind = "flag"      // a boolean; true renders the field's name
	ArgPick      ArgKind = "pick"      // renders `name=value`; Values bound it when set
	ArgSHA       ArgKind = "sha"       // a full commit sha
	ArgDigest    ArgKind = "digest"    // a sha256 in hex, or `-` for none
	ArgVersion   ArgKind = "version"   // a vX.Y.Z tag
	ArgDurations ArgKind = "durations" // durations like 10m, space-joined
	ArgJobs      ArgKind = "jobs"      // job ids, space-joined
	ArgRoute     ArgKind = "route"     // a page route
	ArgURL       ArgKind = "url"       // an http(s) URL
	ArgPath      ArgKind = "path"      // a repo-relative path or a branch
	ArgPaths     ArgKind = "paths"     // paths, comma-joined
	ArgRepo      ArgKind = "repo"      // a repo path under REPOS
	ArgAbsPath   ArgKind = "abspath"   // an absolute path
	ArgBranch    ArgKind = "branch"    // a new branch's name
	ArgSlug      ArgKind = "slug"      // a lower-case word: a level, a class, a feature, a research slug
	ArgWord      ArgKind = "word"      // a word of letters, digits and ._,/-
	ArgToken     ArgKind = "token"     // any word without spaces
	ArgText      ArgKind = "text"      // free text, rendered after ` -- `; the last field
	ArgLine      ArgKind = "line"      // the rest of the line as typed, tabs and newlines kept; the last field
)

// Arg is one field of a page command's arguments; Max caps a text or line in runes.
type Arg struct {
	Name     string   `json:"name"`
	Kind     ArgKind  `json:"kind"`
	Values   []string `json:"values,omitempty"`
	Optional bool     `json:"optional,omitempty"`
	Max      int      `json:"max,omitempty"`
}

// EntryPoint is the listener a request of the page came in on.
type EntryPoint string

const (
	EntryLoopback EntryPoint = "loopback"
	EntryTailnet  EntryPoint = "tailnet"
)

// Entries are the entry points that serve a route or page command.
type Entries []EntryPoint

// Serves says e is served; empty Entries serve loopback only.
func (es Entries) Serves(e EntryPoint) bool {
	if len(es) == 0 {
		return e == EntryLoopback
	}

	return slices.Contains(es, e)
}

// PageCommand is a command the page may post on loopback with the fields args.
func PageCommand(name string, args ...Arg) Command {
	return Command{Name: name, Page: true, Args: args, Entries: Entries{EntryLoopback}}
}

// PageCommandsWith are page commands of the names, each with the fields args.
func PageCommandsWith(args []Arg, names ...string) []Command {
	out := make([]Command, 0, len(names))
	for _, n := range names {
		out = append(out, PageCommand(n, slices.Clone(args)...))
	}

	return out
}

// OnTailnet is c served on the tailnet entry too, where web checks each use of it by the phone.
func (c Command) OnTailnet() Command { //nolint:gocritic // a declaration chain, as Opt
	c.Entries = append(slices.Clone(c.Entries), EntryTailnet)

	return c
}

// SentBy is c that the pins and sidebar rows of features may run too.
func (c Command) SentBy(features ...string) Command { //nolint:gocritic // a declaration chain, as Opt
	c.Senders = append(slices.Clone(c.Senders), features...)

	return c
}

// Field is a required field.
func Field(name string, kind ArgKind) Arg { return Arg{Name: name, Kind: kind} }

// Opt is a with the field optional.
func (a Arg) Opt() Arg {
	a.Optional = true

	return a
}

// Enum is a required field of one of values.
func Enum(name string, values ...string) Arg { return Arg{Name: name, Kind: ArgEnum, Values: values} }

// Pick is an optional `name=value` field, bounded to values when any.
func Pick(name string, values ...string) Arg {
	return Arg{Name: name, Kind: ArgPick, Values: values, Optional: true}
}

// Flag is an optional field rendering name when true.
func Flag(name string) Arg { return Arg{Name: name, Kind: ArgFlag, Optional: true} }

// Note is the optional ` -- TEXT` field named note.
func Note() Arg { return Arg{Name: "note", Kind: ArgText, Optional: true} }

type argJSON int

const (
	jsonString argJSON = iota
	jsonNumber
	jsonNumberOrString
	jsonNumbers
	jsonStrings
	jsonBool
)

// argShape is a kind's JSON type, the shape of one value and, for a list, its separator.
type argShape struct {
	json  argJSON
	shape string
	sep   string
}

const (
	textShape   = `[^\x00-\x1f\x7f]`
	digitsShape = `\d+`
	pathShape   = `[A-Za-z0-9._/-]+`
)

// maxEchoed caps, in runes, a refused value an error quotes.
const maxEchoed = 60

// argShapes is the one table of the kinds' shapes.
func argShapes(kind ArgKind) (argShape, bool) {
	s, ok := map[ArgKind]argShape{
		ArgID:        {json: jsonNumber, shape: digitsShape},
		ArgIDs:       {json: jsonNumbers, shape: digitsShape, sep: " "},
		ArgItem:      {json: jsonNumberOrString, shape: `(?:\d+|` + tracker.TaskKey + `)`},
		ArgName:      {shape: `[A-Za-z0-9][A-Za-z0-9:._-]*`},
		ArgTask:      {shape: tracker.TaskKey},
		ArgMR:        {shape: `https://[^ ]+/-/merge_requests/\d+`},
		ArgEnum:      {},
		ArgFlag:      {json: jsonBool},
		ArgPick:      {shape: `[a-z0-9][a-z0-9._-]*`},
		ArgSHA:       {shape: `[0-9a-f]{40}`},
		ArgDigest:    {shape: `(?:[0-9a-f]{64}|-)`},
		ArgVersion:   {shape: `v\d+\.\d+\.\d+`},
		ArgDurations: {json: jsonStrings, shape: `\d+[smh]`, sep: " "},
		ArgJobs:      {json: jsonStrings, shape: `[a-z][a-z0-9-]*(?:/[a-z][a-z0-9-]*)?`, sep: " "},
		ArgRoute:     {shape: `[A-Za-z0-9:._/%-]+`},
		ArgURL:       {shape: `https?://[^\x00-\x20\x7f]+`},
		ArgPath:      {shape: pathShape},
		ArgPaths:     {json: jsonStrings, shape: pathShape, sep: ","},
		ArgRepo:      {shape: `[A-Za-z0-9_-][A-Za-z0-9._-]*(?:/[A-Za-z0-9_-][A-Za-z0-9._-]*)*`},
		ArgAbsPath:   {shape: `/[^\x00-\x20\x7f]+`},
		ArgBranch:    {shape: `[A-Za-z0-9][A-Za-z0-9._/-]{0,59}`},
		ArgSlug:      {shape: `[a-z0-9][a-z0-9_-]*`},
		ArgWord:      {shape: `[A-Za-z0-9._,/-]+`},
		ArgToken:     {shape: `[^\x00-\x20\x7f]+`},
		ArgText:      {shape: textShape + `+`},
		ArgLine:      {shape: `[^\x00-\x08\x0b-\x1f\x7f]+`},
	}[kind]

	return s, ok
}

// valueShape is the regexp of one value of a, unanchored.
func (a Arg) valueShape(s argShape) string {
	if len(a.Values) == 0 {
		return s.shape
	}

	quoted := make([]string, len(a.Values))
	for i, v := range a.Values {
		quoted[i] = regexp.QuoteMeta(v)
	}

	return `(?:` + strings.Join(quoted, "|") + `)`
}

// piece is the regexp of a's rendered words with their leading space.
func (a Arg) piece() string {
	s, _ := argShapes(a.Kind)
	v := a.valueShape(s)

	if a.Kind == ArgFlag {
		return ` ` + regexp.QuoteMeta(a.Name)
	}

	if a.Kind == ArgPick {
		return ` ` + regexp.QuoteMeta(a.Name) + `=` + v
	}

	if a.Kind == ArgText {
		return ` -- ` + v
	}

	if s.sep != "" {
		return ` ` + v + `(?:` + regexp.QuoteMeta(s.sep) + v + `)*`
	}

	return ` ` + v
}

// Accepts says the line, as a sidebar row or the inbox sends it, fits the command's fields.
func (c Command) Accepts(line string) bool { //nolint:gocritic // one receiver kind with OnTailnet
	if strings.ContainsFunc(line, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
		return false
	}

	var re strings.Builder

	re.WriteString(`^`)

	for i := range c.Args {
		re.WriteString(`(?:` + c.Args[i].piece() + `)`)

		if c.Args[i].Optional {
			re.WriteString(`?`)
		}
	}

	re.WriteString(`$`)

	if line != "" {
		line = " " + line
	}

	ok, err := regexp.MatchString(re.String(), line)

	return err == nil && ok
}

// Line renders the JSON fields as the line Run parses, in declared order; it refuses an unknown or missing required
// field, a wrong JSON type, a control character, a value off its shape and a text over Max.
func (c Command) Line(args map[string]json.RawMessage) (string, error) { //nolint:gocritic // one receiver kind with OnTailnet
	for name := range args {
		if !slices.ContainsFunc(c.Args, func(a Arg) bool { return a.Name == name }) {
			return "", fmt.Errorf("%s: unknown field %q", c.Name, name) //nolint:err113 // shown on the page
		}
	}

	var words []string

	for i := range c.Args {
		a := &c.Args[i]

		raw, set := args[a.Name]
		if set && string(raw) == "null" {
			set = false
		}

		word := ""

		if set {
			var err error
			if word, err = a.render(raw); err != nil {
				return "", fmt.Errorf("%s: field %q: %w", c.Name, a.Name, err)
			}
		}

		if word == "" {
			if !a.Optional {
				return "", fmt.Errorf("%s: field %q is required", c.Name, a.Name) //nolint:err113 // shown on the page
			}

			continue
		}

		words = append(words, word)
	}

	return strings.Join(words, " "), nil
}

// render is a's words for the JSON value raw, empty for an unset flag or an empty value.
func (a Arg) render(raw json.RawMessage) (string, error) {
	s, ok := argShapes(a.Kind)
	if !ok {
		return "", fmt.Errorf("unknown kind %q", a.Kind) //nolint:err113 // a declaration bug
	}

	values, err := decodeArg(s.json, raw)
	if err != nil {
		return "", err
	}

	if s.json == jsonBool {
		if values[0] == "true" {
			return a.Name, nil
		}

		return "", nil
	}

	if len(values) == 0 || len(values) == 1 && values[0] == "" {
		return "", nil
	}

	shape := regexp.MustCompile(`^` + a.valueShape(s) + `$`)

	for _, v := range values {
		if a.Max > 0 && utf8.RuneCountInString(v) > a.Max {
			return "", fmt.Errorf("over %d characters", a.Max) //nolint:err113 // shown on the page
		}

		if !shape.MatchString(v) {
			if r := []rune(v); len(r) > maxEchoed {
				v = string(r[:maxEchoed]) + "…"
			}

			return "", fmt.Errorf("bad value %q", v) //nolint:err113 // shown on the page
		}
	}

	joined := strings.Join(values, s.sep)

	if a.Kind == ArgPick {
		return a.Name + "=" + joined, nil
	}

	if a.Kind == ArgText {
		return "-- " + joined, nil
	}

	return joined, nil
}

// decodeArg reads raw as the JSON type t: the values as text, a text or line trimmed.
func decodeArg(t argJSON, raw json.RawMessage) ([]string, error) {
	switch t {
	case jsonNumber, jsonNumberOrString:
		var n uint64
		if err := json.Unmarshal(raw, &n); err == nil {
			return []string{strconv.FormatUint(n, 10)}, nil
		}

		if t == jsonNumber {
			return nil, fmt.Errorf("want a whole number, got %s", raw) //nolint:err113 // shown on the page
		}
	case jsonNumbers:
		var ns []uint64
		if err := json.Unmarshal(raw, &ns); err != nil {
			return nil, fmt.Errorf("want a list of whole numbers, got %s", raw) //nolint:err113 // shown on the page
		}

		out := make([]string, len(ns))
		for i, n := range ns {
			out[i] = strconv.FormatUint(n, 10)
		}

		return out, nil
	case jsonStrings:
		var out []string
		if err := json.Unmarshal(raw, &out); err != nil {
			return nil, fmt.Errorf("want a list of strings, got %s", raw) //nolint:err113 // shown on the page
		}

		return out, nil
	case jsonBool:
		var b bool
		if err := json.Unmarshal(raw, &b); err != nil {
			return nil, fmt.Errorf("want true or false, got %s", raw) //nolint:err113 // shown on the page
		}

		return []string{strconv.FormatBool(b)}, nil
	case jsonString:
	}

	var v string
	if err := json.Unmarshal(raw, &v); err != nil {
		return nil, fmt.Errorf("want a string, got %s", raw) //nolint:err113 // shown on the page
	}

	return []string{strings.TrimSpace(v)}, nil
}

// checkArgs refuses an unknown kind, two fields of one name, a text or line field that is not last, and an enum
// without values.
func checkArgs(c *Command) error {
	seen := map[string]bool{}

	for i, a := range c.Args {
		_, known := argShapes(a.Kind)

		switch {
		case !known:
			return fmt.Errorf("%w: command %q field %q has unknown kind %q", ErrModule, c.Name, a.Name, a.Kind)
		case a.Name == "" || seen[a.Name]:
			return fmt.Errorf("%w: command %q field %q is unnamed or declared twice", ErrModule, c.Name, a.Name)
		case (a.Kind == ArgText || a.Kind == ArgLine) && i != len(c.Args)-1:
			return fmt.Errorf("%w: command %q field %q is a %s but not the last", ErrModule, c.Name, a.Name, a.Kind)
		case a.Kind == ArgEnum && len(a.Values) == 0:
			return fmt.Errorf("%w: command %q enum %q has no values", ErrModule, c.Name, a.Name)
		case !c.Page && len(c.Args) > 0:
			return fmt.Errorf("%w: command %q has fields but is not the page's", ErrModule, c.Name)
		}

		seen[a.Name] = true
	}

	return nil
}
