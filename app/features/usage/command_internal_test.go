package usage

import (
	"errors"
	"slices"
	"testing"

	"patrol/internal/usage"
)

const sampleLimits = `[{"kind":"session","group":"session","percent":0,"resets_at":null,"scope":null,"severity":"normal",` +
	`"is_active":false},{"kind":"weekly_all","group":"weekly","percent":18,"resets_at":"2026-12-01T22:59:59.67+00:00",` +
	`"scope":null,"severity":"normal","is_active":true},{"kind":"weekly_scoped","group":"weekly","percent":0,` +
	`"resets_at":"2026-12-01T23:00:00+00:00","scope":{"model":{"display_name":"Fable"},"surface":null},` +
	`"severity":"normal","is_active":false}]`

func limitsReply(rateLimits string) string {
	return `{"type":"system","subtype":"init"}` + "\n" +
		`{"type":"assistant","local_command_run":{"command":"usage"},"usage_report":{"rate_limits":` + rateLimits + `}}` +
		"\n" + `{"type":"result","is_error":false,"num_turns":0}` + "\n"
}

func TestParseUsage(t *testing.T) {
	t.Parallel()

	weekly := usage.Window{Name: "seven_day", Percent: 18, ResetsAt: 1796165999}
	fable := usage.Window{Name: usage.WindowFable, ResetsAt: 1796166000}

	for _, c := range []struct {
		name, out string
		want      []usage.Window
		err       error
	}{
		{"the sample", limitsReply(`{"limits":` + sampleLimits + `}`),
			[]usage.Window{{Name: "five_hour"}, weekly, fable}, nil},
		{"no session row, others ignored", limitsReply(`{"limits":[{"kind":"weekly_all","percent":18.04,` +
			`"resets_at":"2026-12-01T22:59:59.67+00:00"},{"kind":"monthly","percent":3},{"kind":"weekly_scoped",` +
			`"percent":4,"scope":{"model":{"display_name":"Opus"}}},{"kind":"weekly_scoped","percent":5,"scope":null},` +
			`{"kind":"session","percent":null}]}`), []usage.Window{weekly}, nil},
		{"no usage line", `{"type":"assistant"}` + "\n" + `{"type":"result"}`, nil, errNoReport},
		{"no usage_report", `{"type":"assistant","local_command_run":{"command":"usage"}}`, nil, errNoReport},
		{"null rate_limits", limitsReply("null"), nil, errNoLimits},
		{"null limits", limitsReply(`{"limits":null}`), nil, errNoLimits},
		{"empty limits", limitsReply(`{"limits":[]}`), nil, errNoLimits},
		{"nothing mapped", limitsReply(`{"limits":[{"kind":"monthly","percent":3}]}`), nil, errNoWindow},
		{"bad reset", limitsReply(`{"limits":[{"kind":"session","percent":3,"resets_at":"soon"}]}`), nil, errResetTime},
		{"error result", limitsReply(`{"limits":`+sampleLimits+`}`) + `{"type":"result","is_error":true}`, nil, errResult},
	} {
		got, err := parseUsage([]byte(c.out))
		if !errors.Is(err, c.err) {
			t.Errorf("%s: error %v, want %v", c.name, err, c.err)
		}

		if !slices.Equal(got.Windows, c.want) || got.Complete != (c.err == nil) || got.Status != "" {
			t.Errorf("%s: %+v, want windows %+v", c.name, got, c.want)
		}
	}
}
