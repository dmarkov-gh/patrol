package features

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"patrol/internal/dispatch"
	"patrol/internal/icon"
	"patrol/internal/textcut"
)

// The board keys of the pins and of the pin catalog.
const (
	KeyPins       = "pins"
	KeyPinCatalog = "pin_catalog"
)

// The core widgets, whose names a local feature's own pin may not take.
const (
	PinMember  = "member"
	PinFeature = "feature"
	PinPage    = "page"
	PinRecord  = "record"
)

// PinPartKind says how the page draws a part.
type PinPartKind string

const (
	PartLine    PinPartKind = "line"
	PartCount   PinPartKind = "count"
	PartMark    PinPartKind = "mark"
	PartDots    PinPartKind = "dots"
	PartMeter   PinPartKind = "meter"
	PartRings   PinPartKind = "rings"
	PartCritter PinPartKind = "critter"
	PartRecord  PinPartKind = "record"
)

type (
	// Pin is a widget a module declares in Module.Pins and the Build of its content. The feature's page offers it after the
	// default pin; its Jobs and Commands become buttons without arguments, so a command with a required field goes on a PinButton.
	Pin struct {
		Widget

		Build PinBuild
	}

	// PinBuild is the pin's content now, for the module's feature or a sub-feature. It reads memory or the database and never
	// waits: it runs on each build of the board. An error draws the fail mark with its first line.
	PinBuild func(ctx context.Context, feature string) (PinBody, error)

	// PinBody is a pin's content at every size: the face takes as many Parts as fit, the most important first, the Peek the
	// rest. Tone, one of the Tone constants, colours the icon.
	PinBody struct {
		Tone    string      `json:"tone,omitempty"`
		Head    PinHead     `json:"head"`
		Parts   []PinPart   `json:"parts,omitempty"`
		Buttons []PinButton `json:"-"`
		// Sidebar, when set, is what the pin's sidebar entry says instead of what Entry derives.
		Sidebar *PinSidebar `json:"-"`
	}

	// PinSidebar is a pin's own words for its sidebar entry: Text for the title, Sub a second line.
	PinSidebar struct {
		Text string
		Sub  string
	}

	// PinEntry is a pin as a row of the sidebar's Features block: Mark or Word stands at its right edge.
	PinEntry struct {
		Tone string   `json:"tone"`
		Text string   `json:"text"`
		Sub  string   `json:"sub,omitempty"`
		Mark *Mark    `json:"mark,omitempty"`
		Word *PinSpan `json:"word,omitempty"`
	}

	// PinHead stands over the parts; without an Icon it is the feature's, without a Title the pin's name.
	PinHead struct {
		Icon  icon.Icon `json:"icon,omitempty"`
		Title string    `json:"title,omitempty"`
		// Word stands beside the title under rings only.
		Word *PinSpan `json:"word,omitempty"`
	}

	// Mark is a number or a check or fail mark in its tone, on a pin and on a sidebar row; a pin's other parts set Kind alone.
	Mark struct {
		Kind  PinPartKind `json:"kind"`
		Tone  string      `json:"tone,omitempty"`
		Count int         `json:"count,omitempty"`
	}

	// PinPart is one piece of a pin, made by its constructor. At limits it to those sizes; Peek keeps it off the face.
	PinPart struct {
		Mark `tstype:",extends"`

		Spans []PinSpan `json:"spans,omitempty"`
		At    []string  `json:"at,omitempty"`
		Peek  bool      `json:"peek,omitempty"`
		Faint bool      `json:"faint,omitempty"`

		Dots    []PinDot   `json:"dots,omitempty"`
		Gauges  []PinGauge `json:"gauges,omitempty"`
		Critter *PinLook   `json:"critter,omitempty"`
		Record  *PinRef    `json:"record,omitempty"`
	}

	// PinSpan is a run of text in a tone; a line joins its spans as they are. Clock and Age are epoch seconds the page
	// writes after Text, as `14:20:00` and as `2m ago`.
	PinSpan struct {
		Text  string `json:"text,omitempty"`
		Tone  string `json:"tone,omitempty"`
		Clock int64  `json:"clock,omitempty"`
		Age   int64  `json:"age,omitempty"`
	}

	// PinDot is a dot in its tone with Text after it, the text alone without a tone. Joined: it stands close to the one before.
	PinDot struct {
		Tone   string `json:"tone,omitempty"`
		Text   string `json:"text,omitempty"`
		Title  string `json:"title,omitempty"`
		Joined bool   `json:"joined,omitempty"`
	}

	// PinGauge is a percent in its tone; Title is its tip.
	PinGauge struct {
		Label   string `json:"label"`
		Title   string `json:"title,omitempty"`
		Percent int    `json:"percent"`
		Tone    string `json:"tone,omitempty"`
	}

	// PinLook is a critter by its kind and name.
	PinLook struct {
		Kind string `json:"kind"`
		Name string `json:"name"`
	}

	// PinRef is a record by its table and id.
	PinRef struct {
		Table string `json:"table"`
		ID    string `json:"id"`
		State string `json:"state,omitempty"`
	}

	// PinButton runs a page command of the module. It is inert, with the reason, while the feature is off or lacks a
	// capability its `allow` grants, the command refuses Args, or a phone that may not run it has the page open.
	PinButton struct {
		// Cmd is the command's name; its Run gets the line its declared fields make of Args.
		Cmd   string
		Args  map[string]any
		Label string
		// Confirm, when set, is asked before the command is sent.
		Confirm string
	}
)

