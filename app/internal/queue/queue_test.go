package queue_test

import (
	"errors"
	"slices"
	"testing"

	"patrol/internal/queue"
	"patrol/internal/tracker"
)

func TestDefaultValid(t *testing.T) {
	t.Parallel()

	if err := queue.Default().Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestCPUShares(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		name                          string
		parallel, checks, land, cores int
		running, most, budget         int
		wantChecks, wantStep          int
	}{
		{"a lone run", 6, 2, 1, 18, 1, 0, 0, 13, 2},
		{"a lone run, other limits", 0, 0, 0, 18, 1, 0, 0, 13, 3},
		{"half the Mac", 0, 0, 0, 18, 1, 0, 50, 9, 2},
		{"two runs", 6, 2, 1, 18, 2, 0, 0, 6, 2},
		{"two runs, other limits", 4, 6, 0, 18, 2, 0, 0, 6, 3},
		{"three runs", 0, 3, 1, 18, 3, 0, 0, 4, 3},
		{"a lone run, capped", 6, 2, 1, 18, 1, 9, 0, 9, 2},
		{"a cap above the share", 6, 2, 1, 18, 3, 9, 0, 4, 2},
		{"a cap below the share", 6, 2, 1, 18, 2, 4, 0, 4, 2},
		{"none running", 0, 3, 1, 20, 0, 0, 0, 15, 3},
		{"floor", 8, 6, 1, 8, 7, 0, 0, 2, 2},
		{"floor over the cap", 8, 6, 1, 8, 1, 1, 0, 2, 2},
		{"one core", 1, 1, 0, 1, 5, 1, 0, 2, 2},
	} {
		cfg := queue.Default()
		cfg.Parallel, cfg.Budget = c.parallel, c.budget
		cfg.Steps[tracker.StepChecks] = queue.Step{Parallel: c.checks, CPUs: c.most}
		cfg.Steps[queue.StepLand] = queue.Step{Parallel: c.land}

		if err := cfg.Validate(); err != nil {
			t.Errorf("%s: %v", c.name, err)
		}

		if got := cfg.ChecksCPUs(c.cores, c.running); got != c.wantChecks {
			t.Errorf("%s: ChecksCPUs = %d, want %d", c.name, got, c.wantChecks)
		}

		if got := cfg.StepCPUs(c.cores); got != c.wantStep {
			t.Errorf("%s: StepCPUs = %d, want %d", c.name, got, c.wantStep)
		}
	}
}

func TestLandStepConfig(t *testing.T) {
	t.Parallel()

	if got := queue.Default().StepLimit(queue.StepLand); got != 1 {
		t.Errorf("default land parallel %d, want 1", got)
	}

	for _, s := range []queue.Step{{Parallel: 0}, {Parallel: 1}, {Parallel: 1, Batch: 1}, {Parallel: 1, Batch: 4},
		{Parallel: 0, Batch: 6}} {
		c := queue.Default()
		c.Steps[queue.StepLand] = s

		if err := c.Validate(); err != nil {
			t.Errorf("land %+v: %v", s, err)
		}
	}

	for name, s := range map[string]queue.Step{
		"two":            {Parallel: 2},
		"negative":       {Parallel: -1},
		"slot false":     {Parallel: 1, Slot: new(false)},
		"slot true":      {Parallel: 1, Slot: new(true)},
		"negative batch": {Parallel: 1, Batch: -1},
		"cpus":           {Parallel: 1, CPUs: 4},
		"commands":       {Parallel: 1, Commands: 1},
		"memory":         {Parallel: 1, Memory: 4},
	} {
		c := queue.Default()
		c.Steps[queue.StepLand] = s

		if err := c.Validate(); !errors.Is(err, queue.ErrConfig) {
			t.Errorf("land %s: %v, want %v", name, err, queue.ErrConfig)
		}
	}
}

func TestLandBatch(t *testing.T) {
	t.Parallel()

	if got := queue.Default().LandBatch(); got != 4 {
		t.Errorf("default land batch %d, want 4", got)
	}

	for _, c := range []struct {
		step queue.Step
		want int
	}{
		{queue.Step{Parallel: 1}, 4},
		{queue.Step{Parallel: 1, Batch: 1}, 1},
		{queue.Step{Parallel: 1, Batch: 6}, 6},
	} {
		cfg := queue.Default()
		cfg.Steps[queue.StepLand] = c.step

		if got := cfg.LandBatch(); got != c.want {
			t.Errorf("land %+v: batch %d, want %d", c.step, got, c.want)
		}
	}
}

