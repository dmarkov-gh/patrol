//go:build preview

package web

import (
	"cmp"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"maps"
	"os"
	"reflect"
	"slices"
	"strconv"
	"time"

	"patrol/internal/features"
	"patrol/internal/tracker"
)

var (
	errStaleDump  = errors.New("the dump is stale: it holds no banter feed of item")
	errNoDumpDiff = errors.New("the dump holds no diff")
)

// dumpDesk serves a dump's details and leaves the rest to the fixture desk, which drops what the page sends.
type dumpDesk struct {
	*previewDesk

	dump *Dump
}

// DumpPreview is the board and a desk a dump serves, for a page that needs no patrol.
func DumpPreview(d *Dump) (func() Dashboard, Desk) {
	desk := &previewDesk{instructions: d.Board.Instructions, use: map[string]int{}, deliveries: d.Deliveries, subscriptions: d.Subscriptions,
		records: d.Records, recordPages: d.RecordPages, jobRuns: d.JobRuns, checkRuns: d.CheckRuns, tables: d.Tables, tablePages: d.TablePages,
		plans: d.Plans, runtime: previewRuntime(time.Unix(d.Taken, 0)), memory: d.Memory}
	if d.Runtime != nil {
		desk.runtime = *d.Runtime
	}

	desk.profiles, desk.captures = d.Profiles, d.Captures
	if len(d.Profiles) == 0 {
		desk.profiles, desk.captures = previewProfiles(time.Unix(d.Taken, 0))
	}

	desk.journal, desk.itemKinds = d.Journal, dumpItemKinds(d)
	if len(d.Journal) == 0 {
		desk.journal, desk.itemKinds = previewEvents(d.Taken), previewItemKinds()
	}

	if desk.calls = d.Calls; desk.calls == nil {
		desk.calls = previewCalls(d.Taken)

		desk.records = maps.Clone(d.Records)
		if desk.records == nil {
			desk.records = map[string]*RecordView{}
		}

		addCallRecords(desk.records, desk.calls.Entries)
	}

	countBanter(d)

	return previewBoard(&d.Board, desk), dumpDesk{previewDesk: desk, dump: d}
}

// countBanter sets the banter counter of every item view of d that has a feed, as this build counts it.
func countBanter(d *Dump) {
	set := func(s *tracker.ItemSummary) {
		if f := d.Feeds[s.ID]; f != nil {
			s.Banter = tracker.BanterRows(&f.View)
		}
	}

	count := func(views []tracker.ItemView) {
		for i := range views {
			set(&views[i].ItemSummary)
		}
	}

	for i := range d.Board.Leaders {
		cards := d.Board.Leaders[i].Cards
		for k := range cards {
			set(&cards[k])
		}
	}

	for i := range d.Board.Tasks {
		count(d.Board.Tasks[i].Parts)
	}

	for _, t := range d.Tasks {
		count(t.Parts)
	}

	for id := range d.Issues {
		if f := d.Feeds[id]; f != nil {
			v := d.Issues[id]
			v.Banter = tracker.BanterRows(&f.View)
			d.Issues[id] = v
		}
	}
}

// dumpItemKinds is the kind of each item the dump's leader cards and issue views name.
func dumpItemKinds(d *Dump) map[int64]string {
	kinds := map[int64]string{}

	for i := range d.Board.Leaders {
		cards := d.Board.Leaders[i].Cards

		for k := range cards {
			kinds[cards[k].ID] = string(cards[k].Kind)
		}
	}

	for id := range d.Issues {
		kinds[id] = string(cmp.Or(d.Issues[id].Kind, tracker.KindIssue))
	}

	return kinds
}

func (k dumpDesk) Task(_ context.Context, key string) (*TaskDetail, error) {
	if t, ok := k.dump.Tasks[key]; ok {
		return t, nil
	}

	return nil, fmt.Errorf("%w: %s", errNoFixture, key)
}

