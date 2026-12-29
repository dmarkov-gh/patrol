// Package areaboard builds the area agents' part of the board: their cards, banter, job rows and the mechanic's error takes.
package areaboard

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"patrol/internal/agents"
	"patrol/internal/area"
	"patrol/internal/boardhealth"
	"patrol/internal/bus"
	"patrol/internal/dashboard"
	"patrol/internal/features"
	"patrol/internal/jobrun"
	"patrol/internal/journal"
	"patrol/internal/leader"
	"patrol/internal/tracker"
	"patrol/internal/web"
)

const mechanic = "mechanic"

// Host is what the board reads of patrol.
type Host interface {
	Manifest() *features.Manifest
	Areas() []area.Area
	Window() int
	SeenFor() time.Duration
	ErrorRepeat() int
	Profile(agent string) string
	ReadDB() *sql.DB
	DB() *sql.DB
	Tracker() *tracker.Store
	RunsOn(db *sql.DB) *area.Runs
	DeepJobRow(ctx context.Context, scripts *jobrun.Scripts, runs *area.Runs, a *area.Area) (web.Job, error)
	AreaWaits(ctx context.Context, d *web.Dashboard, runs *area.Runs) error
	AreasStamp(ctx context.Context) (string, error)
	LoopRows(ctx context.Context, scripts *jobrun.Scripts) ([]web.Job, error)
}

// Board builds the area rows of the dashboard; it caches the mechanic's error takes under their stamp.
type Board struct {
	h Host

	mu    sync.Mutex
	takes []dashboard.ErrorTake
	stamp string
	ok    bool

	cites atomic.Pointer[[]tracker.RuleCite]
}

// New is a Board over h.
func New(h Host) *Board { return &Board{h: h} }

// ResetsSubscriptions sets the card's context resets and the agent's open subscriptions.
func ResetsSubscriptions(ctx context.Context, ro *sql.DB, runs *area.Runs, agent string, c *web.AreaCard) error {
	events, err := journal.List(ctx, ro, &journal.Query{
		Kinds:   []string{"area.cleared"},
		Payload: map[string]string{"area": agent},
	})
	if err != nil {
		return fmt.Errorf("resets %s: %w", agent, err)
	}

	for i := range events {
		c.Resets = append(c.Resets, web.AreaReset{At: events[i].At, By: events[i].Actor})
	}

	list, err := runs.Bus().SubscriptionsOf(ctx, agent)
	if err != nil {
		return err
	}

	for i := range list {
		s := &list[i]
		if s.Fixed {
			continue
		}

		v := web.AreaSubscription{ID: s.ID, Kind: s.Kind, Item: s.Item, Task: s.Task, Match: s.Match, At: s.At, Due: s.Due,
			Text: s.Text, Standing: s.Standing}

		if s.Delay > 0 {
			v.Delay = dashboard.Span(s.Delay)
		}

		c.Subscriptions = append(c.Subscriptions, v)
	}

	return nil
}

// AgentBoardRuns are the agent's newest runs, oldest first, and its newest messages.
func (b *Board) AgentBoardRuns(ctx context.Context, runs *area.Runs, agent string) ([]area.Run, []area.Message, error) {
	list, err := runs.Of(ctx, agent, b.h.Window())
	if err != nil {
		return nil, nil, err
	}

	slices.Reverse(list)

	msgs, err := runs.Messages(ctx, agent, b.h.Window(), false)
	if err != nil {
		return nil, nil, err
	}

	return list, msgs, nil
}