func TestValidateRefuses(t *testing.T) {
	t.Parallel()

	for name, edit := range map[string]func(*queue.Config){
		"no default":      func(c *queue.Config) { c.Levels[4].Default = false },
		"two defaults":    func(c *queue.Config) { c.Levels[0].Default = true },
		"a name twice":    func(c *queue.Config) { c.Levels[1].Name = "high" },
		"no name":         func(c *queue.Config) { c.Levels[2].Name = "" },
		"a bad hold":      func(c *queue.Config) { c.Levels[0].Holds = []string{"step"} },
		"a bad order":     func(c *queue.Config) { c.Order = []string{"age"} },
		"order in_work":   func(c *queue.Config) { c.Order = []string{"in_work"} },
		"a category":      func(c *queue.Config) { c.Categories = []tracker.Category{"chore"} },
		"a part step":     func(c *queue.Config) { c.Steps[tracker.StepShip] = queue.Step{} },
		"a negative step": func(c *queue.Config) { c.Steps[tracker.StepCode] = queue.Step{Parallel: -1} },
		"negative slots":  func(c *queue.Config) { c.Parallel = -1 },
		"negative pages":  func(c *queue.Config) { c.LivePages = -1 },
		"negative cpus":   func(c *queue.Config) { c.Steps[tracker.StepChecks] = queue.Step{CPUs: -1} },
		"cpus off checks": func(c *queue.Config) { c.Steps[tracker.StepCode] = queue.Step{CPUs: 4} },
		"negative commands": func(c *queue.Config) {
			c.Steps[tracker.StepChecks] = queue.Step{Commands: -1}
		},
		"commands off checks": func(c *queue.Config) { c.Steps[tracker.StepCode] = queue.Step{Commands: 1} },
		"negative memory":     func(c *queue.Config) { c.Steps[tracker.StepChecks] = queue.Step{Memory: -1} },
		"memory off checks":   func(c *queue.Config) { c.Steps[tracker.StepCode] = queue.Step{Memory: 4} },
	} {
		c := queue.Default()
		edit(c)

		if err := c.Validate(); !errors.Is(err, queue.ErrConfig) {
			t.Errorf("%s: %v, want %v", name, err, queue.ErrConfig)
		}
	}
}

func TestCompare(t *testing.T) {
	t.Parallel()

	c := queue.Default()
	list := []tracker.Item{
		{ID: 1, Category: tracker.CategoryFriction},
		{ID: 2, Category: tracker.CategoryFriction, Level: "gone"},
		{ID: 3, Category: tracker.CategoryBug},
		{ID: 4, Category: tracker.CategoryFriction, Level: "high"},
		{ID: 5, Category: tracker.CategoryFriction, State: tracker.StateWorking},
		{ID: 6, Category: tracker.CategoryKnowledge, Level: "breakage"},
	}

	slices.SortFunc(list, func(a, b tracker.Item) int { return c.Compare(&a, &b) })

	got := make([]int64, 0, len(list))
	for _, i := range list {
		got = append(got, i.ID)
	}

	// Breakage, high, then the default level: the bug, then by id, in work or not, an unknown level as the default.
	if want := []int64{6, 4, 3, 1, 2, 5}; !slices.Equal(got, want) {
		t.Errorf("order %v, want %v", got, want)
	}
}

func TestHolding(t *testing.T) {
	t.Parallel()

	c := queue.Default()
	if got := c.Holding(queue.HoldLand); !slices.Equal(got, []string{"breakage"}) {
		t.Errorf("holding land %v, want breakage", got)
	}

	if !c.Proposable("breakage") || !c.Proposable("high") {
		t.Error("a creator may propose any built-in level")
	}

	no := false
	c.Levels[0].Propose = &no

	if c.Proposable("breakage") {
		t.Error("propose: false still lets a creator propose breakage")
	}
}

func TestSlots(t *testing.T) {
	t.Parallel()

	c := queue.Default()
	if c.Slots() != 4 {
		t.Errorf("slots %d, want 4", c.Slots())
	}

	if c.TakesSlot(tracker.StepTriage) || !c.TakesSlot(tracker.StepCode) || c.StepLimit(tracker.StepChecks) != 2 ||
		c.StepLimit(tracker.StepCode) != 0 {
		t.Error("triage takes no slot, code one with no limit of its own, checks at most 2")
	}
}

func TestTakesYields(t *testing.T) {
	t.Parallel()

	c := queue.Default()
	for name, takes := range map[string]bool{"breakage": true, "next": true, "high": false, "medium": false, "normal": false,
		"gone": false, "": false} {
		if c.Takes(name) != takes || c.Yields(name) == takes {
			t.Errorf("%q: takes %v, yields %v; want takes %v and yields the opposite", name, c.Takes(name), c.Yields(name), takes)
		}
	}

	if bare := (&queue.Config{}); bare.Takes("x") || !bare.Yields("x") {
		t.Error("with no levels an issue yields and does not take")
	}

	no := false

	for name, edit := range map[string]func(*queue.Config){
		"takes and yields": func(c *queue.Config) { c.Levels[2].Takes = true },
		"slotless code":    func(c *queue.Config) { c.Steps[tracker.StepCode] = queue.Step{Slot: &no} },
	} {
		c := queue.Default()
		edit(c)

		if err := c.Validate(); !errors.Is(err, queue.ErrConfig) {
			t.Errorf("%s: %v, want %v", name, err, queue.ErrConfig)
		}
	}
}
