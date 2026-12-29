package tracker

import (
	"encoding/json"
	"slices"
	"strings"

	"patrol/internal/contract"
	"patrol/internal/journal"
)

// ItemSummary is an item as the board lists it: everything of its ItemView but docs, steps and asks, plus what the
// board reads of them. The full record is at /patrol/api/issue/{id}.
type ItemSummary struct {
	Item `tstype:",extends"`

	Actions   []Action        `json:"actions,omitempty"` // what the item waits for the user to do, oldest first
	Comments  []Comment       `json:"comments,omitempty"`
	Artifacts []Artifact      `json:"artifacts,omitempty"`
	Events    []journal.Event `json:"events,omitempty"` // the feed rows a person reads, oldest first
	Calls     []journal.Event `json:"calls,omitempty"`  // the expert calls made on the item, oldest first
	Held      string          `json:"held,omitempty"`   // why the flow handed it to the steward
	SlotWait  bool            `json:"slot_wait,omitempty"`
	LimitWait bool            `json:"limit_wait,omitempty"` // its next step waits for its step's own limit
	NextStep  string          `json:"next_step,omitempty"`  // the step waiting for a slot
	Preparing string          `json:"preparing,omitempty"`  // the step whose preview patrol builds now
	Decided   *Decided        `json:"decided,omitempty"`    // the runner's stored decision
	Stalled   *Stall          `json:"stalled,omitempty"`    // an open issue's stall
	Frozen    string          `json:"frozen,omitempty"`     // the step waiting to start while its leader's intake is off
	AskWait   string          `json:"ask_wait,omitempty"`   // the user's open before:* ask its next step waits for
	Judging   bool            `json:"judging,omitempty"`    // an approver runs on the open ask
	JudgeWait string          `json:"judge_wait,omitempty"` // why no approver runs on the open ask yet
	JudgeDue  int64           `json:"judge_due,omitempty"`  // when the deputy may take the open ask, unix
	AskTaken  bool            `json:"ask_taken,omitempty"`  // the user answers the open ask, the deputy leaves it
	JudgeLeft string          `json:"judge_left,omitempty"` // why the deputy left the open ask to the user
	Breakage  bool            `json:"breakage,omitempty"`   // an issue patrol takes ahead of every other until it lands
	HeldFor   []int64         `json:"held_for,omitempty"`   // the open breakage issues patrol holds this one for
	Sketch    string          `json:"sketch,omitempty"`     // an issue's designer sketch: due, busy or open
	LivePage  *LivePage       `json:"live_page,omitempty"`  // of an open issue that changes the page, from its first mockup or code step
	Plan      string          `json:"plan,omitempty"`       // `<slug> N` of an issue whose agent keeps that plan's file
	Expect    *Expected       `json:"expect,omitempty"`     // an issue's promised gain and its verdict
	Stats     *Stats          `json:"stats,omitempty"`
	Column    string          `json:"column,omitempty"` // a part's or review's board column
	Route     []RouteStep     `json:"route,omitempty"`
	Findings  map[string]int  `json:"findings,omitempty"` // a review's findings by severity
	Rule      int64           `json:"rule,omitempty"`     // a review's rule: the id of the rule that takes it now
	Lean      bool            `json:"lean,omitempty"`     // a settled card on the board without what /patrol/api/issue/{id} has
	Talk      int             `json:"talk,omitempty"`     // a lean card's comments, calls, asks, answers and steps
	Banter    int             `json:"banter,omitempty"`   // the comment rows its banter draws, the filing included

	// An open issue's: why it waits, its place in the queue from 1, its check's round cap, the main moves its steps saw.
	Wait       string `json:"wait,omitempty"`
	Queue      int    `json:"queue,omitempty"`
	RoundCap   int    `json:"round_cap,omitempty"`
	Lane       string `json:"lane,omitempty"`
	Rebases    int    `json:"rebases,omitempty"`
	Behind     bool   `json:"behind,omitempty"`      // main moved past the base of its newest step
	LiveTokens int    `json:"live_tokens,omitempty"` // the running step's so far

	After []int64 `json:"after,omitempty"` // a part chip's: the ids of the task's parts its spec waits for

	Trail    []StepHead `json:"trail,omitempty"`
	Ask      *Ask       `json:"ask,omitempty"`       // the oldest open ask
	GroomAsk *Ask       `json:"groom_ask,omitempty"` // the newest ask of a groom step
	// Landing: an open ask offers a land, or an ask answered after the attempt's last step started picked one.
	Landing bool     `json:"landing,omitempty"`
	Cause   string   `json:"cause,omitempty"`  // the groom's cause
	Result  []string `json:"result,omitempty"` // the result's lines

	ChangedNote string `json:"changed_note,omitempty"` // the result's one sentence
}

