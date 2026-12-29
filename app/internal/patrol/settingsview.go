package patrol

import (
	"context"
	"slices"
	"strings"
	"time"

	"patrol/internal/dashboard"
	"patrol/internal/dispatch"
	"patrol/internal/features"
	"patrol/internal/leader"
	"patrol/internal/web"
)

// settingsView is v with the rows that wait for a reload marked, and the switches and links of every feature; v's own
// sections stay as they are.
func (p *Patrol) settingsView(ctx context.Context, v web.ConfigView) web.ConfigView { //nolint:gocritic // the server hands over a copy
	var pending []string

	p.board.View(func(b *dashboard.Board) { pending = slices.Clone(b.ConfigPending) })

	v.Sections = p.pendingRows(v.Sections, pending)
	v.Switches, v.Links = SwitchRows(p.modules().Modules(), func(s *features.Switch) (bool, string) { return p.switchState(ctx, s) })

	if p.cfg != nil {
		v.Switches = append(v.Switches, EnableRows(p.cfg.Features, features.UserOff(ctx, p.readDB()))...)
	}

	return v
}

// pendingRows are secs with the rows of the keys as config.yml on disk has them beside the value in effect, those secs
// lack added, and the pieces that hold a key marked.
func (p *Patrol) pendingRows(secs []web.ConfigSection, keys []string) []web.ConfigSection {
	out := slices.Clone(secs)
	disk := p.waitingFile(keys)
	found := map[string]bool{}

	for i := range out {
		sec := &out[i]
		sec.Rows = slices.Clone(sec.Rows)
		sec.Pieces = slices.Clone(sec.Pieces)

		for j := range sec.Rows {
			key := sec.Name + "." + sec.Rows[j].Key
			found[key] = true

			if slices.Contains(keys, key) {
				sec.Rows[j] = pendingRow(&sec.Rows[j], disk, sec.Name)
			}
		}

		for j := range sec.Pieces {
			sec.Pieces[j].Pending = slices.ContainsFunc(keys, func(key string) bool {
				return holdsKey(sec.Name+"."+sec.Pieces[j].Key, key)
			})
		}
	}

	if disk == nil {
		return out
	}

	for _, sec := range disk.Sections {
		for i := range sec.Rows {
			if key := sec.Name + "." + sec.Rows[i].Key; slices.Contains(keys, key) && !found[key] {
				out = addPending(out, &sec, i)
			}
		}
	}

	return out
}

// waitingFile is config.yml on disk while one of keys waits, nil for one patrol cannot read: the config check's problem.
func (p *Patrol) waitingFile(keys []string) *web.ConfigView {
	if p.diskView == nil || len(keys) == 0 {
		return nil
	}

	disk, err := p.diskView()
	if err != nil {
		return nil
	}

	return disk
}

// pendingRow is the row of the section in effect as disk has it, empty and unset where disk lacks it.
func pendingRow(row *web.ConfigRow, disk *web.ConfigView, section string) web.ConfigRow {
	out := *row
	out.Pending = true

	if disk == nil {
		return out
	}

	out.Value, out.Set, out.Default = "", false, false

	for _, sec := range disk.Sections {
		if sec.Name != section {
			continue
		}

		if i := slices.IndexFunc(sec.Rows, func(r web.ConfigRow) bool { return r.Key == row.Key }); i >= 0 {
			out = sec.Rows[i]
			out.Pending = true
		}
	}

	out.Running = row.Value

	return out
}

// holdsKey says key is the piece or stands under it.
func holdsKey(piece, key string) bool {
	rest, ok := strings.CutPrefix(key, piece)

	return ok && (rest == "" || rest[0] == '.' || rest[0] == '[')
}

// addPending puts the i-th row of the file's section into its section of secs, after the row before it in the file.
func addPending(secs []web.ConfigSection, file *web.ConfigSection, i int) []web.ConfigSection {
	row := file.Rows[i]
	row.Pending = true

	at := slices.IndexFunc(secs, func(s web.ConfigSection) bool { return s.Name == file.Name })
	if at < 0 {
		return append(secs, web.ConfigSection{Name: file.Name, Rows: []web.ConfigRow{row}})
	}

	rows, after := secs[at].Rows, 0
	if i > 0 {
		after = slices.IndexFunc(rows, func(r web.ConfigRow) bool { return r.Key == file.Rows[i-1].Key }) + 1
	}

	if i > 0 && after == 0 {
		after = len(rows)
	}

	secs[at].Rows = slices.Insert(rows, after, row)

	return secs
}

// SwitchRows are the switches of mods with what read says of each: whether its store holds a choice, and the value no board
// section has; and their links.
func SwitchRows(mods []features.Module, read func(*features.Switch) (set bool, value string)) ([]web.SwitchRow, []web.LinkRow) {
	var (
		switches []web.SwitchRow
		links    []web.LinkRow
	)

	for i := range mods {
		m := &mods[i]

		for k := range m.Switches {
			s := &m.Switches[k]
			set, value := read(s)
			switches = append(switches, switchRow(m.Name, s, set, value))
		}

		for _, l := range m.Links {
			links = append(links, web.LinkRow{Feature: m.Name, Key: l.Key, Doc: l.Doc, To: l.To})
		}
	}

	return switches, links
}

// switchState says the switch's store holds a choice and which, "" where the board has it; a store it cannot read is a
// problem and counts as no choice.
func (p *Patrol) switchState(ctx context.Context, s *features.Switch) (set bool, value string) {
	key := "setting:" + s.Key

	set, err := s.IsSet(ctx)
	if err == nil && s.Value != nil {
		value, err = s.Value(ctx)
	}

	if err != nil {
		if ctx.Err() == nil {
			p.board.Failf(ctx, key, "setting %s in %s: %v", s.Key, s.Store, err)
		}

		return false, ""
	}

	p.board.Dismiss(key)

	return set, value
}

// EnableRows are the user's switches of the features of fs that may be turned off, in page order; off are the ones the user
// turned off.
func EnableRows(fs features.Set, off map[string]time.Time) []web.SwitchRow {
	var out []web.SwitchRow

	for _, name := range fs.PageOrder() {
		if !features.Switchable(fs, name) {
			continue
		}

		_, set := off[name]

		out = append(out, switchRow(name, &features.Switch{Key: features.SwitchEnable,
			Doc:     "Whether the feature runs, with the features that need it; its config stays",
			Default: leader.StateOn, Store: "patrol.db: feature_off",
			Values: features.Choices(dispatch.CmdFeature, "state", map[string]string{"name": name}, leader.StateOn, leader.StateOff)}, set, ""))
	}

	return out
}

func switchRow(feature string, s *features.Switch, set bool, value string) web.SwitchRow {
	values := make([]web.SwitchValue, len(s.Values))
	for i, c := range s.Values {
		values[i] = web.SwitchValue{Value: c.Value, Command: c.Command, Args: c.Args}
	}

	return web.SwitchRow{Feature: feature, Key: s.Key, Doc: s.Doc, Default: s.Default, Values: values, Store: s.Store, Set: set,
		Live: true, Value: value}
}
