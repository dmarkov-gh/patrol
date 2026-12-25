package features

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"unicode"

	"patrol/internal/dispatch"
)

// The shapes of a SidebarRow; without one it is the plain row.
const (
	RowLeader = "leader"
	RowTask   = "task"
	RowPart   = "part"
)

// The kinds of a SidebarSign, each an icon in its own colour.
const (
	SignHeld   = "held"
	SignAsks   = "asks"
	SignWork   = "work"
	SignPaused = "paused"
	SignQueued = "queued"
)

// The icons of a SidebarAction; without one it has the icon of what it does.
const (
	ActionPause    = "pause"
	ActionPlay     = "play"
	ActionTerminal = "terminal"
)

// The modes of a SidebarWorkspace: WorkspaceBell shows the workspace's bell on the row, WorkspaceRow makes the row the
// workspace's own, which a tap selects and which shows only while the workspace exists.
const (
	WorkspaceBell = "bell"
	WorkspaceRow  = "row"
)

type (
	// SidebarRow is a row a module adds to the cmux sidebar. A tap does its one action: Command is a terminal line, Route a
	// page, Copy a text for the clipboard, URL an http(s) address. A row bound as WorkspaceRow needs none.
	SidebarRow struct {
		Feature string `json:"feature"`
		Tone    string `json:"tone"`
		Text    string `json:"text"`
		Command string `json:"command,omitempty"`
		// Key names the row among its module's; one that changes redraws the row.
		Key string `json:"key,omitempty"`
		// Shape is how the row is drawn; a first row of RowLeader heads its feature's block.
		Shape string `json:"shape,omitempty"`
		// Level is how many steps the row is indented.
		Level int `json:"level,omitempty"`
		// Signs stand right after the text of a RowLeader row.
		Signs []SidebarSign `json:"signs,omitempty"`
		// Marks and then Right stand at the row's right edge.
		Marks []Mark        `json:"marks,omitempty"`
		Right []SidebarWord `json:"right,omitempty"`
		// Sub and Status are the second line, Status in the row's tone.
		Sub    string `json:"sub,omitempty"`
		Status string `json:"status,omitempty"`
		Route  string `json:"route,omitempty"`
		Copy   string `json:"copy,omitempty"`
		URL    string `json:"url,omitempty"`
		// Menu is the row's context menu.
		Menu []SidebarAction `json:"menu,omitempty"`
		// Lit are the routes that light the row, each with the pages under it; empty: Route. A RowPart row is never lit: its Lit
		// says only when it shows with OnPage.
		Lit []string `json:"lit,omitempty"`
		// OnPage shows the row only while a page that lights it is open.
		OnPage bool `json:"-"`
		// Workspace binds the row to a cmux workspace and to the target whose stop it marks.
		Workspace *SidebarWorkspace `json:"workspace,omitempty"`
		// Entry is a row of the Features block; the registry sets it.
		Entry bool `json:"entry,omitempty"`
	}

	// SidebarWord is a short word in a tone.
	SidebarWord struct {
		Text string `json:"text"`
		Tone string `json:"tone"`
	}

	// SidebarSign is a sign of its Kind with Count after it when it is over 0.
	SidebarSign struct {
		Kind  string `json:"kind"`
		Count int    `json:"count,omitempty"`
	}

	// SidebarAction is a menu item: its Label, an optional Icon and one action, as the row's.
	SidebarAction struct {
		Label   string `json:"label"`
		Icon    string `json:"icon,omitempty"`
		Command string `json:"command,omitempty"`
		Route   string `json:"route,omitempty"`
		Copy    string `json:"copy,omitempty"`
		URL     string `json:"url,omitempty"`
	}

	// SidebarWorkspace is the cmux workspace ID in one Mode and Stop, the target whose pending or overdue stop the row marks;
	// an empty ID leaves the stop marks alone. Surface is the tab of the session the row stands for, empty for the
	// workspace's own terminal.
	SidebarWorkspace struct {
		ID      string `json:"id,omitempty"`
		Mode    string `json:"mode,omitempty"`
		Stop    string `json:"stop,omitempty"`
		Surface string `json:"surface,omitempty"`
	}
)

