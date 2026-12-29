package web

import (
	"cmp"
	"encoding/json"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"patrol/internal/agents"
	"patrol/internal/bus"
	"patrol/internal/contract"
	"patrol/internal/deputy"
	"patrol/internal/journal"
	"patrol/internal/tracker"
)

// AttachmentKind is how the page draws a file of a banter row.
type AttachmentKind string

const (
	AttachmentKindImage AttachmentKind = "image"
	AttachmentKindDoc   AttachmentKind = "doc"
)

type (
	// Attachment is a file a banter row shows.
	Attachment struct {
		Kind    AttachmentKind `json:"kind"`
		URL     string         `json:"url"`
		Name    string         `json:"name"`
		Caption string         `json:"caption,omitempty"`
		// View, Width and Row group a step's shots: those equal in all three show one view.
		View  string `json:"view,omitempty"`
		Width int    `json:"width,omitempty"`
		Row   int    `json:"row,omitempty"`
	}

	// FeedMeta are the item ids a row's label or lead names, and whether the user wrote it on a phone.
	FeedMeta struct {
		From      int64   `json:"from,omitempty"`
		SplitFrom int64   `json:"split_from,omitempty"`
		Into      []int64 `json:"into,omitempty"`
		FiledBy   int64   `json:"filed_by,omitempty"`
		FiledStep string  `json:"filed_step,omitempty"`
		Dep       int64   `json:"dep,omitempty"`
		FromPhone bool    `json:"from_phone,omitempty"`
	}

	// FeedComment is a comment-like row of an item's banter; View is the 1-based place of its first file in the
	// page's Files, Anchor the id of a step's row.
	FeedComment struct {
		ID     int64        `json:"id"`
		TS     int64        `json:"ts"`
		Who    string       `json:"who"`
		Kind   string       `json:"kind"`
		Text   string       `json:"text"`
		Blocks *bus.Blocks  `json:"blocks,omitempty"`
		Files  []Attachment `json:"files,omitempty"`
		Note   string       `json:"note,omitempty"` // why a design step has no pair of shots, or how many views it left out
		View   int          `json:"view,omitempty"`
		Model  string       `json:"model,omitempty"`
		Tone   Tone         `json:"tone,omitempty"`
		Meta   *FeedMeta    `json:"meta,omitempty"`
		Anchor string       `json:"anchor,omitempty"`
	}

	// FeedLine is a one-line event of an item's banter: who did what, then its text.
	FeedLine struct {
		TS   int64  `json:"ts"`
		Who  string `json:"who"`
		What string `json:"what"`
		Text string `json:"text,omitempty"`
		Tone Tone   `json:"tone,omitempty"`
		Note string `json:"note,omitempty"`
	}
)

// Feed ids: the filing is minus the item id, a comment its own id, the others a base plus their id.
const (
	feedStep   = 1_000_000
	feedAnswer = 2_000_000
	feedCall   = 3_000_000
	feedAsk    = 4_000_000
	callLines  = 12
	kiloUnit   = 1000
	hourSecs   = 3600
	minuteSecs = 60
	// A variant ranks by its letter, between rankBefore and rankPlain.
	rankBefore = 0
	rankPlain  = 'z' + 1
	rankAfter  = 'z' + 2
)

const (
	kindFiled    = "filed"
	kindComment  = "comment"
	kindAsked    = "asked"
	kindAnswered = "answered"
	kindJudged   = "judged"
	kindNoAnswer = "gave no answer"
	sideBefore   = "before"
	sideAfter    = "after"
	sideMockup   = "mockup"
	sideResult   = "result"
	eventError   = "patrol.error"
	waitsWord    = "waits for"
	youWord      = "you"
	reviewWord   = "review"
	problemWord  = "problem"
	errorWord    = "error"
)

var (
	shotSide     = regexp.MustCompile(`(?i)^(before|after|mockup|result)[-_ .]*`)
	shotVariant  = regexp.MustCompile(`(?i)^variant-([a-z])-`)
	worktreeFlag = regexp.MustCompile(` -C \S+`)
	mrNumber     = regexp.MustCompile(`/merge_requests/(\d+)/?$`)
	depSplit     = regexp.MustCompile(`[\s,]+`)
)

