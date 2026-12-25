package cli

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"time"

	"patrol/internal/app"
	"patrol/internal/area"
	"patrol/internal/config"
	"patrol/internal/features"
	"patrol/internal/gate"
	"patrol/internal/launch"
	"patrol/internal/paths"
	"patrol/internal/roles"
	"patrol/internal/session"
	"patrol/internal/store"
	"patrol/internal/tracker"
)

const (
	byFeature = "feature"
	byCause   = "cause"
	byChain   = "chain"

	sessionArea = "area"
	sessionAsk  = "ask"

	featureNone = "-"
)

// StatsCmd is `patrol stats`.
type StatsCmd struct {
	Days int    `short:"d" default:"7" help:"launches started in the last DAYS"`
	By   string `short:"b" enum:"kind,task,model,profile,session,feature,role-model,cause,chain" default:"kind" help:"kind (a step by role, a call by expert, an agent's run by agent), task, model, profile, session, feature (a manifest feature, or - for none), role-model, cause (area runs by kind and what started them, from their messages, and the runs with no act) or chain (landed issues by size, and per role of issues, parts and reviews the share of rounds >= 2 that resumed and why the fresh ones started fresh)"`

	Recount bool `help:"reread the window's closed launches from their transcripts first"`
	Daily   bool `help:"split -b cause by the day a run started, in local time"`
	Usage   bool `help:"under each group, the launches' token parts, first prompt and its cache read, tool calls and results, CLI versions and latches; not with -b cause"`
	Compare bool `help:"each group beside the DAYS before the window, marking what grew 1.5 times; not with -b cause, -b chain or --usage"`

	kinds map[int64]string
	man   *features.Manifest
}

type statsRow struct {
	key      string
	launches int
	tokens   int
	minutes  int
	calls    map[string]launch.Call
	usages   []*launch.Usage
}

// Run collects the open launches, then prints a line per group, most tokens first.
func (c *StatsCmd) Run(k *Ctx) error {
	if err := c.check(); err != nil {
		return err
	}

	a, err := k.App()
	if err != nil {
		return err
	}

	if cerr := a.Sessions.CollectLaunches(k.Context); cerr != nil {
		return cerr
	}

	since := time.Now().AddDate(0, 0, -c.Days).Unix()

	if c.Recount && c.By != byCause {
		n, rerr := a.Sessions.Launches().Recount(k.Context, c.from(since))
		if rerr != nil {
			return rerr
		}

		fmt.Fprintf(os.Stderr, "recounted %d launches\n", n)
	}

	return c.printSince(k.Context, since, a.Patrol.AreaRuns(), a.Sessions.Launches(), a.Tracker)
}

// StatsStoredCmd is `patrol stats-stored`.
type StatsStoredCmd struct {
	Days int    `short:"d" default:"7" help:"launches started in the last DAYS"`
	By   string `short:"b" enum:"kind,task,model,profile,session,feature,role-model,cause,chain" default:"kind" help:"kind (a step by role, a call by expert, an agent's run by agent), task, model, profile, session, feature (a manifest feature, or - for none), role-model, cause (area runs by kind and what started them, from their messages, and the runs with no act) or chain (landed issues by size, and per role of issues, parts and reviews the share of rounds >= 2 that resumed and why the fresh ones started fresh)"`

	Daily   bool `help:"split -b cause by the day a run started, in local time"`
	Usage   bool `help:"under each group, the launches' token parts, first prompt and its cache read, tool calls and results, CLI versions and latches; not with -b cause"`
	Compare bool `help:"each group beside the DAYS before the window, marking what grew 1.5 times; not with -b cause, -b chain or --usage"`
}

// Run prints what StatsCmd prints from the stored rows; it opens patrol.db read-only and never builds the app.
func (c *StatsStoredCmd) Run(k *Ctx) error {
	stats := &StatsCmd{Days: c.Days, By: c.By, Daily: c.Daily, Usage: c.Usage, Compare: c.Compare}
	if err := stats.check(); err != nil {
		return err
	}

	cfg, err := k.Parser()
	if err != nil {
		return err
	}

	pc, err := config.ReadOptional(cfg, "app:paths", paths.DefaultConfig())
	if err != nil {
		return err
	}

	p, err := paths.New(paths.Root(k.Root), pc)
	if err != nil {
		return err
	}

	ro, err := store.OpenRead(p)
	if err != nil {
		return err
	}
	defer func() { _ = ro.Close() }()

	fmt.Fprintln(os.Stderr, "stored figures: launches still running may lag behind their transcripts")

	since := time.Now().AddDate(0, 0, -c.Days).Unix()

	return stats.printSince(k.Context, since, &area.Runs{DB: ro}, launch.New(ro), tracker.New(ro))
}

// check refuses --daily without -b cause, --usage and --compare with it or with -b chain, and the two together.
func (c *StatsCmd) check() error {
	if c.Daily && c.By != byCause {
		return fmt.Errorf("%w: --daily goes with -b cause", errUsage)
	}

	if c.Usage && (c.By == byCause || c.By == byChain) {
		return fmt.Errorf("%w: --usage does not go with -b %s", errUsage, c.By)
	}

	if c.Compare && (c.By == byCause || c.By == byChain || c.Usage) {
		return fmt.Errorf("%w: --compare does not go with -b cause, -b chain or --usage", errUsage)
	}

	return nil
}

