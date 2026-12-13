package patrol

import (
	"testing"
	"time"
)

func TestSamplerUptimeCountsFromRunStart(t *testing.T) {
	t.Parallel()

	p := &Patrol{manifest: testManifest(), cfg: &Config{Tuning: *DefaultTuning()}, started: time.Now().Add(-3 * time.Hour)}

	r := p.sampler().Read()
	if r.UptimeS < 3*3600 || r.UptimeS > 3*3600+60 {
		t.Fatalf("uptime %ds, want about 3h from the start of Run", r.UptimeS)
	}

	if r.AllocRate <= 0 || r.AllocRate > 1<<40 {
		t.Fatalf("first alloc rate %v B/s, want the mean over the 3h", r.AllocRate)
	}
}
