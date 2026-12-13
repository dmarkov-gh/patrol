//go:build preview

//nolint:mnd,goconst // canned fixture data for the dev page
package machine

import (
	"context"
	"math"

	"patrol/sdk"
)

// Preview is the module's section with a fixture view, as of now, for the page's preview.
func Preview(now int64) []sdk.BoardSection {
	secs := Declaration().Sections
	v := previewView(now)

	for i := range secs {
		secs[i].Build = func(context.Context) (any, error) { return v, nil }
	}

	return secs
}

// previewView is an hour of samples every minute with one gap, and processes owned by an item step, by a named owner
// and by nobody.
func previewView(now int64) *MachineView {
	const (
		gib   = int64(1) << 30
		count = 60
	)

	v := &MachineView{Samples: make([]LoadPoint, 0, count)}

	for i := range count {
		at := now - int64(count-1-i)*60
		if i == 31 {
			v.Samples = append(v.Samples, LoadPoint{At: at})

			continue
		}

		wave := (math.Sin(float64(i)/6) + 1) / 2
		v.Samples = append(v.Samples, LoadPoint{
			At: at, Host: true,
			Tiers:   []LoadTier{{Label: "P", Active: 0.15 + 0.7*wave}, {Label: "S", Active: 0.1 + 0.2*wave}},
			RAMUsed: 20*gib + int64(wave*4*float64(gib)), RAMTotal: 32 * gib, SwapUsed: gib + int64(wave*float64(gib)), SwapTotal: 4 * gib,
			CPUTemp: 48 + 22*wave, GPUTemp: 42 + 8*wave, SysPower: 9 + 30*wave, CPUPower: 4 + 20*wave, GPUPower: 1 + 2*wave,
		})
	}

	feet := func(n int64) *int64 { return &n }
	// The first row is over the limit; Slack's footprint is unread.
	over := LoadProc{PID: 88, CPU: 4, RSS: 3 * gib, Footprint: feet(19 * gib), Over: true,
		Command: "/System/Library/Frameworks/CoreServices.framework/Versions/A/Frameworks/FSEvents.framework/fseventsd"}
	now2 := []LoadProc{
		over,
		{PID: 4120, CPU: 182.5, RSS: 3 * gib, Footprint: feet(7 * gib),
			Command: "node /w/node_modules/.bin/vitest run --reporter=json", Owner: "item",
			Item: 2087, Step: "checks"},
		{PID: 811, CPU: 61, RSS: gib / 2, Footprint: feet(gib), Command: "/usr/local/bin/patrol run", Owner: "patrol"},
		{PID: 3002, CPU: 12.4, RSS: gib / 4, Command: "/Applications/Slack.app/Contents/MacOS/Slack"},
	}
	v.Now = now2
	v.Worst = &WorstMinute{At: now - 1500, CPU: 87, Procs: append([]LoadProc{
		over,
		{PID: 3990, CPU: 310, RSS: 4 * gib, Footprint: feet(5 * gib), Command: "go test ./... -count=1", Owner: "item",
			Item: 2101, Step: "code", Session: "item:2101:coder:2"},
	}, now2[2:]...)}

	return v
}
