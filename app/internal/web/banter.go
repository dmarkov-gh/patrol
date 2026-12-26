package web

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"patrol/internal/area"
	"patrol/internal/journal"
	"patrol/internal/tracker"
)

// The kinds of a banter entry; of two at one time the one that reads later is later in the alphabet.
const (
	BanterAction      = "action"
	BanterActionReply = "action-reply"
	BanterAsk         = "ask"
	BanterAskReply    = "ask-reply"
	BanterCall        = "call"
	BanterComment     = "comment"
	BanterEvent       = "event"
	BanterGroom       = "groom"
	BanterMessage     = "message"
	BanterResult      = "result"
	BanterRun         = "run"
	BanterSaid        = "said"
	BanterStep        = "step"
)

const (
	cursorParts = 3  // ts:kind:id
	echoClose   = 5  // seconds a merged comment may sit before the event it repeats
	echoLate    = 30 // and after it
)

var errBanterCursor = errors.New("bad cursor")

type (
	// BanterEntry is one line of a banter; an item's carries the Row or Line the page draws, a text version only its id.
	BanterEntry struct {
		Key     string           `json:"key"` // kind:id
		TS      int64            `json:"ts"`
		Kind    string           `json:"kind"`
		ID      int64            `json:"id"`
		Event   *journal.Event   `json:"event,omitempty"`
		Comment *tracker.Comment `json:"comment,omitempty"`
		Action  *tracker.Action  `json:"action,omitempty"`
		Run     *area.Run        `json:"run,omitempty"`
		Message *area.Message    `json:"message,omitempty"`
		Said    *Said            `json:"said,omitempty"`
		Row     *FeedComment     `json:"row,omitempty"`
		Line    *FeedLine        `json:"line,omitempty"`
	}

	// BanterPage is the newest Window entries below a cursor, newest first; Total counts the whole banter, Before is the
	// cursor of the page below, empty on the last.
	BanterPage struct {
		Entries []BanterEntry `json:"entries"`
		Total   int           `json:"total"`
		Before  string        `json:"before,omitempty"`
		Window  int           `json:"window"`
		Filed   *FeedComment  `json:"filed,omitempty"` // an item's pinned filing
		Files   []Attachment  `json:"files,omitempty"` // every row's files in the routed viewer's order
		Shots   *FeedComment  `json:"shots,omitempty"` // the row whose files an item's open ask shows
	}

	// BanterFeed is what one item's banter is built from.
	BanterFeed struct {
		View   tracker.ItemView     `json:"view"` // full, with every feed event
		Groom  []tracker.DocVersion `json:"groom,omitempty"`
		Result []tracker.DocVersion `json:"result,omitempty"`
		Asleep []string             `json:"asleep,omitempty"` // features
		Window int                  `json:"window"`
	}
)

// Page is the feed's banter page below the cursor before, as IssueBanter builds it.
func (f *BanterFeed) Page(before string) (*BanterPage, error) {
	return IssueBanter(&f.View, f.Groom, f.Result, before, f.Window, f.Asleep...)
}

// Cursor is the entry's place, `ts:kind:id`.
func (e *BanterEntry) Cursor() string { return strconv.FormatInt(e.TS, 10) + ":" + e.Key }

func entryOf(kind string, id, ts int64) BanterEntry {
	return BanterEntry{Key: kind + ":" + strconv.FormatInt(id, 10), TS: ts, Kind: kind, ID: id}
}

// newer orders entries newest first: by time, then kind, then id.
func newer(a, b *BanterEntry) int {
	return cmp.Or(cmp.Compare(b.TS, a.TS), strings.Compare(b.Kind, a.Kind), cmp.Compare(b.ID, a.ID))
}

// BanterBefore is the time a cursor names, 0 for the empty one; an error for a malformed one.
func BanterBefore(before string) (int64, error) {
	if before == "" {
		return 0, nil
	}

	at, err := parseCursor(before)

	return at.TS, err
}

func parseCursor(s string) (BanterEntry, error) {
	parts := strings.Split(s, ":")
	if len(parts) != cursorParts {
		return BanterEntry{}, fmt.Errorf("%w %q", errBanterCursor, s)
	}

	ts, terr := strconv.ParseInt(parts[0], 10, 64)
	id, ierr := strconv.ParseInt(parts[2], 10, 64)

	if terr != nil || ierr != nil {
		return BanterEntry{}, fmt.Errorf("%w %q", errBanterCursor, s)
	}

	return BanterEntry{TS: ts, Kind: parts[1], ID: id}, nil
}