func baseName(p string) string { return p[strings.LastIndex(p, "/")+1:] }

// sideOf is a step shot's side, before, after, mockup or result, from its file name.
func sideOf(a *tracker.Artifact) string {
	if a.Step == 0 {
		return ""
	}

	if m := shotSide.FindStringSubmatch(baseName(a.Path)); m != nil {
		return strings.ToLower(m[1])
	}

	return ""
}

// variantOf is a step shot's variant letter, upper case, and the rest of its file name.
func variantOf(a *tracker.Artifact) (letter, rest string) {
	if a.Step == 0 {
		return "", ""
	}

	base := baseName(a.Path)

	m := shotVariant.FindStringSubmatch(base)
	if m == nil {
		return "", ""
	}

	return strings.ToUpper(m[1]), base[len(m[0]):]
}

func sideRank(a *tracker.Artifact) int {
	if letter, _ := variantOf(a); letter != "" {
		return int(strings.ToLower(letter)[0])
	}

	switch sideOf(a) {
	case sideBefore, sideMockup:
		return rankBefore
	case sideAfter, sideResult:
		return rankAfter
	}

	return rankPlain
}

// shotView is the view and width a step shot's file name carries, the width its last token of 3 or 4 digits.
func shotView(name string) (view string, width int) {
	name = strings.TrimSuffix(name, path.Ext(name))
	if m := shotVariant.FindString(name); m != "" {
		name = name[len(m):]
	} else {
		name = shotSide.ReplaceAllString(name, "")
	}

	tokens := strings.FieldsFunc(name, func(r rune) bool { return r == '-' || r == '_' })

	for i, token := range slices.Backward(tokens) {
		n, err := strconv.Atoi(token)
		if err == nil && n > 0 && (len(token) == 3 || len(token) == 4) {
			return strings.Join(slices.Delete(tokens, i, i+1), "-"), n
		}
	}

	return strings.Join(tokens, "-"), 0
}

// filesOf are the shots, mockups and documents of arts as the page shows them: a step's before and mockup shots, its
// variants by letter, the others, then its after and result shots.
func filesOf(arts []tracker.Artifact, author string) []Attachment {
	shown := slices.DeleteFunc(slices.Clone(arts), func(a tracker.Artifact) bool {
		return a.Kind != tracker.ArtShot && a.Kind != tracker.ArtMockup && a.Kind != tracker.ArtDoc
	})
	slices.SortStableFunc(shown, func(x, y tracker.Artifact) int { return cmp.Compare(sideRank(&x), sideRank(&y)) })

	var out []Attachment

	n := 0

	for i := range shown {
		a := &shown[i]
		url := "/patrol/api/issue/" + strconv.FormatInt(a.Item, 10) + "/file/" + strconv.FormatInt(a.ID, 10)
		base := baseName(a.Path)

		if a.Kind == tracker.ArtDoc {
			out = append(out, Attachment{Kind: AttachmentKindDoc, URL: url, Name: cmp.Or(a.Label, base)})

			continue
		}

		n++

		shot := Attachment{Kind: AttachmentKindImage, URL: url}
		if a.Step != 0 {
			shot.View, shot.Width = shotView(base)
		}

		if letter, rest := variantOf(a); letter != "" {
			shot.Caption = "Variant " + letter
			shot.Name = shot.Caption + " · " + rest
		} else if side := sideOf(a); side != "" {
			shot.Caption = strings.ToUpper(side[:1]) + side[1:]
			shot.Name = shot.Caption + " · " + cmp.Or(shotSide.ReplaceAllString(base, ""), base)
		} else {
			name := "Screenshot " + strconv.Itoa(n)
			if a.Step != 0 {
				name = base
			}

			shot.Name = author + " · " + name
		}

		out = append(out, shot)
	}

	return out
}

// uploadsOf are the user's uploads by the row they came with: a comment, an answer, else the filing.
func uploadsOf(v *tracker.ItemView) map[int64][]tracker.Artifact {
	out := map[int64][]tracker.Artifact{}

	for _, a := range v.Artifacts {
		if a.Step != 0 {
			continue
		}

		id := -v.ID

		switch {
		case a.Comment != 0:
			id = a.Comment
		case a.Ask != 0:
			id = feedAnswer + a.Ask
		}

		out[id] = append(out[id], a)
	}

	return out
}