// Cards puts each agent on the board with its newest runs and messages and the open notes; it returns each agent's jobs' last runs.
func (b *Board) Cards(ctx context.Context, d *web.Dashboard, runs *area.Runs, scripts *jobrun.Scripts,
	ro *sql.DB) (jobs map[string][]jobrun.Run, err error) {
	areas := b.h.Areas()
	jobs = make(map[string][]jobrun.Run, len(areas))

	for i := range areas {
		a := areas[i]

		c := web.AreaCard{Area: a, Profile: b.h.Profile(a.Agent)}
		if every := a.Every(); every > 0 {
			c.Every = dashboard.Span(every)
		}

		err = b.deepCard(ctx, runs, scripts, &a, &c)
		if err != nil {
			return nil, err
		}

		if c.Jobs, err = scripts.Latest(ctx, a.JobIDs()); err != nil {
			return nil, err
		}

		if c.Runs, c.Messages, err = b.AgentBoardRuns(ctx, runs, a.Agent); err != nil {
			return nil, err
		}

		if c.Sent, err = SentBy(ctx, ro, a.Agent, 0, b.h.Window()); err != nil {
			return nil, err
		}

		err = ResetsSubscriptions(ctx, ro, runs, a.Agent, &c)
		if err != nil {
			return nil, err
		}

		if c.Talk, err = runs.Talk(ctx, a.Agent); err != nil {
			return nil, err
		}

		if c.Oldest, err = runs.FirstMessage(ctx, a.Agent); err != nil {
			return nil, err
		}

		c.Window = b.h.Window()

		if ferr := b.findingCard(ctx, &a, &c); ferr != nil {
			return nil, ferr
		}

		if leader.IsLeader(a.Agent) {
			if c.Health, err = health(ctx, ro, a.Agent); err != nil {
				return nil, err
			}
		}

		jobs[a.Agent] = c.Jobs
		d.Areas = append(d.Areas, c)
	}

	return jobs, b.h.AreaWaits(ctx, d, runs)
}

func health(ctx context.Context, ro *sql.DB, who string) (*web.BoardHealth, error) {
	found, err := boardhealth.Standing(ctx, ro, who)
	if err != nil {
		return nil, err
	}

	read, err := boardhealth.Readings(ctx, ro, who, time.Now())
	if err != nil {
		return nil, err
	}

	out := &web.BoardHealth{}

	for i := range read {
		out.Figures = append(out.Figures, web.HealthFigure(read[i]))
	}

	for i := range found {
		f := &found[i]
		out.Findings = append(out.Findings, web.HealthFinding{Rule: f.Rule, Subject: f.Subject, Text: f.Text, Since: f.Since})
	}

	if who == leader.Steward {
		out.Expected, err = boardhealth.Expectations(ctx, ro, "")
	}

	return out, err
}

// HealthFigure is a figure of the leader by week with the items behind it.
func (b *Board) HealthFigure(ctx context.Context, agent, name string) (*web.HealthFigureDetail, error) {
	if !leader.IsLeader(agent) {
		return nil, web.ErrNoArea
	}

	d, err := boardhealth.FigureDetail(ctx, b.h.ReadDB(), agent, name, time.Now())
	if err != nil {
		return nil, err
	}

	out := &web.HealthFigureDetail{Figure: web.HealthFigure(d.Reading), Weeks: make([]web.HealthWeek, 0, len(d.Weeks)),
		Expected: d.Expected}

	for i := range d.Weeks {
		w := &d.Weeks[i]
		week := web.HealthWeek{From: w.From, To: w.To, Value: w.Value, N: w.N, Gone: w.Gone}

		for _, it := range w.Items {
			week.Items = append(week.Items, web.HealthItem(it))
		}

		out.Weeks = append(out.Weeks, week)
	}

	return out, nil
}

// banterPages is the windows a banter page reads of each source: one and the rows at the cursor's own time.
const banterPages = 2

