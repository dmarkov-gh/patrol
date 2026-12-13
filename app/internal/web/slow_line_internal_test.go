package web

import (
	"encoding/json"
	"fmt"
	"maps"
	"testing"
	"time"
)

func TestParseSlowLineRoundTrip(t *testing.T) {
	t.Parallel()

	var line string

	h := &hub{now: time.Now, say: func(format string, args ...any) { line = fmt.Sprintf(format, args...) }}
	h.slow(1500*time.Millisecond, []Section{
		{Name: "db wait (1 waits, all goroutines)", Took: 0},
		{Name: "db read wait (24 waits)", Took: 300 * time.Microsecond},
		{Name: "tasks.Feed mrevents", Took: 12 * time.Millisecond},
		{Name: "writer held by bus.(*pass).offer", Took: 1200 * time.Millisecond},
		{Name: "fill", Took: 2 * time.Millisecond},
		{Name: "fill", Took: 3 * time.Millisecond},
	}, boardKeys{"areas": json.RawMessage(`[1]`), "tasks": json.RawMessage(`[]`)})

	want := map[string]time.Duration{
		"db wait":                          0,
		"db read wait":                     300 * time.Microsecond,
		"tasks.Feed mrevents":              12 * time.Millisecond,
		"writer held by bus.(*pass).offer": 1200 * time.Millisecond,
		"fill":                             5 * time.Millisecond,
	}

	if got, ok := ParseSlowLine(line); !ok || !maps.Equal(got, want) {
		t.Fatalf("%q parsed to %v, %t", line, got, ok)
	}

	if got, ok := ParseSlowLine(SlowLinePrefix + "1, worst 250ms: "); !ok || len(got) != 0 {
		t.Errorf("an empty list parsed to %v, %t", got, ok)
	}

	for _, bad := range []string{
		"web: slow board: 1, worst 250ms: fill 1ms",
		SlowLinePrefix + "1, worst 250ms",
		SlowLinePrefix + "1, worst 250ms: fill 1ms, encode",
		SlowLinePrefix + "1, worst 250ms: fill soon",
	} {
		if got, ok := ParseSlowLine(bad); ok {
			t.Errorf("%q parsed to %v", bad, got)
		}
	}
}