// Entry is the body's sidebar entry: the tone, the Head's title (else name) and the first count, mark or line off the Peek.
// With Sidebar words they replace the title and a line is dropped. ok is false with none of the four.
func (b PinBody) Entry(name string) (PinEntry, bool) { //nolint:gocritic // a Build's value, as PinPart's chain
	e := PinEntry{Tone: cleanTone(b.Tone), Text: textcut.FirstLine(cmp.Or(b.Head.Title, name))}

	var own PinSidebar
	if b.Sidebar != nil {
		own = *b.Sidebar
	}

	words := own != PinSidebar{}
	if words {
		e.Text, e.Sub = cmp.Or(textcut.FirstLine(own.Text), e.Text), textcut.FirstLine(own.Sub)
	}

	for i := range b.Parts {
		p := &b.Parts[i]
		if p.Peek {
			continue
		}

		switch p.Kind {
		case PartCount, PartMark:
			e.Mark = &Mark{Kind: p.Kind, Tone: cleanTone(p.Tone), Count: p.Count}
		case PartLine:
			word := lineWord(p.Spans)
			if word == nil {
				continue
			}

			if !words {
				e.Word = word
			}
		case PartDots, PartMeter, PartRings, PartCritter, PartRecord:
			continue
		}

		return e, true
	}

	return e, words
}

// lineWord is a line's spans as one short word in the first tone among them, nil when they hold no text.
func lineWord(spans []PinSpan) *PinSpan {
	var (
		text strings.Builder
		tone string
	)

	for i := range spans {
		text.WriteString(spans[i].Text)

		tone = cmp.Or(tone, spans[i].Tone)
	}

	word := shortWord(text.String())
	if word == "" {
		return nil
	}

	return &PinSpan{Text: word, Tone: cleanTone(tone)}
}

// CountMark is the number n in tone.
func CountMark(n int, tone string) Mark { return Mark{Kind: PartCount, Tone: tone, Count: n} }

// DoneMark is a check mark; a sidebar row writes n after it when it is over 0.
func DoneMark(n int) Mark { return Mark{Kind: PartMark, Tone: ToneDone, Count: n} }

// FailMark is a fail mark; a sidebar row writes n after it when it is over 0.
func FailMark(n int) Mark { return Mark{Kind: PartMark, Tone: ToneFail, Count: n} }

// PinLine is a line of text: one row on the face, wrapped in the Peek.
func PinLine(spans ...PinSpan) PinPart { return PinPart{Kind: PartLine, Spans: spans} }

// PinText is a line of plain text.
func PinText(text string) PinPart { return PinLine(PinSpan{Text: text}) }

// PinCount is a number in tone with text after it; at 1x1 the number stands in the icon's place over the pin's name.
func PinCount(n int, tone, text string) PinPart {
	return PinPart{Mark: CountMark(n, tone), Spans: textSpans(text)}
}

// PinDone is a check mark with text after it; at 1x1 the mark stands in the icon's place over the pin's name.
func PinDone(text string) PinPart {
	return PinPart{Mark: DoneMark(0), Spans: textSpans(text)}
}

// PinFail is a fail mark with text after it; at 1x1 the mark stands in the icon's place over the pin's name.
func PinFail(text string) PinPart {
	return PinPart{Mark: FailMark(0), Spans: textSpans(text)}
}

// PinDots is a row of dots.
func PinDots(dots ...PinDot) PinPart { return PinPart{Kind: PartDots, Dots: dots} }

// PinMeter is a bar with its label and percent.
func PinMeter(g PinGauge) PinPart { return PinPart{Kind: PartMeter, Gauges: []PinGauge{g}} }