// Banter is the page of an agent's banter below the cursor before: each source's newest rows at or before its time.
func (b *Board) Banter(ctx context.Context, agent, before string) (*web.BanterPage, error) {
	if !slices.ContainsFunc(b.h.Areas(), func(a area.Area) bool { return a.Agent == agent }) {
		return nil, web.ErrNoArea
	}

	at, err := web.BanterBefore(before)
	if err != nil {
		return nil, fmt.Errorf("banter of %s: %w", agent, err)
	}

	db := b.h.ReadDB()
	runs, n := b.h.RunsOn(db), banterPages*b.h.Window()

	page, err := runs.Page(ctx, agent, at, n)
	if err != nil {
		return nil, err
	}

	msgs, err := runs.MessagesBefore(ctx, agent, at, n)
	if err != nil {
		return nil, err
	}

	sent, err := SentBy(ctx, db, agent, at, n)
	if err != nil {
		return nil, err
	}

	total, err := runs.Talk(ctx, agent)
	if err != nil {
		return nil, err
	}

	return web.AreaBanter(page, msgs, sent, total, before, b.h.Window())
}

// OtherJobRows appends a row per agent job and loop to d.OtherJobs; an agent absent from jobs has its last runs read here.
func (b *Board) OtherJobRows(ctx context.Context, d *web.Dashboard, scripts *jobrun.Scripts, jobs map[string][]jobrun.Run,
	secs *[]web.Section) error {
	areas := b.h.Areas()

	var ids []string

	for i := range areas {
		if _, ok := jobs[areas[i].Agent]; !ok {
			ids = append(ids, areas[i].JobIDs()...)
		}
	}

	var read []jobrun.Run

	if len(ids) > 0 {
		lap := time.Now()

		var err error

		read, err = scripts.Latest(ctx, ids)

		web.Lap(secs, "other_jobs latest", lap)

		if err != nil {
			return err
		}
	}

	for i := range areas {
		a := &areas[i]

		latest, ok := jobs[a.Agent]
		if !ok {
			latest = read
		}

		d.OtherJobs = append(d.OtherJobs, agentJobRows(b.h.Manifest(), a, latest)...)

		if a.Deep > 0 {
			row, err := b.cardDeepRow(ctx, d, scripts, a)
			if err != nil {
				return err
			}

			d.OtherJobs = append(d.OtherJobs, row)
		}
	}

	lap := time.Now()
	loops, err := b.h.LoopRows(ctx, scripts)

	web.Lap(secs, "other_jobs loops", lap)

	if err != nil {
		return err
	}

	d.OtherJobs = append(d.OtherJobs, loops...)

	return nil
}

// recentRuns is how many finished runs a job row's strip shows.
const recentRuns = 20

// JobTicks sets Recent of every row of d.Jobs and d.OtherJobs from one read.
func (b *Board) JobTicks(ctx context.Context, d *web.Dashboard, scripts *jobrun.Scripts) error {
	names := make([]string, 0, len(d.Jobs)+len(d.OtherJobs))

	for _, rows := range [][]web.Job{d.Jobs, d.OtherJobs} {
		for i := range rows {
			names = append(names, rows[i].Name)
		}
	}

	ticks, err := scripts.Recent(ctx, names, recentRuns)
	if err != nil {
		return err
	}

	for _, rows := range [][]web.Job{d.Jobs, d.OtherJobs} {
		for i := range rows {
			rows[i].Recent = ticks[rows[i].Name]
		}
	}

	return nil
}

