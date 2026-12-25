package repotest

import "testing"

// Contract marks a test that holds the whole repo to a rule: the quick checks run every test that calls it.
func Contract(tb testing.TB) { tb.Helper() }
