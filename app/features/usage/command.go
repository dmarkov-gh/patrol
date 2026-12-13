package usage

import (
	"bytes"
	"encoding/json"
	"errors"
	"math"
	"regexp"
	"time"

	"patrol/sdk/usage"
)

const tenth = 10

var (
	errResult    = errors.New("/usage ended in an error result")
	errNoReport  = errors.New("no usage_report line in the /usage output")
	errNoLimits  = errors.New("the /usage report has no limits")
	errNoWindow  = errors.New("no limit of the /usage report is a known window")
	errResetTime = errors.New("a limit of the /usage report has an unreadable resets_at")
)

var fableModel = regexp.MustCompile(`(?i)^fable\b`)

// The types below are Claude Code's stream-json wire format.
type (
	usageLine struct {
		Type    string `json:"type"`
		IsError bool   `json:"is_error"`
		Command struct {
			Command string `json:"command"`
		} `json:"local_command_run"`
		Report *usageReport `json:"usage_report"`
	}

	usageReport struct {
		RateLimits *struct {
			Limits []usageLimit `json:"limits"`
		} `json:"rate_limits"`
	}

	usageLimit struct {
		Kind     string   `json:"kind"`
		Percent  *float64 `json:"percent"`
		ResetsAt *string  `json:"resets_at"`
		Scope    *struct {
			Model *struct {
				DisplayName string `json:"display_name"`
			} `json:"model"`
		} `json:"scope"`
	}
)

// parseUsage reads the account's limits from the stream-json output of `claude -p /usage`.
func parseUsage(out []byte) (usage.Limits, error) {
	report, err := reportOf(out)
	if err != nil {
		return usage.Limits{}, err
	}

	if report.RateLimits == nil || len(report.RateLimits.Limits) == 0 {
		return usage.Limits{}, errNoLimits
	}

	windows, err := usageWindows(report.RateLimits.Limits)
	if err != nil {
		return usage.Limits{}, err
	}

	return usage.Limits{Windows: windows, Complete: true}, nil
}

// reportOf is the report of the output's /usage line; an error result anywhere refuses it.
func reportOf(out []byte) (*usageReport, error) {
	var report *usageReport

	for raw := range bytes.SplitSeq(out, []byte("\n")) {
		var l usageLine
		if json.Unmarshal(raw, &l) != nil {
			continue
		}

		switch {
		case l.Type == "result" && l.IsError:
			return nil, errResult
		case l.Type == "assistant" && l.Command.Command == "usage" && l.Report != nil:
			report = l.Report
		}
	}

	if report == nil {
		return nil, errNoReport
	}

	return report, nil
}

func usageWindows(limits []usageLimit) ([]usage.Window, error) {
	var out []usage.Window

	for i := range limits {
		l := &limits[i]

		name := windowName(l)
		if name == "" || l.Percent == nil {
			continue
		}

		w := usage.Window{Name: name, Percent: math.Round(*l.Percent*tenth) / tenth}

		if l.ResetsAt != nil {
			t, err := time.Parse(time.RFC3339, *l.ResetsAt)
			if err != nil {
				return nil, errResetTime
			}

			w.ResetsAt = t.Unix()
		}

		out = append(out, w)
	}

	if len(out) == 0 {
		return nil, errNoWindow
	}

	return out, nil
}

// windowName is the window a limit is, "" for one the page does not read.
func windowName(l *usageLimit) string {
	switch l.Kind {
	case "session":
		return "five_hour"
	case "weekly_all":
		return "seven_day"
	case "weekly_scoped":
		if l.Scope != nil && l.Scope.Model != nil && fableModel.MatchString(l.Scope.Model.DisplayName) {
			return usage.WindowFable
		}
	}

	return ""
}