// SentBy is the newest n actions the agent asked of the user with their answers and the messages it sent, at or before at, oldest first.
func SentBy(ctx context.Context, db *sql.DB, agent string, at int64, n int) ([]web.Said, error) {
	list, err := bus.About(ctx, db, bus.Subject{Agent: agent, To: bus.SubscriberUser,
		Kinds: []string{bus.KindAction}, Limit: n, At: at})
	if err != nil {
		return nil, err
	}

	msgs, err := bus.UserMessages(ctx, db, agent, at, n)
	if err != nil {
		return nil, err
	}

	out := make([]web.Said, 0, len(list)+len(msgs))

	for i := range msgs {
		m := &msgs[i]
		s := web.Said{ID: m.ID, At: m.At, AnsweredAt: m.Ended, Run: m.AboutRun, Kind: m.Kind, Text: m.Body, State: area.AskOpen,
			Blocks: m.Blocks, Expects: m.Expects}

		if m.Transport == bus.TransportRead {
			s.State = bus.TransportRead
		}

		out = append(out, s)
	}

	for i := range list {
		th := &list[i]
		s := web.Said{ID: th.ID, At: th.At, AnsweredAt: th.Ended, Run: th.AboutRun, Kind: th.Kind, Text: th.Body, State: area.AskOpen,
			Blocks: th.Blocks, Expects: th.Expects}

		var carried struct {
			Command string `json:"command"`
			Dir     string `json:"dir"`
			Bind    string `json:"bind"`
		}

		if err = json.Unmarshal([]byte(th.Payload), &carried); err != nil {
			return nil, fmt.Errorf("payload of delivery %d: %w", th.ID, err)
		}

		s.Command, s.Dir, s.Bind = carried.Command, carried.Dir, carried.Bind

		if th.Ended != 0 || len(th.Replies) > 0 {
			s.State, s.Answer = answerOf(th)
		}

		out = append(out, s)
	}

	slices.SortStableFunc(out, func(a, b web.Said) int { return cmp.Or(cmp.Compare(a.At, b.At), cmp.Compare(a.ID, b.ID)) })

	return out, nil
}

// answerOf is how the user settled a delivery, done, refused or answered, and the text they wrote.
func answerOf(th *bus.Thread) (state, text string) {
	state = area.AskAnswered

	if len(th.Replies) == 0 {
		return state, ""
	}

	r := &th.Replies[0]

	var keys []string
	if json.Unmarshal([]byte(r.Options), &keys) == nil && len(keys) > 0 && (keys[0] == area.AskDone || keys[0] == area.AskRefused) {
		state = keys[0]
	}

	var carried struct {
		Text string `json:"text"`
	}

	if json.Unmarshal([]byte(r.Payload), &carried) == nil && carried.Text != "" {
		return state, carried.Text
	}

	return state, r.Body
}

// MechanicBoard sets the mechanic's open run and what it did with each `patrol.error`, on the Garage rows.
func (b *Board) MechanicBoard(ctx context.Context, d *web.Dashboard, runs *area.Runs, db *sql.DB) error {
	if db == nil {
		return nil
	}

	open, err := runs.Open(ctx)
	if err != nil {
		return err
	}

	var run *web.MechanicRun

	if i := slices.IndexFunc(open, func(r area.Run) bool { return r.Area == mechanic && r.Kind != area.KindChat }); i >= 0 {
		r := &open[i]

		run = &web.MechanicRun{ID: r.ID, Kind: r.Kind, Started: r.Started}
		if run.Errors, err = dashboard.RunErrors(ctx, db, r.ID); err != nil {
			return err
		}
	}

	takes, err := b.ErrorTakes(ctx, db)
	if err != nil {
		return err
	}

	dashboard.LinkMechanic(b.h.Manifest(), d, takes, run)

	return nil
}

// ErrorTakes is dashboard.ErrorTakes of the mechanic, cached while its stamps hold; callers never change the slice.
func (b *Board) ErrorTakes(ctx context.Context, db *sql.DB) ([]dashboard.ErrorTake, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	now := time.Now()

	events, err := dashboard.ErrorTakesStamp(ctx, db, now, b.h.SeenFor())
	if err != nil {
		b.ok = false

		return nil, err
	}

	runs, err := b.h.AreasStamp(ctx)
	if err != nil {
		b.ok = false

		return nil, err
	}

	stamp := events + "|" + runs
	if b.ok && b.stamp == stamp {
		return b.takes, nil
	}

	takes, err := dashboard.ErrorTakes(ctx, db, mechanic, now, b.h.SeenFor())
	if err != nil {
		b.ok = false

		return nil, err
	}

	b.takes, b.stamp, b.ok = takes, stamp, true

	return takes, nil
}

// RefRepeat starts the plan ref of the issue about a repeating error, followed by its key.
const RefRepeat = "repeat "

