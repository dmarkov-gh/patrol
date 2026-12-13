package pins

import (
	"cmp"
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"modernc.org/sqlite"

	busfeature "patrol/features/bus"
	claudefeature "patrol/features/claude"
	dockerfeature "patrol/features/docker"
	errorsfeature "patrol/features/errors"
	eventsfeature "patrol/features/events"
	kindfeature "patrol/features/kind"
	netfeature "patrol/features/net"
	storefeature "patrol/features/store"
	"patrol/internal/dashboard"
	"patrol/internal/features"
	"patrol/internal/journal"
	"patrol/internal/paths"
	"patrol/internal/roster"
	"patrol/internal/session"
	"patrol/internal/store"
	"patrol/internal/store/storetest"
	"patrol/internal/web"
	"patrol/sdk"
	"patrol/sdk/area"
	"patrol/sdk/sdktest"
)

// host is a features.Host over one database; the rest of the interface is nil.
type host struct {
	features.Host

	db     *sql.DB
	man    *features.Manifest
	board  *dashboard.Keeper
	pushed []string
	ready  map[string]bool
	pins   map[string][]features.Pin
	why    map[string]string
	said   []string
}

func (h *host) Pin(feature, widget string) (features.Pin, bool) {
	for _, pin := range h.pins[feature] {
		if pin.Name == widget {
			return pin, true
		}
	}

	return features.Pin{}, false
}
func (h *host) CommandWhy(_, cmd string, _ map[string]any) string { return h.why[cmd] }
func (h *host) Failf(_ context.Context, key, format string, args ...any) {
	h.said = append(h.said, key+": "+fmt.Sprintf(format, args...))
}
func (h *host) Dismiss(key string) { h.said = append(h.said, "dismiss "+key) }

func (h *host) TableOwner(table string) string {
	return map[string]string{"delivery": "bus", "event": "events"}[table]
}
func (h *host) Manifest() *features.Manifest { return h.man }
func (h *host) Board() *dashboard.Keeper     { return h.board }
func (h *host) Store(string) *sdk.Store {
	if h.db == nil {
		return nil
	}

	return sdktest.OwnStore("test", h.db)
}
func (h *host) Ready(feature string) bool { return h.ready[feature] }
func (h *host) Push(keys ...string)       { h.pushed = append(h.pushed, keys...) }

func open(t *testing.T) (*Pins, *host) {
	t.Helper()

	return openPins(t, nil)
}

// widget is a pin with an empty body.
func widget(name string, sizes ...string) features.Pin {
	return features.Pin{Name: name, Sizes: sizes,
		Build: func(context.Context, string) (features.PinBody, error) { return features.PinBody{}, nil }}
}

// openPins is the module over a host whose features have the pins own beside claude's.
func openPins(t *testing.T, own map[string][]features.Pin) (*Pins, *host) {
	t.Helper()

	db, err := storetest.Open(t, &paths.Paths{DB: filepath.Join(t.TempDir(), "patrol.db")})
	if err != nil {
		t.Fatal(err)
	}

	pins := map[string][]features.Pin{"claude": claudefeature.Declaration().Pins}
	maps.Copy(pins, own)

	rows := features.Set{
		"bus": busfeature.Row(), "claude": claudefeature.Row(), "docker": dockerfeature.Row(), "errors": errorsfeature.Row(),
		"events": eventsfeature.Row(), "kind": kindfeature.Row(), "net": netfeature.Row(), "store": storefeature.Row(),
	}

	for name, list := range pins {
		if row, ok := rows[name]; ok {
			row.Widgets = features.PinWidgets(list)
			for i := range row.Widgets {
				row.Jobs = append(row.Jobs, row.Widgets[i].Jobs...)
			}

			rows[name] = row
		}
	}

	man, err := features.NewManifest(rows, nil)
	if err != nil {
		t.Fatal(err)
	}

	h := &host{db: db, man: man, board: dashboard.NewKeeper("", man, nil), ready: map[string]bool{"docker": true}, pins: pins}

	return New(h), h
}

// setLocal adds the local feature sample with its pins of h.
func setLocal(t *testing.T, h *host) {
	t.Helper()

	row := features.Feature{What: "a sample", Publishes: features.Kinds("sample.*"), Widgets: features.PinWidgets(h.pins["sample"])}
	if err := h.man.SetLocal(features.Set{"sample": row}); err != nil {
		t.Fatal(err)
	}
}

func lineText(p *features.PinPart) string {
	var b strings.Builder
	for _, s := range p.Spans {
		b.WriteString(s.Text)
	}

	return b.String()
}

// run sends the page command to the module as the page does.
func run(t *testing.T, p *Pins, name, arg string) error {
	t.Helper()

	for _, c := range p.Module().Commands {
		if c.Name == name {
			_, err := c.Run(t.Context(), arg)

			return err
		}
	}

	t.Fatalf("no command %s", name)

	return nil
}

func mustRun(t *testing.T, p *Pins, name, arg string) {
	t.Helper()

	if err := run(t, p, name, arg); err != nil {
		t.Fatalf("%s %s: %v", name, arg, err)
	}
}

