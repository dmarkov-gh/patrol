package bus

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
)

// Expects is what a message asks of its recipient.
type Expects string

const (
	ExpectsAnswer Expects = "answer"
	ExpectsAck    Expects = "ack"
	ExpectsNone   Expects = "none"
)

// ErrBlock is wrapped by every block validation failure.
var ErrBlock = errors.New("invalid block")

// Text is a markdown paragraph.
type Text struct {
	Markdown string `json:"markdown"`
}

// Option is one lettered answer of a QuestionBlock; tracker.Option is its alias.
type Option struct {
	Key      string   `json:"key"`
	Label    string   `json:"label"`
	Action   string   `json:"action,omitempty"`
	Shot     int64    `json:"shot,omitempty"`
	Pick     []string `json:"pick,omitempty"`
	Switch   bool     `json:"switch,omitempty"`
	On       bool     `json:"on,omitempty"`
	Required bool     `json:"required,omitempty"`
}

// QuestionBlock asks the recipient to pick an option, write text (Free), or both; Pick is the key the sender recommends.
type QuestionBlock struct {
	Text     string   `json:"text"`
	Options  []Option `json:"options,omitempty"`
	Pick     string   `json:"pick,omitempty"`
	Required bool     `json:"required,omitempty"`
	Free     bool     `json:"free,omitempty"`
}

// Answer picks an option key, writes text, or both.
type Answer struct {
	Option string `json:"option,omitempty"`
	Text   string `json:"text,omitempty"`
}

// Ref points at a thing patrol knows; a file ref's ID is its stored name, Name the name it came with and Media image or doc.
type Ref struct {
	Kind  string `json:"kind"`
	ID    string `json:"id"`
	Name  string `json:"name,omitempty"`
	Media string `json:"media,omitempty"`
}

// Facts are named values.
type Facts map[string]string

// Command is a shell command for the user to run in Dir; Bind ties it to a moment.
type Command struct {
	Command string `json:"command"`
	Dir     string `json:"dir,omitempty"`
	Bind    string `json:"bind,omitempty"`
}

// Meta is what patrol records about a message; no other writer may set it.
type Meta struct {
	At      int64    `json:"at,omitempty"`
	Model   string   `json:"model,omitempty"`
	Tokens  int64    `json:"tokens,omitempty"`
	Minutes float64  `json:"minutes,omitempty"`
	Branch  string   `json:"branch,omitempty"`
	Files   []string `json:"files,omitempty"`
}

// Blocks is a message body: one optional key per block type.
type Blocks struct {
	Text     *Text          `json:"text,omitempty"`
	Question *QuestionBlock `json:"question,omitempty"`
	Answer   *Answer        `json:"answer,omitempty"`
	Refs     []Ref          `json:"refs,omitempty"`
	Facts    Facts          `json:"facts,omitempty"`
	Commands []Command      `json:"commands,omitempty"`
	Meta     *Meta          `json:"meta,omitempty"`
}

// blocksColumn scans the stored JSON of a blocks column; an empty column is no blocks.
type blocksColumn Blocks

func column(b *Blocks) *blocksColumn { return (*blocksColumn)(b) }

func (c *blocksColumn) Scan(src any) error {
	*c = blocksColumn{}

	var raw []byte

	switch v := src.(type) {
	case nil:
		return nil
	case string:
		raw = []byte(v)
	case []byte:
		raw = v
	default:
		return bad("blocks column holds %T", src)
	}

	if len(raw) == 0 {
		return nil
	}

	if err := json.Unmarshal(raw, (*Blocks)(c)); err != nil {
		return fmt.Errorf("blocks column: %w", err)
	}

	return nil
}

const (
	kKey      = "key"
	kLabel    = "label"
	kKind     = "kind"
	kID       = "id"
	kCommand  = "command"
	kText     = "text"
	kMarkdown = "markdown"
	kRequired = "required"
	kOption   = "option"
	kEnum     = "enum"
	kRefs     = "refs"
	kFacts    = "facts"

	briefRefs  = `refs: [{"kind": item|task|file|commit|delivery|run|mr, "id"}]`
	briefFacts = `facts: {name: value}`
)

const (
	kString = "string"
	kType   = "type"
	kObject = "object"
)