// printSince prints a line per group of what started since, as the stored rows have it.
func (c *StatsCmd) printSince(ctx context.Context, since int64, runs *area.Runs, launches *launch.Store, tr *tracker.Store) error {
	if c.By == byCause {
		return c.printCauses(ctx, runs, since)
	}

	list, err := launches.Since(ctx, c.from(since))
	if err != nil {
		return err
	}

	if c.By == byChain {
		return c.printChains(ctx, list, tr)
	}

	if c.By == byFeature {
		if lerr := c.loadKinds(ctx, tr, list); lerr != nil {
			return lerr
		}
	}

	if c.Compare {
		c.printCompare(list, since)

		return nil
	}

	for _, r := range c.rows(list) {
		fmt.Printf("%-28s %4d launches · %7dk tokens · %5dm%s\n", r.key, r.launches, r.tokens/kiloTokens, r.minutes, callsText(r.calls))

		if c.Usage {
			fmt.Println("    " + usageText(r))
		}
	}

	return nil
}

// usageText is the breakdown of the launches of a group that have one.
func usageText(r *statsRow) string {
	head := fmt.Sprintf("%d of %d launches", len(r.usages), r.launches)
	if len(r.usages) == 0 {
		return head
	}

	var sum launch.Usage

	prompts, withPrompt := 0, 0
	clis, latches := map[string]int{}, map[string]int{}

	for _, u := range r.usages {
		sum.Input += u.Input
		sum.CacheCreation += u.CacheCreation
		sum.Output += u.Output
		sum.Thinking += u.Thinking
		sum.Requests += u.Requests
		sum.ToolCalls += u.ToolCalls
		sum.ResultChars += u.ResultChars

		if u.FirstPrompt > 0 {
			prompts += u.FirstPrompt
			withPrompt++
		}

		clis[cmp.Or(u.CLI, "-")]++
		latches[cmp.Or(truncate(u.Latch, latchShown), "-")]++
	}

	parts := []string{
		head,
		fmt.Sprintf("input %dk · cache creation %dk · output %dk (thinking %dk)", sum.Input/kiloTokens, sum.CacheCreation/kiloTokens,
			sum.Output/kiloTokens, sum.Thinking/kiloTokens),
		"cache read " + cacheReadText(r.usages),
		"first prompt " + meanK(prompts, withPrompt),
		"first cache read " + firstCacheReadText(r.usages),
		"tool calls/request " + ratio(sum.ToolCalls, sum.Requests),
		"results " + meanK(sum.ResultChars, len(r.usages)) + " chars/launch",
		"cli " + countsText(clis),
		"latch " + countsText(latches),
	}

	return strings.Join(parts, " · ")
}

// cacheReadText is the summed cache read of the usages that know it, and their count.
func cacheReadText(usages []*launch.Usage) string {
	sum, n := 0, 0

	for _, u := range usages {
		if u.CacheRead != nil {
			sum += *u.CacheRead
			n++
		}
	}

	if n == 0 {
		return "-"
	}

	return fmt.Sprintf("%dk ×%d", sum/kiloTokens, n)
}

// firstCacheReadText is the average first-request cache read of the usages that know it, and their count.
func firstCacheReadText(usages []*launch.Usage) string {
	sum, n := 0, 0

	for _, u := range usages {
		if u.FirstCacheRead != nil {
			sum += *u.FirstCacheRead
			n++
		}
	}

	if n == 0 {
		return "-"
	}

	return fmt.Sprintf("%s ×%d", meanK(sum, n), n)
}

const latchShown = 8

func truncate(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}

	return s
}

func meanK(sum, n int) string {
	if n == 0 {
		return "-"
	}

	return fmt.Sprintf("%.1fk", float64(sum)/float64(n)/kiloTokens)
}

func ratio(a, b int) string {
	if b == 0 {
		return "-"
	}

	return fmt.Sprintf("%.2f", float64(a)/float64(b))
}

// countsText is each key with its count, the most counted first.
func countsText(m map[string]int) string {
	keys := slices.SortedFunc(maps.Keys(m), func(x, y string) int { return cmp.Or(m[y]-m[x], strings.Compare(x, y)) })
	out := make([]string, 0, len(keys))

	for _, k := range keys {
		out = append(out, fmt.Sprintf("%s ×%d", k, m[k]))
	}

	return strings.Join(out, ", ")
}

