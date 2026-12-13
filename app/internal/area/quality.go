package area

import (
	"context"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"

	"patrol/internal/agents"
	"patrol/internal/bus"
	"patrol/internal/tracker"
)

// qualityListMax caps each id list the digest prints; the newest ids stay.
const qualityListMax = 20

type (
	// Quality is the digest of the agents' own quality over a window: what their runs, issues, asks and messages came to.
	Quality struct {
		Agents []AgentQuality
	}

	// AgentQuality is one agent's rows in the window; the id lists are whole, Render and Refs cap them.
	AgentQuality struct {
		Agent   string
		Runs    map[string]int
		Tokens  int
		Minutes int
		Deep    int
		// AskedDeep counts the deep passes the user asked for; they are not in Deep or EmptyDeep.
		AskedDeep int
		// EmptyDeep are the deep passes that answered clean or filed nothing, by run id.
		EmptyDeep []int64
		Done      []int64
		Wontfix   []int64
		// Answered counts the agent's closed asks, Open lists its open ones by id.
		Answered int
		Open     []int64
		// Unanswered are messages to the agent no answer closed, Exhausted those among them out of attempts, by delivery id.
		Unanswered []int64
		Exhausted  []int64
	}
)

// Quality builds the digest of the window [from, until): runs by started, issues by closed, asks and messages by at.
func (r *Runs) Quality(ctx context.Context, from, until int64) (*Quality, error) {
	by := agentSet{}

	for _, read := range []func() error{
		func() error { return r.qualityRuns(ctx, from, until, by) },
		func() error { return r.qualityIssues(ctx, from, until, by) },
		func() error { return r.qualityAsks(ctx, from, until, by) },
		func() error { return r.qualityMessages(ctx, from, until, by) },
	} {
		if err := read(); err != nil {
			return nil, err
		}
	}

	q := &Quality{}

	for _, agent := range slices.Sorted(maps.Keys(by)) {
		if agents.Of(agent).Name != "" {
			q.Agents = append(q.Agents, *by[agent])
		}
	}

	return q, nil
}

// agentSet are the agents with a row in the window, by name.
type agentSet map[string]*AgentQuality

func (s agentSet) of(agent string) *AgentQuality {
	if s[agent] == nil {
		s[agent] = &AgentQuality{Agent: agent, Runs: map[string]int{}}
	}

	return s[agent]
}

// empty tells an outcome that filed, added, closed and did nothing.
func (o *Outcome) empty() bool {
	return len(o.Issues)+len(o.Instructions)+len(o.Asks)+len(o.Checks)+len(o.Actions) == 0
}

func (r *Runs) qualityRuns(ctx context.Context, from, until int64, by agentSet) error {
	runs, err := r.list(ctx, `WHERE started >= ? AND started < ? AND ended != 0 ORDER BY id`, from, until)
	if err != nil {
		return err
	}

	for i := range runs {
		x, a := &runs[i], by.of(runs[i].Area)

		a.Runs[x.Kind]++
		a.Tokens += x.Tokens
		a.Minutes += x.Minutes

		if x.Kind == KindDeep && (x.Result == ResClean || x.Result == ResFindings) {
			if x.Asked {
				a.AskedDeep++

				continue
			}

			a.Deep++

			if x.Result == ResClean || x.Outcome.empty() {
				a.EmptyDeep = append(a.EmptyDeep, x.ID)
			}
		}
	}

	return nil
}

func (r *Runs) qualityIssues(ctx context.Context, from, until int64, by agentSet) error {
	rows, err := r.DB.QueryContext(ctx, `SELECT id, origin, state FROM item
		WHERE kind = 'issue' AND origin LIKE ? AND state IN ('done', 'wontfix') AND closed >= ? AND closed < ? ORDER BY id`,
		tracker.OriginArea+"%", from, until)
	if err != nil {
		return fmt.Errorf("quality issues: %w", err)
	}
	defer func() { _ = rows.Close() }()

	for rows.Next() {
		var (
			id            int64
			origin, state string
		)

		if err = rows.Scan(&id, &origin, &state); err != nil {
			return fmt.Errorf("quality issues: %w", err)
		}

		a := by.of(strings.TrimPrefix(origin, tracker.OriginArea))

		if state == string(tracker.StateDone) {
			a.Done = append(a.Done, id)
		} else {
			a.Wontfix = append(a.Wontfix, id)
		}
	}

	if err = rows.Err(); err != nil {
		return fmt.Errorf("quality issues: %w", err)
	}

	return nil
}

func (r *Runs) qualityAsks(ctx context.Context, from, until int64, by agentSet) error {
	rows, err := bus.ActionsToUser(ctx, r.DB, from, until)
	if err != nil {
		return fmt.Errorf("quality asks: %w", err)
	}

	for _, x := range rows {
		a := by.of(x.Sender)

		if x.Conversation != bus.ConversationAnswered {
			a.Open = append(a.Open, x.ID)
		} else {
			a.Answered++
		}
	}

	return nil
}