func bad(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrBlock, fmt.Sprintf(format, args...))
}

func (t Text) Validate() error {
	if strings.TrimSpace(t.Markdown) == "" {
		return bad("text is empty")
	}

	return nil
}

func (t Text) Plain() string { return strings.TrimSpace(t.Markdown) }

func (o *Option) Validate() error {
	if o.Key == "" || o.Label == "" {
		return bad("option needs key and label")
	}

	return nil
}

func (q QuestionBlock) Validate() error {
	if strings.TrimSpace(q.Text) == "" {
		return bad("question text is empty")
	}

	seen := map[string]bool{}

	for i := range q.Options {
		if err := q.Options[i].Validate(); err != nil {
			return err
		}

		if seen[q.Options[i].Key] {
			return bad("duplicate option key %q", q.Options[i].Key)
		}

		seen[q.Options[i].Key] = true
	}

	if q.Pick != "" && !seen[q.Pick] {
		return bad("pick %q is not among the question's options", q.Pick)
	}

	return nil
}

// ActionReply is the action of an option that needs the answerer's text.
const ActionReply = "reply"

// Check refuses an answer the question does not allow: an option key outside its options, a reply option without text,
// or text alone on a question that is not Free.
func (q QuestionBlock) Check(a Answer) error {
	if err := a.Validate(); err != nil {
		return err
	}

	if a.Option == "" {
		if !q.Free {
			return bad("question takes an option key")
		}

		return nil
	}

	i := slices.IndexFunc(q.Options, func(o Option) bool { return o.Key == a.Option })
	if i < 0 {
		return bad("option %q is not among the question's", a.Option)
	}

	if q.Options[i].Action == ActionReply && strings.TrimSpace(a.Text) == "" {
		return bad("option %q needs text", a.Option)
	}

	return nil
}

func (q QuestionBlock) Plain() string {
	lines := make([]string, 0, 1+len(q.Options))
	lines = append(lines, strings.TrimSpace(q.Text))

	for i := range q.Options {
		lines = append(lines, q.Options[i].Key+") "+q.Options[i].Label)
	}

	return strings.Join(lines, "\n")
}

func (a Answer) Validate() error {
	if a.Option == "" && strings.TrimSpace(a.Text) == "" {
		return bad("answer has neither option nor text")
	}

	return nil
}

func (a Answer) Plain() string {
	text := strings.TrimSpace(a.Text)

	switch {
	case a.Option == "":
		return text
	case text == "":
		return a.Option
	}

	return a.Option + ": " + text
}

func (r Ref) Validate() error {
	if !slices.Contains(refKinds, r.Kind) {
		return bad("unknown ref kind %q", r.Kind)
	}

	if r.ID == "" {
		return bad("ref has no id")
	}

	return nil
}

func (r Ref) Plain() string { return r.Kind + " " + r.ID }

func (f Facts) Validate() error {
	for k := range f {
		if k == "" {
			return bad("fact has an empty key")
		}
	}

	return nil
}

func (f Facts) Plain() string {
	keys := make([]string, 0, len(f))
	for k := range f {
		keys = append(keys, k)
	}

	sort.Strings(keys)

	lines := make([]string, len(keys))
	for i, k := range keys {
		lines[i] = k + ": " + f[k]
	}

	return strings.Join(lines, "\n")
}

func (c Command) Validate() error {
	if strings.TrimSpace(c.Command) == "" {
		return bad("command is empty")
	}

	if c.Bind == "" || c.Bind == "after:land" || c.Bind == "after:reload" {
		return nil
	}

	if rest, ok := strings.CutPrefix(c.Bind, "before:"); ok && rest != "" {
		return nil
	}

	return bad("command bind %q", c.Bind)
}

func (c Command) Plain() string {
	if c.Dir == "" {
		return c.Command
	}

	return c.Command + " (in " + c.Dir + ")"
}

func (m *Meta) Validate() error {
	if m.Tokens < 0 || m.Minutes < 0 {
		return bad("meta has a negative count")
	}

	return nil
}