// nick is the name an agent goes by; an id with none stays.
func nick(id string) string { return cmp.Or(agents.Of(id).Nick, id) }

func byWho(who string) string {
	if who == tracker.AuthorUser {
		return "You"
	}

	return nick(who)
}

// kilo is a count as 950 or 12k.
func kilo(n int) string {
	if n < kiloUnit {
		return strconv.Itoa(n)
	}

	return strconv.Itoa((n+kiloUnit/2)/kiloUnit) + "k"
}

// span is a span of seconds as 2h05m, 14m or 30s.
func span(secs int64) string {
	switch {
	case secs >= hourSecs:
		return fmt.Sprintf("%dh%02dm", secs/hourSecs, secs%hourSecs/minuteSecs)
	case secs >= minuteSecs:
		return strconv.FormatInt(secs/minuteSecs, 10) + "m"
	}

	return strconv.FormatInt(max(0, secs), 10) + "s"
}

// took is a command's time as 45s, 2m or 2m5s.
func took(s int) string {
	if s < minuteSecs {
		return strconv.Itoa(s) + "s"
	}

	out := strconv.Itoa(s/minuteSecs) + "m"
	if s%minuteSecs != 0 {
		out += strconv.Itoa(s%minuteSecs) + "s"
	}

	return out
}

func joinSet(sep string, parts ...string) string {
	return strings.Join(slices.DeleteFunc(parts, func(s string) bool { return s == "" }), sep)
}

func filedRow(v *tracker.ItemView, up map[int64][]tracker.Artifact) *FeedComment {
	r := &FeedComment{ID: -v.ID, TS: v.Created, Who: v.Origin, Kind: kindFiled, Text: cmp.Or(v.Body, v.Title),
		Files: filesOf(up[-v.ID], byWho(v.Origin))}
	if v.FiledBy != 0 && v.Parent == 0 {
		r.Meta = &FeedMeta{FiledBy: v.FiledBy, FiledStep: v.FiledStep, FromPhone: v.FromPhone}
	} else if v.FromPhone {
		r.Meta = &FeedMeta{FromPhone: true}
	}

	return r
}

func commentMeta(m *tracker.Comment) *FeedMeta {
	first := int64(0)
	if len(m.Refs) > 0 {
		first = m.Refs[0]
	}

	switch m.Kind { //nolint:exhaustive // the other kinds name no item
	case tracker.CmtMerged:
		return &FeedMeta{From: first}
	case tracker.CmtSplit:
		return &FeedMeta{Into: m.Refs}
	case tracker.CmtDep:
		return &FeedMeta{Dep: first}
	}

	if m.FromPhone {
		return &FeedMeta{FromPhone: true}
	}

	return nil
}

func commentRow(m *tracker.Comment, up map[int64][]tracker.Artifact) *FeedComment {
	return &FeedComment{ID: m.ID, TS: m.At, Who: m.Author, Kind: cmp.Or(string(m.Kind), kindComment), Text: m.Body,
		Blocks: m.Blocks, Files: filesOf(up[m.ID], byWho(m.Author)), Meta: commentMeta(m)}
}

// askedRow is a question to the user from the item's leader, its option labels on a second line.
func askedRow(kind tracker.Kind, id, at int64, text string, opts []tracker.Option) *FeedComment {
	if len(opts) > 0 {
		labels := make([]string, 0, len(opts))
		for _, o := range opts {
			labels = append(labels, o.Label)
		}

		text += "\n" + strings.Join(labels, " · ")
	}

	return &FeedComment{ID: feedAsk + id, TS: at, Who: tracker.LeaderOf(kind), Kind: kindAsked, Text: text}
}

func answerRow(id, at int64, text string, files []Attachment) *FeedComment {
	return &FeedComment{ID: feedAnswer + id, TS: at, Who: tracker.AuthorUser, Kind: kindAnswered, Text: text, Files: files}
}

