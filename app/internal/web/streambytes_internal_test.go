package web

import (
	"bytes"
	"context"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"patrol/internal/features"
	"patrol/internal/testkit"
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

		r.s.streamTo(ctx, rec, rec, 0, []string{features.AllRoutes})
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
}

func TestStreamMeterHourWindow(t *testing.T) {
	t.Parallel()

	var m streamMeter

	start := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	at := start.Add

	m.open([]string{"a", "b"}, start)
	m.add([]string{"a", "b"}, 1000, start)
	m.open([]string{"b", "a"}, start)
	m.add([]string{"b", "a"}, 500, at(time.Minute))
	m.open([]string{"idle"}, start)
	m.close([]string{"idle"}, at(time.Minute))

	got := m.rates(at(2 * time.Minute))
	if len(got) != 2 || got[0].Bytes != 1500 || got[0].OpenS != 240 || got[0].PerMin != 375 || got[0].Open != 2 {
		t.Fatalf("rates = %+v, want 1500 bytes over 240 open seconds of two streams", got)
	}

	m.add([]string{"a", "b"}, 70, at(90*time.Minute))

	got = m.rates(at(90 * time.Minute))
	if len(got) != 1 || got[0].Bytes != 70 || got[0].OpenS != 2*59*60 {
		t.Fatalf("rates = %+v, want only the last hour and the idle set dropped", got)
	}
}