// wordRunes caps a status and a right-hand word, which the sidebar draws whole.
const wordRunes = 20

// Lights says the open page lights the row.
func (r *SidebarRow) Lights(page string) bool {
	lit := r.Lit
	if len(lit) == 0 && r.Route != "" {
		lit = []string{r.Route}
	}

	return slices.ContainsFunc(lit, func(p string) bool { return page == p || strings.HasPrefix(page, p+"/") })
}

// HasSidebar says the feature's module has rows in the sidebar.
func (r *Registry) HasSidebar(name string) bool {
	return slices.ContainsFunc(r.mods, func(m Module) bool { return m.Name == name && m.Sidebar != nil })
}

// SidebarRows runs the OnPublish hooks and returns the cleaned Sidebar rows and, of built-in modules, SidebarEntries in
// manifest order, less those whose action may not run; blocked is why a feature's commands do not run, "" when they do.
func (r *Registry) SidebarRows(ctx context.Context, blocked func(feature string) string) []SidebarRow {
	var out []SidebarRow

	for i := range r.mods {
		m := &r.mods[i]
		if m.OnPublish != nil {
			m.OnPublish(ctx)
		}

		if m.Sidebar != nil {
			out = r.appendRows(out, m, m.Sidebar(ctx), false, blocked)
		}

		if m.SidebarEntries != nil && !r.man.IsLocal(m.Name) {
			out = r.appendRows(out, m, m.SidebarEntries(ctx), true, blocked)
		}
	}

	return out
}

// appendRows appends the module's rows, cleaned and marked as entries or not, less those whose action may not run.
func (r *Registry) appendRows(out []SidebarRow, m *Module, from []SidebarRow, entry bool,
	blocked func(feature string) string) []SidebarRow {
	rows, seen := slices.Clone(from), map[string]bool{}

	for k := range rows {
		row := &rows[k]
		r.own(m, row)

		if row.Key == "" || seen[row.Key] {
			row.Key = fmt.Sprintf("f:%s:#%d", m.Name, k)
		}

		seen[row.Key] = true

		row.clean()
		row.Entry = entry

		if !r.tapRuns(row, blocked) {
			continue
		}

		row.Menu = slices.DeleteFunc(slices.Clone(row.Menu), func(a SidebarAction) bool {
			return a.Label == "" || !r.actionRuns(row.Feature, &a, blocked)
		})

		out = append(out, *row)
	}

	return out
}

// tapRuns says the row's tap may run: its one action, or for a workspace's own row a Route or nothing beside the select.
func (r *Registry) tapRuns(row *SidebarRow, blocked func(string) string) bool {
	a := SidebarAction{Command: row.Command, Route: row.Route, Copy: row.Copy, URL: row.URL}

	if w := row.Workspace; w != nil && w.Mode == WorkspaceRow && w.ID != "" {
		if a == (SidebarAction{}) {
			return true
		}

		if a.Route == "" {
			return false
		}
	}

	return r.actionRuns(row.Feature, &a, blocked)
}

// own sets the row's feature and key: a built-in module may name another feature, a local one speaks for itself alone.
func (r *Registry) own(m *Module, row *SidebarRow) {
	local := r.man.IsLocal(m.Name)

	if local || row.Feature == "" {
		row.Feature = m.Name
	}

	if local && strings.HasPrefix(row.Key, "#") {
		row.Key = ""
	}

	if local && row.Key != "" {
		row.Key = "f:" + m.Name + ":" + row.Key
	}
}