// askAnswerRow is the user's or the deputy's answer: its key, label, wait and grounds, then its text and uploads.
func askAnswerRow(a *tracker.Ask, up map[int64][]tracker.Artifact) *FeedComment {
	label := ""

	for _, o := range a.Options {
		if o.Key == a.AnswerKey {
			label = o.Label

			break
		}
	}

	head := joinSet(" · ", a.AnswerKey+" — "+label, "waited "+span(a.Answered-a.At), a.Grounds())
	who := cmp.Or(a.By, tracker.AuthorUser)
	row := answerRow(a.ID, a.Answered, joinSet("\n", head, a.AnswerText), filesOf(up[feedAnswer+a.ID], byWho(who)))
	row.Who = who

	return row
}

func actionAnswerRow(a *tracker.Action, up map[int64][]tracker.Artifact) *FeedComment {
	return answerRow(a.ID, a.AnsweredAt, joinSet("\n", a.State+" · waited "+span(a.AnsweredAt-a.At), a.Answer),
		filesOf(up[feedAnswer+a.ID], byWho(tracker.AuthorUser)))
}

// runsLine is each command patrol ran itself, without the worktree it ran in: its time, or how it ended when not passed.
func runsLine(runs []tracker.CheckRun) string {
	out := make([]string, 0, len(runs))

	for i := range runs {
		r := &runs[i]

		cmd := r.Cmd
		if loc := worktreeFlag.FindStringIndex(cmd); loc != nil {
			cmd = cmd[:loc[0]] + cmd[loc[1]:]
		}

		switch r.Result {
		case tracker.ResSkipped:
			out = append(out, cmd+" skipped")
		case tracker.ResPassed:
			out = append(out, cmd+" "+took(r.Seconds))
		default:
			out = append(out, cmd+" "+r.Result+" "+took(r.Seconds))
		}
	}

	return strings.Join(out, " · ")
}

// stepHead is a step's first line: its round, how it ended, its blockers, tokens, minutes and model.
func stepHead(s *tracker.Step) string {
	head := []string{"", cmp.Or(s.Result, "running"), "", "", "", joinSet(" ", s.Model, s.Effort)}

	if s.Round > 1 {
		head[0] = "round " + strconv.Itoa(s.Round)
	}

	switch blockers := len(contract.Only(s.Output.Findings, contract.SeverityBlocker)); {
	case blockers == 1:
		head[2] = "1 blocker"
	case blockers > 1:
		head[2] = strconv.Itoa(blockers) + " blockers"
	}

	if s.Tokens > 0 {
		head[3] = kilo(s.Tokens) + " tokens"
	}

	if s.Minutes > 0 {
		head[4] = strconv.Itoa(s.Minutes) + "m"
	}

	return joinSet(" · ", head...)
}

// stepRow is a step's row: its head, its report unless the ask quotes it, the commands patrol ran, and its files.
func stepRow(s *tracker.Step, arts []tracker.Artifact, ask *tracker.Ask) *FeedComment {
	report := s.Output.Report
	if ask != nil && strings.Contains(ask.Question, report) {
		report = ""
	}

	own := slices.DeleteFunc(slices.Clone(arts), func(a tracker.Artifact) bool { return a.Step != s.ID })
	r := &FeedComment{ID: feedStep + s.ID, TS: cmp.Or(s.Ended, s.Started), Who: s.Role, Kind: s.Step,
		Text:  joinSet("\n", stepHead(s), report, runsLine(s.Output.Runs)),
		Files: filesOf(own, byWho(s.Role)), Note: s.Output.ShotsNote, Model: s.Model, Anchor: "step-" + strconv.FormatInt(s.ID, 10)}

	if s.Result == tracker.ResStopped || s.Result == tracker.ResFailed || s.Result == tracker.ResLost {
		r.Tone = ToneFail
	}

	return r
}

func payloadMap(m map[string]any, k string) map[string]any {
	out, _ := m[k].(map[string]any)

	return out
}

func payloadStrs(m map[string]any, k string) []string {
	l, _ := m[k].([]any)

	var out []string

	for _, x := range l {
		if s, ok := x.(string); ok {
			out = append(out, s)
		}
	}

	return out
}

func payloadOf(e *journal.Event) map[string]any {
	var p map[string]any

	_ = json.Unmarshal(e.Payload, &p)

	return p
}

// clip cuts a text to its first callLines lines.
func clip(text string) string {
	text = strings.TrimSpace(text)
	if lines := strings.Split(text, "\n"); len(lines) > callLines {
		return strings.Join(append(lines[:callLines:callLines], "…"), "\n")
	}

	return text
}

