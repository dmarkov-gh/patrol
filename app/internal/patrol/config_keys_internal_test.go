package patrol

import (
	"errors"
	"strings"
	"testing"
	"time"
)

// keepKeys are the store, machine, usage, sessions and profile keys of c in one comparable value.
type keepKeys struct {
	diskSample, machineSample, statusline, launchRow time.Duration
	vacuum                                           float64
	looseMax                                         int64
	backups, probeAttempts                           int
	macmon, probe, profileSpan, profileGap, command  time.Duration
}

func TestStoreMachineUsageKeysDefault(t *testing.T) {
	t.Parallel()

	c := NewConfig(testManifest())
	got := keepKeys{c.DiskSampleKeep, c.MachineSampleKeep, c.StatuslineKeep, c.LaunchRowKeep, c.VacuumFree, c.WorkLooseMax,
		c.BackupKeep, c.UsageProbeAttempts, c.MacmonTimeout, c.UsageProbeTimeout, c.ProfileSpan, c.ProfileGap, c.ProfileCommandSpan}
	want := keepKeys{90 * 24 * time.Hour, 7 * 24 * time.Hour, 7 * 24 * time.Hour, 365 * 24 * time.Hour, 0.2, 10 << 10,
		3, 3, 5 * time.Second, 40 * time.Second, 5 * time.Second, 5 * time.Minute, time.Minute}

	if got != want {
		t.Fatalf("defaults %+v, want %+v", got, want)
	}
}

func TestStoreMachineUsageKeysAreRequired(t *testing.T) {
	t.Parallel()

	for name, zero := range map[string]func(*Config){
		"store.disk_sample_keep":      func(c *Config) { c.DiskSampleKeep = 0 },
		"store.backup_keep":           func(c *Config) { c.BackupKeep = 0 },
		"store.work_loose_max":        func(c *Config) { c.WorkLooseMax = 0 },
		"machine.machine_sample_keep": func(c *Config) { c.MachineSampleKeep = 0 },
		"machine.macmon_timeout":      func(c *Config) { c.MacmonTimeout = 0 },
		"usage.usage_probe_timeout":   func(c *Config) { c.UsageProbeTimeout = 0 },
		"usage.usage_probe_attempts":  func(c *Config) { c.UsageProbeAttempts = 0 },
		"sessions.statusline_keep":    func(c *Config) { c.StatuslineKeep = 0 },
		"sessions.launch_row_keep":    func(c *Config) { c.LaunchRowKeep = 0 },
		"app.profile_span":            func(c *Config) { c.ProfileSpan = 0 },
		"app.profile_gap":             func(c *Config) { c.ProfileGap = 0 },
		"app.profile_command_span":    func(c *Config) { c.ProfileCommandSpan = 0 },
	} {
		c := NewConfig(testManifest())
		zero(c)

		if err := c.validateWaits(); !errors.Is(err, ErrConfig) || !strings.Contains(err.Error(), name) {
			t.Errorf("%s 0: %v, want a config error naming it", name, err)
		}
	}
}

func TestVacuumShareIsAFraction(t *testing.T) {
	t.Parallel()

	for _, share := range []float64{0, 1, 1.5} {
		c := NewConfig(testManifest())
		c.VacuumFree = share

		if err := c.validateStoreKeys(); !errors.Is(err, ErrConfig) {
			t.Errorf("vacuum_free %g: %v, want a config error", share, err)
		}
	}
}
