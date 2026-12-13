package claude

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"patrol/internal/web"
	"patrol/sdk"
	"patrol/sdk/page"
)

// text is a part as `KIND@SIZES: words`, with a gauge as `label percent% tone` and a time as its epoch.
func text(p *sdk.PinPart) string {
	var b strings.Builder

	fmt.Fprintf(&b, "%s@%s: ", p.Kind, strings.Join(p.At, ","))

	for _, s := range p.Spans {
		b.WriteString(s.Text)

		if at := s.Clock + s.Age; at > 0 {
			fmt.Fprint(&b, at)
		}
	}

	for _, g := range p.Gauges {
		fmt.Fprintf(&b, "%s %d%% %s;", g.Label, g.Percent, g.Tone)
	}

	for _, d := range p.Dots {
		fmt.Fprintf(&b, "%s[%s]", d.Text, d.Tone)
	}

	if p.Peek {
		b.WriteString(" peek")
	}

	return b.String()
}

func texts(body *sdk.PinBody) []string {
	out := make([]string, 0, len(body.Parts))
	for i := range body.Parts {
		out = append(out, text(&body.Parts[i]))
	}

	return out
}

func wantParts(t *testing.T, name string, body *sdk.PinBody, tone string, want ...string) {
	t.Helper()

	if got := texts(body); body.Tone != tone || !slices.Equal(got, want) {
		t.Errorf("%s: tone %q\n%s\nwant tone %q\n%s", name, body.Tone, strings.Join(got, "\n"), tone, strings.Join(want, "\n"))
	}
}

func TestAccountPin(t *testing.T) {
	t.Parallel()

	windows := []web.AccountWindow{
		{Name: "seven_day_overage_included", Percent: 3},
		{Name: "seven_day", Percent: 85, ResetsAt: 700, SeenAt: 40},
		{Name: "five_hour", Percent: 12.6, ResetsAt: 500, SeenAt: 50},
		{Name: "odd", Percent: 99, Reset: true},
	}
	board := func(a *web.AccountUsage) *page.Board {
		return &page.Board{Accounts: []web.AccountUsage{{Profile: "other"}, *a}}
	}

	ok := board(&web.AccountUsage{Profile: "work", State: "ok", Threshold: 80, Windows: windows, Account: "3f2a9c1e-0000-4000",
		Held: []web.HeldWork{{Feature: "tasks", Steps: 2}}})
	body := profilePin(ok, "work")
	wantParts(t, "ok", &body, sdk.ToneDone,
		"rings@2x1: 5h 13% done;7d 85% work;",
		"line@2x1,4x2: live · ready",
		"line@4x1: live · ready · 5h 13% · 7d 85% · odd 0%",
		"meter@4x2: 5h 13% done;",
		"meter@4x2: 7d 85% work;",
		"meter@: Fable 7d 3% done; peek",
		"meter@2x1,4x2: odd 0% done;",
		"line@: new work waits from 80% · 2 steps wait",
		"line@: 7d resets 700 · account 3f2a9c1e",
		"line@: seen 50 peek",
	)

	if body.Head.Title != "work" || body.Head.Word != nil || body.Head.Icon != sdk.IconGauge {
		t.Errorf("head = %+v", body.Head)
	}

	ok.Checks = []web.CheckRow{{Name: "limit-work", State: "down"}, {Name: "usage-work", State: "up"}}
	if body = profilePin(ok, "work"); body.Tone != sdk.ToneFail || body.Head.Word == nil || body.Head.Word.Text != "not live" {
		t.Errorf("a profile whose limit check is down = %+v", body.Head)
	}

	near := profilePin(board(&web.AccountUsage{Profile: "work", State: "near", Windows: windows[2:3]}), "work")
	if near.Tone != sdk.ToneWork || near.Head.Word == nil || near.Head.Word.Text != "not ready" {
		t.Errorf("a profile near its limit = %+v, tone %s", near.Head, near.Tone)
	}

	rejected := profilePin(board(&web.AccountUsage{Profile: "work", State: "rejected", RejectedUntil: 900, Account: "dir:/cfg/work"}), "work")
	wantParts(t, "rejected", &rejected, sdk.ToneFail, "line@: not live · not ready · resets 900", "line@: account dir:/cfg/work")

	empty := profilePin(board(&web.AccountUsage{Profile: "work", State: "ok"}), "work")
	wantParts(t, "no windows", &empty, "", "line@: no usage seen yet")
}

func TestAccountSummary(t *testing.T) {
	t.Parallel()

	b := &page.Board{
		Features: []web.FeatureRow{{Name: "claude"}, {Name: "claude/patrol", Live: true, Ready: true}, {Name: "claude/work", Live: true}},
		Checks:   []web.CheckRow{{Name: "claude", State: "up", Output: "2.1.0 (Claude Code)"}, {Name: "limit-work", State: "up", Resting: 5}},
	}

	body := summaryPin(b)
	wantParts(t, "summary", &body, sdk.ToneFail,
		"dots@2x1: 2.1.0p[done]w[fail]",
		"dots@4x1: patrol[][done][done]work[][fail][idle]",
		"line@: patrol live · ready",
		"line@: work not live · not ready",
		"line@: claude 2.1.0",
	)

	none := summaryPin(&page.Board{})
	wantParts(t, "no profiles", &none, "", "line@: no usage seen yet")
}
