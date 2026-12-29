// Package pins is the pins feature: the routes the user pinned on the Patrol page, their order and size, and how the
// block shows.
package pins

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"patrol/sdk"
	"patrol/sdk/config"
	"patrol/sdk/journal"
	"patrol/sdk/page"
	"patrol/sdk/store"
)

// Name is the pins feature; KeyPins is its board key.
const (
	Name    = "pins"
	KeyPins = sdk.KeyPins
)

const featurePage = "page"

// Row is the feature's built-in row.
func Row() sdk.Entry {
	const order = 110

	return sdk.Entry{
		Caps:   []sdk.Capability{sdk.CapStoreOwn},
		Order:  order,
		What:   "Pins on the Patrol page: what the user pinned and how the block shows",
		Icon:   sdk.IconPin,
		Parent: featurePage,
		Needs:  []string{featurePage},
		Hears:  hears(),
	}
}

func hears() []sdk.Hear {
	kinds := deleteKinds()
	out := make([]sdk.Hear, 0, len(kinds))

	for _, k := range kinds {
		out = append(out, sdk.Hear{Kind: k, By: syncSub(k)})
	}

	return out
}

// syncSub is the name of the subscription that syncs the pins on a delete of kind.
func syncSub(kind string) string { return "pins-sync-" + kind }

// The page commands of the module.
const (
	CmdPin      = "pin"
	CmdUnpin    = "unpin"
	CmdPinOrder = "pin-order"
	CmdPinSize  = "pin-size"
	CmdPlace    = "pins-place"
	CmdFold     = "pins-fold"
)

// The kinds of a pin, as the pin table keeps them.
const (
	kindMember  = sdk.PinMember
	kindFeature = sdk.PinFeature
	kindPage    = sdk.PinPage
	kindRecord  = sdk.PinRecord
)

const (
	settingPlace = "place"
	settingFold  = "fold"
	// settingStore is where both are kept, as a Switch names it.
	settingStore = "patrol.db: pin_setting"

	// routeHead is the segments of `patrol/KIND/NAME`.
	routeHead = 3

	// pinArgs is the fields of `pin ROUTE [WIDGET [COLSxROWS [PAGE]]]`.
	pinArgs = 4
)

// pinSizes are the COLSxROWS a pin takes.
func pinSizes() []string {
	var out []string

	for cols := 1; cols <= 4; cols++ {
		for rows := 1; rows <= 2; rows++ {
			out = append(out, fmt.Sprintf("%dx%d", cols, rows))
		}
	}

	return out
}

// A pin is on Patrol's Pins block or in the sidebar's Features block.
const (
	pagePatrol  = "patrol"
	pageSidebar = "sidebar"
)

func pinPages() []string {
	return []string{pagePatrol, pageSidebar}
}

var (
	errRoute  = errors.New("not a pinnable route")
	errTarget = errors.New("nothing to pin")
	errPinned = errors.New("already pinned")
	errRecord = errors.New("a record is temporary and is not pinned")
	errNoPin  = errors.New("no such pin")
	errOrder  = errors.New("pin-order names the pinned ids, each once")
	errSize   = errors.New("size not in the widget's sizes")
	errArg    = errors.New("bad argument")
	errWidget = errors.New("no such widget")
	errEntry  = errors.New("no sidebar entry")
)

// Host is what the module reads of the core.
type Host interface {
	sdk.CoreHost
	page.Boards
	config.Catalog

	// Pin is the pin a feature's module declares under the widget's name.
	Pin(feature, widget string) (sdk.Pin, bool)
	// CommandWhy is why a pin of the feature may not run cmd with args now, "" when it may.
	CommandWhy(feature, cmd string, args map[string]any) string
}

// Pins is the module over h.
type Pins struct {
	h      Host
	synced atomic.Bool

	mu sync.Mutex
	// failed is whether the last build of a pin failed, by its problem's key.
	failed map[string]bool
}

// New is the module over h.
func New(h Host) *Pins { return &Pins{h: h, failed: map[string]bool{}} }

// Sync reports the broken pins to the board's Garage.
func (p *Pins) Sync(ctx context.Context) error {
	items, err := p.rows(ctx)
	if err != nil {
		return err
	}

	f := p.facts()

	// Resolving reads the database, so the pin rows are closed first.
	for i := range items {
		p.resolve(ctx, &items[i], f)
	}

	p.report(items)

	return nil
}

