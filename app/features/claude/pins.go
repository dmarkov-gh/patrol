package claude

import (
	"cmp"
	"context"
	"fmt"
	"math"
	"slices"
	"strings"
	"unicode/utf8"

	"patrol/sdk"
	"patrol/sdk/page"
)

// widgetAccount is the pin of a profile's usage on claude/NAME and of every profile on claude.
const widgetAccount = "account"

const (
	size2x1 = "2x1"
	size4x1 = "4x1"
	size4x2 = "4x2"

	// faceRings is how many windows a 2x1 pin draws as rings.
	faceRings = 2

	stateNear     = "near"
	stateRejected = "rejected"
	stateUp       = "up"
	stateDown     = "down"

	wordLive     = "live"
	wordNotLive  = "not live"
	wordReady    = "ready"
	wordNotReady = "not ready"

	dot = " · "

	// peekWindow is the window no face draws.
	peekWindow = "seven_day_overage_included"

	// accountKeyLen is how much of an account's uuid a pin shows.
	accountKeyLen = 8
)

// Host is what the module reads of the core.
type Host interface{ page.Boards }

// Claude is the module over h.
type Claude struct{ h Host }

// New is the module over h.
func New(h Host) *Claude { return &Claude{h: h} }

// Module is Declaration with the pin's build set.
func (c *Claude) Module() sdk.Module {
	m := Declaration()
	for i := range m.Pins {
		m.Pins[i].Build = c.account
	}

	return m
}

// account is the pin of the profile a claude/NAME feature stands for, the summary of them all on claude.
func (c *Claude) account(_ context.Context, feature string) (sdk.PinBody, error) {
	var b page.Board

	c.h.Board().View(func(n *page.Board) {
		b.Accounts, b.Checks, b.Features = slices.Clone(n.Accounts), slices.Clone(n.Checks), slices.Clone(n.Features)
	})

	if profile, ok := strings.CutPrefix(feature, Name+"/"); ok {
		return profilePin(&b, profile), nil
	}

	return summaryPin(&b), nil
}

// status is a profile's live and ready, each from its check, else as given.
type status struct{ live, ready bool }

func statusOf(b *page.Board, profile string, or status) status {
	for i := range b.Checks {
		k := &b.Checks[i]
		up := k.State == stateUp && k.Resting == 0

		switch k.Name {
		case "limit-" + profile:
			or.live = up
		case "usage-" + profile:
			or.ready = up
		}
	}

	return or
}

// words are the live and ready words; notReady is the tone of a profile that is not ready.
func (s status) words(notReady string) []sdk.PinSpan {
	live, ready := sdk.PinSpan{Text: wordNotLive, Tone: sdk.ToneFail}, sdk.PinSpan{Text: wordNotReady, Tone: notReady}

	if s.live {
		live = sdk.PinSpan{Text: wordLive, Tone: sdk.ToneDone}
	}

	if s.ready {
		ready = sdk.PinSpan{Text: wordReady, Tone: sdk.ToneDone}
	}

	return []sdk.PinSpan{live, {Text: dot}, ready}
}

// worst is the word that is wrong, nil when none is.
func (s status) worst() *sdk.PinSpan {
	switch {
	case !s.live:
		return &sdk.PinSpan{Text: wordNotLive, Tone: sdk.ToneFail}
	case !s.ready:
		return &sdk.PinSpan{Text: wordNotReady, Tone: sdk.ToneFail}
	}

	return nil
}

func head(title string) sdk.PinHead { return sdk.PinHead{Icon: sdk.IconGauge, Title: title} }

func noUsage() []sdk.PinPart { return []sdk.PinPart{sdk.PinText("no usage seen yet")} }