func bullets(items []string) []string {
	out := make([]string, 0, len(items))
	for _, s := range items {
		out = append(out, "- "+s)
	}

	return out
}

// callRow is an expert call: who asked, the question cut to its head, the typed answer.
func callRow(e *journal.Event) *FeedComment {
	p := payloadOf(e)
	a, caller := payloadMap(p, "answer"), payloadMap(p, "caller")
	tokens, _ := strconv.ParseFloat(payloadWord(p, "tokens"), 64)

	head := []string{"", "", "", payloadWord(p, "model")}
	if by := cmp.Or(payloadWord(caller, "agent"), e.Actor, "the user"); by != payloadWord(p, "agent") {
		head[0] = "asked by " + nick(by)
	}

	if tokens > 0 {
		head[1] = kilo(int(tokens)) + " tokens"
	}

	if m := payloadWord(p, "minutes"); m != "" {
		head[2] = m + "m"
	}

	result := payloadWord(a, "result")
	answer := "No answer: " + payloadWord(p, "end")
	kind := kindNoAnswer

	if result != "" {
		lines := append([]string{"**" + result + "** " + payloadWord(a, "answer")}, bullets(payloadStrs(a, "why"))...)
		if flip := payloadWord(a, "flip"); flip != "" {
			lines = append(lines, "Would change it: "+flip)
		}

		if risks := payloadStrs(a, "risks"); len(risks) > 0 {
			lines = append(append(lines, "Risks:"), bullets(risks)...)
		}

		answer, kind = joinSet("\n", lines...), kindAnswered
	}

	if v := payloadMap(p, "verdict"); v != nil {
		answer, kind = verdictAnswer(v)
	} else if e.Actor == tracker.AuthorDeputy && result == "" && payloadWord(p, "end") == "" {
		answer, kind = "", kindJudged
	}

	return &FeedComment{ID: feedCall + e.Seq, TS: e.At, Who: payloadWord(p, "agent"), Kind: kind,
		Text:  joinSet("\n\n", joinSet(" · ", head...), clip(payloadWord(p, "question")), answer),
		Model: payloadWord(p, "model")}
}

// verdictAnswer is an approver's run as its call row's answer and kind; decides is set only when its answer parsed.
func verdictAnswer(v map[string]any) (answer, kind string) {
	if hidden, _ := v["hidden"].(bool); hidden {
		if closed, _ := v["closed"].(bool); closed {
			return "hidden: the ask closed without your answer", kindJudged
		}

		return "hidden until you answer", kindJudged
	}

	why := payloadWord(v, "why")

	switch {
	case payloadWord(v, "decides") == "":
		return "No answer: " + why, kindNoAnswer
	case payloadWord(v, "result") == deputy.ResultUnsure:
		return "**unsure** " + cmp.Or(why, payloadWord(v, "reason")), kindAnswered
	}

	return joinSet("\n", "**"+payloadWord(v, "pick")+"** "+payloadWord(v, "reason"), payloadWord(v, "note")), kindAnswered
}

// depsOf are the deps of a dep wait as #12 and Next #3.
func depsOf(ref string) string {
	var deps []string

	for _, r := range depSplit.Split(ref, -1) {
		switch {
		case r == "":
		case strings.HasPrefix(r, "next:"):
			deps = append(deps, "Next #"+r[len("next:"):])
		default:
			deps = append(deps, "#"+strings.TrimPrefix(r, "#"))
		}
	}

	return strings.Join(deps, " ")
}

// waitWord is what an item waits for on a reason that names no ref.
func waitWord(reason, ref string) string {
	switch reason {
	case tracker.WaitDevkube:
		return "the devkube"
	case tracker.WaitMR:
		return "the MR"
	case tracker.WaitAuthor:
		return "the author"
	case tracker.WaitReload:
		return "a reload"
	}

	return joinSet(" ", strings.ReplaceAll(reason, "_", " "), ref)
}

