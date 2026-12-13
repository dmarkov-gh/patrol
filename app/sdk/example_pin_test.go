package sdk_test

import (
	"context"
	"fmt"
	"sync/atomic"

	"go.yaml.in/yaml/v3"

	"patrol/sdk"
)

const (
	cmdRecheck = "sample-recheck"

	// startBroken is the broken links before the first recheck.
	startBroken = 3
)

// links is the state of the sample feature: how many links are broken.
type links struct {
	host   sdk.Host
	broken atomic.Int64
}

// newSample is the factory a local feature's init gives to sdk.RegisterLocal.
func newSample(_ *yaml.Node, host sdk.Host) (*sdk.Feature, error) { //nolint:unparam // the factory's signature
	l := &links{host: host}
	l.broken.Store(startBroken)

	recheck := sdk.PageCommand(cmdRecheck, sdk.Enum("scope", "docs", "all"))
	recheck.Run = l.recheck

	return &sdk.Feature{
		Entry: sdk.Entry{What: "Checks the links of the docs", Icon: sdk.IconPin},
		Module: sdk.Module{
			Commands: []sdk.Command{recheck},
			Pins: []sdk.Pin{
				{Name: "open-findings", Sizes: []string{"1x1", "2x1"}, Build: l.count},
				{Name: "last-check", Sizes: []string{"1x1", "2x1", "4x1"}, Build: l.last},
			},
			Sidebar: l.rows,
		},
	}, nil
}

// count is the number of broken links, a check mark without any.
func (l *links) count(context.Context, string) (sdk.PinBody, error) {
	n := int(l.broken.Load())
	if n == 0 {
		return sdk.PinBody{Tone: sdk.ToneDone, Parts: []sdk.PinPart{sdk.PinDone("no broken links")}}, nil
	}

	return sdk.PinBody{Tone: sdk.ToneWork, Parts: []sdk.PinPart{sdk.PinCount(n, sdk.ToneWork, "broken links")}}, nil
}

// last is the result of the last check with a button that checks again.
func (l *links) last(context.Context, string) (sdk.PinBody, error) {
	body := sdk.PinBody{Tone: sdk.ToneDone, Parts: []sdk.PinPart{sdk.PinDone("every link leads somewhere")}}
	if l.broken.Load() > 0 {
		body = sdk.PinBody{Tone: sdk.ToneFail, Parts: []sdk.PinPart{sdk.PinFail("some links lead nowhere")}}
	}

	body.Buttons = []sdk.PinButton{{Cmd: cmdRecheck, Args: map[string]any{"scope": "docs"}, Label: "Recheck"}}
	body.Sidebar = &sdk.PinSidebar{Text: "Links of the docs", Sub: "last check"}

	return body, nil
}

// rows is the feature's block in the cmux sidebar.
func (l *links) rows(context.Context) []sdk.SidebarRow {
	const route = "patrol/feature/sample"

	return []sdk.SidebarRow{{
		Key: "links", Level: 1, Tone: sdk.ToneWork, Text: "Links of the docs", Sub: "docs", Status: "checking",
		Marks: []sdk.Mark{sdk.CountMark(int(l.broken.Load()), sdk.ToneFail)},
		Right: []sdk.SidebarWord{{Text: "2m", Tone: sdk.ToneIdle}},
		Route: route,
		Menu:  []sdk.SidebarAction{{Label: "Recheck the docs", Command: cmdRecheck + " docs"}, {Label: "Copy the route", Copy: route}},
	}}
}

// recheck runs the button's command and has the open pages rebuild their pins.
func (l *links) recheck(_ context.Context, scope string) (bool, error) {
	if scope == "docs" {
		l.broken.Store(0)
	}

	sdk.PushPins(l.host)

	return false, nil
}

// A local feature declares two pins, a button and a sidebar row in its own code.
func Example() {
	feature, err := newSample(nil, &exampleHost{})
	if err != nil {
		fmt.Println(err)

		return
	}

	for _, pin := range feature.Module.Pins {
		body, _ := pin.Build(context.Background(), "sample")
		fmt.Print(pin.Name, ": ", body.Parts[0].Kind, "; ")
	}

	row := feature.Module.Sidebar(context.Background())[0]
	fmt.Print(row.Key, ": ", row.Marks[0].Kind)
	// Output: open-findings: count; last-check: mark; links: count
}
