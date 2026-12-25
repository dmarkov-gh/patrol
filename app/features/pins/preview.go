//go:build preview

package pins

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"patrol/sdk"
	"patrol/sdk/area"
	"patrol/sdk/session"
)

const (
	widgetAccount = "account"

	// previewLocal is the made-up local feature with own pins.
	previewLocal   = "sample"
	previewCount   = "open-findings"
	previewDone    = "last-check"
	previewFail    = "broken-links"
	previewError   = "link-list"
	previewGone    = "release-queue"
	previewCommand = "sample-recheck"

	previewSub   = "claude/"
	previewWork  = previewSub + "work"
	previewExtra = previewSub + "extra"
	previewUltra = previewSub + "ultra"
	previewDot   = " · "

	size4x2 = "4x2"

	sampleTotal = 3

	previewMachine     = "patrol/feature/machine"
	widgetTemperature  = "temperature"
	previewTemp        = 67
	previewTempNear    = 88
	previewTempOver    = 97
	previewTempStop    = 95
	previewTempPercent = 100
)

// preview composes the fixture pins as the module does, without a host.
type preview struct {
	man      *sdk.Manifest
	now      int64
	sessions []session.Session
}

// temperatures are the machine's temperature pins, one per state; ids follow after.
func (p *preview) temperatures(after int) []PinView {
	states := []struct {
		page       string
		cols, rows int
		temp       int
		fans       bool
	}{
		{cols: 4, rows: 2, temp: previewTemp, fans: true},
		{cols: 1, rows: 1, temp: previewTempNear, fans: true},
		{cols: 2, rows: 1, temp: previewTempOver, fans: true},
		{cols: 4, rows: 2, temp: previewTemp},
		{cols: 4, rows: 2},
		{page: pageSidebar, cols: 1, rows: 1, temp: previewTemp, fans: true},
	}

	out := make([]PinView, 0, len(states))

	for _, s := range states {
		pv := PinView{ID: int64(after + len(out) + 1), Page: s.page, Route: previewMachine, Kind: kindFeature,
			Widget: widgetTemperature, Cols: s.cols, Rows: s.rows}
		p.fill(&pv)

		body := p.temperature(s.temp, s.fans)
		pv.setEntry(&body)
		pv.Body = &body
		out = append(out, pv)
	}

	return out
}

// temperature is the temperature pin at temp °C, with no current reading at 0.
func (p *preview) temperature(temp int, fans bool) sdk.PinBody {
	const age, power = 720, "system 14 W"

	head := sdk.PinHead{Icon: sdk.IconActivity, Title: "CPU"}

	if temp == 0 {
		return sdk.PinBody{Tone: sdk.ToneIdle, Head: head, Parts: []sdk.PinPart{sdk.PinText("no reading"),
			sdk.PinLine(sdk.PinSpan{Text: "last reading ", Age: p.now - age}).Muted()}}
	}

	tone := ""

	switch {
	case temp > previewTempStop:
		tone = sdk.ToneFail
	case temp >= previewTempNear:
		tone = sdk.ToneWork
	}

	parts := []sdk.PinPart{
		sdk.PinLine(sdk.PinSpan{Text: fmt.Sprintf("%d°C", temp), Tone: tone}).On(size2x1, size4x2),
		sdk.PinCount(temp, tone, "°C").On(size1x1),
		sdk.PinMeter(sdk.PinGauge{Label: fmt.Sprintf("of %d°C", previewTempStop),
			Percent: min(temp*previewTempPercent/previewTempStop, previewTempPercent), Tone: tone}),
	}

	if fans {
		parts = append(parts, sdk.PinText("fans 3414 · 3696 rpm"))
	}

	return sdk.PinBody{Tone: tone, Head: head, Parts: append(parts, sdk.PinText(power), seenLine(p.now))}
}

// seenLine is the age of what a pin shows, in its Peek.
func seenLine(at int64) sdk.PinPart {
	return sdk.PinLine(sdk.PinSpan{Text: "seen ", Age: at}).Muted().InPeek()
}

