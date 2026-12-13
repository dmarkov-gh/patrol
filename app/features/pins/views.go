package pins

import (
	"cmp"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"patrol/sdk"
	"patrol/sdk/area"
	"patrol/sdk/page"
	"patrol/sdk/session"
)

const (
	defaultPlace = "top"
	defaultFold  = "folds"
)

var errPanic = errors.New("panic")

// PinsView is the board's pins key: where the block sits, whether it folds, and the pins in order.
type PinsView struct { //nolint:revive // the page's type name
	Place string    `json:"place"` // top | bottom
	Fold  string    `json:"fold"`  // folds | static
	Items []PinView `json:"items"`
}

// PinView is one pin, resolved on the server. A Broken one, with the reason, has no Label and no Body.
type PinView struct {
	ID     int64  `json:"id"`             // below zero in the catalog
	Page   string `json:"page,omitempty"` // the page whose block shows the pin; empty is Patrol
	Route  string `json:"route"`
	Kind   string `json:"kind"`
	Label  string `json:"label"`
	Broken string `json:"broken,omitempty"`

	// Widget is the block the pin shows, Name its display name, Cols and Rows its size in cells, Sizes the COLSxROWS it allows.
	Widget string   `json:"widget"`
	Name   string   `json:"name"`
	Cols   int      `json:"cols"`
	Rows   int      `json:"rows"`
	Sizes  []string `json:"sizes"`

	// Size is s, or l when the pin is larger than its widget's smallest size.
	Size string `json:"size"`

	Body *sdk.PinBody `json:"body,omitempty"`
	// Entry is the pin's row in the sidebar's Features block, on a feature pin that has one.
	Entry *sdk.PinEntry `json:"entry,omitempty"`

	// Actions are the commands a feature pin offers, the refresh of its jobs first.
	Actions []PinAction `json:"actions,omitempty"`
}

// PinAction is a command a widget runs from the pin. Confirm is asked first; Off is why it may not run now.
type PinAction struct {
	Cmd     string         `json:"cmd"`
	Args    map[string]any `json:"args,omitempty"`
	Label   string         `json:"label"`
	Confirm string         `json:"confirm,omitempty"`
	Off     string         `json:"off,omitempty"`
}

// facts is what the pins read of the board, taken once per build.
type facts struct {
	features []string
	offBy    map[string]string
	icons    map[string]sdk.Icon
	sessions []session.Session
}

func (p *Pins) facts() *facts {
	f := &facts{offBy: map[string]string{}, icons: map[string]sdk.Icon{}}

	p.h.Board().View(func(b *page.Board) {
		for i := range b.Features {
			row := &b.Features[i]
			f.features = append(f.features, row.Name)
			f.offBy[row.Name], f.icons[row.Name] = row.OffBy, row.Icon
		}

		f.sessions = slices.Clone(b.Sessions)
	})

	return f
}

// view reads the pins and the settings from the read pool, and reports the broken pins.
func (p *Pins) view(ctx context.Context) (*PinsView, error) {
	v := &PinsView{Place: defaultPlace, Fold: defaultFold, Items: []PinView{}}

	if err := p.readSettings(ctx, v); err != nil {
		return nil, err
	}

	items, err := p.rows(ctx)
	if err != nil {
		return nil, err
	}

	f := p.facts()

	for i := range items {
		p.fill(ctx, &items[i], f)
	}

	p.report(items)

	v.Items = items

	return v, nil
}

// fill resolves pv and composes its body unless it is broken.
func (p *Pins) fill(ctx context.Context, pv *PinView, f *facts) {
	if t, w := p.resolve(ctx, pv, f); pv.Broken == "" {
		p.compose(ctx, pv, &t, &w, f)
	} else if t.kind == kindFeature {
		p.note(ctx, t.name, pv.Widget, nil)
	}
}

// catalog is every pin a page offers, unpinned and at its first size: each feature's default one and its own, then each
// member's.
func (p *Pins) catalog(ctx context.Context) ([]PinView, error) {
	f := p.facts()
	man := p.h.Manifest()
	names := slices.Concat(man.Names(), man.LocalNames())

	for _, name := range f.features {
		if !slices.Contains(names, name) {
			names = append(names, name)
		}
	}

	out := []PinView{}
	add := func(route, kind string, ws ...sdk.Widget) {
		for i := range ws {
			cols, rows, _ := parseSize(ws[i].Sizes[0])
			pv := PinView{ID: -int64(len(out) + 1), Route: route, Kind: kind, Widget: ws[i].Name, Cols: cols, Rows: rows}
			p.fill(ctx, &pv, f)
			out = append(out, pv)
		}
	}

	for _, name := range names {
		add("patrol/feature/"+name, kindFeature, append([]sdk.Widget{coreWidget(kindFeature)}, man.WidgetsOf(name)...)...)
	}

	for _, name := range sdk.Agents() {
		add("patrol/critters/"+name, kindMember, coreWidget(kindMember))
	}

	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("pins: %w", err)
	}

	return out, nil
}