// waitsFor is what a waiting item waits for, and its tone.
func waitsFor(w map[string]any) (string, Tone) {
	reason, ref := payloadWord(w, "reason"), payloadWord(w, "ref")

	switch reason {
	case tracker.WaitUserAction:
		return joinSet(": ", youWord, ref), ToneYou
	case tracker.WaitDep:
		return depsOf(ref), ""
	case tracker.WaitFeature:
		return cmp.Or(ref, "a feature"), ""
	}

	return waitWord(reason, ref), ""
}

// stateLine is an item moving into a state: what it now waits for, wakes for an asleep feature, or how it went on.
func stateLine(p map[string]any, asleep []string) (what, text string, tone Tone) {
	switch to := payloadWord(p, "to"); tracker.State(to) { //nolint:exhaustive // the other states read as moved to
	case tracker.StateWaiting:
		w := payloadMap(p, "waiting")
		if ref := payloadWord(w, "ref"); payloadWord(w, "reason") == tracker.WaitFeature && slices.Contains(asleep, ref) {
			return "wakes", ref, ""
		}

		text, tone = waitsFor(w)

		return waitsWord, text, tone
	case tracker.StateAsking:
		return waitsWord, youWord, ToneYou
	case tracker.StateWorking:
		return "back to work", "", ""
	case tracker.StateDone:
		return "closed as done", "", ""
	case tracker.StateWontfix:
		return "closed as won't fix", "", ""
	case tracker.StateLanded:
		return "landed", "", ""
	default:
		return "moved to " + to, "", ""
	}
}

func mrName(url string) string {
	if m := mrNumber.FindStringSubmatch(url); m != nil {
		return "!" + m[1]
	}

	return url
}

// eventLine is a feed event as the one line the banter draws; changes are an item.review's against the one before it,
// asleep the features asleep now.
func eventLine(kind tracker.Kind, e *journal.Event, changes, asleep []string) *FeedLine {
	p := payloadOf(e)
	l := &FeedLine{TS: e.At, Who: e.Actor}

	switch e.Kind {
	case tracker.EventState:
		if into := payloadWord(p, "into"); into != "" {
			l.What, l.Text = "merged", "into #"+into

			break
		}

		l.What, l.Text, l.Tone = stateLine(p, asleep)
		l.Note = payloadWord(p, "from") + " → " + payloadWord(p, "to")
	case tracker.EventMR:
		l.What, l.Text = "linked MR", mrName(payloadWord(p, "mr"))
	case tracker.EventReview:
		l.What, l.Text = reviewWord, strings.Join(changes, " · ")
	case tracker.EventDeputyVerdict:
		l.What = "took the question"
		if by := payloadWord(p, "approver"); by != e.Actor {
			l.Text = "and asked " + nick(by)
		}
	case tracker.EventDeputyTold:
		l.What, l.Text = "left the question to you", tracker.ToldWhy(payloadWord(p, "why"))
	case tracker.EventRetried:
		l.What, l.Text = "reran", payloadWord(p, "step")
	case tracker.EventDoc:
		l.What, l.Text = "wrote", payloadWord(p, "kind")+" v"+payloadWord(p, "version")
	case tracker.EventRebased:
		l.What, l.Text = "rebased", e.Text
	case tracker.EventGranted:
		l.What, l.Text = "allowed files", strings.Join(payloadStrs(p, "files"), " · ")
	default:
		l.What, l.Text, l.Tone = outcomeWords(kind, e, p)
	}

	return l
}

// outcomeWords are the words of an event that ends or flags a step: an accept, a groom, a problem or an error.
func outcomeWords(kind tracker.Kind, e *journal.Event, p map[string]any) (what, text string, tone Tone) {
	switch e.Kind {
	case tracker.EventAccepted:
		if child, _ := strconv.ParseFloat(payloadWord(p, "child"), 64); child != 0 {
			text = "findings in #" + strconv.FormatInt(int64(child), 10)
		}

		return "skipped to Land", text, ToneDone
	case tracker.EventGroomed:
		if size := payloadWord(p, "size"); size != "" {
			text = "size " + size
		}

		return "groomed", joinSet(" · ", "v"+payloadWord(p, "version"), text), ""
	case tracker.EventProblem:
		text = e.Text
		if rest, ok := strings.CutPrefix(text, "needs you:"); ok {
			text = "needs " + tracker.LeaderOf(kind) + ":" + rest
		}

		return problemWord, text, ToneFail
	case eventError:
		text, _, _ = strings.Cut(e.Text, "\n")

		return errorWord, text, ToneFail
	}

	return strings.TrimPrefix(e.Kind, "item."), "", ""
}