// Preview is the module's sections with fixture views, for the page's preview.
func Preview(man *sdk.Manifest, now int64) []sdk.BoardSection {
	p := preview{man: man, now: now, sessions: []session.Session{{Name: "area:designer:7", State: session.StateRunning}}}
	views := map[string]any{KeyPins: p.view(), sdk.KeyPinCatalog: p.catalog()}
	secs := Declaration().Sections

	for i := range secs {
		v := views[secs[i].Key]
		secs[i].Build = func(context.Context) (any, error) { return v, nil }
	}

	return secs
}

func (p *preview) view() *PinsView {
	const (
		account, local = "patrol/feature/claude", "patrol/feature/" + previewLocal
		docker, store  = "patrol/feature/docker", "patrol/feature/store"
	)

	items := []PinView{
		{Route: "patrol/critters/designer", Kind: kindMember, Widget: kindMember, Cols: 1, Rows: 1},
		{Route: "patrol/critters/steward", Kind: kindMember, Widget: kindMember, Cols: 2, Rows: 2},
		{Route: docker, Kind: kindFeature, Widget: kindFeature, Cols: 1, Rows: 1},
		{Route: store, Kind: kindFeature, Widget: kindFeature, Cols: 2, Rows: 2},
		{Route: "patrol/feature/errors/garage", Kind: kindPage, Widget: kindPage, Cols: 2, Rows: 1},
		{Route: "patrol/critters/retired", Kind: kindMember, Widget: kindMember, Cols: 1, Rows: 1, Broken: "member retired is gone"},
		{Route: "patrol/feature/bus/record/delivery/5", Kind: kindRecord, Widget: kindRecord, Cols: 2, Rows: 1},
		{Route: "patrol/feature/bus/record/delivery/999", Kind: kindRecord, Widget: kindRecord, Cols: 2, Rows: 1,
			Broken: "record delivery/999 is gone"},
		{Route: account, Kind: kindFeature, Widget: widgetAccount, Cols: 4, Rows: 1},
		{Route: account + "/work", Kind: kindFeature, Widget: kindFeature, Cols: 2, Rows: 1},
		{Route: account + "/ultra", Kind: kindFeature, Widget: widgetAccount, Cols: 2, Rows: 1},
		{Route: local, Kind: kindFeature, Widget: previewCount, Cols: 1, Rows: 1},
		{Route: local, Kind: kindFeature, Widget: previewDone, Cols: 2, Rows: 1},
		{Route: local, Kind: kindFeature, Widget: previewFail, Cols: 4, Rows: 1},
		{Route: local, Kind: kindFeature, Widget: previewError, Cols: 2, Rows: 1},
		{Page: pageSidebar, Route: docker, Kind: kindFeature, Widget: kindFeature, Cols: 1, Rows: 1},
		{Page: pageSidebar, Route: store, Kind: kindFeature, Widget: kindFeature, Cols: 1, Rows: 1},
		{Page: pageSidebar, Route: local, Kind: kindFeature, Widget: previewCount, Cols: 1, Rows: 1},
		{Page: pageSidebar, Route: local, Kind: kindFeature, Widget: previewDone, Cols: 1, Rows: 1},
		{Page: pageSidebar, Route: local, Kind: kindFeature, Widget: previewGone, Cols: 1, Rows: 1,
			Broken: "widget " + previewGone + " of " + previewLocal + " is not declared"},
	}

	for i := range items {
		items[i].ID = int64(i + 1)
		p.fill(&items[i])
	}

	return &PinsView{Place: defaultPlace, Fold: defaultFold, Items: slices.Concat(items, p.temperatures(len(items)))}
}

func (p *preview) catalog() []PinView {
	var out []PinView

	add := func(route, kind string, widgets ...string) {
		for _, name := range widgets {
			w := p.widget(kind, name)
			pv := PinView{ID: -int64(len(out) + 1), Route: route, Kind: kind, Widget: name}
			pv.Cols, pv.Rows, _ = parseSize(w.Sizes[0])
			p.fill(&pv)
			out = append(out, pv)
		}
	}

	names := p.man.Names()
	profiles := previewProfiles()

	for i := range profiles {
		names = append(names, profiles[i].feature)
	}

	for _, name := range append(names, "dotfiles", "dotfiles-sync") {
		widgets := []string{kindFeature}
		if strings.HasPrefix(name, "claude") {
			widgets = append(widgets, widgetAccount)
		}

		if name == "machine" {
			widgets = append(widgets, widgetTemperature)
		}

		add("patrol/feature/"+name, kindFeature, widgets...)
	}

	add("patrol/feature/"+previewLocal, kindFeature, kindFeature, previewCount, previewDone, previewFail, previewError)

	for _, name := range sdk.Agents() {
		add("patrol/critters/"+name, kindMember, kindMember)
	}

	return out
}

