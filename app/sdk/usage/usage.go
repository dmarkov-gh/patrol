// Package usage is the usage service a feature reads Claude's token use and rate limits through.
package usage

import (
	"time"

	"patrol/internal/claude"
	"patrol/internal/usage"
)

type (
	// Usage is the token use under a folder.
	Usage = usage.Usage
	// Limits are the rate limits Claude reports.
	Limits = usage.Limits
	// Window is one rate-limit window.
	Window = usage.Window
)

// WindowFable is the weekly window only Fable sessions report; its rejection blocks Fable alone.
const WindowFable = usage.WindowFable

// Scan reads the use under dir over keep.
func Scan(dir string, now time.Time, keep time.Duration) Usage { return usage.Scan(dir, now, keep) }

// Args is the command line that asks the claude binary bin for its usage.
func Args(bin string) []string { return claude.Usage(bin) }