// PinRings are rings with their percents inside; two fit at 2x1, where the head becomes a caption under them.
func PinRings(gauges ...PinGauge) PinPart { return PinPart{Kind: PartRings, Gauges: gauges} }

// PinCritter draws a critter in the icon's place: its head, the whole one at 2x2.
func PinCritter(kind, name string) PinPart {
	return PinPart{Kind: PartCritter, Critter: &PinLook{Kind: kind, Name: name}}
}

// PinRecordLink draws a record's ref and title in the title's place.
func PinRecordLink(table, id, state string) PinPart {
	return PinPart{Kind: PartRecord, Record: &PinRef{Table: table, ID: id, State: state}}
}

// On is p drawn at those sizes only.
func (p PinPart) On(sizes ...string) PinPart { //nolint:gocritic // a declaration chain, as Arg.Opt
	p.At = sizes

	return p
}

// InPeek is p kept off the face.
func (p PinPart) InPeek() PinPart { //nolint:gocritic // a declaration chain, as Arg.Opt
	p.Peek = true

	return p
}

// Muted is p in the faintest colour.
func (p PinPart) Muted() PinPart { //nolint:gocritic // a declaration chain, as Arg.Opt
	p.Faint = true

	return p
}

func textSpans(text string) []PinSpan {
	if text == "" {
		return nil
	}

	return []PinSpan{{Text: text}}
}

// PushPins has every open page rebuild its pins now: a module calls it when what its Build reads changed.
func PushPins(n Notices) { n.Push(KeyPins, KeyPinCatalog) }

// PinWidgets are the widgets of pins, as a feature's row lists them.
func PinWidgets(pins []Pin) []Widget {
	out := make([]Widget, 0, len(pins))

	for i := range pins {
		out = append(out, pins[i].Widget)
	}

	return cloneWidgets(out)
}

func cloneWidgets(ws []Widget) []Widget {
	out := slices.Clone(ws)

	for i := range out {
		out[i].Sizes, out[i].Jobs, out[i].Commands = slices.Clone(out[i].Sizes), slices.Clone(out[i].Jobs), slices.Clone(out[i].Commands)
	}

	return out
}

// Pin is the pin named widget of the feature's module, else of its parent's.
func (r *Registry) Pin(feature, widget string) (Pin, bool) {
	for _, name := range []string{feature, r.man.current()[feature].Parent} {
		i := slices.IndexFunc(r.mods, func(m Module) bool { return m.Name == name })
		if i < 0 {
			continue
		}

		if j := slices.IndexFunc(r.mods[i].Pins, func(p Pin) bool { return p.Name == widget }); j >= 0 {
			return r.mods[i].Pins[j], true
		}
	}

	return Pin{}, false
}

// CommandOwner is the feature whose module declares cmd, "" for none.
func (r *Registry) CommandOwner(cmd string) string {
	for i := range r.mods {
		if slices.ContainsFunc(r.mods[i].Commands, func(c Command) bool { return c.Name == cmd }) {
			return r.mods[i].Name
		}
	}

	return ""
}

// CommandWhy is the command cmd and why a pin or sidebar row of the feature may not run it, "" when it may: cmd is neither
// refresh nor of the feature's module or a sub-feature's parent nor names the feature in its Senders, or blocked has a reason
// for the feature or the owner. One rule holds for a local and a built-in feature's Senders.
func (r *Registry) CommandWhy(feature, cmd string, blocked func(feature string) string) (c Command, why string) {
	c, ok := r.cmds[cmd]
	owner := r.CommandOwner(cmd)

	if ok && cmd != dispatch.CmdRefresh && owner != feature && !slices.Contains(c.Senders, feature) {
		ok = !r.man.IsLocal(feature) && owner == r.man.current()[feature].Parent
	}

	if !ok {
		return Command{}, fmt.Sprintf("%s is no command of %s", cmd, feature)
	}

	if why := blocked(feature); why != "" {
		return c, why
	}

	return c, blocked(owner)
}

// checkPins refuses a pin without a Build.
func checkPins(m *Module) error {
	for i := range m.Pins {
		if m.Pins[i].Build == nil {
			return fmt.Errorf("%w %s: pin %q has no build", ErrModule, m.Name, m.Pins[i].Name)
		}
	}

	return nil
}

// ErrWidget is a widget the manifest refuses.
var ErrWidget = errors.New("feature widget")

var (
	widgetSize = regexp.MustCompile(`^[1-4]x[12]$`)
	widgetName = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)
)