// pageOf is the newest window entries of all below the cursor before. Before is set while older ones remain; with exact
// false, whenever the page is full, as all holds only the rows a source read.
func pageOf(all []BanterEntry, total int, before string, exact bool, window int) (*BanterPage, error) {
	slices.SortFunc(all, func(a, b BanterEntry) int { return newer(&a, &b) })

	if before != "" {
		at, err := parseCursor(before)
		if err != nil {
			return nil, err
		}

		i := slices.IndexFunc(all, func(e BanterEntry) bool { return newer(&e, &at) > 0 })
		if i < 0 {
			i = len(all)
		}

		all = all[i:]
	}

	if all == nil {
		all = []BanterEntry{}
	}

	out := &BanterPage{Entries: all, Total: total, Window: window}

	if len(all) > window {
		out.Entries = all[:window]
		out.Before = out.Entries[window-1].Cursor()
	} else if !exact && len(all) == window {
		out.Before = all[window-1].Cursor()
	}

	return out, nil
}

// windowRows is the newest size rows below the cursor before, newest first by place; next is the page below's cursor.
func windowRows[T any](rows []T, before string, size int, place func(*T) BanterEntry) (page []T, next string, err error) {
	var at BanterEntry

	if before != "" {
		if at, err = parseCursor(before); err != nil {
			return nil, "", err
		}
	}

	rows = slices.Clone(rows)
	slices.SortStableFunc(rows, func(a, b T) int {
		pa, pb := place(&a), place(&b)

		return newer(&pa, &pb)
	})

	if before != "" {
		i := slices.IndexFunc(rows, func(r T) bool {
			p := place(&r)

			return newer(&p, &at) > 0
		})
		if i < 0 {
			i = len(rows)
		}

		rows = rows[i:]
	}

	if len(rows) > size {
		last := place(&rows[size-1])

		return rows[:size], last.Cursor(), nil
	}

	if rows == nil {
		rows = []T{}
	}

	return rows, "", nil
}

// hasKeys tells a JSON object body that holds every one of keys.
func hasKeys(body json.RawMessage, keys ...string) bool {
	var m map[string]json.RawMessage
	if json.Unmarshal(body, &m) != nil {
		return false
	}

	for _, k := range keys {
		if _, ok := m[k]; !ok {
			return false
		}
	}

	return true
}

// echoes tells a merge event that a merged comment states too.
func echoes(e *journal.Event, comments []tracker.Comment) bool {
	if e.Kind != tracker.EventState {
		return false
	}

	var p struct {
		Into int64 `json:"into"`
	}

	if json.Unmarshal(e.Payload, &p) != nil || p.Into == 0 {
		return false
	}

	return slices.ContainsFunc(comments, func(c tracker.Comment) bool {
		d := c.At - e.At

		return c.Kind == tracker.CmtMerged && d >= -echoClose && d <= echoLate
	})
}

// shown tells a feed event the page draws a line for: an issue's groom and result are blocks of their own.
func shown(v *tracker.ItemView, e *journal.Event) bool {
	switch e.Kind {
	case tracker.EventComment:
		return false
	case tracker.EventDeputyVerdict:
		return payloadWord(payloadOf(e), "state") == "asked"
	case tracker.EventDeputyTold:
		p := payloadOf(e)
		outcome, ask := payloadWord(p, "outcome"), payloadWord(p, "ask")

		return payloadWord(p, "act") == tracker.ToldAnswer && (outcome == tracker.ToldLeft || outcome == tracker.ToldHeld) &&
			ask != "" && ask != "0" && payloadWord(p, "why") != tracker.WhyTaken
	}

	if v.Kind == tracker.KindIssue {
		var p struct {
			Kind string `json:"kind"`
		}

		_ = json.Unmarshal(e.Payload, &p)

		if e.Kind == tracker.EventGroomed || e.Kind == tracker.EventDoc && (p.Kind == tracker.DocGroom || p.Kind == tracker.DocResult) {
			return false
		}
	}

	return !echoes(e, v.Comments)
}

// IssueBanter is the page of one item's banter below the cursor before, newest first: its comments, asks and answers,
// user actions, steps, expert calls, feed events and groom and result versions, each with its row; the page pins the filing.
func IssueBanter(
	v *tracker.ItemView, groom, result []tracker.DocVersion, before string, window int, asleep ...string,
) (*BanterPage, error) {
	up := uploadsOf(v)
	all := slices.Concat(commentEntries(v, up), askEntries(v, up), actionEntries(v, up), workEntries(v, asleep),
		docEntries(groom, result))

	p, err := pageOf(slices.Clone(all), len(all), before, true, window)
	if err != nil {
		return nil, err
	}

	withExtras(p, v, filedRow(v, up), all)

	return p, nil
}

func commentEntries(v *tracker.ItemView, up map[int64][]tracker.Artifact) (out []BanterEntry) {
	for i := range v.Comments {
		e := entryOf(BanterComment, v.Comments[i].ID, v.Comments[i].At)
		e.Comment, e.Row = &v.Comments[i], commentRow(&v.Comments[i], up)
		out = append(out, e)
	}

	return out
}