// deleteKinds are the journal kinds of a delete: Clean, fresh start and each feature's prune.
func deleteKinds() []string {
	kinds := []string{sdk.EventStoreCleaned, sdk.EventStoreReset}

	for f := range strings.FieldsSeq("events bus sessions store team issues tasks reviews") {
		kinds = append(kinds, page.PrunedKind(f))
	}

	return kinds
}

// Declaration is the module with no run bound.
func Declaration() sdk.Module {
	kinds := deleteKinds()
	subs := make([]sdk.Subscription, 0, len(kinds))

	for _, k := range kinds {
		subs = append(subs, sdk.Subscription{Name: syncSub(k), Kind: k})
	}

	id := sdk.Field("id", sdk.ArgID)
	size := sdk.Enum("size", pinSizes()...)
	pages := sdk.Enum("page", pinPages()...)

	return sdk.Module{Name: Name, Feature: Row(),
		Keeps:         sdk.Owned{Tables: []string{"pin", "pin_setting"}},
		Subscriptions: subs,
		Commands: []sdk.Command{
			sdk.PageCommand(CmdPin, sdk.Field("route", sdk.ArgRoute), sdk.Field("widget", sdk.ArgWord).Opt(), size.Opt(), pages.Opt()),
			sdk.PageCommand(CmdUnpin, id), sdk.PageCommand(CmdPinOrder, sdk.Field("ids", sdk.ArgIDs)),
			sdk.PageCommand(CmdPinSize, id, sdk.Enum("size", append(pinSizes(), "s", "l")...)),
			sdk.PageCommand(CmdPlace, sdk.Enum("place", "top", "bottom")),
			sdk.PageCommand(CmdFold, sdk.Enum("fold", "folds", "static")),
		},
		Sections: []sdk.BoardSection{
			{Key: KeyPins, Routes: []string{sdk.AllRoutes}, Keeper: true, View: (*PinsView)(nil)},
			{Key: sdk.KeyPinCatalog, Routes: []string{pagePatrol}, Keeper: true, View: []PinView(nil)},
		},
		Switches: []sdk.Switch{
			{Key: CmdPlace, Doc: "Where the Pins block sits on the Patrol page", Default: defaultPlace, Store: settingStore,
				Values: sdk.Choices(CmdPlace, settingPlace, nil, "top", "bottom")},
			{Key: CmdFold, Doc: "Whether the Pins block folds or always stays open", Default: defaultFold, Store: settingStore,
				Values: sdk.Choices(CmdFold, settingFold, nil, "folds", "static")},
		},
	}
}

// Module is Declaration with the command runs and the sections' builds set.
func (p *Pins) Module() sdk.Module {
	m := Declaration()
	runs := map[string]func(context.Context, string) error{
		CmdPin: p.pin, CmdUnpin: p.unpin, CmdPinOrder: p.order, CmdPinSize: p.size,
		CmdPlace: func(ctx context.Context, arg string) error { return p.setting(ctx, settingPlace, arg) },
		CmdFold:  func(ctx context.Context, arg string) error { return p.setting(ctx, settingFold, arg) },
	}

	for i := range m.Commands {
		run := runs[m.Commands[i].Name]
		m.Commands[i].Run = func(ctx context.Context, arg string) (bool, error) {
			if err := run(ctx, arg); err != nil {
				return false, err
			}

			if err := p.Sync(ctx); err != nil {
				return false, err
			}

			sdk.PushPins(p.h)

			return false, nil
		}
	}

	for i := range m.Subscriptions {
		m.Subscriptions[i].Run = p.onDelete
	}

	builds := map[string]func(context.Context) (any, error){
		KeyPins:           func(ctx context.Context) (any, error) { return p.view(ctx) },
		sdk.KeyPinCatalog: func(ctx context.Context) (any, error) { return p.catalog(ctx) },
	}
	for i := range m.Sections {
		m.Sections[i].Build = builds[m.Sections[i].Key]
	}

	settings := map[string]string{CmdPlace: settingPlace, CmdFold: settingFold}
	for i := range m.Switches {
		m.Switches[i].IsSet = sdk.SetByRow(p.h, Name, `SELECT count(*) FROM pin_setting WHERE key = ?`, settings[m.Switches[i].Key])
	}

	m.OnPublish = p.syncOnce
	m.SidebarEntries = p.SidebarEntries

	return m
}

