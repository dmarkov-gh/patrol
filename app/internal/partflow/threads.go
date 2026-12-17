package partflow

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"patrol/internal/flow"
	forgepkg "patrol/internal/forge"
	"patrol/internal/mrwatch"
	"patrol/internal/tracker"
)

// ThreadLine is one open thread of an EventThreads detail: its discussion, author, place and what it says.
func ThreadLine(discussion, author, path string, line int, body string) string {
	at := ""
	if path != "" {
		at = fmt.Sprintf(" at %s:%d", path, line)
	}

	return fmt.Sprintf("- discussion %s by %s%s: %s", discussion, author, at, strings.Join(strings.Fields(body), " "))
}

var threadLine = regexp.MustCompile(`^- discussion (\S+) by (\S*?)(?: at (\S+):(\d+))?: (.*)$`)

// PlaceThreads sets Path, Line, Author and Text of each thread from its ThreadLine in detail; a thread with no line
// keeps them empty, whatever it carried.
func PlaceThreads(th *tracker.Threads, detail string) {
	found := map[string][]string{}

	for l := range strings.SplitSeq(detail, "\n") {
		if m := threadLine.FindStringSubmatch(l); m != nil {
			found[m[1]] = m
		}
	}

	for k := range th.Threads {
		t := &th.Threads[k]
		t.Path, t.Line, t.Author, t.Text = "", 0, "", ""

		m, ok := found[t.ID]
		if !ok {
			continue
		}

		t.Author, t.Path, t.Text = m[2], m[3], m[5]
		t.Line, _ = strconv.Atoi(m[4])
	}
}

// MissingThreads lists the ThreadLines in detail whose discussion th lacks, one per discussion, in the report's order.
func MissingThreads(th *tracker.Threads, detail string) []string {
	var missing []string

	for l := range strings.SplitSeq(detail, "\n") {
		id := threadOf(l)
		if id == "" {
			continue
		}

		if _, ok := th.Thread(id); !ok && !slices.ContainsFunc(missing, func(m string) bool { return threadOf(m) == id }) {
			missing = append(missing, l)
		}
	}

	return missing
}

// threadOf is the discussion of a ThreadLine, "" for another line.
func threadOf(line string) string {
	if m := threadLine.FindStringSubmatch(line); m != nil {
		return m[1]
	}

	return ""
}

// mergeThreadLines joins two thread reports; a line of newer replaces older's line of the same discussion.
func mergeThreadLines(older, newer string) string {
	if older == "" || newer == "" {
		return older + newer
	}

	lines := strings.Split(newer, "\n")
	left := slices.DeleteFunc(strings.Split(older, "\n"), func(old string) bool {
		id := threadOf(old)

		return slices.ContainsFunc(lines, func(l string) bool { return l == old || id != "" && threadOf(l) == id })
	})

	return strings.Join(append(left, lines...), "\n")
}

// keptThreads is the report of the team review threads kept for the item, "" without one.
func (f *Flow) keptThreads(ctx context.Context, id int64) (string, error) {
	kept, err := f.db().KeptEvents(ctx)
	if err != nil {
		return "", err
	}

	for k := range kept {
		if x := &kept[k]; x.Item == id && x.Step == tracker.StepTeamReview && x.End.Result == tracker.ResThreads {
			return x.End.Output.Report, nil
		}
	}

	return "", nil
}

// unansweredThreads are the discussions team reviews named that no post, refusal or note of the forge user answers.
func (f *Flow) unansweredThreads(ctx context.Context, i *tracker.Item) ([]string, error) {
	if i.MR == "" {
		return nil, nil
	}

	steps, err := f.db().Steps(ctx, i.ID, 0)
	if err != nil {
		return nil, err
	}

	named := namedThreads(steps)
	if len(named) == 0 {
		return nil, nil
	}

	me, discussions, err := f.mrDiscussions(ctx, i.MR)
	if err != nil {
		return nil, err
	}

	docs, err := f.db().Docs(ctx, i.ID, tracker.DocThreads)
	if err != nil {
		return nil, err
	}

	return openThreadIDs(steps, named, docs, discussions, me)
}