// reviewChanges are the changes an item.review payload drew against the one before it; none for a review that changed
// no field the page draws.
func reviewChanges(p, prev map[string]any) []string {
	var out []string

	changed := func(k string) bool {
		w := payloadWord(p, k)

		return w != "" && w != payloadWord(prev, k)
	}
	add := func(ok bool, text string) {
		if ok {
			out = append(out, text)
		}
	}

	add(changed(reviewVerdict), "verdict "+payloadWord(p, reviewVerdict))
	add(changed(reviewPipeline), "pipeline "+payloadWord(p, reviewPipeline))
	add(flagRose(p, prev, "auto"), "approved automatically")
	add(flagRose(p, prev, "commented"), "comments posted")
	add(flagRose(p, prev, "draft"), "draft")
	add(flagRose(prev, p, "draft"), "ready")
	add(changed("head"), "new head")
	add(len(payloadStrs(p, "replies")) > len(payloadStrs(prev, "replies")), "author replied")
	add(changed(reviewReviewer), "reviewer "+payloadWord(p, reviewReviewer))

	return out
}

// withExtras gives the page the filing, the files of every row in the routed viewer's order with each row's place in
// them, and the shots of the open ask.
func withExtras(p *BanterPage, v *tracker.ItemView, filed *FeedComment, all []BanterEntry) {
	rows := make([]*FeedComment, 0, len(all))

	for i := range all {
		if all[i].Row != nil {
			rows = append(rows, all[i].Row)
		}
	}

	slices.SortStableFunc(rows, func(a, b *FeedComment) int { return cmp.Compare(a.TS, b.TS) })

	for _, r := range slices.Concat([]*FeedComment{filed}, rows) {
		if len(r.Files) > 0 {
			r.View = len(p.Files) + 1

			for i := range r.Files {
				if f := &r.Files[i]; f.View != "" || f.Width != 0 {
					f.Row = r.View
				}
			}

			p.Files = append(p.Files, r.Files...)
		}
	}

	p.Filed, p.Shots = filed, askShots(v, rows)
}

const noDesignNote = "No screenshots of the change: no design step finished"

// hasShots says the row has files, or a note in their place.
func (r *FeedComment) hasShots() bool { return len(r.Files) > 0 || r.Note != "" }

// askShots is the row whose files and note the open ask shows: its step's, when that has any or the ask offers no land,
// else the newest design or mockup step's; a change of the page no design step looked at gets a note saying so.
func askShots(v *tracker.ItemView, rows []*FeedComment) *FeedComment {
	i := slices.IndexFunc(v.Asks, func(a tracker.Ask) bool { return a.Answered == 0 })
	if i < 0 {
		return nil
	}

	ask := &v.Asks[i]

	var step *FeedComment

	if k := slices.IndexFunc(rows, func(r *FeedComment) bool { return r.ID == feedStep+ask.Step }); ask.Step != 0 && k >= 0 {
		step = rows[k]
	}

	lands := slices.ContainsFunc(ask.Options, func(o tracker.Option) bool {
		return o.Action == tracker.ActLand || o.Action == tracker.ActAccept
	})
	if step != nil && step.hasShots() || !lands {
		return step
	}

	if best := newestStep(rows, tracker.StepDesign); best != nil {
		return best
	}

	best := newestStep(rows, tracker.StepMockup)

	var g tracker.Groom
	if v.Kind != tracker.KindIssue || json.Unmarshal(v.Docs[tracker.DocGroom], &g) != nil || !g.ChangesPage() {
		return best
	}

	noted := FeedComment{}
	if best != nil {
		noted = *best
	}

	noted.Note = noDesignNote

	return &noted
}

// newestStep is the newest row of a step of the kind with files or a note.
func newestStep(rows []*FeedComment, kind string) *FeedComment {
	var best *FeedComment

	for _, r := range rows {
		if r.ID > feedStep && r.ID < feedAnswer && r.Kind == kind && r.hasShots() && (best == nil || r.ID > best.ID) {
			best = r
		}
	}

	return best
}