func (p *Pins) rows(ctx context.Context) ([]PinView, error) {
	rows, err := p.h.Store(Name).Read().QueryContext(ctx, `SELECT id, page, route, kind, widget, cols, rows FROM pin ORDER BY ord, id`)
	if err != nil {
		return nil, fmt.Errorf("pins: %w", err)
	}

	defer rows.Close()

	items := []PinView{}

	for rows.Next() {
		var pv PinView
		if err = rows.Scan(&pv.ID, &pv.Page, &pv.Route, &pv.Kind, &pv.Widget, &pv.Cols, &pv.Rows); err != nil {
			return nil, fmt.Errorf("pins: %w", err)
		}

		items = append(items, pv)
	}

	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("pins: %w", err)
	}

	return items, nil
}

// report sets the board's broken pins from items.
func (p *Pins) report(items []PinView) {
	var out []page.BrokenPin

	for i := range items {
		if it := &items[i]; it.Broken != "" {
			out = append(out, page.BrokenPin{ID: it.ID, Route: it.Route, Why: it.Broken, Feature: Name})
		}
	}

	p.h.Board().SetBrokenPins(out)
}

// readSettings sets the place and fold of v from the rows that exist.
func (p *Pins) readSettings(ctx context.Context, v *PinsView) error {
	set, err := p.h.Store(Name).Read().QueryContext(ctx, `SELECT key, value FROM pin_setting`)
	if err != nil {
		return fmt.Errorf("pins: %w", err)
	}

	defer set.Close()

	for set.Next() {
		var key, value string
		if err = set.Scan(&key, &value); err != nil {
			return fmt.Errorf("pins: %w", err)
		}

		switch key {
		case settingPlace:
			v.Place = value
		case settingFold:
			v.Fold = value
		}
	}

	if err = set.Err(); err != nil {
		return fmt.Errorf("pins: %w", err)
	}

	return nil
}

// resolve fills the widget, size and name of pv from what its route names, or Broken when the target or widget is gone.
func (p *Pins) resolve(ctx context.Context, pv *PinView, f *facts) (t target, w sdk.Widget) {
	t, err := p.parseRoute(pv.Route)
	if err != nil {
		w = coreWidget(pv.Kind)
		pv.Broken = err.Error()
		pv.fit(&w)

		return t, w
	}

	w, why := p.widgetOf(&t, pv.Widget, f)
	pv.Broken = cmp.Or(p.gone(ctx, &t), why)

	if len(w.Sizes) == 0 {
		w.Sizes = []string{fmt.Sprintf("%dx%d", pv.Cols, pv.Rows)}
	}

	if !slices.Contains(w.Sizes, fmt.Sprintf("%dx%d", pv.Cols, pv.Rows)) {
		pv.Cols, pv.Rows, _ = parseSize(w.Sizes[0])
	}

	pv.fit(&w)

	return t, w
}

// widgetOf is the widget named name of the target and why it may not show: the feature does not declare it or is off.
func (p *Pins) widgetOf(t *target, name string, f *facts) (w sdk.Widget, why string) {
	w, ok := p.pinWidget(t, name)

	switch {
	case t.kind != kindFeature:
		return coreWidget(t.kind), ""
	case !ok:
		return sdk.Widget{Name: name}, fmt.Sprintf("widget %s of %s is not declared", name, t.name)
	case name != kindFeature && f.offBy[t.name] != "":
		return w, "turned off by you: " + f.offBy[t.name]
	}

	return w, ""
}

// compose fills the label, body and actions of a pin that is not broken.
func (p *Pins) compose(ctx context.Context, pv *PinView, t *target, w *sdk.Widget, f *facts) {
	var body sdk.PinBody

	switch t.kind {
	case kindMember:
		a := area.Of(t.name)
		pv.Label, body = cmp.Or(a.Nick, a.Name), memberBody(&a, f.sessions)
	case kindPage:
		pv.Label, body = t.page, pageBody(t.page)
	case kindRecord:
		pv.Label, body = t.table, recordBody(t.table, t.id, p.recordState(ctx, t.table, t.id))
	case kindFeature:
		pv.Label = t.name

		if w.Name == kindFeature {
			body = featureBody(t.name, p.h.Ready(t.name))
		} else {
			if p.h.Manifest().IsLocal(t.name) {
				pv.Label += " · " + pv.Name
			}

			body = p.build(ctx, t.name, w.Name)
			body.Head.Icon = cmp.Or(body.Head.Icon, f.icons[t.name])
			body.Head.Title = cmp.Or(body.Head.Title, pv.Name)
			pv.Actions = p.actionsOf(t.name, w, body.Buttons)
		}

		pv.setEntry(&body)
	}

	pv.Body = &body
}

func (pv *PinView) setEntry(body *sdk.PinBody) {
	if e, ok := body.Entry(pv.Name); ok {
		pv.Entry = &e
	}
}