// Stall is a working issue with no step over a failure or repeated work outside the tick: idle since Since, Reason why.
type Stall struct {
	Since  int64  `json:"since"`
	Reason string `json:"reason"`
}

// StepHead is a step without its output, session and tree; Said is the first thing it said, Blockers its blocker count.
type StepHead struct {
	ID       int64  `json:"id"`
	Attempt  int    `json:"attempt"`
	Step     string `json:"step"`
	Round    int    `json:"round"`
	Role     string `json:"role"`
	Model    string `json:"model,omitempty"`
	Started  int64  `json:"started"`
	Ended    int64  `json:"ended,omitempty"`
	Result   string `json:"result,omitempty"`
	Tokens   int    `json:"tokens,omitempty"`
	Minutes  int    `json:"minutes,omitempty"`
	Said     string `json:"said,omitempty"`
	Blockers int    `json:"blockers,omitempty"`
}

// saidRunes is where Said cuts a step's first line, at a word.
const saidRunes = 140

// Summarize fills the summary's trail, asks, landing, cause and result from the full view.
func Summarize(v *ItemView) {
	v.Trail = make([]StepHead, len(v.Steps))
	for k := range v.Steps {
		v.Trail[k] = headOf(&v.Steps[k])
	}

	if len(v.Trail) == 0 {
		v.Trail = nil
	}

	v.Ask, v.GroomAsk = nil, nil

	for k := range v.Asks {
		a := v.Asks[k]
		if v.Ask == nil && a.Answered == 0 {
			v.Ask = &a
		}

		if slices.ContainsFunc(v.Steps, func(st Step) bool { return st.ID == a.Step && st.Step == StepGroom }) {
			v.GroomAsk = &a
		}
	}

	v.Landing = landing(v)
	v.Cause, v.Result, v.ChangedNote = "", nil, ""

	var g struct {
		Cause string `json:"cause"`
	}

	if raw, ok := v.Docs[DocGroom]; ok && json.Unmarshal(raw, &g) == nil {
		v.Cause = g.Cause
	}

	var r Result
	if raw, ok := v.Docs[DocResult]; ok && json.Unmarshal(raw, &r) == nil {
		v.Result, v.ChangedNote = r.Lines, r.ChangedNote
	}
}

// landing tells an open ask offering a land, or a land picked by an ask answered after the attempt's last step started.
func landing(v *ItemView) bool {
	for k := range v.Asks {
		a := &v.Asks[k]
		if a.Answered == 0 && slices.ContainsFunc(a.Options, func(o Option) bool { return o.Action == ActLand }) {
			return true
		}
	}

	var last *Step

	for k := range v.Steps {
		if v.Steps[k].Attempt == v.Attempt {
			last = &v.Steps[k]
		}
	}

	if last == nil {
		return false
	}

	for k := range v.Asks {
		a := &v.Asks[k]
		if a.Answered == 0 || a.Answered <= last.Started {
			continue
		}

		if at := slices.IndexFunc(a.Options, func(o Option) bool { return o.Key == a.AnswerKey }); at >= 0 &&
			a.Options[at].Action == ActLand {
			return true
		}
	}

	return false
}

func headOf(s *Step) StepHead {
	return StepHead{ID: s.ID, Attempt: s.Attempt, Step: s.Step, Round: s.Round, Role: s.Role, Model: s.Model,
		Started: s.Started, Ended: s.Ended, Result: s.Result, Tokens: s.Tokens, Minutes: s.Minutes, Said: said(&s.Output),
		Blockers: len(contract.Only(s.Output.Findings, contract.SeverityBlocker))}
}

// said is the first line of the subject, report, first blocker or first line of an output, cut at a word.
func said(o *Output) string {
	text := o.Subject
	if text == "" {
		text = o.Report
	}

	if blockers := contract.Only(o.Findings, contract.SeverityBlocker); text == "" && len(blockers) > 0 {
		text = blockers[0].Text
	}

	if text == "" && len(o.Lines) > 0 {
		text = o.Lines[0]
	}

	line, _, _ := strings.Cut(text, "\n")
	r := []rune(strings.TrimSpace(line))

	if len(r) <= saidRunes {
		return string(r)
	}

	cut := saidRunes
	for at := saidRunes; at > 0; at-- {
		if r[at] == ' ' {
			cut = at

			break
		}
	}

	return string(r[:cut]) + "…"
}

// Summaries are the summaries of the views.
func Summaries(views []ItemView) []ItemSummary {
	out := make([]ItemSummary, len(views))
	for k := range views {
		out[k] = views[k].ItemSummary
	}

	return out
}