// printCauses prints a line per agent, run kind and message class of the runs started since, most tokens first, led by
// the day with --daily; each line has the messages per run and the thousands of tokens per message.
func (c *StatsCmd) printCauses(ctx context.Context, runs *area.Runs, since int64) error {
	var day *time.Location
	if c.Daily {
		day = time.Local //nolint:gosmopolitan // the user's own day
	}

	list, err := runs.Causes(ctx, since, day)
	if err != nil {
		return err
	}

	for _, x := range list {
		perMsg := "-"
		if x.Messages > 0 {
			perMsg = fmt.Sprintf("%.1fk", float64(x.Tokens)/float64(x.Messages)/kiloTokens)
		}

		lead := ""
		if c.Daily {
			lead = x.Day + " "
		}

		fmt.Printf("%s%-28s %4d runs · %5d messages · %4.1f msg/run · %7dk tokens · %6s tokens/msg · %4d no-op · %6dk tokens\n", lead,
			sessionArea+":"+x.Area+" "+x.Kind+"/"+x.Cause, x.Runs, x.Messages, float64(x.Messages)/float64(x.Runs), x.Tokens/kiloTokens, perMsg,
			x.Noop, x.NoopTokens/kiloTokens)
	}

	return nil
}

// loadKinds fills kinds with the kind of each item a step in list names; an item that is gone stays absent.
func (c *StatsCmd) loadKinds(ctx context.Context, tr *tracker.Store, list []launch.Launch) error {
	man, err := app.NewManifest()
	if err != nil {
		return err
	}

	c.man, c.kinds = man, map[int64]string{}

	for i := range list {
		n, ok := tracker.ParseStepSession(list[i].Session)
		if !ok {
			continue
		}

		if _, seen := c.kinds[n.Item]; seen {
			continue
		}

		item, err := tr.Get(ctx, n.Item)

		switch {
		case errors.Is(err, tracker.ErrNoItem):
			c.kinds[n.Item] = ""
		case err != nil:
			return err
		default:
			c.kinds[n.Item] = string(item.Kind)
		}
	}

	return nil
}

// rows groups list by the key, most tokens first.
func (c *StatsCmd) rows(list []launch.Launch) []*statsRow {
	rows := map[string]*statsRow{}

	for i := range list {
		l := &list[i]
		key := c.key(l)

		r := rows[key]
		if r == nil {
			r = &statsRow{key: key, calls: map[string]launch.Call{}}
			rows[key] = r
		}

		r.launches++

		if l.Usage != nil {
			r.usages = append(r.usages, l.Usage)
		}

		r.tokens += l.Tokens
		r.minutes += l.Minutes

		for who, call := range l.Calls {
			x := r.calls[who]
			x.Calls += call.Calls
			x.Tokens += call.Tokens
			r.calls[who] = x
		}
	}

	return slices.SortedFunc(maps.Values(rows), func(x, y *statsRow) int {
		return cmp.Or(y.tokens-x.tokens, strings.Compare(x.key, y.key))
	})
}

func (c *StatsCmd) key(l *launch.Launch) string {
	switch c.By {
	case "task":
		return cmp.Or(l.Task, "-")
	case "model":
		return modelKey(l)
	case "profile":
		return cmp.Or(l.Profile, "-")
	case "session":
		return l.Session
	case byFeature:
		return c.feature(l)
	case "role-model":
		return c.role(l) + " " + modelKey(l)
	}

	return c.role(l)
}

func modelKey(l *launch.Launch) string {
	return strings.TrimSuffix(cmp.Or(l.Model, "-")+"/"+l.Effort, "/")
}

// feature is the manifest feature a launch worked for: an item's, an agent's, else "-".
func (c *StatsCmd) feature(l *launch.Launch) string {
	if c.man == nil {
		c.man, _ = app.NewManifest()
	}

	itemKind := ""
	if n, ok := tracker.ParseStepSession(l.Session); ok {
		itemKind = c.kinds[n.Item]
	}

	return cmp.Or(c.man.OfSession(l.Session, l.Kind, l.Task, itemKind), featureNone)
}

// role is a step's role, an expert's or area agent's name, or the launch kind.
func (c *StatsCmd) role(l *launch.Launch) string {
	if n, ok := tracker.ParseStepSession(l.Session); ok {
		return "step:" + n.Role
	}

	if parts := strings.Split(l.Session, ":"); len(parts) == 3 && (parts[0] == sessionAsk || parts[0] == sessionArea) {
		return parts[0] + ":" + parts[1]
	}

	switch r, _ := gate.SessionRole(l.Session); r {
	case roles.AgentChat:
		if agent, ok := session.AgentChatOf(l.Session); ok {
			return r + ":" + agent
		}

		return r
	case roles.ResearchChat, roles.ReviewChat, roles.Chat:
		return r
	}

	return l.Kind
}

func callsText(calls map[string]launch.Call) string {
	if len(calls) == 0 {
		return ""
	}

	names := slices.SortedFunc(maps.Keys(calls), func(x, y string) int {
		return cmp.Or(calls[y].Calls-calls[x].Calls, strings.Compare(x, y))
	})

	parts := make([]string, 0, len(names))

	for _, n := range names {
		c := calls[n]
		if c.Tokens > 0 {
			parts = append(parts, fmt.Sprintf("%s %d (%dk)", n, c.Calls, c.Tokens/kiloTokens))
		} else {
			parts = append(parts, fmt.Sprintf("%s %d", n, c.Calls))
		}
	}

	return " · calls: " + strings.Join(parts, ", ")
}