// qualityMessages reads the messages to the agents that expect an answer and got none; closed ones, runs ending
// `answer` and replies no run took are apart. Exhausted: failed.
func (r *Runs) qualityMessages(ctx context.Context, from, until int64, by agentSet) error {
	rows, err := bus.UnansweredRunMessages(ctx, r.DB, from, until, bus.UnansweredFilter{Answer: ResAnswer})
	if err != nil {
		return fmt.Errorf("quality messages: %w", err)
	}

	for _, u := range rows {
		a := by.of(u.Recipient)

		a.Unanswered = append(a.Unanswered, u.ID)

		if u.Exhausted {
			a.Exhausted = append(a.Exhausted, u.ID)
		}
	}

	return nil
}

// Refs are the references Render prints, as `run N`, `#N`, `QN` and `ask N`.
func (q *Quality) Refs() map[string]bool {
	refs := map[string]bool{}

	for i := range q.Agents {
		a := &q.Agents[i]

		for _, g := range a.groups() {
			for _, id := range shown(g.ids) {
				refs[g.ref(id)] = true
			}
		}
	}

	return refs
}

var refPattern = regexp.MustCompile(`(?i)\b(run|ask)\s+(\d+)\b|#(\d+)\b|\bq(\d+)\b`)

// Cited are the references text names, in the form Render prints them.
func Cited(text string) []string {
	var out []string

	for _, m := range refPattern.FindAllStringSubmatch(text, -1) {
		switch {
		case m[1] != "":
			out = append(out, strings.ToLower(m[1])+" "+m[2])
		case m[3] != "":
			out = append(out, "#"+m[3])
		default:
			out = append(out, "Q"+m[4])
		}
	}

	return out
}

// group is an id list of an agent with the ref its ids print as.
type group struct {
	label string
	ids   []int64
	ref   func(int64) string
}

func (a *AgentQuality) groups() []group {
	return []group{
		{"empty deep passes", a.EmptyDeep, refRun},
		{"done", a.Done, refIssue},
		{"wontfix", a.Wontfix, refIssue},
		{"open", a.Open, refAsk},
		{"unanswered", a.Unanswered, refMessage},
		{"out of attempts", a.Exhausted, refMessage},
	}
}

func refRun(id int64) string     { return fmt.Sprintf("run %d", id) }
func refIssue(id int64) string   { return fmt.Sprintf("#%d", id) }
func refAsk(id int64) string     { return fmt.Sprintf("ask %d", id) }
func refMessage(id int64) string { return fmt.Sprintf("Q%d", id) }

// shown are the newest qualityListMax ids of an ascending list.
func shown(ids []int64) []int64 { return ids[max(0, len(ids)-qualityListMax):] }

// Render prints the digest, one block per agent; empty when no agent has a row.
func (q *Quality) Render() string {
	var b strings.Builder

	for i := range q.Agents {
		a := &q.Agents[i]

		fmt.Fprintf(&b, "## %s\n", a.Agent)
		fmt.Fprintf(&b, "- runs: %s; %d tokens, %d minutes\n", a.kinds(), a.Tokens, a.Minutes)
		fmt.Fprintf(&b, "- deep passes: %d, empty %d%s, asked %d\n", a.Deep, len(a.EmptyDeep), list(a.EmptyDeep, refRun),
			a.AskedDeep)
		fmt.Fprintf(&b, "- issues closed: done %d%s, wontfix %d%s\n", len(a.Done), list(a.Done, refIssue), len(a.Wontfix),
			list(a.Wontfix, refIssue))
		fmt.Fprintf(&b, "- asks: answered %d, open %d%s\n", a.Answered, len(a.Open), list(a.Open, refAsk))
		fmt.Fprintf(&b, "- messages never answered: %d%s, out of attempts %d%s\n", len(a.Unanswered),
			list(a.Unanswered, refMessage), len(a.Exhausted), list(a.Exhausted, refMessage))
	}

	return b.String()
}

func (a *AgentQuality) kinds() string {
	if len(a.Runs) == 0 {
		return "none"
	}

	var parts []string
	for _, kind := range slices.Sorted(maps.Keys(a.Runs)) {
		parts = append(parts, fmt.Sprintf("%s %d", kind, a.Runs[kind]))
	}

	return strings.Join(parts, ", ")
}

// list is " (ref, ref)" for the newest ids, with the total when it caps them; empty for none.
func list(ids []int64, ref func(int64) string) string {
	if len(ids) == 0 {
		return ""
	}

	tail := shown(ids)
	parts := make([]string, len(tail))

	for i, id := range tail {
		parts[i] = ref(id)
	}

	head := ""
	if len(tail) < len(ids) {
		head = fmt.Sprintf("newest %d of %d: ", len(tail), len(ids))
	}

	return " (" + head + strings.Join(parts, ", ") + ")"
}