// profilePin is one profile: its windows, its live and ready words, its threshold, held steps and account.
func profilePin(b *page.Board, profile string) sdk.PinBody {
	body := sdk.PinBody{Head: head(profile), Parts: noUsage()}

	for i := range b.Accounts {
		a := &b.Accounts[i]
		rejected := a.State == stateRejected

		if a.Profile != profile || len(a.Windows) == 0 && !rejected {
			continue
		}

		st := status{live: !rejected, ready: !rejected && a.State != stateNear}

		for k := range b.Features {
			if f := &b.Features[k]; f.Name == Name+"/"+profile {
				st = status{live: f.Live, ready: f.Ready}
			}
		}

		st = statusOf(b, profile, st)
		body.Tone, body.Head.Word = accountTone(a.State, st.live), st.worst()

		words := st.words(sdk.ToneFail)
		if rejected && a.RejectedUntil > 0 {
			words = append(words, sdk.PinSpan{Text: dot}, sdk.PinSpan{Text: "resets ", Clock: a.RejectedUntil, Tone: body.Tone})
		}

		gauges := make([]gauge, 0, len(a.Windows))
		for _, w := range a.Windows {
			gauges = append(gauges, gaugeOf(w.Name, w.Percent, w.Reset, w.Status == stateRejected, a.Threshold))
		}

		body.Parts = slices.Concat(usageParts(gauges, words), notes(b, i))
	}

	return body
}

func accountTone(state string, live bool) string {
	switch {
	case !live || state == stateRejected:
		return sdk.ToneFail
	case state == stateNear:
		return sdk.ToneWork
	}

	return sdk.ToneDone
}

// gauge is a limit window with its place among the others.
type gauge struct {
	sdk.PinGauge

	rank int
}

func gaugeOf(window string, percent float64, reset, rejected bool, threshold int) gauge {
	label, rank := windowLabel(window)
	g := gauge{Label: label, Title: window, Tone: sdk.ToneDone, rank: rank}

	if reset {
		return g
	}

	g.Percent = int(math.Round(percent))

	switch {
	case rejected:
		g.Tone = sdk.ToneFail
	case threshold > 0 && percent >= float64(threshold):
		g.Tone = sdk.ToneWork
	}

	return g
}

// windowLabel is the short name of a limit window and its place; an unknown one keeps its name, after the known.
func windowLabel(window string) (label string, rank int) {
	known := [][2]string{
		{"five_hour", "5h"}, {"seven_day", "7d"}, {peekWindow, "Fable 7d"}, {"seven_day_opus", "Opus 7d"},
		{"seven_day_sonnet", "Sonnet 7d"}, {"seven_day_oauth_apps", "Apps 7d"}, {"seven_day_cowork", "Cowork 7d"},
	}

	for i, k := range known {
		if k[0] == window {
			return k[1], i
		}
	}

	return window, len(known)
}

// usageParts are the windows and the words: rings at 2x1, one line at 4x1, the words over the bars at 4x2.
func usageParts(gauges []gauge, words []sdk.PinSpan) []sdk.PinPart {
	slices.SortStableFunc(gauges, func(a, b gauge) int { return cmp.Compare(a.rank, b.rank) })

	var (
		rings []sdk.PinGauge
		bars  []sdk.PinPart
	)

	line := slices.Clone(words)

	for i := range gauges {
		g := gauges[i].PinGauge
		bar := sdk.PinMeter(g)

		switch {
		case g.Title == peekWindow:
			bars = append(bars, bar.InPeek())

			continue
		case len(rings) < faceRings:
			rings = append(rings, g)
			bars = append(bars, bar.On(size4x2))
		default:
			bars = append(bars, bar.On(size2x1, size4x2))
		}

		line = append(line, sdk.PinSpan{Text: fmt.Sprintf("%s%s %d%%", dot, g.Label, g.Percent)})
	}

	if len(rings) == 0 {
		return append([]sdk.PinPart{sdk.PinLine(words...)}, bars...)
	}

	return append([]sdk.PinPart{
		sdk.PinRings(rings...).On(size2x1), sdk.PinLine(words...).On(size2x1, size4x2), sdk.PinLine(line...).On(size4x1),
	}, bars...)
}