func (p *preview) widget(kind, name string) sdk.Widget {
	switch name {
	case widgetAccount:
		return p.man.WidgetsOf("claude")[0]
	case widgetTemperature:
		return p.man.WidgetsOf("machine")[0]
	case previewCount, previewDone, previewFail, previewError, previewGone:
		return sdk.Widget{Name: name, Sizes: []string{size1x1, size2x1, size4x1}}
	}

	return coreWidget(kind)
}

func (p *preview) fill(pv *PinView) {
	w := p.widget(pv.Kind, pv.Widget)
	pv.fit(&w)

	if pv.Broken != "" {
		return
	}

	parts := strings.Split(pv.Route, "/")
	name := strings.Join(parts[2:], "/")

	var body sdk.PinBody

	switch {
	case pv.Kind == kindMember:
		a := area.Of(name)
		pv.Label, body = a.Nick, memberBody(&a, p.sessions)

		if pv.Label == "" {
			pv.Label = a.Name
		}
	case pv.Kind == kindPage:
		pv.Label = parts[len(parts)-1]
		body = pageBody(pv.Label)
	case pv.Kind == kindRecord:
		pv.Label = parts[4]
		body = recordBody(pv.Label, parts[5], "queued")
	case pv.Widget == widgetAccount:
		pv.Label, body = name, p.account(name)
	case pv.Widget == widgetTemperature:
		pv.Label, body = name+" · "+pv.Widget, p.temperature(previewTemp, true)
	case pv.Widget == kindFeature:
		down := []string{"store", previewWork, previewExtra, "dotfiles", "dotfiles-sync"}
		pv.Label, body = name, featureBody(name, !slices.Contains(down, name))
	default:
		pv.Label, body = name+" · "+pv.Name, sampleBody(pv.Widget)
		body.Head = sdk.PinHead{Title: pv.Name, Icon: sdk.IconPin}

		if pv.Widget == previewFail {
			off := previewLocal + " lacks git.push: allow it in config.yml under " + previewLocal + ".allow"
			pv.Actions = []PinAction{{Cmd: previewCommand, Label: "Recheck", Off: off}}
		}
	}

	if pv.Kind == kindFeature {
		pv.setEntry(&body)
	}

	pv.Body = &body
}

func sampleBody(widget string) sdk.PinBody {
	switch widget {
	case previewCount:
		return sdk.PinBody{Tone: sdk.ToneWork, Parts: []sdk.PinPart{sdk.PinCount(sampleTotal, sdk.ToneWork, "open findings")},
			Sidebar: &sdk.PinSidebar{Text: "Nightly copy to the backup", Sub: "12 notes left, 2 failed"}}
	case previewDone:
		return sdk.PinBody{Tone: sdk.ToneDone, Parts: []sdk.PinPart{sdk.PinDone("all files in place")},
			Sidebar: &sdk.PinSidebar{Text: "Nightly report of every file in the notes"}}
	case previewError:
		return failBody("links.txt is missing")
	}

	return sdk.PinBody{Tone: sdk.ToneFail, Parts: []sdk.PinPart{sdk.PinFail("2 links lead nowhere")}}
}

// previewProfile is a made-up profile: its live and ready words, its windows and the tone of its pin.
type previewProfile struct {
	feature     string
	live, ready sdk.PinSpan
	gauges      []sdk.PinGauge
	tone        string
}

