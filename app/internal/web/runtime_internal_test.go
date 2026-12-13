package web

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"patrol/internal/profile"
	"patrol/internal/vitals"
)

func TestRuntimeEndpointNeedsCookie(t *testing.T) {
	t.Parallel()

	s := seeded(t)
	s.OnRuntime(func(context.Context) vitals.Reading { return vitals.Reading{Goroutines: 7, Busy: []string{"refresh"}} })

	if w := bare(t, s, http.MethodGet, "/patrol/api/runtime"); w.Code != http.StatusForbidden {
		t.Errorf("without the cookie: %d", w.Code)
	}

	w := do(t, s, http.MethodGet, "/patrol/api/runtime", defaultAddr, "", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("with the cookie: %d", w.Code)
	}

	var got vitals.Reading
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || got.Goroutines != 7 || len(got.Busy) != 1 {
		t.Errorf("reading %+v, %v", got, err)
	}

	bareSrv := seeded(t)
	if w = do(t, bareSrv, http.MethodGet, "/patrol/api/runtime", defaultAddr, "", nil); w.Code != http.StatusServiceUnavailable {
		t.Errorf("without a reader: %d", w.Code)
	}
}

func TestRuntimeJSONWriterHolds(t *testing.T) {
	t.Parallel()

	at := time.Date(2026, 11, 21, 14, 23, 0, 0, time.UTC)
	hold := vitals.Hold{Label: "tracker.Save", AgeMS: 250, At: at}

	for name, tc := range map[string]struct {
		writer []vitals.Hold
		want   string
	}{
		"list":  {[]vitals.Hold{hold}, `"writer":[{"label":"tracker.Save","age_ms":250,"at":"2026-11-21T14:23:00Z","open":false}]`},
		"empty": {[]vitals.Hold{}, `"writer":[]`},
	} {
		s := seeded(t)
		s.OnRuntime(func(context.Context) vitals.Reading { return vitals.Reading{Writer: tc.writer} })

		w := do(t, s, http.MethodGet, "/patrol/api/runtime", defaultAddr, "", nil)
		if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), tc.want) {
			t.Errorf("%s: %d %s, want %s", name, w.Code, w.Body.String(), tc.want)
		}
	}
}

const (
	oldCapture = "20261120T234900Z-slow-board"
	newCapture = "20261121T001500Z-slow-board"
)

func profilesServer(t *testing.T) *Server {
	t.Helper()

	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS("../profile/testdata")); err != nil {
		t.Fatal(err)
	}

	s := seeded(t)
	s.OnProfiles(profile.Store(dir))

	return s
}

// profilesGet reads path with the cookie, wants 200 and no-store, and decodes the body into v.
func profilesGet(t *testing.T, s *Server, path string, v any) {
	t.Helper()

	w := do(t, s, http.MethodGet, path, defaultAddr, "", nil)
	if w.Code != http.StatusOK || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("%s: %d %v", path, w.Code, w.Header())
	}

	if err := json.Unmarshal(w.Body.Bytes(), v); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
}

func TestProfilesRoutesNeedCookie(t *testing.T) {
	t.Parallel()

	if w := bare(t, profilesServer(t), http.MethodGet, "/patrol/api/profiles"); w.Code != http.StatusForbidden {
		t.Errorf("without the cookie: %d", w.Code)
	}
}

func TestProfilesRoutesList(t *testing.T) {
	t.Parallel()

	var list []profile.Entry

	profilesGet(t, profilesServer(t), "/patrol/api/profiles", &list)

	if len(list) != 2 || list[0].Name != newCapture || list[0].Reason != "slow-board" || list[0].At == "" {
		t.Errorf("list %+v", list)
	}
}

func TestProfilesRoutesOpen(t *testing.T) {
	t.Parallel()

	var o profile.Opened

	profilesGet(t, profilesServer(t), "/patrol/api/profiles/"+newCapture, &o)

	if o.Against == nil || o.Against.Name != oldCapture || o.Against.Reason != "slow-board" || len(o.Pools) == 0 || len(o.Groups) == 0 || !o.Groups[0].DBWait {
		t.Errorf("opened %+v", o)
	}
}

func TestProfilesRoutesUnknownName(t *testing.T) {
	t.Parallel()

	s := profilesServer(t)

	for _, name := range []string{"nope", "..%2Fx", "x%2Fy", newCapture + "%2F.."} {
		if w := do(t, s, http.MethodGet, "/patrol/api/profiles/"+name, defaultAddr, "", nil); w.Code != http.StatusNotFound {
			t.Errorf("open %q: %d", name, w.Code)
		}
	}
}

func TestProfilesRoutesNoDir(t *testing.T) {
	t.Parallel()

	s := seeded(t)

	for _, path := range []string{"/patrol/api/profiles", "/patrol/api/profiles/" + newCapture} {
		if w := do(t, s, http.MethodGet, path, defaultAddr, "", nil); w.Code != http.StatusServiceUnavailable {
			t.Errorf("%s without a dir: %d", path, w.Code)
		}
	}
}

func TestRuntimeHistoryEndpoint(t *testing.T) {
	t.Parallel()

	s := seeded(t)
	s.OnRuntimeHistory(func() vitals.Day {
		return vitals.Day{Points: []vitals.Point{{At: 1, Goroutines: 9}}, Starts: []int64{1}}
	})

	if w := bare(t, s, http.MethodGet, "/patrol/api/runtime/history"); w.Code != http.StatusForbidden {
		t.Errorf("without the cookie: %d", w.Code)
	}

	w := do(t, s, http.MethodGet, "/patrol/api/runtime/history", defaultAddr, "", nil)

	var got vitals.Day
	if err := json.Unmarshal(w.Body.Bytes(), &got); w.Code != http.StatusOK || err != nil || len(got.Points) != 1 || got.Points[0].Goroutines != 9 {
		t.Errorf("%d %s %v", w.Code, w.Body.String(), err)
	}

	if w = do(t, seeded(t), http.MethodGet, "/patrol/api/runtime/history", defaultAddr, "", nil); w.Code != http.StatusServiceUnavailable {
		t.Errorf("without a reader: %d", w.Code)
	}
}