// onDelete re-syncs the broken pins after a delete event.
func (p *Pins) onDelete(ctx context.Context, _ store.Querier, _ *journal.Event) error {
	if err := p.Sync(ctx); err != nil {
		return err
	}

	sdk.PushPins(p.h)

	return nil
}

// syncOnce is the OnPublish hook: it syncs on the first publish of the process and retries after a failure.
func (p *Pins) syncOnce(ctx context.Context) {
	if !p.synced.Load() && p.Sync(ctx) == nil {
		p.synced.Store(true)
	}
}

// target is what a route names: a member or feature by name, a page by its owner and id, a record by table and id.
type target struct{ kind, name, page, table, id string }

// recordRoute is the segments of `patrol/feature/OWNER/record/TABLE/ID`.
const recordRoute = 6

// parseRoute reads `patrol/critters/NAME`, `patrol/feature/NAME`, `…/OWNER/PAGE[/…]` and `…/OWNER/record/TABLE/ID`.
func (p *Pins) parseRoute(route string) (target, error) {
	parts := strings.Split(route, "/")

	parts = p.joinSub(parts)

	if len(parts) >= routeHead && parts[2] != "" {
		switch {
		case parts[1] == "critters" && len(parts) == routeHead:
			return target{kind: kindMember, name: parts[2]}, nil
		case parts[1] != kindFeature:
		case len(parts) == routeHead:
			return target{kind: kindFeature, name: parts[2]}, nil
		case parts[3] == kindRecord:
			if t, ok := recordTarget(parts); ok {
				return t, nil
			}
		case parts[3] != "":
			return target{kind: kindPage, name: parts[2], page: parts[3]}, nil
		}
	}

	return target{}, fmt.Errorf("%w: %q", errRoute, route)
}

// joinSub makes the two segments of a registered sub-feature's name one.
func (p *Pins) joinSub(parts []string) []string {
	if len(parts) > routeHead && parts[1] == kindFeature && p.h.Manifest().Has(parts[2]+"/"+parts[3]) {
		return slices.Concat([]string{parts[0], parts[1], parts[2] + "/" + parts[3]}, parts[4:])
	}

	return parts
}

func recordTarget(parts []string) (target, bool) {
	if len(parts) != recordRoute || parts[4] == "" || parts[5] == "" {
		return target{}, false
	}

	return target{kind: kindRecord, name: parts[2], table: parts[4], id: parts[5]}, true
}

// pinnable is the unescaped route and its target; a record route is refused.
func (p *Pins) pinnable(raw string) (string, target, error) {
	route, err := url.PathUnescape(raw)
	if err != nil {
		return "", target{}, fmt.Errorf("%w: %q", errRoute, raw)
	}

	t, err := p.parseRoute(route)
	if err != nil {
		return "", target{}, err
	}

	if t.kind == kindRecord {
		return "", target{}, fmt.Errorf("%w: %s", errRecord, route)
	}

	return route, t, nil
}

// pin runs `pin ROUTE [WIDGET [COLSxROWS [PAGE]]]`; without them the first widget at its first size on the Patrol page.
func (p *Pins) pin(ctx context.Context, arg string) error {
	f := strings.Fields(arg)
	if len(f) == 0 || len(f) > pinArgs {
		return fmt.Errorf("%w %q", errArg, arg)
	}

	route, t, err := p.pinnable(f[0])
	if err != nil {
		return err
	}

	if why := p.gone(ctx, &t); why != "" {
		return fmt.Errorf("%w: %s", errTarget, why)
	}

	onPage, err := pageArg(f)
	if err != nil {
		return err
	}

	w, cols, rows, err := p.pinChoice(&t, f[1:min(len(f), pinArgs-1)])
	if err != nil {
		return err
	}

	board := p.facts()

	if _, why := p.widgetOf(&t, w.Name, board); why != "" {
		return fmt.Errorf("%w: %s", errTarget, why)
	}

	if onPage == pageSidebar {
		pv := PinView{Route: route, Kind: t.kind, Widget: w.Name, Cols: cols, Rows: rows}
		p.fill(ctx, &pv, board)

		if pv.Entry == nil {
			return fmt.Errorf("%w: %s %s", errEntry, route, w.Name)
		}
	}

	db := p.h.Store(Name).Write()

	var n int

	if err = db.QueryRowContext(ctx, `SELECT COUNT(*) FROM pin WHERE page = ? AND route = ? AND widget = ?`, onPage, route, w.Name).
		Scan(&n); err != nil {
		return fmt.Errorf("pin: %w", err)
	}

	if n > 0 {
		return fmt.Errorf("%w: %s %s", errPinned, route, w.Name)
	}

	_, err = p.h.Store(Name).Write().ExecContext(ctx,
		`INSERT INTO pin (page, route, kind, widget, cols, rows, ord, created)
		 SELECT ?, ?, ?, ?, ?, ?, COALESCE(MAX(ord), 0) + 1, ? FROM pin`,
		onPage, route, t.kind, w.Name, cols, rows, time.Now().Unix())
	if err != nil {
		return fmt.Errorf("pin: %w", err)
	}

	return nil
}

