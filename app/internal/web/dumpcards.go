package web

import (
	"context"
	"fmt"
	"strconv"

	"golang.org/x/sync/errgroup"

	"patrol/internal/tracker"
)

// dumpReaders is how many cards are read at once: the read pool has 4 connections, one stays for the page.
const dumpReaders = 3

// put runs a write to the Dump's maps alone.
func (d *Dump) put(write func()) {
	d.mu.Lock()
	defer d.mu.Unlock()

	write()
}

func (s *Server) dumpCards(ctx context.Context, d *Dump, b *Dashboard) error {
	var g errgroup.Group

	g.SetLimit(dumpReaders)

	for i := range b.Leaders {
		for k := range b.Leaders[i].Cards {
			g.Go(func() error { return s.dumpCard(ctx, d, &b.Leaders[i].Cards[k]) })
		}
	}

	return g.Wait() //nolint:wrapcheck // dumpCard wraps it
}

func banterKey(agent, before string) string { return "area/" + agent + "/" + before }

// dumpBanter adds the banter feed of each card and part and the first two banter pages of each agent; one that fails
// to read is left out.
func (s *Server) dumpBanter(ctx context.Context, d *Dump, b *Dashboard) {
	if s.desk == nil {
		return
	}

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

	var g errgroup.Group

	g.SetLimit(dumpReaders)

	for _, id := range ids {
		g.Go(func() error {
			s.dumpFeed(ctx, d, id)

			return nil
		})
	}

	for i := range b.Areas {
		g.Go(func() error {
			s.dumpAreaBanter(ctx, d, b.Areas[i].Area.Agent)

			return nil
		})
	}

	_ = g.Wait()
}

func (s *Server) dumpFeed(ctx context.Context, d *Dump, id int64) {
	if ctx.Err() != nil {
		return
	}

	feed, err := s.desk.IssueFeed(ctx, id)
	if err != nil {
		return
	}

	d.put(func() {
		if d.Feeds == nil {
			d.Feeds = map[int64]*BanterFeed{}
		}

		d.Feeds[id] = feed
	})
}

func (s *Server) dumpAreaBanter(ctx context.Context, d *Dump, agent string) {
	before := ""

	for range 2 {
		if ctx.Err() != nil {
			return
		}

		page, err := s.desk.AreaBanter(ctx, agent, before)
		if err != nil {
			return
		}

		d.put(func() {
			if d.Banter == nil {
				d.Banter = map[string]*BanterPage{}
			}

			d.Banter[banterKey(agent, before)] = page
		})

		if before = page.Before; before == "" {
			return
		}
	}
}

// dumpDocs adds the versions of an issue's groom and result; a kind that fails to load is left out.
func (s *Server) dumpDocs(ctx context.Context, d *Dump, id int64) {
	for _, kind := range []string{tracker.DocGroom, tracker.DocResult} {
		vs, err := s.desk.ItemDocs(ctx, id, kind)
		if err != nil || len(vs) == 0 {
			continue
		}

		d.put(func() {
			if d.Docs[id] == nil {
				d.Docs[id] = map[string][]tracker.DocVersion{}
			}

			d.Docs[id][kind] = vs
		})
	}
}

// dumpReviewDiff adds the diff of review id; one that cannot be read is left out.
func (s *Server) dumpReviewDiff(ctx context.Context, d *Dump, id int64) {
	if s.desk == nil {
		return
	}

	diff, err := s.desk.ReviewDiff(ctx, id)
	if err != nil || diff == nil {
		return
	}

	d.put(func() {
		if d.ReviewDiffs == nil {
			d.ReviewDiffs = map[string]*Diff{}
		}

		d.ReviewDiffs[strconv.FormatInt(id, 10)] = diff
	})
}

// dumpCard adds the detail the page loads for a card: an issue's view (lean ones) and doc versions, a review's detail.
func (s *Server) dumpCard(ctx context.Context, d *Dump, c *tracker.ItemSummary) error {
	if s.desk != nil {
		if v, err := s.desk.IssueView(ctx, c.ID); err == nil {
			d.put(func() { d.Issues[c.ID] = v })
		}
	}

	switch {
	case c.Kind == tracker.KindIssue && s.desk != nil:
		s.dumpDocs(ctx, d, c.ID)
	case c.Kind == tracker.KindReview && s.reviews != nil:
		id := strconv.FormatInt(c.ID, 10)

		if r, err := s.reviews.Review(ctx, id); err == nil && r != nil {
			d.put(func() { d.Reviews[id] = r })
		}

		s.dumpReviewDiff(ctx, d, c.ID)
	}

	if ctx.Err() != nil {
		return fmt.Errorf("dump: %w", ctx.Err())
	}

	return nil
}