// build is the content the feature's module gives its widget; an error or a panic is the fail mark with its first line.
func (p *Pins) build(ctx context.Context, feature, widget string) sdk.PinBody {
	body, err := p.call(ctx, feature, widget)
	p.note(ctx, feature, widget, err)

	if err != nil {
		return failBody(firstLine(err))
	}

	return body
}

func firstLine(err error) string {
	line, _, _ := strings.Cut(strings.TrimSpace(err.Error()), "\n")

	return line
}

func (p *Pins) call(ctx context.Context, feature, widget string) (body sdk.PinBody, err error) {
	pin, ok := p.h.Pin(feature, widget)
	if !ok {
		return body, fmt.Errorf("%w: %q", errWidget, widget)
	}

	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("%w: %v", errPanic, r)
		}
	}()

	return pin.Build(ctx, feature)
}

// note lists a failed build among the problems once, until one succeeds; a cancelled build says nothing.
func (p *Pins) note(ctx context.Context, feature, widget string, err error) {
	if ctx.Err() != nil {
		return
	}

	key := "pin:" + feature + "/" + widget

	p.mu.Lock()
	was := p.failed[key]
	p.failed[key] = err != nil
	p.mu.Unlock()

	switch {
	case err != nil && !was:
		p.h.Failf(ctx, key, "pin %s of %s: %s", widget, feature, firstLine(err))
	case err == nil && was:
		p.h.Dismiss(key)
	}
}

// displayName is a widget's name as shown: `open-findings` is `Open findings`.
func displayName(name string) string {
	if name == "" {
		return ""
	}

	s := strings.ReplaceAll(name, "-", " ")

	return strings.ToUpper(s[:1]) + s[1:]
}

// actionsOf is the refresh of the widget's own jobs, one action per widget command, then the buttons of its body.
func (p *Pins) actionsOf(feature string, w *sdk.Widget, buttons []sdk.PinButton) []PinAction {
	var out []PinAction

	if len(w.Jobs) > 0 {
		out = append(out, PinAction{Cmd: "refresh", Args: map[string]any{"jobs": w.Jobs}, Label: "Refresh"})
	}

	for _, c := range w.Commands {
		out = append(out, PinAction{Cmd: c, Label: displayName(c)})
	}

	for i := range buttons {
		b := &buttons[i]
		out = append(out, PinAction{Cmd: b.Cmd, Args: maps.Clone(b.Args), Label: cmp.Or(b.Label, displayName(b.Cmd)), Confirm: b.Confirm})
	}

	for i := range out {
		out[i].Off = p.h.CommandWhy(feature, out[i].Cmd, out[i].Args)
	}

	return out
}

// fit sets the widget, name and sizes of pv from w and its Size from where Cols and Rows sit in them.
func (pv *PinView) fit(w *sdk.Widget) {
	pv.Widget, pv.Name = w.Name, displayName(w.Name)
	pv.Sizes = w.Sizes
	pv.Size = "s"

	if len(pv.Sizes) > 0 && fmt.Sprintf("%dx%d", pv.Cols, pv.Rows) != pv.Sizes[0] {
		pv.Size = "l"
	}
}

// recordState is the record's `state` (a delivery's `transport`) text, "" when it has none.
func (p *Pins) recordState(ctx context.Context, table, id string) string {
	rec, err := p.record(ctx, table, id)
	if err != nil {
		return ""
	}

	for _, col := range [...]string{"state", "transport"} {
		for _, f := range rec.Fields {
			var s string
			if f.Name == col && json.Unmarshal(f.Value, &s) == nil {
				return s
			}
		}
	}

	return ""
}

func (p *Pins) record(ctx context.Context, table, id string) (*page.RecordView, error) {
	l := page.RecordLog{DB: p.h.Store(Name).Read(), Owner: p.h.TableOwner}

	return l.Record(ctx, table, id)
}

// goneRecord is why the record is no longer there, "" while it is.
func (p *Pins) goneRecord(ctx context.Context, t *target) string {
	if p.h.TableOwner(t.table) != t.name {
		return fmt.Sprintf("table %s is not of %s", t.table, t.name)
	}

	if _, err := p.record(ctx, t.table, t.id); errors.Is(err, page.ErrNoRecord) {
		return fmt.Sprintf("record %s/%s is gone", t.table, t.id)
	}

	return ""
}

// gone is why the target is no longer there, "" while it is.
func (p *Pins) gone(ctx context.Context, t *target) string {
	switch t.kind {
	case kindMember:
		if area.Of(t.name).Name == "" {
			return fmt.Sprintf("member %s is gone", t.name)
		}
	case kindFeature:
		if !p.h.Manifest().Has(t.name) {
			return fmt.Sprintf("feature %s is gone", t.name)
		}
	case kindPage:
		if p.h.Manifest().OwnerOfPage(t.page) != t.name {
			return fmt.Sprintf("page %s of %s is gone", t.page, t.name)
		}
	case kindRecord:
		return p.goneRecord(ctx, t)
	}

	return ""
}
