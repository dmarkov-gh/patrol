package cli

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"patrol/internal/area"
	"patrol/internal/bus"
	"patrol/internal/jobrun"
	"patrol/internal/patrol"
	"patrol/internal/tracker"
)

// AreaCmd is `patrol area`.
type AreaCmd struct {
	List          AreaList          `cmd:"" default:"withargs" help:"each agent: its scope, topics, job and deep intervals, and its jobs' last results"`
	Say           AreaSay           `cmd:"" write:"" help:"writes to AGENT; its next run answers, read it with area show"`
	Show          AreaShow          `cmd:"" help:"AGENT's conversation and runs, newest last"`
	Asks          AreaAsks          `cmd:"" help:"what the agents ask of you, oldest first: text, then its dir and command, or a decision's options with the agent's pick"`
	Answer        AreaAnswer        `cmd:"" write:"" help:"answers ask ID: done, refused or reply with TEXT, on a decision also option KEY [TEXT], on an approval ask also approve, rework TEXT or wontfix TEXT; the agent gets it as a message; your own terminal only"`
	Subscriptions AreaSubscriptions `cmd:"" help:"the open subscriptions of every subscriber (an agent, a leader, user, patrol): filter, delay or time, mode, cursor, due"`
	Subscribe     AreaSubscribe     `cmd:"" write:"" help:"subscribes NAME (an agent, a leader, user or patrol) to journal events or a time; prints the id"`
	Clear         AreaClear         `cmd:"" write:"" help:"hides AGENT's conversation up to its last ended run from the page and its next message run; no row is removed; the user's (refused in a session)"`
}

// AreaList is `area list`.
type AreaList struct{}

// Run prints a line per area, then one per job that ran.
func (c *AreaList) Run(k *Ctx) error {
	a, err := k.App()
	if err != nil {
		return err
	}

	areas := a.Patrol.Areas()
	for i := range areas {
		x := &areas[i]
		fmt.Printf("%s · %s · scope %s · jobs %s · deep %s · %s\n", x.Agent, x.Title, x.Scope, every(x.Every()),
			every(x.Deep), strings.Join(x.Topics, ", "))

		latest, lerr := a.Patrol.Scripts().Latest(k.Context, x.JobIDs())
		if lerr != nil {
			return lerr
		}

		for j := range latest {
			fmt.Printf("  %s\n", runLine(&latest[j]))
		}
	}

	return nil
}

func every(d time.Duration) string {
	const day = 24 * time.Hour

	switch {
	case d == 0:
		return "off"
	case d%day == 0:
		return fmt.Sprintf("%dd", d/day)
	}

	return strings.TrimSuffix(strings.TrimSuffix(d.String(), "0s"), "0m")
}

func runLine(r *jobrun.Run) string {
	state := outcomeOK

	switch {
	case r.Faulty():
		state = fmt.Sprintf("failed (exit %d)", r.Exit)
	case r.Exit != 0:
		state = fmt.Sprintf("findings (exit %d)", r.Exit)
	}

	at := time.Unix(r.Started, 0).Format("2006-01-02 15:04")

	return fmt.Sprintf("%s %s · %s · %ds", r.Job, state, at, r.Ended-r.Started)
}

func indent(s string) string { return "  " + strings.ReplaceAll(s, "\n", "\n  ") }

// AreaSay is `area say`.
type AreaSay struct {
	Agent string `arg:"" help:"the agent"`

	Message
}

// Run queues the message.
func (c *AreaSay) Run(k *Ctx) error {
	a, err := k.App()
	if err != nil {
		return err
	}

	if _, ok := a.Patrol.Areas().Get(c.Agent); !ok {
		return exitError{fmt.Errorf("%w: %s", patrol.ErrNoArea, c.Agent), exitUsage}
	}

	text, err := c.required(a.Paths.Work)
	if err != nil {
		return err
	}

	_, err = a.Patrol.AreaRuns().Say(k.Context, c.Agent, cmp.Or(k.caller().session, "user"), text)

	return err
}

// AreaShow is `area show`.
type AreaShow struct {
	Agent string `arg:"" help:"the agent"`
	N     int    `short:"n" default:"10" help:"how many runs and messages"`
}

type areaLine struct {
	at   int64
	text string
}

// Run prints the messages and runs in time order.
func (c *AreaShow) Run(k *Ctx) error {
	a, err := k.App()
	if err != nil {
		return err
	}

	runs := a.Patrol.AreaRuns()

	msgs, err := runs.Messages(k.Context, c.Agent, c.N, false)
	if err != nil {
		return err
	}

	list, err := runs.Of(k.Context, c.Agent, c.N)
	if err != nil {
		return err
	}

	lines := make([]areaLine, 0, len(msgs)+len(list))

	for i := range msgs {
		m := &msgs[i]
		lines = append(lines, areaLine{m.At, fmt.Sprintf("%s %s: %s", stamp(m.At), m.Author, m.Body)})
	}

	for i := range list {
		lines = append(lines, areaLine{list[i].Started, areaRunText(&list[i])})
	}

	slices.SortStableFunc(lines, func(x, y areaLine) int { return cmp.Compare(x.at, y.at) })

	for _, l := range lines {
		fmt.Println(l.text)
	}

	return nil
}