// pageArg is the page of `pin ROUTE [WIDGET [COLSxROWS [PAGE]]]`, Patrol's without one.
func pageArg(fields []string) (string, error) {
	if len(fields) < pinArgs {
		return pagePatrol, nil
	}

	if !slices.Contains(pinPages(), fields[pinArgs-1]) {
		return "", fmt.Errorf("%w: page %q", errArg, fields[pinArgs-1])
	}

	return fields[pinArgs-1], nil
}

// pinChoice is the widget and size of `[WIDGET [COLSxROWS]]`; each defaults to the first.
func (p *Pins) pinChoice(t *target, rest []string) (w sdk.Widget, cols, rows int, err error) {
	w = p.widgetFor(t.kind, t.name)

	if len(rest) > 0 {
		var ok bool
		if w, ok = p.pinWidget(t, rest[0]); !ok {
			return w, 0, 0, fmt.Errorf("%w: %q", errWidget, rest[0])
		}
	}

	size := w.Sizes[0]
	if len(rest) > 1 {
		size = rest[1]
	}

	cols, rows, ok := parseSize(size)
	if !ok || !slices.Contains(w.Sizes, size) {
		return w, 0, 0, fmt.Errorf("%w: %q, one of %s", errSize, size, strings.Join(w.Sizes, " "))
	}

	return w, cols, rows, nil
}