func sameWidgets(a, b []Widget) bool {
	return slices.EqualFunc(a, b, func(x, y Widget) bool {
		return x.Name == y.Name && slices.Equal(x.Sizes, y.Sizes) && slices.Equal(x.Jobs, y.Jobs) && slices.Equal(x.Commands, y.Commands)
	})
}

// checkWidgetJobs refuses a widget job that no feature of m owns.
func checkWidgetJobs(m Set) error {
	jobs := map[string]bool{}

	for name := range m {
		for _, id := range m[name].Jobs {
			jobs[id] = true
		}
	}

	for name := range m {
		for _, w := range m[name].Widgets {
			for _, id := range w.Jobs {
				if !jobs[id] {
					return fmt.Errorf("%w: %s widget %s names job %q no feature owns", ErrWidget, name, w.Name, id)
				}
			}
		}
	}

	return nil
}

// checkLocalWidgets refuses what CheckWidgets does, a core widget's name and a job that is not the feature's.
func checkLocalWidgets(name string, f *Feature) error {
	for i := range f.Widgets {
		w := &f.Widgets[i]

		if slices.Contains([]string{PinMember, PinFeature, PinPage, PinRecord}, w.Name) {
			return fmt.Errorf("%w: %s widget %s has the name of a core widget", ErrWidget, name, w.Name)
		}

		for _, id := range w.Jobs {
			if !strings.HasPrefix(id, name+"/") || !slices.Contains(f.Jobs, id) {
				return fmt.Errorf("%w: %s widget %s names job %q, which is not its own", ErrWidget, name, w.Name, id)
			}
		}
	}

	return CheckWidgets(name, f.Widgets)
}

// badName is the first empty or repeated name of list.
func badName(list []string) (string, bool) {
	seen := map[string]bool{}

	for _, s := range list {
		if s == "" || seen[s] {
			return s, true
		}

		seen[s] = true
	}

	return "", false
}

// CheckWidgets refuses a widget without a lowercase name or sizes, a repeated name, or a size not COLSxROWS within 4x2.
func CheckWidgets(name string, ws []Widget) error {
	seen := map[string]bool{}

	for i := range ws {
		w := &ws[i]

		switch {
		case !widgetName.MatchString(w.Name):
			return fmt.Errorf("%w: %s widget name %q is no lowercase word", ErrWidget, name, w.Name)
		case seen[w.Name]:
			return fmt.Errorf("%w: %s repeats widget %s", ErrWidget, name, w.Name)
		case len(w.Sizes) == 0:
			return fmt.Errorf("%w: %s widget %s has no sizes", ErrWidget, name, w.Name)
		}

		seen[w.Name] = true

		if s, bad := badName(w.Commands); bad {
			return fmt.Errorf("%w: %s widget %s has a command %q empty or repeated", ErrWidget, name, w.Name, s)
		}

		if s, bad := badName(w.Jobs); bad {
			return fmt.Errorf("%w: %s widget %s has a job %q empty or repeated", ErrWidget, name, w.Name, s)
		}

		for _, s := range w.Sizes {
			if !widgetSize.MatchString(s) {
				return fmt.Errorf("%w: %s widget %s size %q is not COLSxROWS within 4x2", ErrWidget, name, w.Name, s)
			}
		}
	}

	return nil
}

// checkBareWidgets refuses a command on the widget of a manifest feature that has no module.
func checkBareWidgets(set Set, mods []Module) error {
	for name := range set {
		if slices.ContainsFunc(mods, func(m Module) bool { return m.Name == name }) {
			continue
		}

		if err := CheckWidgetCommands(name, set[name].Widgets, nil); err != nil {
			return err
		}
	}

	return nil
}

// CheckWidgetCommands refuses a widget command that is not in cmds, is not the page's or has a required field, which a
// button without arguments never fills.
func CheckWidgetCommands(feature string, ws []Widget, cmds []Command) error {
	for i := range ws {
		for _, name := range ws[i].Commands {
			j := slices.IndexFunc(cmds, func(c Command) bool { return c.Name == name })
			if j < 0 {
				return fmt.Errorf("%w %s: widget %s offers command %q the module lacks", ErrModule, feature, ws[i].Name, name)
			}

			if !cmds[j].Page {
				return fmt.Errorf("%w %s: widget %s command %q is not the page's", ErrModule, feature, ws[i].Name, name)
			}

			if slices.ContainsFunc(cmds[j].Args, func(a Arg) bool { return !a.Optional }) {
				return fmt.Errorf("%w %s: widget %s command %q needs an argument; a PinButton carries one",
					ErrModule, feature, ws[i].Name, name)
			}
		}
	}

	return nil
}