func stamp(at int64) string { return time.Unix(at, 0).Format("2006-01-02 15:04") }

func areaRunText(r *area.Run) string { return stamp(r.Started) + " " + areaRunBody(r) }

// areaRunBody is a run's words: its result and report, the answer, and what patrol did with the output.
func areaRunBody(r *area.Run) string {
	var b strings.Builder

	fmt.Fprintf(&b, "run #%d %s: %s", r.ID, r.Kind, cmp.Or(r.Result, "running"))

	if r.Output.Report != "" {
		fmt.Fprintf(&b, " · %s", r.Output.Report)
	}

	if r.Output.Answer != "" {
		fmt.Fprintf(&b, "\n%s", indent(r.Output.Answer))
	}

	o := &r.Outcome
	for _, id := range o.Issues {
		fmt.Fprintf(&b, "\n  filed #%d", id)
	}

	for _, id := range o.Instructions {
		fmt.Fprintf(&b, "\n  added instruction %d", id)
	}

	for _, id := range o.Asks {
		fmt.Fprintf(&b, "\n  asked %d", id)
	}

	for _, to := range o.Sent {
		fmt.Fprintf(&b, "\n  wrote to %s", to)
	}

	for _, act := range o.Actions {
		fmt.Fprintf(&b, "\n  %s", act)
	}

	for _, e := range o.Errors {
		fmt.Fprintf(&b, "\n  could not: %s", e)
	}

	return b.String()
}

// AreaAsks is `area asks`.
type AreaAsks struct{}

// Run prints the open asks, with the dir and command, or the options, under each.
func (c *AreaAsks) Run(k *Ctx) error {
	a, err := k.App()
	if err != nil {
		return err
	}

	asks, err := a.Patrol.AreaRuns().OpenAsks(k.Context)
	if err != nil {
		return err
	}

	for i := range asks {
		if err := printAsk(k.Context, a.Tracker, &asks[i]); err != nil {
			return err
		}
	}

	return nil
}

func printAsk(ctx context.Context, t *tracker.Store, n *area.StoredAsk) error {
	fmt.Printf("%d %s from %s: %s\n", n.ID, stamp(n.At), n.Agent, n.Text)

	if n.Command != "" {
		fmt.Printf("  %s $ %s\n", n.Dir, n.Command)
	}

	if len(n.Options) > 0 {
		printDecision(n)
	}

	if n.Item == 0 {
		return nil
	}

	item, err := t.Get(ctx, n.Item)
	if err != nil {
		return err
	}

	if item.ApprovalAsking(n.ID) != nil {
		fmt.Printf("  scripts/patrol area answer %d approve | rework TEXT | wontfix TEXT\n", n.ID)
	}

	return nil
}

// printDecision prints the page and the options of a decision ask, the pick marked, and the command that answers it.
func printDecision(n *area.StoredAsk) {
	if n.URL != "" {
		fmt.Printf("  %s\n", n.URL)
	}

	for _, o := range n.Options {
		mark := ""
		if o.Key == n.Pick {
			mark = "  (the agent's pick)"
		}

		fmt.Printf("  %s  %s%s\n", o.Key, o.Label, mark)
	}

	fmt.Printf("  scripts/patrol area answer %d option KEY [TEXT]\n", n.ID)
}

// AreaAnswer is `area answer`.
type AreaAnswer struct {
	ID      int64  `arg:"" help:"the ask"`
	Verdict string `arg:"" enum:"done,refused,reply,option,approve,rework,wontfix" help:"done, refused or reply TEXT; on a decision also option KEY [TEXT]; on an approval ask also approve, rework TEXT or wontfix TEXT"`

	Message
}

// Run answers the ask; its agent gets the answer as a message.
func (c *AreaAnswer) Run(k *Ctx) error {
	if err := k.ownTerminal("answers an ask"); err != nil {
		return err
	}

	a, err := k.App()
	if err != nil {
		return err
	}

	text, err := c.read(a.Paths.Work)
	if err != nil {
		return err
	}

	verdict := c.Verdict
	if verdict == area.VerdictOption {
		var key string

		key, text, _ = strings.Cut(strings.TrimSpace(text), " ")
		verdict += " " + key
	}

	if err = a.Patrol.AnswerAskWord(k.Context, c.ID, verdict, text); errors.Is(err, area.ErrAreas) {
		return exitError{err, exitUsage}
	}

	return err
}

