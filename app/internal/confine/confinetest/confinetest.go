// Package confinetest lets tests run commands in the real sandbox.
package confinetest

import (
	"runtime"
	"testing"

	"patrol/internal/proc"
)

// Need skips tb off macOS and, with inSession, in a patrol session, whose own sandbox takes no second one; anywhere else
// a sandbox that does not apply fails it.
func Need(tb testing.TB, inSession bool) {
	tb.Helper()

	if runtime.GOOS != "darwin" {
		tb.Skip("sandbox-exec is macOS only")
	}

	_, err := proc.Output(tb.Context(), "/usr/bin/sandbox-exec", "-p", "(version 1)(allow default)", "/usr/bin/true")

	switch {
	case err == nil:
	case inSession:
		tb.Skipf("a session's sandbox takes no second one: %v", err)
	default:
		tb.Fatal(err)
	}
}