// settledThreads judges each discussion alone: over the whole MR one general note answers every older general comment.
func (f *Flow) settledThreads(ctx context.Context, mr string) (map[string]bool, error) {
	settled := map[string]bool{}
	if mr == "" {
		return settled, nil
	}

	me, discussions, err := f.mrDiscussions(ctx, mr)
	if err != nil {
		return nil, err
	}

	for k := range discussions {
		if len(mrwatch.OpenThreads(discussions[k:k+1], me)) == 0 {
			settled[discussions[k].ID] = true
		}
	}

	return settled, nil
}

// draftRound is the thread round the part's next or open draft replies to; false when it needs no MR read.
func (f *Flow) draftRound(ctx context.Context, i *tracker.Item) (round int64, ok bool, err error) {
	steps, err := f.db().Steps(ctx, i.ID, 0)
	if err != nil {
		return 0, false, err
	}

	th, err := f.openThreads(ctx, i.ID, steps)
	if err != nil || th == nil || i.MR == "" {
		return 0, false, err
	}

	return flow.ThreadRound(steps).ID, true, nil
}

// DraftWaits says the next draft replies to threads and the MR is not read for it yet.
func (f *Flow) DraftWaits(ctx context.Context, i *tracker.Item) (bool, error) {
	round, ok, err := f.draftRound(ctx, i)
	if !ok {
		return false, err
	}

	f.threadsMu.Lock()

	// A dropped answer makes an unchanged refresh count as new, which wakes the runner.
	if e := f.threadsEntry(i.ID); e.step == round && e.err == nil && time.Since(e.at) >= threadsFresh {
		e.at, e.settled = time.Time{}, nil
	}

	f.threadsMu.Unlock()

	_, read, err := f.resolvedThreads(ctx, i, round)

	return !read, err
}

// ReadDraft reads the settled threads for the ended draft st, which ApplyDraft takes.
func (f *Flow) ReadDraft(ctx context.Context, st *tracker.Step, i *tracker.Item) {
	if _, ok, err := f.draftRound(ctx, i); !ok || err != nil {
		return // ApplyDraft meets the same error
	}

	settled, err := f.settledThreads(ctx, i.MR)

	f.threadsMu.Lock()
	defer f.threadsMu.Unlock()

	e := f.threadsEntry(i.ID)
	*e = threadsRead{step: st.ID, at: time.Now(), settled: settled, err: err, flying: e.flying}
}

// settledFor is the settled threads read aside for step, read from the forge without them.
func (f *Flow) settledFor(ctx context.Context, id, step int64, mr string) (map[string]bool, error) {
	if settled, ok, err := f.takeThreads(id, step); ok {
		return settled, err
	}

	return f.settledThreads(ctx, mr)
}

// openThreadIDs are the named threads still on the MR that nothing answers.
func openThreadIDs(steps []tracker.Step, named []NamedThread, docs []tracker.Doc, discussions []forgepkg.Discussion,
	me string,
) ([]string, error) {
	var open []string

	for _, n := range named {
		k := slices.IndexFunc(discussions, func(d forgepkg.Discussion) bool { return d.ID == n.ID })
		if k < 0 || answeredByForgeUser(&discussions[k], me) {
			continue
		}

		question, err := questionNamed(docs, n)
		if err != nil {
			return nil, err
		}

		if !ThreadAnswered(steps, n, question) {
			open = append(open, n.ID)
		}
	}

	return open, nil
}

// questionNamed says a threads doc stored since the round named the thread sorts it as a question.
func questionNamed(docs []tracker.Doc, n NamedThread) (bool, error) {
	for k := range docs {
		if docs[k].At < n.Ended {
			continue
		}

		th := new(tracker.Threads)
		if err := json.Unmarshal(docs[k].Body, th); err != nil {
			return false, fmt.Errorf("threads doc %d: %w", docs[k].Version, err)
		}

		if t, ok := th.Thread(n.ID); ok && t.Question {
			return true, nil
		}
	}

	return false, nil
}

// NamedThread is a discussion a team review round named.
type NamedThread struct {
	ID           string
	Round, Ended int64
}

func (f *Flow) mrDiscussions(ctx context.Context, mr string) (string, []forgepkg.Discussion, error) {
	me, err := f.forge.CurrentUser(ctx)
	if err != nil {
		return "", nil, err
	}

	d, err := f.forge.Discussions(ctx, mr)

	return me, d, err
}

