package usage

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeLog(t *testing.T, lines ...string) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), "log.jsonl")

	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	return path
}

func TestReadLimitsWindows(t *testing.T) {
	t.Parallel()

	const (
		sevenOnly = `{"type":"rate_limit_event","rate_limit_info":{"status":"allowed_warning","resetsAt":1794369600,` +
			`"rateLimitType":"seven_day","unifiedWindows":{"seven_day":{"utilization":0.55,"resetsAt":1794369600,"status":"allowed_warning"}}}}`
		both = `{"type":"rate_limit_event","rate_limit_info":{"status":"allowed","resetsAt":1794323400,"unifiedWindows":` +
			`{"seven_day":{"utilization":0.06,"resetsAt":1794351600,"status":"allowed"},` +
			`"five_hour":{"utilization":0.87,"resetsAt":1794323400,"status":"allowed"}}}}`
		rejected = `{"type":"rate_limit_event","rate_limit_info":{"status":"rejected","unifiedWindows":` +
			`{"five_hour":{"utilization":1,"resetsAt":1794323400,"status":"rejected"},` +
			`"seven_day":{"utilization":0.5,"resetsAt":1794351600,"status":"allowed"}}}}`
		fableRejected = `{"type":"rate_limit_event","rate_limit_info":{"status":"rejected","unifiedWindows":` +
			`{"seven_day":{"utilization":0.5,"resetsAt":1794351600,"status":"allowed"},` +
			`"seven_day_overage_included":{"utilization":1,"resetsAt":1794400000,"status":"rejected"}}}}`
		fableAndSeven = `{"type":"rate_limit_event","rate_limit_info":{"status":"rejected","unifiedWindows":` +
			`{"seven_day":{"utilization":1,"resetsAt":1794351600,"status":"rejected"},` +
			`"seven_day_overage_included":{"utilization":1,"resetsAt":1794400000,"status":"rejected"}}}}`
		limited = `{"type":"result","is_error":true,"api_error":"usage_limit_reached"}`
		okay    = `{"type":"result","is_error":false}`
	)

	for _, tc := range []struct {
		name  string
		lines []string
		want  Limits
	}{
		{"seven_day only", []string{sevenOnly, okay}, Limits{Status: "allowed_warning", Until: 1794369600,
			Windows: []Window{{"seven_day", 55, 1794369600, "allowed_warning", 0}}}},
		{"two windows, the last event wins", []string{sevenOnly, both, okay}, Limits{Status: "allowed", Until: 1794323400,
			Windows: []Window{{"five_hour", 87, 1794323400, "allowed", 0}, {"seven_day", 6, 1794351600, "allowed", 0}}}},
		{"rejected without a limit result is no rejection", []string{rejected, okay}, Limits{Status: "rejected",
			Windows: []Window{{"five_hour", 100, 1794323400, "rejected", 0}, {"seven_day", 50, 1794351600, "allowed", 0}}}},
		{"until falls back to the rejected window", []string{rejected, limited}, Limits{Status: "rejected", Until: 1794323400,
			Rejected: true, Windows: []Window{{"five_hour", 100, 1794323400, "rejected", 0}, {"seven_day", 50, 1794351600, "allowed", 0}}}},
		{"a rejected Fable window alone is no rejection", []string{fableRejected, limited}, Limits{Status: "rejected",
			Windows: []Window{{"seven_day", 50, 1794351600, "allowed", 0}, {WindowFable, 100, 1794400000, "rejected", 0}}}},
		{"a rejected seven_day next to Fable still rejects", []string{fableAndSeven, limited}, Limits{Status: "rejected",
			Until: 1794400000, Rejected: true,
			Windows: []Window{{"seven_day", 100, 1794351600, "rejected", 0}, {WindowFable, 100, 1794400000, "rejected", 0}}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			got, ok := ReadLimits(writeLog(t, tc.lines...))
			if !ok {
				t.Fatal("no limits read")
			}

			if gj, wj := mustJSON(t, got), mustJSON(t, tc.want); gj != wj {
				t.Errorf("limits = %s, want %s", gj, wj)
			}
		})
	}

	if _, ok := ReadLimits(writeLog(t, okay)); ok {
		t.Error("a log without a rate_limit_event read as limits")
	}

	if _, ok := ReadLimits(filepath.Join(t.TempDir(), "missing")); ok {
		t.Error("a missing log read as limits")
	}
}

func TestFromStatusline(t *testing.T) {
	t.Parallel()

	got := FromStatusline(json.RawMessage(`{"seven_day":{"used_percentage":61.26,"resets_at":1794369600},"five_hour":{"used_percentage":12}}`))
	want := []Window{{Name: "five_hour", Percent: 12}, {Name: "seven_day", Percent: 61.3, ResetsAt: 1794369600}}

	if mustJSON(t, got) != mustJSON(t, want) {
		t.Errorf("windows = %+v, want %+v", got, want)
	}

	for _, raw := range []string{"", "null", "[]", `{"x":{}}`} {
		if w := FromStatusline(json.RawMessage(raw)); len(w) != 0 {
			t.Errorf("FromStatusline(%q) = %+v, want none", raw, w)
		}
	}
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()

	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}

	return string(b)
}
