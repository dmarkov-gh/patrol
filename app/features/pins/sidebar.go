package pins

import (
	"context"
	"strconv"
	"strings"

	"patrol/sdk"
)

// SidebarEntries are the pins of the sidebar's Features block in the order they were added, less the broken ones and
// those with no entry now.
func (p *Pins) SidebarEntries(ctx context.Context) []sdk.SidebarRow {
	items, err := p.rows(ctx)
	if err != nil {
		return nil
	}

	var (
		f   *facts
		out []sdk.SidebarRow
	)

	for i := range items {
		pv := &items[i]
		if pv.Page != pageSidebar {
			continue
		}

		if f == nil {
			f = p.facts()
		}

		t, w := p.resolve(ctx, pv, f)
		if pv.Broken != "" {
			continue
		}

		p.compose(ctx, pv, &t, &w, f)

		if pv.Entry == nil {
			continue
		}

		out = append(out, entryRow(pv.ID, t.name, pv.Entry))
	}

	return out
}

// entryRow is the sidebar row of the pin id of the feature. Its route names a sub-feature NAME:SUB, which the page reads
// back: a slash would split the name, and show refuses %2F.
func entryRow(id int64, feature string, e *sdk.PinEntry) sdk.SidebarRow {
	row := sdk.SidebarRow{
		Key: "pin:" + strconv.FormatInt(id, 10), Feature: feature,
		Route: "patrol/feature/" + strings.Replace(feature, "/", ":", 1),
		Tone:  e.Tone, Text: e.Text, Sub: e.Sub,
	}

	if e.Mark != nil {
		row.Marks = []sdk.Mark{*e.Mark}
	}

	if e.Word != nil {
		row.Right = []sdk.SidebarWord{{Text: e.Word.Text, Tone: e.Word.Tone}}
	}

	return row
}
