package web

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"patrol/internal/features"
	"patrol/internal/testkit"
	"patrol/internal/vitals"
)

type streamRecorder struct {
	mu   sync.Mutex
	body bytes.Buffer
}

func (r *streamRecorder) Header() http.Header { return http.Header{} }
func (r *streamRecorder) WriteHeader(int)     {}
func (r *streamRecorder) Flush()              {}

func (r *streamRecorder) Write(b []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	return r.body.Write(b)
}

func (r *streamRecorder) String() string {
	r.mu.Lock()
	defer r.mu.Unlock()

	return r.body.String()
}

func TestStreamMeterCountsPatch(t *testing.T) {
	t.Parallel()

	r := newHubRig(t)
	r.s.limits.StreamPing = time.Hour

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	rec := &streamRecorder{}
	done := make(chan struct{})

	go func() {
		defer close(done)

		r.s.streamTo(ctx, rec, rec, 0, []string{features.AllRoutes}, "", false)
	}()

	testkit.Eventually(t, "the board frame", func() bool { return strings.Contains(rec.String(), "data: ") })

	r.set("patched")
	r.s.Push()
	testkit.Eventually(t, "the patch frame", func() bool {
		return strings.Contains(rec.String(), "event: patch\ndata: ")
	})

	cancel()
	<-done

	got := r.s.StreamRates()
	if len(got) != 1 || got[0].Open != 0 || got[0].Bytes != int64(len(rec.String())) {
		t.Fatalf("rates = %+v, want one closed set of %d bytes", got, len(rec.String()))
	}

	first := firstWrite(rec.String())
	if got[0].Opens != 1 || got[0].FirstBytes != first || got[0].PatchedOpens != 0 {
		t.Errorf("rates = %+v, want one open with %d first bytes", got, first)
	}

	want := []vitals.KeyBytes{{Key: "state", Bytes: int64(len(`"patched"`))}}
	if !slices.Equal(got[0].Keys, want) || got[0].PatchBytes != want[0].Bytes {
		t.Errorf("keys = %+v of %d, want %+v", got[0].Keys, got[0].PatchBytes, want)
	}
}

// firstWrite is the bytes of a stream's first board frame with its snapshot event.
func firstWrite(body string) int64 {
	at := strings.Index(body, "event: snapshot\n")

	return int64(at + strings.Index(body[at:], "\n\n") + 2)
}

func TestStreamMeterCountsPatchedOpen(t *testing.T) {
	t.Parallel()

	var m streamMeter

	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	routes := []string{features.AllRoutes}
	w := &meteredWriter{ResponseWriter: &streamRecorder{}, meter: &m, routes: routes, now: func() time.Time { return now }}

	m.open(routes, false, now)

	if !w.sendBoard(w, &streamRecorder{}, boardKeys{"state": []byte(`"a"`)}, boardKeys{"state": []byte(`"b"`)}, true,
		func() string { return "x.1" }) {
		t.Fatal("the patch was not sent")
	}

	got := m.rates(now.Add(time.Minute))
	if len(got) != 1 || got[0].PatchedOpens != 1 || got[0].PatchedBytes != got[0].Bytes || got[0].Bytes == 0 ||
		got[0].FirstBytes != 0 || got[0].PerMin != 0 || got[0].PatchBytes != 0 || len(got[0].Wire) != 0 {
		t.Fatalf("rates = %+v, want one patched open apart from the boards, the rate and the patch keys", got)
	}
}

func TestStreamMeterHourWindow(t *testing.T) {
	t.Parallel()

	var m streamMeter

	start := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	at := start.Add

	m.open([]string{"a", "b"}, false, start)
	m.add([]string{"a", "b"}, false, 1000, true, start)
	m.open([]string{"b", "a"}, false, start)
	m.add([]string{"b", "a"}, false, 500, false, at(time.Minute))
	m.open([]string{"idle"}, false, start)
	m.close([]string{"idle"}, false, at(time.Minute))

	got := m.rates(at(2 * time.Minute))
	if len(got) != 2 || got[0].Bytes != 1500 || got[0].OpenS != 240 || got[0].PerMin != 125 || got[0].Open != 2 ||
		got[0].Opens != 2 || got[0].FirstBytes != 1000 {
		t.Fatalf("rates = %+v, want 500 bytes after the first board over 240 open seconds of two streams", got)
	}

	m.add([]string{"a", "b"}, false, 70, false, at(90*time.Minute))

	got = m.rates(at(90 * time.Minute))
	if len(got) != 1 || got[0].Bytes != 70 || got[0].OpenS != 2*59*60 || got[0].Opens != 0 || got[0].FirstBytes != 0 {
		t.Fatalf("rates = %+v, want only the last hour and the idle set dropped", got)
	}
}

func TestStreamMeterPatchKeys(t *testing.T) {
	t.Parallel()

	var m streamMeter

	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	routes := []string{features.AllRoutes}

	m.open(routes, false, now)
	m.patch(routes, false, boardKeys{
		leadersKey: []byte("12"), cardKey("steward", 1): []byte("123"), cardKey("foreman", 2): []byte("1234"),
		"a": []byte("12345678"), "b": []byte("1234567"), "c": []byte("123456"), "d": []byte("12345"), "e": []byte("1"),
		tasksKey: []byte("1234"), tasksKey + "/A-1/2": []byte("1234567"),
		areasKey: []byte("123"), areasKey + "/guard": []byte("1234567"),
		jobsKey: []byte("12"), jobsKey + "/mr/poll": []byte("1234567890123"),
		featuresKey: []byte("12"), featuresKey + "/mr": []byte("123456789012"),
	}, now)

	want := []vitals.KeyBytes{
		{Key: jobsKey, Bytes: 15}, {Key: featuresKey, Bytes: 14}, {Key: tasksKey, Bytes: 11},
		{Key: areasKey, Bytes: 10}, {Key: leadersKey, Bytes: 9},
	}

	got := m.rates(now)
	if len(got) != 1 || !slices.Equal(got[0].Keys, want) || got[0].PatchBytes != 86 {
		t.Fatalf("rates = %+v, want %+v of 86 bytes", got, want)
	}
}

func TestStreamMeterWireKeys(t *testing.T) {
	t.Parallel()

	var m streamMeter

	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	later := now.Add(time.Minute)
	routes := []string{features.AllRoutes}
	card := cardKey("steward", 1)

	m.open(routes, false, now)

	first := boardKeys{card: make([]byte, 1000), leadersKey: make([]byte, 900)}
	// The cap keeps the largest keys of the patch, so these small ones add up as other.
	for i := range maxWireKeys + 1 {
		first[fmt.Sprintf("%s/n%03d", featuresKey, i)] = make([]byte, 2)
	}

	m.patch(routes, false, first, now)
	m.patch(routes, false, boardKeys{card: make([]byte, 500)}, later)

	want := []vitals.WireKey{
		{Key: card, Bytes: 1500, Sends: 2},
		{Key: leadersKey, Bytes: 900, Sends: 1},
		{Key: otherWireKey, Bytes: 6, Sends: 3},
	}
	for i := range topWireKeys - len(want) {
		want = append(want, vitals.WireKey{Key: fmt.Sprintf("%s/n%03d", featuresKey, i), Bytes: 2, Sends: 1})
	}

	got := m.rates(later)
	if len(got) != 1 || !slices.Equal(got[0].Wire, want) {
		t.Fatalf("rates = %+v, want wire keys %+v", got, want)
	}
}