// previewProfiles are one profile that is fine, one not live, one not ready and one with a single window.
func previewProfiles() []previewProfile {
	const (
		low, some, half, high = 12, 22, 40, 87
		rest, near, full      = 38, 91, 100
	)

	live, ready := sdk.PinSpan{Text: "live", Tone: sdk.ToneDone}, sdk.PinSpan{Text: "ready", Tone: sdk.ToneDone}
	notLive, notReady := sdk.PinSpan{Text: "not live", Tone: sdk.ToneFail}, sdk.PinSpan{Text: "not ready", Tone: sdk.ToneFail}
	five := func(percent int, tone string) sdk.PinGauge {
		return sdk.PinGauge{Label: "5h", Title: "five_hour", Percent: percent, Tone: tone}
	}
	seven := func(percent int) sdk.PinGauge {
		return sdk.PinGauge{Label: "7d", Title: "seven_day", Percent: percent, Tone: sdk.ToneDone}
	}

	return []previewProfile{
		{previewSub + "patrol", live, ready, []sdk.PinGauge{five(rest, sdk.ToneDone), seven(low)}, sdk.ToneDone},
		{previewWork, notLive, notReady, []sdk.PinGauge{five(full, sdk.ToneFail), seven(high)}, sdk.ToneFail},
		{previewExtra, live, notReady, []sdk.PinGauge{five(near, sdk.ToneWork), seven(half)}, sdk.ToneWork},
		{previewUltra, live, ready, []sdk.PinGauge{seven(some)}, sdk.ToneDone},
	}
}

// account is the summary of the profiles on claude, one profile's usage on its sub-feature.
func (p *preview) account(feature string) sdk.PinBody {
	profiles := previewProfiles()

	if i := slices.IndexFunc(profiles, func(x previewProfile) bool { return x.feature == feature }); i >= 0 {
		return p.usage(&profiles[i])
	}

	var (
		initials, pairs []sdk.PinDot
		rows            []sdk.PinPart
	)

	for i := range profiles {
		x := &profiles[i]
		name := strings.TrimPrefix(x.feature, previewSub)

		ready := x.ready
		if ready.Tone == sdk.ToneFail {
			ready.Tone = sdk.ToneIdle
		}

		worst := ready.Tone
		if x.live.Tone == sdk.ToneFail {
			worst = sdk.ToneFail
		}

		initials = append(initials, sdk.PinDot{Tone: worst, Text: name[:1], Title: name + previewDot + x.live.Text + previewDot + ready.Text})
		pairs = append(pairs, sdk.PinDot{Text: name}, sdk.PinDot{Tone: x.live.Tone, Title: "live: " + x.live.Text, Joined: true},
			sdk.PinDot{Tone: ready.Tone, Title: "ready: " + ready.Text, Joined: true})
		rows = append(rows, sdk.PinLine(sdk.PinSpan{Text: name + " "}, x.live, sdk.PinSpan{Text: previewDot}, ready))
	}

	return sdk.PinBody{Tone: sdk.ToneFail, Head: sdk.PinHead{Icon: sdk.IconGauge, Title: feature}, Parts: append([]sdk.PinPart{
		sdk.PinDots(initials...).On(size2x1), sdk.PinDots(pairs...).On(size4x1),
	}, rows...)}
}

// usage is the pin of one profile.
func (p *preview) usage(x *previewProfile) sdk.PinBody {
	const resetIn = 5400

	head := sdk.PinHead{Icon: sdk.IconGauge, Title: strings.TrimPrefix(x.feature, previewSub)}

	for _, word := range []sdk.PinSpan{x.ready, x.live} {
		if word.Tone == sdk.ToneFail {
			head.Word = &word
		}
	}

	words := []sdk.PinSpan{x.live, {Text: previewDot}, x.ready}
	line := slices.Clone(words)

	bars := make([]sdk.PinPart, 0, len(x.gauges))

	for _, g := range x.gauges {
		line = append(line, sdk.PinSpan{Text: fmt.Sprintf("%s%s %d%%", previewDot, g.Label, g.Percent)})
		bars = append(bars, sdk.PinMeter(g).On(size4x2))
	}

	return sdk.PinBody{Tone: x.tone, Head: head, Parts: slices.Concat([]sdk.PinPart{
		sdk.PinRings(x.gauges...).On(size2x1), sdk.PinLine(words...).On(size2x1, size4x2), sdk.PinLine(line...).On(size4x1),
	}, bars, []sdk.PinPart{
		sdk.PinLine(sdk.PinSpan{Text: "7d resets ", Clock: p.now + resetIn}).Muted(),
		seenLine(p.now),
	})}
}