// clean cuts the row's texts to a line, its tones, shape, icons and workspace mode to the known ones, its signs to the known
// kinds and its marks to counts and marks.
func (r *SidebarRow) clean() {
	r.Text, r.Tone, r.Sub, r.Status = firstLine(r.Text), cleanTone(r.Tone), firstLine(r.Sub), shortWord(r.Status)
	r.Shape = known(r.Shape, RowLeader, RowTask, RowPart)

	r.Signs = slices.DeleteFunc(slices.Clone(r.Signs), func(s SidebarSign) bool {
		return known(s.Kind, SignHeld, SignAsks, SignWork, SignPaused, SignQueued) == ""
	})

	if r.Workspace != nil {
		w := *r.Workspace
		w.Mode = known(w.Mode, WorkspaceBell, WorkspaceRow)
		r.Workspace = &w
	}

	r.Marks = slices.DeleteFunc(slices.Clone(r.Marks), func(m Mark) bool { return m.Kind != PartCount && m.Kind != PartMark })
	for i := range r.Marks {
		r.Marks[i].Tone = cleanTone(r.Marks[i].Tone)
	}

	r.Right = slices.Clone(r.Right)
	for i := range r.Right {
		r.Right[i] = SidebarWord{Text: shortWord(r.Right[i].Text), Tone: cleanTone(r.Right[i].Tone)}
	}

	r.Menu = slices.Clone(r.Menu)
	for i := range r.Menu {
		r.Menu[i].Label = firstLine(r.Menu[i].Label)
		r.Menu[i].Icon = known(r.Menu[i].Icon, ActionPause, ActionPlay, ActionTerminal)
	}

	if len(r.Lit) == 1 && r.Lit[0] == r.Route {
		r.Lit = nil
	}
}

// actionRuns says a holds exactly one action and the sidebar may do it for a row of the feature. Each may be typed into
// patrol's terminal, so a control character in any refuses it.
func (r *Registry) actionRuns(feature string, a *SidebarAction, blocked func(string) string) bool {
	set := slices.DeleteFunc([]string{a.Command, a.Route, a.Copy, a.URL}, func(s string) bool { return s == "" })
	if len(set) != 1 || strings.ContainsFunc(set[0], unicode.IsControl) {
		return false
	}

	switch {
	case a.Route != "":
		return fits(ArgRoute, a.Route)
	case a.URL != "":
		return fits(ArgURL, a.URL)
	case a.Command != "":
		return r.lineRuns(feature, a.Command, blocked)
	}

	return true
}

// lineRuns says the feature's row may send line: page or show with a route, else a command CommandWhy allows the feature,
// without arguments unless it is the page's.
func (r *Registry) lineRuns(feature, line string, blocked func(string) string) bool {
	name, arg, _ := strings.Cut(strings.TrimSpace(line), " ")
	arg = strings.TrimSpace(arg)

	if (name == dispatch.CmdPage || name == dispatch.CmdShow) && fits(ArgRoute, arg) {
		return true
	}

	c, why := r.CommandWhy(feature, name, blocked)
	if why != "" || name == dispatch.CmdQuit {
		return false
	}

	if !c.Page {
		return arg == ""
	}

	return c.Accepts(arg)
}

// fits says value is one value of the kind.
func fits(kind ArgKind, value string) bool {
	return Command{Args: []Arg{Field("value", kind)}}.Accepts(value)
}

// firstLine is the text's first line, trimmed.
func firstLine(s string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(s), "\n")

	return line
}

// shortWord is the text's first line cut to wordRunes.
func shortWord(s string) string {
	line := firstLine(s)
	if r := []rune(line); len(r) > wordRunes {
		return string(r[:wordRunes-1]) + "…"
	}

	return line
}

// known is s when it is one of all, else empty.
func known(s string, all ...string) string {
	if slices.Contains(all, s) {
		return s
	}

	return ""
}

// cleanTone is the tone when it is one of the Tone constants, else ToneIdle.
func cleanTone(tone string) string {
	if slices.Contains([]string{ToneIdle, ToneWork, ToneYou, ToneFail, ToneDone, ToneClaude, ToneTeam}, tone) {
		return tone
	}

	return ToneIdle
}