// FileErrorRepeats files one issue per key the mechanic judged no failure error_repeat times, never an overdue job's.
func (b *Board) FileErrorRepeats(ctx context.Context) error {
	if b.h.DB() == nil || b.h.Tracker() == nil {
		return nil
	}

	takes, err := b.ErrorTakes(ctx, b.h.DB())
	if err != nil {
		return err
	}

	known, err := b.h.Tracker().PlanRefs(ctx, tracker.OriginArea+mechanic, RefRepeat)
	if err != nil {
		return err
	}

	var errs []error

	for i := range takes {
		t := &takes[i]
		if t.Overdue || t.Fine < b.h.ErrorRepeat() || hasRef(known, RefRepeat+t.Key) {
			continue
		}

		body := fmt.Sprintf("The mechanic judged `%s` no failure %d times within a week; the newest was:\n\n%s\n\nIts why: %s\n\n"+
			"Decide: ignore the key (drop the failure at its source so it is not journaled) or fix what raises it.",
			t.Key, t.Fine, t.Text, cmp.Or(t.Take.Note, "none given"))

		_, err = b.h.Tracker().File(ctx, &tracker.NewItem{Category: tracker.CategoryFriction, Origin: tracker.OriginArea + mechanic,
			Title: "Ignore or fix the repeating error " + t.Key, Body: body, PlanRef: RefRepeat + t.Key})
		if err != nil {
			errs = append(errs, err)
		}
	}

	return errors.Join(errs...)
}

// agentJobRows is a row per job of the area, matched to its latest run; a job that never ran has none.
func agentJobRows(man *features.Manifest, a *area.Area, latest []jobrun.Run) []web.Job {
	rows := make([]web.Job, 0, len(a.Jobs))

	for i := range a.Jobs {
		j := &a.Jobs[i]
		id := j.ID()

		var run *jobrun.Run
		if i := slices.IndexFunc(latest, func(r jobrun.Run) bool { return r.Job == id }); i >= 0 {
			run = &latest[i]
		}

		rows = append(rows, dashboard.AgentJobRow(man, a.Agent, id, j.Every, run))
	}

	return rows
}

func hasRef(known map[string]tracker.State, ref string) bool {
	_, ok := known[ref]

	return ok
}

// findingCard sets the designer's cites and the finding classes of the agent with their panel.
func (b *Board) findingCard(ctx context.Context, a *area.Area, c *web.AreaCard) (err error) {
	if p := b.cites.Load(); p != nil && a.Agent == tracker.RoleDesigner {
		c.Cites = *p
	}

	if t := b.h.Tracker(); t != nil && slices.Contains(a.Panels, agents.PanelClasses) {
		c.Classes, err = t.FindingClasses(ctx)
	}

	return err
}

// deepCard sets the card's deep interval, whether a deep request is queued and its deep job's row.
func (b *Board) deepCard(ctx context.Context, runs *area.Runs, scripts *jobrun.Scripts, a *area.Area, c *web.AreaCard) error {
	if a.Deep == 0 {
		return nil
	}

	c.DeepEvery = dashboard.Span(a.Deep)

	due, err := runs.DeepAsked(ctx, a.Agent)
	if err != nil {
		return err
	}

	row, err := b.h.DeepJobRow(ctx, scripts, runs, a)
	if err != nil {
		return err
	}

	c.DeepDue, c.Deep = due, &row

	return nil
}

// cardDeepRow is the agent's deep job row its card on d holds, else one read here.
func (b *Board) cardDeepRow(ctx context.Context, d *web.Dashboard, scripts *jobrun.Scripts, a *area.Area) (web.Job, error) {
	if i := slices.IndexFunc(d.Areas, func(c web.AreaCard) bool { return c.Area.Agent == a.Agent && c.Deep != nil }); i >= 0 {
		return *d.Areas[i].Deep, nil
	}

	return b.h.DeepJobRow(ctx, scripts, b.h.RunsOn(scripts.DB), a)
}