func (p *Pins) unpin(ctx context.Context, arg string) error {
	id, err := strconv.ParseInt(arg, 10, 64)
	if err != nil {
		return fmt.Errorf("%w %q", errArg, arg)
	}

	res, err := p.h.Store(Name).Write().ExecContext(ctx, `DELETE FROM pin WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("unpin: %w", err)
	}

	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("%w: %d", errNoPin, id)
	}

	return nil
}

// parseIDs reads the pin ids of `pin-order`.
func parseIDs(arg string) ([]int64, error) {
	var ids []int64

	for f := range strings.FieldsSeq(arg) {
		id, err := strconv.ParseInt(f, 10, 64)
		if err != nil {
			return nil, fmt.Errorf("%w %q", errArg, arg)
		}

		ids = append(ids, id)
	}

	return ids, nil
}

// order puts the pins of one page in the order given, which names exactly that page's ids; the pins keep the slots
// their order values hold, so another page's pins stay where they are.
func (p *Pins) order(ctx context.Context, arg string) error {
	ids, err := parseIDs(arg)
	if err != nil {
		return err
	}

	err = p.h.Store(Name).Write().Tx(ctx, func(ctx context.Context, tx store.Querier) error {
		var onPage string
		if qerr := tx.QueryRowContext(ctx, `SELECT page FROM pin WHERE id = ?`, ids[0]).Scan(&onPage); errors.Is(qerr, sql.ErrNoRows) {
			return errOrder
		} else if qerr != nil {
			return fmt.Errorf("page: %w", qerr)
		}

		current, slots, perr := pinSlots(ctx, tx, onPage)
		if perr != nil {
			return perr
		}

		if !slices.Equal(slices.Sorted(slices.Values(ids)), current) {
			return errOrder
		}

		for i, id := range ids {
			if _, xerr := tx.ExecContext(ctx, `UPDATE pin SET ord = ? WHERE id = ?`, slots[i], id); xerr != nil {
				return fmt.Errorf("set ord: %w", xerr)
			}
		}

		return nil
	})
	if errors.Is(err, errOrder) {
		return errOrder
	}

	if err != nil {
		return fmt.Errorf("pin-order: %w", err)
	}

	return nil
}

// pinSlots are the ids of a page's pins, ascending, and their order values, ascending.
func pinSlots(ctx context.Context, tx store.Querier, onPage string) (ids, slots []int64, err error) {
	rows, err := tx.QueryContext(ctx, `SELECT id, ord FROM pin WHERE page = ? ORDER BY id`, onPage)
	if err != nil {
		return nil, nil, err
	}

	defer rows.Close()

	for rows.Next() {
		var id, ord int64
		if err := rows.Scan(&id, &ord); err != nil {
			return nil, nil, err //nolint:wrapcheck // order wraps it
		}

		ids, slots = append(ids, id), append(slots, ord)
	}

	if err := rows.Err(); err != nil {
		return nil, nil, err //nolint:wrapcheck // order wraps it
	}

	slices.Sort(slots)

	return ids, slots, nil
}

// size runs `pin-size ID COLSxROWS`; the size must be one of the pin's widget; s and l stand for its smallest and largest.
func (p *Pins) size(ctx context.Context, arg string) error {
	idArg, size, _ := strings.Cut(arg, " ")

	id, err := strconv.ParseInt(idArg, 10, 64)
	if err != nil {
		return fmt.Errorf("%w %q", errArg, arg)
	}

	var kind, route, widget string
	if err = p.h.Store(Name).Write().QueryRowContext(ctx, `SELECT kind, route, widget FROM pin WHERE id = ?`, id).
		Scan(&kind, &route, &widget); errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("%w: %d", errNoPin, id)
	} else if err != nil {
		return fmt.Errorf("pin-size: %w", err)
	}

	w := coreWidget(kind)

	if t, perr := p.parseRoute(route); perr == nil && t.kind == kindFeature {
		var found bool
		if w, found = p.pinWidget(&t, widget); !found {
			return fmt.Errorf("%w: %q", errWidget, widget)
		}
	}

	switch size {
	case "s":
		size = w.Sizes[0]
	case "l":
		size = w.Sizes[len(w.Sizes)-1]
	}

	cols, rows, ok := parseSize(size)
	if !ok || !slices.Contains(w.Sizes, size) {
		return fmt.Errorf("%w: %q, one of %s", errSize, size, strings.Join(w.Sizes, " "))
	}

	if _, err = p.h.Store(Name).Write().ExecContext(ctx, `UPDATE pin SET cols = ?, rows = ? WHERE id = ?`, cols, rows, id); err != nil {
		return fmt.Errorf("pin-size: %w", err)
	}

	return nil
}

// The sizes of the core widgets, from the smallest up.
const (
	size1x1 = "1x1"
	size2x1 = "2x1"
	size2x2 = "2x2"
	size4x1 = "4x1"
)

// coreWidget is the widget of a kind.
func coreWidget(kind string) sdk.Widget {
	switch kind {
	case kindMember, kindFeature:
		return sdk.Widget{Name: kind, Sizes: []string{size1x1, size2x1, size2x2}}
	default:
		return sdk.Widget{Name: kind, Sizes: []string{size2x1, size4x1}}
	}
}

// widgetFor is the default widget of a pin: a built-in feature's first own one, else the core widget of the kind.
func (p *Pins) widgetFor(kind, name string) sdk.Widget {
	if kind == kindFeature && !p.h.Manifest().IsLocal(name) {
		if ws := p.h.Manifest().WidgetsOf(name); len(ws) > 0 {
			return ws[0]
		}
	}

	return coreWidget(kind)
}

// pinWidget is the widget a pin names: a feature's manifest widget or the kind's core widget.
func (p *Pins) pinWidget(t *target, name string) (sdk.Widget, bool) {
	if t.kind == kindFeature {
		for _, w := range p.h.Manifest().WidgetsOf(t.name) {
			if w.Name == name {
				return w, true
			}
		}
	}

	if w := coreWidget(t.kind); w.Name == name {
		return w, true
	}

	return sdk.Widget{}, false
}

// parseSize reads COLSxROWS.
func parseSize(s string) (cols, rows int, ok bool) {
	c, r, found := strings.Cut(s, "x")
	if !found {
		return 0, 0, false
	}

	cols, err1 := strconv.Atoi(c)
	rows, err2 := strconv.Atoi(r)

	return cols, rows, err1 == nil && err2 == nil
}

func (p *Pins) setting(ctx context.Context, key, value string) error {
	_, err := p.h.Store(Name).Write().ExecContext(ctx,
		`INSERT INTO pin_setting (key, value) VALUES (?, ?) ON CONFLICT (key) DO UPDATE SET value = excluded.value`, key, value)
	if err != nil {
		return fmt.Errorf("pins setting %s: %w", key, err)
	}

	return nil
}
