package leader

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"patrol/internal/tracker"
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
		Steps        map[string]StepLimit
	}

	// InspectorConfig: Slots caps the reviews a rule takes; a deep pass names a review waiting for its author past
	// StaleAfter.
	InspectorConfig struct {
		Slots      int
		StaleAfter time.Duration
		Steps      map[string]StepLimit
	}

	// StepLimit is a step's own limit across the kind's items; 0: none.
	StepLimit struct {
		Parallel int `yaml:"parallel" doc:"how many of the step run at once" live:"true" zero:"no limit of its own"`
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
		Slots        *int                 `yaml:"slots"         doc:"the tasks the foreman starts on its own"`
		PartParallel *int                 `yaml:"part_parallel" doc:"the parts with a step running at once"`
		StuckAfter   *time.Duration       `yaml:"stuck_after"   doc:"how long a part may stand unchanged before it is stuck"`
		Steps        map[string]StepLimit `yaml:"steps"   doc:"each part step's own limit"`
	} `yaml:"foreman"`
	Inspector struct {
		Slots      *int                 `yaml:"slots"       doc:"the reviews a rule takes at once"`
		StaleAfter *time.Duration       `yaml:"stale_after" doc:"how long a review waits for its author before it is stale"`
		Steps      map[string]StepLimit `yaml:"steps"       doc:"each review step's own limit"`
	} `yaml:"inspector"`
}

// With applies the rows over c and validates it.
func (c *Config) With(r *Rows) error {
	set(&c.Foreman.Slots, r.Foreman.Slots)
	set(&c.Foreman.PartParallel, r.Foreman.PartParallel)
	set(&c.Foreman.StuckAfter, r.Foreman.StuckAfter)
	set(&c.Inspector.Slots, r.Inspector.Slots)
	set(&c.Inspector.StaleAfter, r.Inspector.StaleAfter)

	if r.Foreman.Steps != nil {
		c.Foreman.Steps = r.Foreman.Steps
	}

	if r.Inspector.Steps != nil {
		c.Inspector.Steps = r.Inspector.Steps
	}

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
	r.Foreman.Steps, r.Inspector.Steps = f.Steps, i.Steps

	return &r
}

func (c *Config) Validate() error {
	if c.Foreman.Slots <= 0 || c.Foreman.PartParallel <= 0 || c.Inspector.Slots <= 0 {
		return fmt.Errorf("%w: tasks.slots and part_parallel and reviews.slots must be above 0", ErrConfig)
	}

	if c.Foreman.StuckAfter <= 0 || c.Inspector.StaleAfter <= 0 {
		return fmt.Errorf("%w: tasks.stuck_after and reviews.stale_after must be above 0", ErrConfig)
	}

	if err := validSteps("tasks", c.Foreman.Steps, PartSteps()...); err != nil {
		return err
	}

	return validSteps("reviews", c.Inspector.Steps, ReviewSteps()...)
}

// PartSteps are the steps tasks.steps may limit.
func PartSteps() []string {
	return []string{tracker.StepPlan, tracker.StepCode, tracker.StepChecks, tracker.StepReview, tracker.StepTest,
		tracker.StepMake, tracker.StepDraft}
}

// ReviewSteps are the steps reviews.steps may limit.
func ReviewSteps() []string {
	return []string{tracker.StepReview, tracker.StepRefute, tracker.StepEdit, tracker.StepAnswer, tracker.StepAnswerEdit}
}

// validSteps refuses a limit no launch of the section's steps would read.
func validSteps(section string, steps map[string]StepLimit, gated ...string) error {
	for _, step := range slices.Sorted(maps.Keys(steps)) {
		if !slices.Contains(gated, step) {
			return fmt.Errorf("%w: %s.steps.%s: no limited step, one of %s", ErrConfig, section, step,
				strings.Join(gated, ", "))
		}

		if steps[step].Parallel < 0 {
			return fmt.Errorf("%w: %s.steps.%s.parallel must not be below 0", ErrConfig, section, step)
		}
	}

	return nil
}