// AreaSubscriptions is `area subscriptions`.
type AreaSubscriptions struct{}

// Run prints the open subscriptions, two lines each.
func (c *AreaSubscriptions) Run(k *Ctx) error {
	a, err := k.App()
	if err != nil {
		return err
	}

	list, err := a.Patrol.AreaRuns().Bus().Subscriptions(k.Context)
	if err != nil {
		return err
	}

	for i := range list {
		fmt.Println(subscriptionText(&list[i]))
	}

	return nil
}

// AreaSubscribe is `area subscribe`.
type AreaSubscribe struct {
	For      string   `required:"" placeholder:"NAME" help:"the subscriber: an agent, user or patrol"`
	Kind     string   `help:"the journal event kind"`
	Item     int64    `help:"the item the event is about"`
	Task     string   `help:"the task the event is about"`
	Match    []string `placeholder:"KEY=V1|V2" help:"a payload key and the values, any of which the event may have; repeatable"`
	Delay    string   `help:"a Go duration after the event, like 24h"`
	At       string   `help:"a future RFC 3339 time, with no event filter"`
	Standing bool     `help:"stay open after each message; one message for a repeated event"`

	Message
}

// Run stores the subscription and prints its id.
func (c *AreaSubscribe) Run(k *Ctx) error {
	a, err := k.App()
	if err != nil {
		return err
	}

	text, err := c.required(a.Paths.Work)
	if err != nil {
		return err
	}

	match, err := parseMatch(c.Match)
	if err != nil {
		return err
	}

	runs := a.Patrol.AreaRuns()
	req := area.SubscribeRequest{Kind: c.Kind, Item: c.Item, Task: c.Task, Match: match, Delay: c.Delay, At: c.At, Text: text,
		Standing: c.Standing}

	s, err := req.Subscription(c.For, runs.Now())
	if err == nil {
		var id int64

		if id, err = runs.Bus().Subscribe(k.Context, s); err == nil {
			fmt.Println(id)

			return nil
		}
	}

	if errors.Is(err, bus.ErrSubscription) {
		return exitError{err, exitUsage}
	}

	return err
}

// parseMatch reads each KEY=V1|V2 into the payload key and its values.
func parseMatch(flags []string) (map[string][]string, error) {
	if len(flags) == 0 {
		return nil, nil //nolint:nilnil // no match
	}

	out := make(map[string][]string, len(flags))

	for _, f := range flags {
		key, values, ok := strings.Cut(f, "=")
		if !ok || key == "" || values == "" {
			return nil, exitError{fmt.Errorf("%w: --match %q is not KEY=V1|V2", errUsage, f), exitUsage}
		}

		out[key] = append(out[key], strings.Split(values, "|")...)
	}

	return out, nil
}

func subscriptionText(s *bus.Subscription) string {
	var b strings.Builder

	fmt.Fprintf(&b, "#%d %s", s.ID, s.Subscriber)

	if s.Kind != "" {
		fmt.Fprintf(&b, " · kind %s", s.Kind)
	}

	if s.Item != 0 {
		fmt.Fprintf(&b, " · item %d", s.Item)
	}

	if s.Task != "" {
		fmt.Fprintf(&b, " · task %s", s.Task)
	}

	for _, k := range slices.Sorted(maps.Keys(s.Match)) {
		fmt.Fprintf(&b, " · match %s=%s", k, strings.Join(s.Match[k], "|"))
	}

	if s.At != 0 {
		fmt.Fprintf(&b, " · at %s", stamp(s.At))
	}

	if s.Delay != 0 {
		fmt.Fprintf(&b, " · delay %s", every(s.Delay))
	}

	due := "-"
	if s.Due != 0 {
		due = stamp(s.Due)
	}

	mode := "once"
	if s.Standing {
		mode = "standing"
	}

	fmt.Fprintf(&b, " · %s · cursor %d · due %s\n%s", mode, s.Seq, due, indent(s.Text))

	return b.String()
}

// AreaClear is `area clear`.
type AreaClear struct {
	Agent string `arg:"" help:"the agent"`
}

// Run hides the conversation; only the user's own terminal may.
func (c *AreaClear) Run(k *Ctx) error {
	if k.caller().session != "" {
		msg := "only the user clears a conversation: the page, or area clear in your own terminal"

		return exitError{errors.New(msg), exitUsage}
	}

	a, err := k.App()
	if err != nil {
		return err
	}

	if _, ok := a.Patrol.Areas().Get(c.Agent); !ok {
		return exitError{fmt.Errorf("%w: %s", patrol.ErrNoArea, c.Agent), exitUsage}
	}

	return a.Patrol.AreaRuns().Clear(k.Context, c.Agent, k.caller().actor())
}
