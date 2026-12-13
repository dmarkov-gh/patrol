package leader

import (
	"errors"
	"fmt"
	"time"
)

type (
	// Config is the leaders' settings.
	Config struct {
		Foreman   ForemanConfig
		Inspector InspectorConfig
	}

	// ForemanConfig: Slots caps the active unheld tasks it starts on its own, PartParallel the parts with a step
	// running; a deep pass names an open part unchanged for StuckAfter.
	ForemanConfig struct {
		Slots        int
		PartParallel int
		StuckAfter   time.Duration
	}

	// InspectorConfig: Slots caps the reviews a rule takes; a deep pass names a review waiting for its author past
	// StaleAfter.
	InspectorConfig struct {
		Slots      int
		StaleAfter time.Duration
	}
)

var ErrConfig = errors.New("leaders config")

// DefaultConfig is what the leaders' rows apply over.
//
//nolint:mnd // the settings' defaults
func DefaultConfig() *Config {
	const day = 24 * time.Hour

	return &Config{
		Foreman:   ForemanConfig{Slots: 4, PartParallel: 6, StuckAfter: 6 * time.Hour},
		Inspector: InspectorConfig{Slots: 2, StaleAfter: 3 * day},
	}
}

// Rows are the leaders' limits as the sections tasks and reviews write them.
type Rows struct {
	Foreman struct {
		Slots        *int           `yaml:"slots"         doc:"the tasks the foreman starts on its own"`
		PartParallel *int           `yaml:"part_parallel" doc:"the parts with a step running at once"`
		StuckAfter   *time.Duration `yaml:"stuck_after"   doc:"how long a part may stand unchanged before it is stuck"`
	} `yaml:"foreman"`
	Inspector struct {
		Slots      *int           `yaml:"slots"       doc:"the reviews a rule takes at once"`
		StaleAfter *time.Duration `yaml:"stale_after" doc:"how long a review waits for its author before it is stale"`
	} `yaml:"inspector"`
}

// With applies the rows over c and validates it.
func (c *Config) With(r *Rows) error {
	set(&c.Foreman.Slots, r.Foreman.Slots)
	set(&c.Foreman.PartParallel, r.Foreman.PartParallel)
	set(&c.Foreman.StuckAfter, r.Foreman.StuckAfter)
	set(&c.Inspector.Slots, r.Inspector.Slots)
	set(&c.Inspector.StaleAfter, r.Inspector.StaleAfter)

	return c.Validate()
}

func set[T any](dst, v *T) {
	if v != nil {
		*dst = *v
	}
}

// Rows are the limits as they stand.
func (c *Config) Rows() *Rows {
	var r Rows

	f, i := c.Foreman, c.Inspector
	r.Foreman.Slots, r.Foreman.PartParallel, r.Foreman.StuckAfter = &f.Slots, &f.PartParallel, &f.StuckAfter
	r.Inspector.Slots, r.Inspector.StaleAfter = &i.Slots, &i.StaleAfter

	return &r
}

func (c *Config) Validate() error {
	if c.Foreman.Slots <= 0 || c.Foreman.PartParallel <= 0 || c.Inspector.Slots <= 0 {
		return fmt.Errorf("%w: tasks.slots and part_parallel and reviews.slots must be above 0", ErrConfig)
	}

	if c.Foreman.StuckAfter <= 0 || c.Inspector.StaleAfter <= 0 {
		return fmt.Errorf("%w: tasks.stuck_after and reviews.stale_after must be above 0", ErrConfig)
	}

	return nil
}