// askEntries are each ask and, once the user answered it, its answer.
func askEntries(v *tracker.ItemView, up map[int64][]tracker.Artifact) (out []BanterEntry) {
	for i := range v.Asks {
		a := &v.Asks[i]

		e := entryOf(BanterAsk, a.ID, a.At)
		e.Row = askedRow(v.Kind, a.ID, a.At, a.Question, a.Options)
		out = append(out, e)

		if tracker.AnsweredAsk(a) {
			e = entryOf(BanterAskReply, a.ID, a.Answered)
			e.Row = askAnswerRow(a, up)
			out = append(out, e)
		}
	}

	return out
}

// actionEntries are each settled action asked of the user and its answer.
func actionEntries(v *tracker.ItemView, up map[int64][]tracker.Artifact) (out []BanterEntry) {
	for i := range v.Actions {
		a := &v.Actions[i]
		if !tracker.SettledUserAction(a) {
			continue
		}

		asked, replied := entryOf(BanterAction, a.ID, a.At), entryOf(BanterActionReply, a.ID, a.AnsweredAt)
		asked.Action, replied.Action = a, a
		asked.Row, replied.Row = askedRow(v.Kind, a.ID, a.At, a.Text, nil), actionAnswerRow(a, up)
		out = append(out, asked, replied)
	}

	return out
}

// workEntries are the steps the banter draws, the expert calls and the feed events the page draws.
func workEntries(v *tracker.ItemView, asleep []string) (out []BanterEntry) {
	for i := range v.Steps {
		if s := &v.Steps[i]; tracker.ShownStep(s) {
			e := entryOf(BanterStep, s.ID, cmp.Or(s.Ended, s.Started))
			e.Row = stepRow(s, v.Artifacts, stepAsk(v, s.ID))
			out = append(out, e)
		}
	}

	for i := range v.Calls {
		e := entryOf(BanterCall, v.Calls[i].Seq, v.Calls[i].At)
		e.Event, e.Row = &v.Calls[i], callRow(&v.Calls[i])
		out = append(out, e)
	}

	prev := map[string]any{}

	for i := range v.Events {
		if !shown(v, &v.Events[i]) {
			continue
		}

		var changes []string

		if v.Events[i].Kind == tracker.EventReview {
			p := payloadOf(&v.Events[i])

			changes, prev = reviewChanges(p, prev), p

			if len(changes) == 0 {
				continue
			}
		}

		e := entryOf(BanterEvent, v.Events[i].Seq, v.Events[i].At)
		e.Event, e.Line = &v.Events[i], eventLine(v.Kind, &v.Events[i], changes, asleep)
		out = append(out, e)
	}

	return out
}

// stepAsk is the first ask the step holds.
func stepAsk(v *tracker.ItemView, step int64) *tracker.Ask {
	if i := slices.IndexFunc(v.Asks, func(a tracker.Ask) bool { return a.Step == step }); i >= 0 {
		return &v.Asks[i]
	}

	return nil
}

const (
	reviewVerdict  = "verdict"
	reviewPipeline = "pipeline"
	reviewReviewer = "reviewer"
)

func payloadWord(m map[string]any, k string) string {
	switch x := m[k].(type) {
	case string:
		return x
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	}

	return ""
}

func payloadFlag(m map[string]any, k string) bool {
	b, _ := m[k].(bool)

	return b
}

func flagRose(p, prev map[string]any, k string) bool {
	return payloadFlag(p, k) && !payloadFlag(prev, k)
}

// docEntries are the versions of the groom and the result the page draws as blocks.
func docEntries(groom, result []tracker.DocVersion) (out []BanterEntry) {
	for i := range groom {
		if hasKeys(groom[i].Body, "cause", "fix", "done_when") {
			out = append(out, entryOf(BanterGroom, int64(groom[i].Version), groom[i].At))
		}
	}

	for i := range result {
		if hasKeys(result[i].Body, "lines") {
			out = append(out, entryOf(BanterResult, int64(result[i].Version), result[i].At))
		}
	}

	return out
}

// AreaBanter is the page of an agent's banter below the cursor before, newest first, from the runs, messages and sent
// deliveries a source read at or before its time; total counts them all.
func AreaBanter(runs []area.Run, msgs []area.Message, sent []Said, total int, before string, window int) (*BanterPage, error) {
	all := make([]BanterEntry, 0, len(runs)+len(msgs)+len(sent))

	for i := range runs {
		e := entryOf(BanterRun, runs[i].ID, runs[i].Started)
		e.Run = &runs[i]
		all = append(all, e)
	}

	for i := range msgs {
		e := entryOf(BanterMessage, msgs[i].ID, msgs[i].At)
		e.Message = &msgs[i]
		all = append(all, e)
	}

	for i := range sent {
		e := entryOf(BanterSaid, sent[i].ID, sent[i].At)
		e.Said = &sent[i]
		all = append(all, e)
	}

	return pageOf(all, total, before, false, window)
}