func (k dumpDesk) Diff(context.Context, string, string, string, string) (*Diff, error) {
	return nil, errNoDumpDiff
}

// IssueDiff is overridden too: the fixture's calls the fixture's Diff.
func (k dumpDesk) IssueDiff(context.Context, int64) (*Diff, error) {
	return nil, errNoDumpDiff
}

// ReviewDiff serves the diff the dump stored for a review.
func (k dumpDesk) ReviewDiff(_ context.Context, id int64) (*Diff, error) {
	if d := k.dump.ReviewDiffs[strconv.FormatInt(id, 10)]; d != nil {
		return d, nil
	}

	return nil, errNoDumpDiff
}

func (k dumpDesk) IssueView(_ context.Context, id int64) (tracker.ItemView, error) {
	if v, ok := k.dump.Issues[id]; ok {
		return v, nil
	}

	return tracker.ItemView{}, tracker.ErrNoItem
}

func (k dumpDesk) IssueBanter(ctx context.Context, id int64, before string) (*BanterPage, error) {
	f, err := k.IssueFeed(ctx, id)
	if err != nil {
		return nil, err
	}

	return f.Page(before)
}

func (k dumpDesk) IssueFeed(_ context.Context, id int64) (*BanterFeed, error) {
	if f := k.dump.Feeds[id]; f != nil {
		return f, nil
	}

	return nil, fmt.Errorf("%w %d", errStaleDump, id)
}

func (k dumpDesk) ItemDocs(ctx context.Context, id int64, kind string) ([]tracker.DocVersion, error) {
	if vs := k.dump.Docs[id][kind]; len(vs) > 0 {
		return vs, nil
	}

	v, err := k.IssueView(ctx, id)

	return latestVersion(&v, kind), err
}

// Review serves the dump's review detail; nil answers 404.
func (k dumpDesk) Review(id string) *ReviewDetail { return k.dump.Reviews[id] }

// AreaBanter is the dumped page, else an empty one with the first page's total.
func (k dumpDesk) AreaBanter(_ context.Context, agent, before string) (*BanterPage, error) {
	if p, ok := k.dump.Banter[banterKey(agent, before)]; ok {
		return p, nil
	}

	first, ok := k.dump.Banter[banterKey(agent, "")]
	if !ok {
		return nil, fmt.Errorf("%w: area %s", errNoFixture, agent)
	}

	return &BanterPage{Entries: []BanterEntry{}, Total: first.Total, Window: first.Window}, nil
}

func (k dumpDesk) HealthFigure(_ context.Context, agent, name string) (*HealthFigureDetail, error) {
	if d, ok := k.dump.Figures[figureKey(agent, name)]; ok {
		return d, nil
	}

	return nil, fmt.Errorf("%w: figure %s of %s", errNoFixture, name, agent)
}

// sections serves the dumped values; a section the dump lacks, or whose value its View refuses, loses its Build, so its
// key comes from the dumped board.
func (k dumpDesk) sections(secs []features.BoardSection) []features.BoardSection {
	out := slices.Clone(secs)

	for i := range out {
		out[i].Build = nil

		raw, ok := k.dump.Sections[out[i].Key]
		if !ok {
			continue
		}

		v, err := typed(raw, out[i].View)
		if err != nil {
			fmt.Fprintf(os.Stderr, "preview: section %s: %v\n", out[i].Key, err)

			continue
		}

		out[i].Build = func(context.Context) (any, error) { return v, nil }
	}

	return out
}

// typed is raw decoded into view's type, so a field raw lacks is zero; raw itself without a view.
func typed(raw jsontext.Value, view any) (any, error) {
	if view == nil {
		return raw, nil
	}

	v := reflect.New(reflect.TypeOf(view))
	if err := json.Unmarshal(raw, v.Interface(), jsontext.AllowInvalidUTF8(true)); err != nil {
		return nil, fmt.Errorf("decode: %w", err)
	}

	return v.Elem().Interface(), nil
}