func view(t *testing.T, p *Pins) *PinsView {
	t.Helper()

	v, err := p.view(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	return v
}

func routes(v *PinsView) []string {
	out := make([]string, 0, len(v.Items))
	for i := range v.Items {
		out = append(out, v.Items[i].Route)
	}

	return out
}

func wantRoutes(t *testing.T, p *Pins, want ...string) *PinsView {
	t.Helper()

	v := view(t, p)
	if got := routes(v); !slices.Equal(got, want) {
		t.Fatalf("routes = %v, want %v", got, want)
	}

	return v
}

func itoa(id int64) string { return strconv.FormatInt(id, 10) }

func TestPinSubFeature(t *testing.T) {
	t.Parallel()

	route := "patrol/feature/claude/work"
	p, h := open(t)
	h.pins["claude/work"] = []features.Pin{widget("account", "2x1", "4x1", "4x2")}

	if got, err := p.parseRoute(route); err != nil || got != (target{kind: kindPage, name: "claude", page: "work"}) {
		t.Fatalf("parseRoute without the sub-feature = %+v, %v, want page work of claude", got, err)
	}

	account := features.Widget{Name: "account", Sizes: []string{"2x1", "4x1", "4x2"}}

	if err := p.h.Manifest().SetSubs(features.Set{"claude/work": {Parent: "claude", Needs: []string{"claude"}, Widgets: []features.Widget{account}}}); err != nil {
		t.Fatal(err)
	}

	if got, err := p.parseRoute(route); err != nil || got != (target{kind: kindFeature, name: "claude/work"}) {
		t.Fatalf("parseRoute = %+v, %v, want feature claude/work", got, err)
	}

	mustRun(t, p, CmdPin, route)

	it := wantRoutes(t, p, route).Items[0]
	if it.Kind != "feature" || it.Label != "claude/work" || it.Broken != "" {
		t.Errorf("sub-feature pin = %+v", it)
	}

	wantWidget(t, it.Widget, it.Cols, it.Rows, "account", 2, 1)
}

func wantWidget(t *testing.T, widget string, cols, rows int, wantWidget string, wantCols, wantRows int) {
	t.Helper()

	if widget != wantWidget || cols != wantCols || rows != wantRows {
		t.Errorf("pin widget = %q at %dx%d, want %q at %dx%d", widget, cols, rows, wantWidget, wantCols, wantRows)
	}
}

func TestPinEncodedSlash(t *testing.T) {
	t.Parallel()

	p, _ := open(t)

	if err := p.h.Manifest().SetSubs(features.Set{"claude/patrol": {Parent: "claude", Needs: []string{"claude"}}}); err != nil {
		t.Fatal(err)
	}

	for _, c := range p.Module().Commands {
		if line, err := c.Line(map[string]json.RawMessage{"route": json.RawMessage(`"patrol/feature/claude%2Fpatrol"`)}); c.Name == CmdPin &&
			(err != nil || line != "patrol/feature/claude%2Fpatrol") {
			t.Fatalf("pin renders %q, %v from a %%2F route", line, err)
		}
	}

	mustRun(t, p, CmdPin, "patrol/feature/claude%2Fpatrol")

	if v := wantRoutes(t, p, "patrol/feature/claude/patrol"); v.Items[0].Broken != "" {
		t.Errorf("pin = %+v", v.Items[0])
	}
}

func TestPinCommands(t *testing.T) {
	t.Parallel()

	p, h := open(t)

	if v := view(t, p); v.Items == nil || len(v.Items) != 0 {
		t.Fatalf("empty view = %+v", v)
	}

	mustRun(t, p, CmdPin, "patrol/feature/docker")
	mustRun(t, p, CmdPin, "patrol/critters/designer")

	v := wantRoutes(t, p, "patrol/feature/docker", "patrol/critters/designer")
	feat, member := v.Items[0], v.Items[1]
	body := featureBody("docker", true)

	want := PinView{
		ID: feat.ID, Page: "patrol", Route: "patrol/feature/docker", Kind: "feature", Widget: "feature", Name: "Feature", Cols: 1, Rows: 1,
		Sizes: []string{"1x1", "2x1", "2x2"}, Size: "s", Label: "docker", Body: &body,
		Entry: &sdk.PinEntry{Tone: sdk.ToneDone, Text: "docker", Word: &sdk.PinSpan{Text: "ready", Tone: sdk.ToneDone}},
	}
	if !reflect.DeepEqual(feat, want) {
		t.Fatalf("feature pin = %+v, want %+v", feat, want)
	}

	if member.Kind != "member" || member.Label == "" || member.Broken != "" {
		t.Fatalf("member pin = %+v", member)
	}

	mustRun(t, p, CmdPinOrder, itoa(member.ID)+" "+itoa(feat.ID))
	wantRoutes(t, p, "patrol/critters/designer", "patrol/feature/docker")

	mustRun(t, p, CmdPinSize, itoa(feat.ID)+" l")

	feat.Size, feat.Cols, feat.Rows = "l", 2, 2

	if got := view(t, p).Items[1]; !reflect.DeepEqual(got, feat) {
		t.Fatalf("after pin-size = %+v, want %+v", got, feat)
	}

	mustRun(t, p, CmdUnpin, itoa(member.ID))
	wantRoutes(t, p, "patrol/feature/docker")

	if want := slices.Repeat([]string{KeyPins, sdk.KeyPinCatalog}, 5); !slices.Equal(h.pushed, want) {
		t.Fatalf("pushed %v, want %v", h.pushed, want)
	}

	h.ready["docker"] = false

	if got := view(t, p).Items[0].Body; got.Tone != sdk.ToneFail || lineText(&got.Parts[0]) != "down" {
		t.Fatalf("body of a feature not ready = %+v", got)
	}
}

func TestPinRefuses(t *testing.T) {
	t.Parallel()

	p, h := open(t)

	mustRun(t, p, CmdPin, "patrol/feature/docker")
	mustRun(t, p, CmdPin, "patrol/feature/errors/garage")
	mustRun(t, p, CmdPin, "patrol/critters/designer")

	v := view(t, p)
	docker, page, member := v.Items[0], v.Items[1], v.Items[2]

	if page.Kind != "page" || page.Label != "garage" {
		t.Fatalf("page pin = %+v", page)
	}

	pushed := len(h.pushed)
	two := itoa(docker.ID) + " " + itoa(page.ID)

	for _, c := range []struct{ name, arg string }{
		{CmdPin, "patrol/critters/nobody"},
		{CmdPin, "patrol/feature/nothing"},
		{CmdPin, "patrol/feature/errors/nopage"},
		{CmdPin, "patrol/feature/store/garage"},
		{CmdPin, "patrol/feature/team/nick"},
		{CmdPin, "patrol/feature/docker"},
		{CmdPin, "patrol/feature/errors/record/1"},
		{CmdPin, "patrol/feature/errors/record/delivery/1"},
		{CmdPin, "patrol/feature/bus/record/delivery/1/extra"},
		{CmdPin, "patrol/feature/bus/record/delivery"},
		{CmdPin, "patrol/feature/bus/record/delivery/999"},
		{CmdPin, "patrol/feature/bus/record/nothing/1"},
		{CmdPin, "patrol/elsewhere"},
		{CmdPinSize, itoa(page.ID) + " 2x2"},
		{CmdPinSize, itoa(page.ID) + " 3x1"},
		{CmdPinSize, itoa(docker.ID) + " 4x1"},
		{CmdPinSize, itoa(docker.ID) + " 5x1"},
		{CmdPinSize, itoa(docker.ID)},
		{CmdPinSize, "999 s"},
		{CmdPinOrder, two},
		{CmdPinOrder, two + " " + itoa(member.ID) + " " + itoa(member.ID+1)},
		{CmdPinOrder, itoa(docker.ID) + " " + two},
		{CmdUnpin, "999"},
	} {
		if err := run(t, p, c.name, c.arg); err == nil {
			t.Errorf("%s %s: no error", c.name, c.arg)
		}
	}

	if len(h.pushed) != pushed {
		t.Errorf("a refused command pushed: %v", h.pushed[pushed:])
	}

	wantRoutes(t, p, "patrol/feature/docker", "patrol/feature/errors/garage", "patrol/critters/designer")
}

func wantGrid(t *testing.T, v *PinsView, id int64, cols, rows int, size string) {
	t.Helper()

	for i := range v.Items {
		if it := &v.Items[i]; it.ID == id && (it.Cols != cols || it.Rows != rows || it.Size != size) {
			t.Fatalf("pin %d: %dx%d %s, want %dx%d %s", id, it.Cols, it.Rows, it.Size, cols, rows, size)
		}
	}
}

func TestPinSizeGrid(t *testing.T) {
	t.Parallel()

	p, _ := open(t)

	mustRun(t, p, CmdPin, "patrol/feature/docker")
	mustRun(t, p, CmdPin, "patrol/feature/errors/garage")

	v := view(t, p)
	feat, page := v.Items[0], v.Items[1]

	if page.Cols != 2 || page.Rows != 1 {
		t.Fatalf("page pin starts at %dx%d, want 2x1", page.Cols, page.Rows)
	}

	for _, c := range []struct {
		id         int64
		arg        string
		cols, rows int
		size       string
	}{
		{feat.ID, "2x1", 2, 1, "l"},
		{feat.ID, "2x2", 2, 2, "l"},
		{feat.ID, "1x1", 1, 1, "s"},
		{feat.ID, "l", 2, 2, "l"},
		{feat.ID, "s", 1, 1, "s"},
		{page.ID, "4x1", 4, 1, "l"},
		{page.ID, "s", 2, 1, "s"},
		{page.ID, "l", 4, 1, "l"},
	} {
		mustRun(t, p, CmdPinSize, itoa(c.id)+" "+c.arg)
		wantGrid(t, view(t, p), c.id, c.cols, c.rows, c.size)
	}

	err := run(t, p, CmdPinSize, itoa(page.ID)+" 2x2")
	if err == nil || !strings.Contains(err.Error(), "2x1 4x1") {
		t.Fatalf("size outside the widget: %v, want the allowed sizes listed", err)
	}
}

func TestFeaturePinOwnWidget(t *testing.T) {
	t.Parallel()

	p, _ := openPins(t, map[string][]features.Pin{"docker": {widget("dock", "1x2", "3x2")}})

	mustRun(t, p, CmdPin, "patrol/feature/docker")
	mustRun(t, p, CmdPin, "patrol/feature/store")

	v := view(t, p)
	own, core := v.Items[0], v.Items[1]

	if own.Widget != "dock" || own.Cols != 1 || own.Rows != 2 || !slices.Equal(own.Sizes, []string{"1x2", "3x2"}) {
		t.Fatalf("own widget pin = %+v", own)
	}

	if core.Widget != "feature" || !slices.Equal(core.Sizes, []string{"1x1", "2x1", "2x2"}) {
		t.Fatalf("core widget pin = %+v", core)
	}

	mustRun(t, p, CmdPinSize, itoa(own.ID)+" 3x2")

	if got := view(t, p).Items[0]; got.Cols != 3 || got.Rows != 2 {
		t.Fatalf("after pin-size = %dx%d", got.Cols, got.Rows)
	}
}

func TestFeaturePinStoredCoreWidget(t *testing.T) {
	t.Parallel()

	p, h := openPins(t, map[string][]features.Pin{"docker": {widget("account", "2x1", "4x1", "4x2")}})

	mustRun(t, p, CmdPin, "patrol/feature/docker")
	mustRun(t, p, CmdPin, "patrol/feature/store")

	setSize := func(cols, rows int) {
		t.Helper()

		if _, err := h.db.ExecContext(t.Context(), `UPDATE pin SET widget = 'feature', cols = ?, rows = ?`, cols, rows); err != nil {
			t.Fatal(err)
		}
	}

	setSize(2, 1)

	v := view(t, p)

	if v.Items[0].Widget != "feature" || v.Items[1].Widget != "feature" {
		t.Fatalf("widgets = %q, %q, want feature, feature", v.Items[0].Widget, v.Items[1].Widget)
	}

	if err := run(t, p, CmdPinSize, itoa(v.Items[0].ID)+" 4x2"); err == nil {
		t.Fatal("4x2 accepted for the core widget")
	}

	mustRun(t, p, CmdPinSize, itoa(v.Items[0].ID)+" 2x2")
	wantGrid(t, view(t, p), v.Items[0].ID, 2, 2, "l")
}

func TestPinWidgetAndSize(t *testing.T) {
	t.Parallel()

	p, _ := openPins(t, map[string][]features.Pin{"docker": {widget("account", "2x1", "4x1", "4x2"), widget("usage", "1x1", "2x1")}})

	mustRun(t, p, CmdPin, "patrol/feature/docker usage 2x1")
	mustRun(t, p, CmdPin, "patrol/feature/docker account")
	mustRun(t, p, CmdPin, "patrol/feature/docker feature 2x2")

	v := view(t, p)
	if len(v.Items) != 3 {
		t.Fatalf("pins = %d, want 3", len(v.Items))
	}

	for i, want := range []struct {
		widget     string
		cols, rows int
	}{{"usage", 2, 1}, {"account", 2, 1}, {"feature", 2, 2}} {
		it := &v.Items[i]
		if it.Widget != want.widget || it.Cols != want.cols || it.Rows != want.rows {
			t.Errorf("pin %d = %s %dx%d, want %s %dx%d", i, it.Widget, it.Cols, it.Rows, want.widget, want.cols, want.rows)
		}
	}

	for _, arg := range []string{
		"patrol/feature/docker usage 1x1",
		"patrol/feature/docker feature",
		"patrol/feature/docker nope",
		"patrol/feature/docker usage 4x2",
		"patrol/feature/docker usage 2x1 extra",
	} {
		if err := run(t, p, CmdPin, arg); err == nil {
			t.Errorf("pin %q accepted", arg)
		}
	}

	if got := len(view(t, p).Items); got != 3 {
		t.Errorf("pins after the refusals = %d, want 3", got)
	}
}

func TestFeaturePinActions(t *testing.T) {
	t.Parallel()

	dock := widget("dock", "1x1")
	dock.Jobs, dock.Commands = []string{"docker-usage"}, []string{"docker-start"}
	dock.Build = func(context.Context, string) (features.PinBody, error) {
		return features.PinBody{Buttons: []features.PinButton{{Cmd: "docker-prune", Args: map[string]any{"what": "images"}, Label: "Prune", Confirm: "Prune the images?"}}}, nil
	}

	p, h := openPins(t, map[string][]features.Pin{"docker": {dock}, "net": {widget("net", "1x1")}})
	h.why = map[string]string{"docker-prune": "docker lacks exec"}

	mustRun(t, p, CmdPin, "patrol/feature/docker")
	mustRun(t, p, CmdPin, "patrol/feature/net")
	mustRun(t, p, CmdPin, "patrol/critters/designer")

	v := view(t, p)

	wantOwn := []PinAction{
		{Cmd: "refresh", Args: map[string]any{"jobs": []string{"docker-usage"}}, Label: "Refresh"},
		{Cmd: "docker-start", Label: "Docker start"},
		{Cmd: "docker-prune", Args: map[string]any{"what": "images"}, Label: "Prune", Confirm: "Prune the images?", Off: "docker lacks exec"},
	}
	if got := v.Items[0].Actions; !reflect.DeepEqual(got, wantOwn) {
		t.Fatalf("own widget actions = %+v, want %+v", got, wantOwn)
	}

	if got := v.Items[1].Actions; got != nil {
		t.Fatalf("widget without jobs actions = %+v, want none", got)
	}

	if got := v.Items[2].Actions; got != nil {
		t.Fatalf("member actions = %+v, want none", got)
	}
}

// broken is the board's broken pins.
func broken(h *host) []dashboard.BrokenPin {
	var got []dashboard.BrokenPin

	h.board.View(func(b *dashboard.Board) { got = b.BrokenPins })

	return got
}

// insertGone adds a pin row on a feature that does not exist and returns its id.
func insertGone(t *testing.T, h *host) int64 {
	t.Helper()

	res, err := h.db.ExecContext(t.Context(), `INSERT INTO pin (route, kind, widget, cols, rows, ord, created) VALUES ('patrol/feature/gone', 'feature', 'feature', 1, 1, 9, 1)`)
	if err != nil {
		t.Fatal(err)
	}

	id, err := res.LastInsertId()
	if err != nil {
		t.Fatal(err)
	}

	return id
}

func TestSyncReportsBroken(t *testing.T) {
	t.Parallel()

	p, h := open(t)

	mustRun(t, p, CmdPin, "patrol/feature/docker")

	id := insertGone(t, h)

	mustRun(t, p, CmdPin, "patrol/critters/designer")

	want := []dashboard.BrokenPin{{ID: id, Route: "patrol/feature/gone", Why: "feature gone is gone", Feature: Name}}
	if got := broken(h); !slices.Equal(got, want) {
		t.Fatalf("broken pins = %+v, want %+v", got, want)
	}

	mustRun(t, p, CmdUnpin, itoa(id))

	if got := broken(h); len(got) != 0 {
		t.Fatalf("broken pins after unpin = %+v, want none", got)
	}
}

// insertDelivery adds a delivery row and returns its route.
func insertDelivery(t *testing.T, h *host) (id int64, route string) {
	t.Helper()

	res, err := h.db.ExecContext(t.Context(), `INSERT INTO delivery (at, channel, recipient, sender, body) VALUES (100, 'run', 'steward', 'patrol', 'look')`)
	if err != nil {
		t.Fatal(err)
	}

	if id, err = res.LastInsertId(); err != nil {
		t.Fatal(err)
	}

	return id, "patrol/feature/bus/record/delivery/" + itoa(id)
}

// insertRecordPin stores a record pin directly, as one made before `pin` refused records.
func insertRecordPin(t *testing.T, h *host, route string) {
	t.Helper()

	_, err := h.db.ExecContext(t.Context(),
		`INSERT INTO pin (route, kind, widget, cols, rows, ord, created) VALUES (?, 'record', 'record', 2, 1, 1, 100)`, route)
	if err != nil {
		t.Fatal(err)
	}
}

func TestPinRecordRefused(t *testing.T) {
	t.Parallel()

	p, h := open(t)
	_, route := insertDelivery(t, h)

	if err := run(t, p, CmdPin, route); !errors.Is(err, errRecord) {
		t.Fatalf("pin record err = %v, want %v", err, errRecord)
	}

	wantRoutes(t, p)
}

func TestPinRecord(t *testing.T) {
	t.Parallel()

	p, h := open(t)
	id, route := insertDelivery(t, h)

	if got, err := p.parseRoute(route); err != nil || got != (target{kind: kindRecord, name: "bus", table: "delivery", id: itoa(id)}) {
		t.Fatalf("parseRoute = %+v, %v", got, err)
	}

	insertRecordPin(t, h, route)

	body := recordBody("delivery", itoa(id), "queued")
	want := PinView{
		Page: "patrol", Route: route, Kind: "record", Widget: "record", Name: "Record", Cols: 2, Rows: 1, Sizes: []string{"2x1", "4x1"}, Size: "s",
		Label: "delivery", Body: &body,
	}
	got := wantRoutes(t, p, route).Items[0]
	want.ID = got.ID

	if !reflect.DeepEqual(got, want) {
		t.Fatalf("record pin = %+v, want %+v", got, want)
	}
}

func TestPinRecordBroken(t *testing.T) {
	t.Parallel()

	p, h := open(t)
	id, route := insertDelivery(t, h)

	insertRecordPin(t, h, route)

	if _, err := h.db.ExecContext(t.Context(), `DELETE FROM delivery WHERE id = ?`, id); err != nil {
		t.Fatal(err)
	}

	if err := p.Sync(t.Context()); err != nil {
		t.Fatal(err)
	}

	why := "record delivery/" + itoa(id) + " is gone"

	if it := view(t, p).Items[0]; it.Broken != why || it.Label != "" || it.Body != nil {
		t.Fatalf("pin = %+v, want broken %q", it, why)
	}

	if got := broken(h); len(got) != 1 || got[0].Why != why || got[0].Route != route {
		t.Fatalf("broken pins = %+v", got)
	}
}

func TestDeleteEventSyncsBrokenPins(t *testing.T) {
	t.Parallel()

	for _, kind := range deleteKinds() {
		t.Run(kind, func(t *testing.T) {
			t.Parallel()

			p, h := open(t)
			id, route := insertDelivery(t, h)

			insertRecordPin(t, h, route)

			if _, err := h.db.ExecContext(t.Context(), `DELETE FROM delivery WHERE id = ?`, id); err != nil {
				t.Fatal(err)
			}

			h.pushed = nil

			var sub *features.Subscription

			m := p.Module()
			for i := range m.Subscriptions {
				if m.Subscriptions[i].Kind == kind {
					sub = &m.Subscriptions[i]
				}
			}

			if sub == nil {
				t.Fatalf("no subscription on %s", kind)
			}

			if err := sub.Run(t.Context(), h.db, &journal.Event{Kind: kind}); err != nil {
				t.Fatal(err)
			}

			if got := broken(h); len(got) != 1 || got[0].Route != route {
				t.Fatalf("broken pins = %+v, want %s", got, route)
			}

			if !slices.Contains(h.pushed, KeyPins) {
				t.Fatalf("pushed = %v, want %s", h.pushed, KeyPins)
			}
		})
	}
}

func TestDeclarationSubscribesDeleteKinds(t *testing.T) {
	t.Parallel()

	names := map[string]bool{}
	kinds := map[string]bool{}

	for _, s := range Declaration().Subscriptions {
		if names[s.Name] {
			t.Fatalf("duplicate subscription name %s", s.Name)
		}

		names[s.Name] = true
		kinds[s.Kind] = true
	}

	for _, k := range []string{
		"store.cleaned", "store.reset", "events.pruned", "bus.pruned", "sessions.pruned", "store.pruned",
		"team.pruned", "issues.pruned", "tasks.pruned", "reviews.pruned",
	} {
		if !kinds[k] {
			t.Errorf("no subscription on %s", k)
		}
	}
}

func TestSyncOnSidebar(t *testing.T) {
	t.Parallel()

	p, h := open(t)

	id := insertGone(t, h)

	p.Module().OnPublish(t.Context())

	if got := broken(h); len(got) != 1 || got[0].ID != id {
		t.Fatalf("broken pins = %+v, want pin %d", got, id)
	}
}

func TestPinsSettings(t *testing.T) {
	t.Parallel()

	p, _ := open(t)

	if v := view(t, p); v.Place != "top" || v.Fold != "folds" {
		t.Fatalf("defaults = %s/%s", v.Place, v.Fold)
	}

	mustRun(t, p, CmdPlace, "bottom")
	mustRun(t, p, CmdFold, "static")

	if v := view(t, p); v.Place != "bottom" || v.Fold != "static" {
		t.Fatalf("set = %s/%s", v.Place, v.Fold)
	}

	mustRun(t, p, CmdPlace, "top")

	if v := view(t, p); v.Place != "top" || v.Fold != "static" {
		t.Fatalf("place back = %s/%s", v.Place, v.Fold)
	}
}

func TestPinBroken(t *testing.T) {
	t.Parallel()

	p, h := open(t)

	for i, r := range []struct{ route, kind string }{
		{"patrol/critters/removed", "member"},
		{"patrol/feature/removed", "feature"},
		{"patrol/feature/errors/removed", "page"},
	} {
		_, err := h.db.ExecContext(t.Context(), `INSERT INTO pin (route, kind, widget, cols, rows, ord, created) VALUES (?, ?, ?, 1, 1, ?, 1)`,
			r.route, r.kind, r.kind, i+1)
		if err != nil {
			t.Fatal(err)
		}
	}

	want := []string{"member removed is gone", "feature removed is gone", "page removed of errors is gone"}

	for i, it := range view(t, p).Items {
		if it.Broken != want[i] || it.Label != "" || it.Body != nil {
			t.Errorf("pin %d = %+v, want broken %q and no label", i, it, want[i])
		}
	}
}

func TestPinOwnWidgetBroken(t *testing.T) {
	t.Parallel()

	p, h := openPins(t, map[string][]features.Pin{"sample": {widget("links", "1x1")}})
	setLocal(t, h)
	mustRun(t, p, CmdPin, "patrol/feature/sample links")
	mustRun(t, p, CmdPin, "patrol/feature/sample")

	off := func(by string) {
		h.board.Update(func(b *dashboard.Board) { b.Features = []web.FeatureRow{{Name: "sample", OffBy: by}} })
	}

	want := func(why string) {
		t.Helper()

		v := view(t, p)
		if got := v.Items[0]; got.Broken != why || (got.Body == nil) != (why != "") {
			t.Errorf("own pin = %+v, want broken %q", got, why)
		}

		if why != "" && (len(broken(h)) == 0 || broken(h)[0].Why != why) || why == "" && len(broken(h)) != 0 {
			t.Errorf("broken pins = %+v, want %q", broken(h), why)
		}
	}

	want("")

	if got := view(t, p).Items[1]; got.Widget != "feature" {
		t.Errorf("default pin of a local feature = %+v, want the core widget", got)
	}

	off("sample")
	want("turned off by you: sample")

	if err := run(t, p, CmdPin, "patrol/feature/sample links 1x1 issues"); !errors.Is(err, errTarget) {
		t.Errorf("pin of an off feature's own widget: %v, want %v", err, errTarget)
	}

	off("")
	want("")

	h.pins["sample"] = nil
	setLocal(t, h)
	want("widget links of sample is not declared")

	if err := h.man.SetLocal(nil); err != nil {
		t.Fatal(err)
	}

	want("feature sample is gone")
}

func TestSidebarEntries(t *testing.T) {
	t.Parallel()

	part := func(name string, part features.PinPart) features.Pin {
		return features.Pin{Name: name, Sizes: []string{"1x1"}, Build: func(context.Context, string) (features.PinBody, error) {
			return features.PinBody{Tone: sdk.ToneWork, Parts: []features.PinPart{part}}, nil
		}}
	}

	p, h := openPins(t, map[string][]features.Pin{"sample": {
		part("links", sdk.PinCount(3, sdk.ToneYou, "broken")), part("rings", sdk.PinRings())}})
	setLocal(t, h)

	add := func(feature, widget string) {
		t.Helper()
		mustRun(t, p, CmdPin, "patrol/feature/"+feature+" "+widget+" 1x1 sidebar")
	}

	texts := func() []string {
		rows := p.SidebarEntries(t.Context())
		out := make([]string, 0, len(rows))

		for i := range rows {
			out = append(out, rows[i].Text)
		}

		return out
	}

	add("docker", "feature")
	add("sample", "links")

	want := []sdk.SidebarRow{
		{Key: "pin:1", Feature: "docker", Route: "patrol/feature/docker", Tone: sdk.ToneDone, Text: "docker",
			Right: []sdk.SidebarWord{{Text: "ready", Tone: sdk.ToneDone}}},
		{Key: "pin:2", Feature: "sample", Route: "patrol/feature/sample", Tone: sdk.ToneWork, Text: "Links",
			Marks: []sdk.Mark{sdk.CountMark(3, sdk.ToneYou)}},
	}
	if got := p.SidebarEntries(t.Context()); !reflect.DeepEqual(got, want) {
		t.Fatalf("entries\n got %+v\nwant %+v", got, want)
	}

	mustRun(t, p, CmdUnpin, itoa(view(t, p).Items[0].ID))
	add("docker", "feature")

	if got := texts(); !slices.Equal(got, []string{"Links", "docker"}) {
		t.Errorf("entries after off and on = %v, want docker last", got)
	}

	for _, arg := range []string{
		"patrol/feature/sample rings 1x1 sidebar",
		"patrol/critters/designer member 1x1 sidebar",
		"patrol/feature/errors/garage page 2x1 sidebar",
	} {
		if err := run(t, p, CmdPin, arg); !errors.Is(err, errEntry) {
			t.Errorf("pin %s: %v, want %v", arg, err, errEntry)
		}
	}

	h.pins["sample"] = nil
	setLocal(t, h)

	if got := texts(); !slices.Equal(got, []string{"docker"}) {
		t.Errorf("entries with a broken pin = %v, want docker alone", got)
	}

	if got := entryRow(3, "claude/work", &sdk.PinEntry{}).Route; got != "patrol/feature/claude:work" {
		t.Errorf("sub-feature route = %q, want one segment for the name", got)
	}
}

func TestPinBuildFails(t *testing.T) {
	t.Parallel()

	links := widget("links", "2x1")
	p, h := openPins(t, map[string][]features.Pin{"sample": {links}})
	setLocal(t, h)
	mustRun(t, p, CmdPin, "patrol/feature/sample links")

	build := func(fn features.PinBuild) features.PinBody {
		h.pins["sample"][0].Build = fn

		return *view(t, p).Items[0].Body
	}

	fails := func(context.Context, string) (features.PinBody, error) {
		return features.PinBody{}, errors.New("no file\nat all")
	}
	for range 2 {
		if got := build(fails); got.Tone != sdk.ToneFail || got.Head.Title != "Links" || !reflect.DeepEqual(got.Parts, []features.PinPart{sdk.PinFail("no file")}) {
			t.Errorf("failed build draws %+v", got)
		}
	}

	if got := build(func(context.Context, string) (features.PinBody, error) { panic("boom") }); lineText(&got.Parts[0]) != "panic: boom" {
		t.Errorf("panicking build draws %+v", got)
	}

	if got := build(links.Build); got.Tone != "" || len(got.Parts) != 0 {
		t.Errorf("recovered build draws %+v", got)
	}

	if want := []string{"pin:sample/links: pin links of sample: no file", "dismiss pin:sample/links"}; !slices.Equal(h.said, want) {
		t.Errorf("problems = %q, want %q", h.said, want)
	}
}

func TestPinCatalog(t *testing.T) {
	t.Parallel()

	p, h := openPins(t, map[string][]features.Pin{"sample": {widget("links", "1x1", "2x1"), widget("last-check", "2x1")}})
	setLocal(t, h)
	h.board.Update(func(b *dashboard.Board) {
		b.Features = []web.FeatureRow{{Name: "left-out"}, {Name: "sample", Icon: "Pin"}}
	})

	items, err := p.catalog(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	byRoute := map[string][]string{}

	for i := range items {
		it := &items[i]
		byRoute[it.Route] = append(byRoute[it.Route], it.Widget)

		if it.ID != -int64(i+1) || it.Size != "s" || (it.Body == nil) != (it.Broken != "") {
			t.Errorf("catalog entry %d = %+v", i, it)
		}

		if it.Widget == "last-check" && (it.Name != "Last check" || it.Label != "sample · Last check" || it.Body.Head != features.PinHead{Icon: "Pin", Title: "Last check"}) {
			t.Errorf("own pin of sample = %+v", it)
		}
	}

	for route, want := range map[string][]string{
		"patrol/feature/sample":    {"feature", "links", "last-check"},
		"patrol/feature/docker":    {"feature"},
		"patrol/feature/claude":    {"feature", "account"},
		"patrol/feature/left-out":  {"feature"},
		"patrol/critters/sage":     {"member"},
		"patrol/critters/designer": {"member"},
	} {
		if !slices.Equal(byRoute[route], want) {
			t.Errorf("catalog of %s = %v, want %v", route, byRoute[route], want)
		}
	}
}

func TestMemberBody(t *testing.T) {
	t.Parallel()

	golden, err := os.ReadFile("../../internal/roster/testdata/team.golden.json")
	if err != nil {
		t.Fatal(err)
	}

	var team []roster.Dept
	if err := json.Unmarshal(golden, &team); err != nil || len(team) == 0 {
		t.Fatalf("team = %d sections, %v", len(team), err)
	}

	for _, d := range team {
		for _, m := range d.Members {
			a := area.Of(m.Role)
			body := memberBody(&a, nil)

			if got, want := lineText(&body.Parts[1]), m.Role+" · "+d.Title; got != want {
				t.Errorf("member line = %q, want %q", got, want)
			}

			if look := body.Parts[0].Critter; look.Kind != m.Kind || look.Name != cmp.Or(m.Name, m.Role) {
				t.Errorf("critter of %s = %+v, want %s %s", m.Role, look, m.Kind, m.Name)
			}
		}
	}

	running := []session.Session{
		{Name: "area:designer:7", State: session.StateRunning},
		{Name: "item:12:coder:30", State: session.StateRunning},
		{Name: "item:13:reviewer:31", State: session.StateRunning, Task: "DEMO-1"},
		{Name: "DEMO-2", Kind: session.KindPlanner, State: session.StateRunning, Task: "DEMO-2"},
		{Name: "area:keeper:8", State: session.StateParked},
	}
	for member, want := range map[string]string{
		"designer": "working", "coder": "working · #12", "reviewer": "working · DEMO-1", "planner": "working · DEMO-2", "keeper": "",
	} {
		if got := workOf(member, running); got != want {
			t.Errorf("work of %s = %q, want %q", member, got, want)
		}
	}
}

func TestPinsKeyedByPage(t *testing.T) {
	t.Parallel()

	p, _ := open(t)

	mustRun(t, p, CmdPin, "patrol/feature/docker")
	mustRun(t, p, CmdPin, "patrol/critters/designer member 1x1 issues")
	mustRun(t, p, CmdPin, "patrol/critters/designer member 1x1 tasks")
	mustRun(t, p, CmdPin, "patrol/feature/docker feature 1x1 issues")
	mustRun(t, p, CmdPin, "patrol/feature/docker feature 2x1 task")

	byPage := map[string][]string{}
	for _, it := range view(t, p).Items {
		byPage[it.Page] = append(byPage[it.Page], it.Route)
	}

	want := map[string][]string{
		"patrol": {"patrol/feature/docker"},
		"issues": {"patrol/critters/designer", "patrol/feature/docker"},
		"tasks":  {"patrol/critters/designer"},
		"task":   {"patrol/feature/docker"},
	}
	if !reflect.DeepEqual(byPage, want) {
		t.Fatalf("pins by page = %v, want %v", byPage, want)
	}

	for _, arg := range []string{"patrol/feature/docker feature 1x1 issues", "patrol/feature/docker feature 1x1 nowhere"} {
		if err := run(t, p, CmdPin, arg); err == nil {
			t.Errorf("pin %q was accepted", arg)
		}
	}
}

// holdProbe registers the SQL function probe_hold, which runs the stored func; sqlite takes a name once per process.
var holdProbe = sync.OnceValues(func() (*atomic.Pointer[func()], error) {
	probe := &atomic.Pointer[func()]{}

	return probe, sqlite.RegisterScalarFunction("probe_hold", 0, func(*sqlite.FunctionContext, []driver.Value) (driver.Value, error) {
		(*probe.Load())()

		return int64(0), nil
	})
})

func TestOrderHoldLabel(t *testing.T) {
	t.Parallel()

	probe, err := holdProbe()
	if err != nil {
		t.Fatal(err)
	}

	p, h := open(t)
	mustRun(t, p, CmdPin, "patrol/feature/docker")

	var holds []store.Hold

	read := func() { holds = store.WriterHolds(h.db) }
	probe.Store(&read)

	if _, err = h.db.ExecContext(t.Context(), `CREATE TRIGGER probe BEFORE UPDATE ON pin BEGIN SELECT probe_hold(); END`); err != nil {
		t.Fatal(err)
	}

	mustRun(t, p, CmdPinOrder, itoa(view(t, p).Items[0].ID))

	if len(holds) == 0 || !holds[0].Open || !strings.HasSuffix(holds[0].Label, "pins.(*Pins).order") {
		t.Fatalf("holds inside order = %+v, want an open one of pins.(*Pins).order", holds)
	}
}

func TestPinOrderStaysOnItsPage(t *testing.T) {
	t.Parallel()

	p, _ := open(t)

	mustRun(t, p, CmdPin, "patrol/feature/docker feature 1x1 issues")
	mustRun(t, p, CmdPin, "patrol/feature/bus feature 1x1 tasks")
	mustRun(t, p, CmdPin, "patrol/critters/designer member 1x1 issues")
	mustRun(t, p, CmdPin, "patrol/critters/keeper member 1x1 tasks")

	items := view(t, p).Items
	docker, bus, designer, keeper := items[0].ID, items[1].ID, items[2].ID, items[3].ID

	mustRun(t, p, CmdPinOrder, itoa(designer)+" "+itoa(docker))

	got := make([]int64, 0, len(items))
	for _, it := range view(t, p).Items {
		got = append(got, it.ID)
	}

	if want := []int64{designer, bus, docker, keeper}; !slices.Equal(got, want) {
		t.Fatalf("order = %v, want %v: the tasks page keeps its places", got, want)
	}

	for _, arg := range []string{itoa(designer), itoa(designer) + " " + itoa(docker) + " " + itoa(bus), itoa(bus) + " " + itoa(docker)} {
		if err := run(t, p, CmdPinOrder, arg); !errors.Is(err, errOrder) {
			t.Errorf("pin-order %q: %v, want errOrder", arg, err)
		}
	}
}
