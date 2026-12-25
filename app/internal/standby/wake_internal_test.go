package standby

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"patrol/internal/checks"
)

func TestWake(t *testing.T) {
	t.Parallel()

	managed := &Power{Start: []string{"up"}, Stop: []string{"down"}, StartWait: time.Minute}
	hasty := &Power{Start: []string{"up"}, Stop: []string{"down"}, StartWait: 50 * time.Millisecond}

	for _, tc := range []struct {
		name            string
		power           *Power
		on, off, up     bool
		starts          bool // the kicked power job brings both features up
		want            error
		kicked, waiting bool
	}{
		{name: "unmanaged and up", power: &Power{}, up: true},
		{name: "unmanaged and down", power: &Power{}, on: true, want: ErrDown},
		{name: "switch off and down", power: managed, starts: true, want: ErrDown},
		{name: "turned off by the user and down", power: managed, on: true, off: true, starts: true, want: ErrDown},
		{name: "turned off by the user and up", power: managed, on: true, off: true, up: true},
		{name: "the power job starts it", power: managed, on: true, starts: true, kicked: true, waiting: true},
		{name: "never comes up", power: hasty, on: true, want: ErrTimeout, kicked: true, waiting: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			dir := t.TempDir()
			s := openStore(t, dir)
			noErr(t, s.Set(t.Context(), kind, tc.on, "test"))

			raise := func() {
				for _, name := range []string{docker, kind} {
					noErr(t, os.WriteFile(filepath.Join(dir, name), nil, 0o600))
				}
			}
			if tc.up {
				raise()
			}

			c := checks.Config{}
			for _, name := range []string{docker, kind} {
				c[name] = checks.Check{Type: checks.TypeCmd, Run: []string{"test", "-e", filepath.Join(dir, name)}, Every: time.Minute}
			}

			noErr(t, c.Validate())

			units := map[string]Unit{
				docker: {Ready: []string{docker}, Power: tc.power},
				kind:   {Needs: []string{docker, "disk"}, Ready: []string{kind}, Power: tc.power},
			}
			kicked := false

			err := Wake(t.Context(), &WakeOptions{Feature: kind, Unit: func(name string) Unit { return units[name] }, Off: tc.off,
				Store: s, Registry: checks.NewRegistry(&c, dir), Kick: func() {
					kicked = true

					if tc.starts {
						raise()
					}
				}})

			if !errors.Is(err, tc.want) {
				t.Errorf("Wake: %v, want %v", err, tc.want)
			}

			if kicked != tc.kicked {
				t.Errorf("kicked %v, want %v", kicked, tc.kicked)
			}

			for _, name := range []string{docker, kind} {
				if got := !rowOf(t, s, name).WantedAt.IsZero(); got != tc.waiting {
					t.Errorf("%s wanted %v, want %v", name, got, tc.waiting)
				}
			}
		})
	}
}