func (m *Meta) Plain() string {
	var parts []string

	if m.Model != "" {
		parts = append(parts, m.Model)
	}

	if m.Tokens > 0 {
		parts = append(parts, strconv.FormatInt(m.Tokens, 10)+" tokens")
	}

	if m.Minutes > 0 {
		parts = append(parts, strconv.FormatFloat(m.Minutes, 'f', -1, 64)+" min")
	}

	if m.Branch != "" {
		parts = append(parts, m.Branch)
	}

	return strings.Join(parts, ", ")
}

// Validate checks every set block; meta is accepted only from patrol, and a body holds at least one block.
//
//nolint:gocritic // a Blocks is passed as a value
func (b Blocks) Validate(fromPatrol bool) error {
	if b.Meta != nil && !fromPatrol {
		return bad("only patrol writes meta")
	}

	if blocksEmpty(&b) {
		return bad("no blocks")
	}

	if err := validateSingles(&b); err != nil {
		return err
	}

	return validateMany(&b)
}

func blocksEmpty(b *Blocks) bool {
	return b.Text == nil && b.Question == nil && b.Answer == nil && len(b.Refs) == 0 &&
		len(b.Facts) == 0 && len(b.Commands) == 0 && b.Meta == nil
}

type validator interface{ Validate() error }

func validateSingles(b *Blocks) error {
	var singles []validator

	if b.Text != nil {
		singles = append(singles, b.Text)
	}

	if b.Question != nil {
		singles = append(singles, b.Question)
	}

	if b.Answer != nil {
		singles = append(singles, b.Answer)
	}

	if b.Meta != nil {
		singles = append(singles, b.Meta)
	}

	for _, v := range singles {
		if err := v.Validate(); err != nil {
			return err
		}
	}

	return nil
}

func validateMany(b *Blocks) error {
	for _, r := range b.Refs {
		if err := r.Validate(); err != nil {
			return err
		}
	}

	for _, c := range b.Commands {
		if err := c.Validate(); err != nil {
			return err
		}
	}

	return b.Facts.Validate()
}

// Plain joins the people-facing blocks in catalog order, a blank line between; meta is left out.
//
//nolint:gocritic // see Validate
func (b Blocks) Plain() string {
	var parts []string

	if b.Text != nil {
		parts = append(parts, b.Text.Plain())
	}

	if b.Question != nil {
		parts = append(parts, b.Question.Plain())
	}

	if b.Answer != nil {
		parts = append(parts, b.Answer.Plain())
	}

	if len(b.Refs) > 0 {
		lines := make([]string, len(b.Refs))
		for i, r := range b.Refs {
			lines[i] = r.Plain()
		}

		parts = append(parts, strings.Join(lines, "\n"))
	}

	if len(b.Facts) > 0 {
		parts = append(parts, b.Facts.Plain())
	}

	if len(b.Commands) > 0 {
		lines := make([]string, len(b.Commands))
		for i, c := range b.Commands {
			lines[i] = c.Plain()
		}

		parts = append(parts, strings.Join(lines, "\n"))
	}

	return strings.Join(parts, "\n\n")
}

func str(desc string) map[string]any { return map[string]any{kType: kString, "description": desc} }

func array(items any) map[string]any { return map[string]any{kType: "array", "items": items} }

func object(props map[string]any, required ...string) map[string]any {
	o := map[string]any{kType: kObject, "properties": props}
	if len(required) > 0 {
		o[kRequired] = required
	}

	return o
}

func refsSchema() map[string]any {
	return array(object(map[string]any{
		kKind: map[string]any{kType: kString, kEnum: refKinds},
		kID:   str("the thing's id"),
	}, kKind, kID))
}

func factsSchema() map[string]any {
	return map[string]any{kType: kObject, "additionalProperties": map[string]any{kType: kString}}
}

// ReplySchema is the block properties of a reply to any message: refs, facts and answer.
func ReplySchema() map[string]any {
	answer := map[string]any{kOption: map[string]any{kType: kString}, kText: str("free text")}

	return map[string]any{kRefs: refsSchema(), kFacts: factsSchema(), "answer": object(answer)}
}

// ReplyBrief is one line per block a reply may carry.
func ReplyBrief() string {
	return strings.Join([]string{
		`answer: {"option": key, "text": prose}; the option is one of the message's options`,
		briefRefs,
		briefFacts,
	}, "\n")
}