// notes are the threshold and held steps of account i, the reset of its fullest window, its key and the age of its usage.
func notes(b *page.Board, i int) []sdk.PinPart {
	a := &b.Accounts[i]

	var (
		out    []sdk.PinPart
		waits  []string
		sub    []sdk.PinSpan
		held   int
		seen   int64
		full   = -1.0
		resets sdk.PinSpan
	)

	for _, h := range a.Held {
		held += h.Steps
	}

	if a.Threshold > 0 {
		waits = append(waits, fmt.Sprintf("new work waits from %d%%", a.Threshold))
	}

	if held > 0 {
		waits = append(waits, fmt.Sprintf("%d steps wait", held))
	}

	if len(waits) > 0 {
		out = append(out, sdk.PinText(strings.Join(waits, dot)).Muted())
	}

	for _, w := range a.Windows {
		seen = max(seen, w.SeenAt)

		if !w.Reset && w.Percent > full {
			label, _ := windowLabel(w.Name)
			full, resets = w.Percent, sdk.PinSpan{Text: label + " resets ", Clock: w.ResetsAt}
		}
	}

	if resets.Clock > 0 {
		sub = append(sub, resets)
	}

	if a.Account != "" {
		if len(sub) > 0 {
			sub = append(sub, sdk.PinSpan{Text: dot})
		}

		sub = append(sub, sdk.PinSpan{Text: "account " + accountKey(a.Account)})
	}

	if len(sub) > 0 {
		out = append(out, sdk.PinLine(sub...).Muted())
	}

	if seen > 0 {
		out = append(out, sdk.PinLine(sdk.PinSpan{Text: "seen ", Age: seen}).Muted().InPeek())
	}

	return out
}

// accountKey is the account as shown: a `dir:` fallback as it is, a uuid by its first characters.
func accountKey(account string) string {
	if strings.HasPrefix(account, "dir:") || len(account) <= accountKeyLen {
		return account
	}

	return account[:accountKeyLen]
}

// summaryPin is every profile's live and ready, then the claude check with its version.
func summaryPin(b *page.Board) sdk.PinBody {
	var (
		initials, pairs []sdk.PinDot
		rows            []sdk.PinPart
		tones           []string
	)

	for i := range b.Features {
		f := &b.Features[i]

		profile, ok := strings.CutPrefix(f.Name, Name+"/")
		if !ok {
			continue
		}

		words := statusOf(b, profile, status{live: f.Live, ready: f.Ready}).words(sdk.ToneIdle)
		live, ready := words[0], words[2]
		tones = append(tones, live.Tone, ready.Tone)

		worst := ready.Tone
		if live.Tone == sdk.ToneFail {
			worst = sdk.ToneFail
		}

		_, n := utf8.DecodeRuneInString(profile)
		initials = append(initials, sdk.PinDot{Tone: worst, Text: profile[:n], Title: profile + dot + live.Text + dot + ready.Text})
		pairs = append(pairs, sdk.PinDot{Text: profile},
			sdk.PinDot{Tone: live.Tone, Title: "live: " + live.Text, Joined: true},
			sdk.PinDot{Tone: ready.Tone, Title: "ready: " + ready.Text, Joined: true})
		rows = append(rows, sdk.PinLine(append([]sdk.PinSpan{{Text: profile + " "}}, words...)...))
	}

	short := sdk.PinDots(initials...).On(size2x1)

	if v, ok := version(b); ok {
		tones = append(tones, v.Tone)
		short.Spans = []sdk.PinSpan{v}
		rows = append(rows, sdk.PinLine(sdk.PinSpan{Text: Name + " "}, v).Muted())
	}

	if len(rows) == 0 {
		return sdk.PinBody{Head: head(Name), Parts: noUsage()}
	}

	body := sdk.PinBody{Head: head(Name), Parts: []sdk.PinPart{short}}
	if len(pairs) > 0 {
		body.Parts = append(body.Parts, sdk.PinDots(pairs...).On(size4x1))
	}

	body.Parts = append(body.Parts, rows...)

	for _, t := range []string{sdk.ToneDone, sdk.ToneWork, sdk.ToneFail} {
		if slices.Contains(tones, t) {
			body.Tone = t
		}
	}

	return body
}

// version is the first word the claude check printed, its state while it is not up; false without the check.
func version(b *page.Board) (sdk.PinSpan, bool) {
	for i := range b.Checks {
		c := &b.Checks[i]
		if c.Name != Name {
			continue
		}

		switch {
		case c.Resting != 0:
			return sdk.PinSpan{Text: "resting", Tone: sdk.ToneIdle}, true
		case c.State == stateUp:
			return sdk.PinSpan{Text: cmp.Or(firstWord(c.Output), c.State), Tone: sdk.ToneDone}, true
		case c.State == stateDown:
			return sdk.PinSpan{Text: c.State, Tone: sdk.ToneFail}, true
		}

		return sdk.PinSpan{Text: c.State, Tone: sdk.ToneIdle}, true
	}

	return sdk.PinSpan{}, false
}

func firstWord(s string) string {
	for w := range strings.FieldsSeq(s) {
		return w
	}

	return ""
}
