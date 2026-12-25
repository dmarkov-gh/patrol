package machine

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"patrol/internal/paths"
	"patrol/internal/store/storetest"
	"patrol/sdk"
	"patrol/sdk/machine"
	"patrol/sdk/sdktest"
)

func TestTemperaturePin(t *testing.T) {
	t.Parallel()

	fans := []machine.Fan{{Name: "fan0", RPM: 1200}}

	for _, tc := range []struct {
		name string
		age  time.Duration
		host *machine.Host
		// tone and word are the sidebar row's.
		tone, word string
		fans       bool
	}{
		{"below", 0, &machine.Host{CPUTemp: 67, Fans: fans}, sdk.ToneIdle, "67°C", true},
		{"near", 0, &machine.Host{CPUTemp: 85}, sdk.ToneWork, "85°C", false},
		{"at the limit", 0, &machine.Host{CPUTemp: 95}, sdk.ToneWork, "95°C", false},
		{"above", 0, &machine.Host{CPUTemp: 96}, sdk.ToneFail, "96°C", false},
		{"hot under a cool average", 0, &machine.Host{CPUTemp: 70, CPUMax: 99}, sdk.ToneFail, "99°C", false},
		{"near under a cool average", 0, &machine.Host{CPUTemp: 60, CPUMax: 85}, sdk.ToneWork, "85°C", false},
		{"old", machine.StaleAfter, &machine.Host{CPUTemp: 96, Fans: fans}, sdk.ToneIdle, "no reading", false},
		{"no host", 0, nil, sdk.ToneIdle, "no reading", false},
		{"no sample", -1, nil, sdk.ToneIdle, "no reading", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			db, err := storetest.Open(t, &paths.Paths{DB: filepath.Join(t.TempDir(), "patrol.db")})
			if err != nil {
				t.Fatal(err)
			}

			if tc.age >= 0 {
				repo := machine.NewRepository(sdktest.OwnStore("machine", db).Write())
				if err = repo.Insert(t.Context(), &machine.Sample{At: time.Now().Add(-tc.age), Host: tc.host}); err != nil {
					t.Fatal(err)
				}
			}

			body, err := New(newHost(t, db), testLimits(), Deps{}).Module().Pins[0].Build(t.Context(), Name)
			if err != nil {
				t.Fatal(err)
			}

			entry, ok := body.Entry(pinTemperature)
			if !ok || entry.Word == nil || entry.Word.Text != tc.word || entry.Tone != tc.tone || entry.Text != pinTitle {
				t.Errorf("sidebar entry = %+v, word %+v, want %s %q", entry, entry.Word, tc.tone, tc.word)
			}

			wantParts(t, body.Parts, tc.word == "no reading", tc.fans)

			average := tc.host != nil && tc.host.CPUMax > 0
			if got := strings.Contains(partTexts(body.Parts), "average"); got != average {
				t.Errorf("average line drawn: %v, want %v", got, average)
			}
		})
	}
}

// wantParts fails on a number in a stale pin, a face too short for 4x2 or a fan line that should not be.
func wantParts(t *testing.T, parts []sdk.PinPart, stale, fans bool) {
	t.Helper()

	face := 0

	for i := range parts {
		p := &parts[i]
		if !p.Peek && (len(p.At) == 0 || slices.Contains(p.At, size4x2)) {
			face++
		}

		if stale && (p.Kind == "count" || p.Kind == "meter") {
			t.Errorf("a stale pin draws %s", p.Kind)
		}
	}

	if face < 2 {
		t.Errorf("%d lines at 4x2, the size needs 2", face)
	}

	if texts := partTexts(parts); strings.Contains(texts, "rpm") != fans {
		t.Errorf("fan line drawn: %v, want %v in %q", !fans, fans, texts)
	}
}

// partTexts are the parts' texts, one per line.
func partTexts(parts []sdk.PinPart) string {
	var b strings.Builder

	for i := range parts {
		for _, s := range parts[i].Spans {
			b.WriteString(s.Text + "\n")
		}
	}

	return b.String()
}

func TestTemperaturePinExpires(t *testing.T) {
	t.Parallel()

	db, err := storetest.Open(t, &paths.Paths{DB: filepath.Join(t.TempDir(), "patrol.db")})
	if err != nil {
		t.Fatal(err)
	}

	synctest.Test(t, func(t *testing.T) {
		repo := machine.NewRepository(sdktest.OwnStore("machine", db).Write())
		if err := repo.Insert(t.Context(), &machine.Sample{At: time.Now(), Host: calm()}); err != nil {
			t.Fatal(err)
		}

		h := newHost(t, db)
		if _, err := New(h, testLimits(), Deps{}).Module().Pins[0].Build(t.Context(), Name); err != nil {
			t.Fatal(err)
		}

		time.Sleep(machine.StaleAfter)
		synctest.Wait()

		if !slices.Equal(h.pushed, []string{sdk.KeyPins, sdk.KeyPinCatalog}) {
			t.Errorf("pushed %v once the reading aged out, want the pin keys", h.pushed)
		}
	})
}
