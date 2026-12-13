package usage

import (
	"bytes"
	"encoding/json"
	"maps"
	"math"
	"os"
	"slices"
)

type (
	// Window is one rate-limit window an account reports, by its name (five_hour, seven_day, …); a plan reports only its own.
	Window struct {
		Name    string
		Percent float64
		// ResetsAt is the unix time the window resets, zero when unknown.
		ResetsAt int64
		Status   string
		// SeenAt is the unix time the window was last reported; zero before it is read back from the store.
		SeenAt int64
	}

	// Limits is what one read says of its account.
	Limits struct {
		Status string
		// Until is when a rejection lifts, zero without one.
		Until int64
		// Rejected is true when the account refused the session: a rejected status and a usage_limit_reached result.
		Rejected bool
		Windows  []Window
		// Complete says Windows are every window the account has.
		Complete bool
		// Seen is the unix time the values were observed; zero: when they are recorded.
		Seen int64
	}
)

// StatusRejected is the status a window or an account reports once it takes nothing.
const StatusRejected = "rejected"

// WindowFable is the weekly window only Fable sessions report; its rejection blocks Fable alone.
const WindowFable = "seven_day_overage_included"

const errLimitReached = "usage_limit_reached"

type (
	//nolint:tagliatelle // Claude Code stream-json wire format
	eventLine struct {
		Type string `json:"type"`
		Info struct {
			Status   string                  `json:"status"`
			ResetsAt int64                   `json:"resetsAt"`
			Windows  map[string]eventWindows `json:"unifiedWindows"`
		} `json:"rate_limit_info"`
		APIError string `json:"api_error"`
	}

	//nolint:tagliatelle // Claude Code stream-json wire format
	eventWindows struct {
		Utilization *float64 `json:"utilization"`
		ResetsAt    int64    `json:"resetsAt"`
		Status      string   `json:"status"`
	}
)

// ReadLimits reads the last rate_limit_event of a session log and the limit error its result line may carry; false
// when the log has no rate_limit_event.
func ReadLimits(path string) (Limits, bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Limits{}, false
	}

	return ParseLimits(data)
}

// ParseLimits is ReadLimits on a log's bytes.
func ParseLimits(data []byte) (Limits, bool) {
	ev, limited, found := lastEvents(bytes.Split(data, []byte("\n")))
	if !found {
		return Limits{}, false
	}

	out := Limits{Status: ev.Info.Status, Until: ev.Info.ResetsAt, Windows: windowsOf(ev.Info.Windows)}

	out.Rejected = ev.Info.Status == StatusRejected && limited && !fableOnly(out.Windows)
	if !out.Rejected && fableOnly(out.Windows) {
		out.Until = 0
	}

	if out.Rejected && out.Until == 0 {
		for _, w := range out.Windows {
			if w.Status == StatusRejected {
				out.Until = max(out.Until, w.ResetsAt)
			}
		}
	}

	return out, true
}

// fableOnly is true when at least one window is rejected and every rejected one is the Fable window.
func fableOnly(ws []Window) bool {
	found := false

	for _, w := range ws {
		if w.Status != StatusRejected {
			continue
		}

		if w.Name != WindowFable {
			return false
		}

		found = true
	}

	return found
}

// lastEvents is the last rate_limit_event of the log's lines, and whether its last result line is a limit error.
func lastEvents(lines [][]byte) (ev eventLine, limited, found bool) {
	seenResult := false

	for _, line := range slices.Backward(lines) {
		if !seenResult {
			if l, ok := lineOf(line, "result"); ok {
				seenResult, limited = true, l.APIError == errLimitReached

				continue
			}
		}

		if !found {
			if l, ok := lineOf(line, "rate_limit_event"); ok {
				ev, found = l, true
			}
		}

		if found && seenResult {
			break
		}
	}

	return ev, limited, found
}

// lineOf decodes a log line of the given type.
func lineOf(line []byte, typ string) (eventLine, bool) {
	var l eventLine

	if !bytes.Contains(line, []byte(`"type":"`+typ+`"`)) || json.Unmarshal(line, &l) != nil {
		return l, false
	}

	return l, l.Type == typ
}

// windowsOf are the windows an event reports, by name; one without a utilization is left out.
func windowsOf(in map[string]eventWindows) []Window {
	var out []Window

	for _, name := range slices.Sorted(maps.Keys(in)) {
		if w := in[name]; w.Utilization != nil {
			out = append(out, Window{Name: name, Percent: round(*w.Utilization * percent), ResetsAt: w.ResetsAt, Status: w.Status})
		}
	}

	return out
}

const (
	percent = 100
	tenth   = 10
)

func round(v float64) float64 { return math.Round(v*tenth) / tenth }

type statuslineWindow struct {
	UsedPercentage *float64 `json:"used_percentage"`
	ResetsAt       *float64 `json:"resets_at"`
}

// FromStatusline reads the `rate_limits` object a statusline saved: each window's used_percentage and, when present,
// resets_at. Windows carry no status.
func FromStatusline(raw json.RawMessage) []Window {
	var in map[string]statuslineWindow
	if len(raw) == 0 || json.Unmarshal(raw, &in) != nil {
		return nil
	}

	var out []Window

	for _, name := range slices.Sorted(maps.Keys(in)) {
		w := in[name]
		if w.UsedPercentage == nil {
			continue
		}

		win := Window{Name: name, Percent: round(*w.UsedPercentage)}
		if w.ResetsAt != nil {
			win.ResetsAt = int64(*w.ResetsAt)
		}

		out = append(out, win)
	}

	return out
}