// namedThreads are the discussions in the reports of every ended team review that left threads, with their round.
func namedThreads(steps []tracker.Step) []NamedThread {
	var out []NamedThread

	for k := range steps {
		s := &steps[k]
		if s.Step != tracker.StepTeamReview || s.Ended == 0 || s.Result != tracker.ResThreads {
			continue
		}

		for l := range strings.SplitSeq(s.Output.Report, "\n") {
			m := threadLine.FindStringSubmatch(l)
			if len(m) > 1 && !slices.ContainsFunc(out, func(n NamedThread) bool { return n.ID == m[1] }) {
				out = append(out, NamedThread{ID: m[1], Round: s.ID, Ended: s.Ended})
			}
		}
	}

	return out
}

// ThreadAnswered says a post answered the thread, or a posted post followed a draft that skips it.
func ThreadAnswered(steps []tracker.Step, n NamedThread, question bool) bool {
	if question && postedAfter(steps, n.Round) {
		return true
	}

	for k := range steps {
		s := &steps[k]

		switch {
		case s.Step == tracker.StepPost && replyFor(s, n.ID, false):
			return true
		case s.Step == tracker.StepDraft && replyFor(s, n.ID, true) && postedAfter(steps, s.ID):
			return true
		}
	}

	return false
}

func replyFor(s *tracker.Step, id string, skip bool) bool {
	return slices.ContainsFunc(s.Output.Replies, func(p tracker.Reply) bool { return p.Thread == id && p.Skip == skip })
}

func postedAfter(steps []tracker.Step, id int64) bool {
	return slices.ContainsFunc(steps, func(p tracker.Step) bool {
		return p.Step == tracker.StepPost && p.Result == tracker.ResPosted && p.ID > id
	})
}

// answeredByForgeUser says the discussion holds a note of the forge user after its first.
func answeredByForgeUser(d *forgepkg.Discussion, me string) bool {
	for k, n := range d.Notes {
		if k > 0 && !n.System && n.Author.Username == me {
			return true
		}
	}

	return false
}

// The sorts a thread gets.
const (
	sortReply    = "reply"
	sortFix      = "fix"
	sortQuestion = "question"
)

// threadLines lists every sorted thread with its author's own words and its sort.
func threadLines(th *tracker.Threads) string {
	var b strings.Builder

	for _, x := range th.Threads {
		sort := sortReply

		switch {
		case x.Fix:
			sort = sortFix
		case x.Question:
			sort = sortQuestion
		}

		at := ""
		if x.Path != "" {
			at = fmt.Sprintf(" at %s:%d", x.Path, x.Line)
		}

		fmt.Fprintf(&b, "\n- %s%s [%s]: %s", cmp.Or(x.Author, x.ID), at, sort, cmp.Or(x.Text, x.Note))

		if x.Note != "" && x.Text != "" {
			b.WriteString("\n  " + x.Note)
		}
	}

	return b.String()
}

func questionIDs(th *tracker.Threads) []string {
	var out []string

	for _, x := range th.Threads {
		if x.Question {
			out = append(out, x.ID)
		}
	}

	return out
}

// ThreadsDoc is the part's newest sorted threads and when they were stored; nil when the foreman stored none.
func (f *Flow) ThreadsDoc(ctx context.Context, id int64) (*tracker.Threads, int64, error) {
	d, err := f.db().LatestDoc(ctx, id, tracker.DocThreads)
	if errors.Is(err, tracker.ErrNoDoc) {
		return nil, 0, nil
	}

	if err != nil {
		return nil, 0, err
	}

	th := new(tracker.Threads)
	if jerr := json.Unmarshal(d.Body, th); jerr != nil {
		return nil, 0, fmt.Errorf("threads of #%d: %w", id, jerr)
	}

	return th, d.At, nil
}

// openThreads is the sorted threads whose replies a draft writes now: the newest team review left threads, the foreman
// sorted them since and no post answered them; nil otherwise.
func (f *Flow) openThreads(ctx context.Context, id int64, steps []tracker.Step) (*tracker.Threads, error) {
	tr := flow.ThreadRound(steps)
	if tr == nil || tr.Result != tracker.ResThreads {
		return nil, nil //nolint:nilnil // no threads wait
	}

	if p := flow.LastEnded(steps, tracker.StepPost); p != nil && p.ID > tr.ID {
		return nil, nil //nolint:nilnil // posted
	}

	th, at, err := f.ThreadsDoc(ctx, id)
	if err != nil || th == nil || at < tr.Ended {
		return nil, err
	}

	return th, nil
}
