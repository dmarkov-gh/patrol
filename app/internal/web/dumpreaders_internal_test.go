//go:build preview

package web

import (
	"context"
	"reflect"
	"sync"
	"testing"

	"patrol/internal/tracker"
)

// lateDesk ends the first read of the held card and of its feed only after another one of its sort has ended.
type lateDesk struct {
	Desk

	held       int64
	view, feed *overtaken
}

type overtaken struct {
	once   sync.Once
	passed chan struct{}
}

func (o *overtaken) pass(ctx context.Context, held bool) {
	if !held {
		o.once.Do(func() { close(o.passed) })

		return
	}

	select {
	case <-o.passed:
	case <-ctx.Done():
	}
}

func (d lateDesk) IssueView(ctx context.Context, id int64) (tracker.ItemView, error) {
	d.view.pass(ctx, id == d.held)

	return d.Desk.IssueView(ctx, id)
}

func (d lateDesk) IssueFeed(ctx context.Context, id int64) (*BanterFeed, error) {
	d.feed.pass(ctx, id == d.held)

	return d.Desk.IssueFeed(ctx, id)
}

func TestDumpReadsCardsAtOnce(t *testing.T) {
	t.Parallel()

	s := dumpServer(t)
	_, desk := Preview(testRoles, testMan, testAreas)

	board, ok := s.view(t.Context(), nil, nil)
	if !ok || len(board.Leaders) == 0 || len(board.Leaders[0].Cards) < 2 {
		t.Fatal("the fixture board holds too few cards")
	}

	s.OnDesk(lateDesk{
		Desk: desk, held: board.Leaders[0].Cards[0].ID,
		view: &overtaken{passed: make(chan struct{})}, feed: &overtaken{passed: make(chan struct{})},
	})

	d, err := s.Dump(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	checkDumpedOneByOne(t, d, desk)
}

// cardsOneByOne is the views and docs of the leaders' cards, read one at a time.
func cardsOneByOne(t *testing.T, b *Dashboard, desk Desk) (views map[int64]tracker.ItemView, docs map[int64]map[string][]tracker.DocVersion) {
	t.Helper()

	views = map[int64]tracker.ItemView{}
	docs = map[int64]map[string][]tracker.DocVersion{}

	for i := range b.Leaders {
		for k := range b.Leaders[i].Cards {
			c := &b.Leaders[i].Cards[k]

			if v, err := desk.IssueView(t.Context(), c.ID); err == nil {
				views[c.ID] = v
			}

			if c.Kind == tracker.KindIssue {
				docsOneByOne(t, desk, c.ID, docs)
			}
		}
	}

	return views, docs
}

func docsOneByOne(t *testing.T, desk Desk, id int64, docs map[int64]map[string][]tracker.DocVersion) {
	t.Helper()

	for _, kind := range []string{tracker.DocGroom, tracker.DocResult} {
		if vs, err := desk.ItemDocs(t.Context(), id, kind); err == nil && len(vs) > 0 {
			if docs[id] == nil {
				docs[id] = map[string][]tracker.DocVersion{}
			}

			docs[id][kind] = vs
		}
	}
}

// feedsOneByOne is the feeds of the cards and parts, read one at a time.
func feedsOneByOne(t *testing.T, b *Dashboard, desk Desk) map[int64]*BanterFeed {
	t.Helper()

	var ids []int64

	for i := range b.Leaders {
		for k := range b.Leaders[i].Cards {
			ids = append(ids, b.Leaders[i].Cards[k].ID)
		}
	}

	for i := range b.Tasks {
		for k := range b.Tasks[i].Parts {
			ids = append(ids, b.Tasks[i].Parts[k].ID)
		}
	}

	feeds := map[int64]*BanterFeed{}

	for _, id := range ids {
		if f, err := desk.IssueFeed(t.Context(), id); err == nil {
			feeds[id] = f
		}
	}

	return feeds
}

func pagesOneByOne(t *testing.T, b *Dashboard, desk Desk) map[string]*BanterPage {
	t.Helper()

	pages := map[string]*BanterPage{}

	for i := range b.Areas {
		agent, before := b.Areas[i].Area.Agent, ""

		for range 2 {
			p, err := desk.AreaBanter(t.Context(), agent, before)
			if err != nil {
				break
			}

			pages[banterKey(agent, before)] = p

			if before = p.Before; before == "" {
				break
			}
		}
	}

	return pages
}

// checkDumpedOneByOne fails unless d's cards, docs, feeds and banter pages are what desk answers read one at a time.
func checkDumpedOneByOne(t *testing.T, d *Dump, desk Desk) {
	t.Helper()

	views, docs := cardsOneByOne(t, &d.Board, desk)
	feeds, pages := feedsOneByOne(t, &d.Board, desk), pagesOneByOne(t, &d.Board, desk)

	for _, c := range []struct {
		name      string
		got, want any
	}{
		{"issues", d.Issues, views}, {"docs", d.Docs, docs}, {"feeds", d.Feeds, feeds}, {"banter", d.Banter, pages},
	} {
		if !reflect.DeepEqual(c.got, c.want) {
			t.Errorf("%s read at once differ from those read one by one", c.name)
		}
	}
}
