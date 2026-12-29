// Package queue is the issues section's levels: the order every issue queue follows and what each level lets an issue do.
package queue

import (
	"cmp"
	"errors"
	"fmt"
	"slices"

	"patrol/internal/tracker"
)

// What a level's holds bar for every other issue while one of its issues is open.
const (
	HoldTake = "take"
	HoldLand = "land"
)

// The keys of Order.
const (
	OrderCategory = "category"
	OrderID       = "id"
)

// StepLand keys the land ticket holder's checks run outside the shared slots, within checks.parallel; no flow step.
const StepLand = "land"

// ErrConfig is an issues section patrol refuses.
var ErrConfig = errors.New("issues config")

// The built-in slots: Parallel's, and a gated step's own.
const (
	defaultParallel     = 4
	defaultStepParallel = 2
)

// defaultLandBatch is how many ready issues one checks run lands together.
const defaultLandBatch = 4

// minCPUs is the least share of cores a heavy command gets.
const minCPUs = 2

// defaultBudget is the percent of the Mac's cores the issues' commands share.
const (
	defaultBudget = 75
	percent       = 100
)

const defaultLivePages = 2

type (
	// Config is the issues section: the slots, the steps' limits, and the queue order, Levels highest first, then Order.
	Config struct {
		Parallel   int                `yaml:"parallel" doc:"the shared slots the issues' steps take; 0 takes 4" live:"true"`
		Budget     int                `yaml:"budget,omitempty" doc:"percent of the Mac's cores checks commands and step sessions share; 0: 75"`
		Steps      map[string]Step    `yaml:"steps"      doc:"each step's limits, else none; land: ticket holder's checks, in checks.parallel"`
		Levels     []Level            `yaml:"levels"     doc:"the levels, highest first; for a slot, in work goes first unless takes or Start"`
		Order      []string           `yaml:"order"      doc:"what orders the issues of one level: category, id"`
		Categories []tracker.Category `yaml:"categories" doc:"the category order the category key follows"`
		LivePages  int                `yaml:"live_pages" doc:"live pages up at once; past it the idlest stops" live:"true" zero:"no live pages"`
	}

	// Step is one step's limits.
	Step struct {
		Slot     *bool `yaml:"slot,omitempty"     doc:"false: the step takes no shared slot"`
		Parallel int   `yaml:"parallel,omitempty" doc:"most of the step at once, 0 no cap; land: 1, 0 off" live:"true" zero:"no limit of its own"`
		Batch    int   `yaml:"batch,omitempty"    doc:"land only: most one run lands, 1 off"`
		CPUs     int   `yaml:"cpus,omitempty" doc:"checks only: the most cores one run's command takes; 0: no cap" live:"true" zero:"no limit"`
		Commands int   `yaml:"commands,omitempty" doc:"checks only: check commands patrol runs at once; 0: no limit" live:"true" zero:"no limit"`
		Memory   int   `yaml:"memory,omitempty" doc:"checks only: soft GiB one check command keeps to; 0: no limit" live:"true" zero:"no limit"`
	}

	// Level is one level: Holds bars the others while one of its issues is open.
	Level struct {
		Name    string   `yaml:"name"              doc:"the level's name"`
		Takes   bool     `yaml:"takes,omitempty"   doc:"its issue waiting for a slot gets the last taken yielder's between its steps"`
		Yields  bool     `yaml:"yields,omitempty"  doc:"its issue gives its slot between steps to a waiting taker; else it keeps it to land"`
		Holds   []string `yaml:"holds,omitempty"   doc:"while one of its issues is open, the others are not taken or do not land"`
		Reload  bool     `yaml:"reload,omitempty"  doc:"patrol reloads right after its land; it stays landed until patrol runs its commit"`
		Propose *bool    `yaml:"propose,omitempty" doc:"false: a creator may not propose it, only the user and the steward set it"`
		Default bool     `yaml:"default,omitempty"    doc:"the level of an issue nobody set one for"`
	}
)

// Default is the built-in issues section.
func Default() *Config {
	no := false

	return &Config{
		Steps: map[string]Step{
			tracker.StepTriage: {Slot: &no, Parallel: 1},
			tracker.StepGroom:  {Slot: &no, Parallel: defaultStepParallel},
			tracker.StepMockup: {Parallel: defaultStepParallel},
			tracker.StepChecks: {Parallel: defaultStepParallel},
			tracker.StepDesign: {Parallel: defaultStepParallel},
			tracker.StepMake:   {Parallel: defaultStepParallel},
			StepLand:           {Parallel: 1},
		},
		Levels: []Level{
			{Name: "breakage", Takes: true, Holds: []string{HoldTake, HoldLand}, Reload: true},
			{Name: "next", Takes: true},
			{Name: "high", Yields: true},
			{Name: "medium", Yields: true},
			{Name: "normal", Yields: true, Default: true},
		},
		Order: []string{OrderCategory, OrderID},
		Categories: []tracker.Category{tracker.CategorySecurity, tracker.CategoryBug, tracker.CategoryPermission,
			tracker.CategoryFriction, tracker.CategoryKnowledge},
		LivePages: defaultLivePages,
	}
}

// Validate refuses a bad level (no name, a name twice, not one default, takes and yields), hold, order key or category.
func (c *Config) Validate() error {
	if err := c.checkLevels(); err != nil {
		return err
	}

	if err := c.checkSlots(); err != nil {
		return err
	}

	if c.Budget < 0 || c.Budget > percent {
		return fmt.Errorf("%w: budget %d is not a percent from 0 to 100", ErrConfig, c.Budget)
	}

	if c.LivePages < 0 {
		return fmt.Errorf("%w: live_pages %d is negative", ErrConfig, c.LivePages)
	}

	for _, o := range c.Order {
		if !slices.Contains([]string{OrderCategory, OrderID}, o) {
			return fmt.Errorf("%w: order %q is not category or id", ErrConfig, o)
		}
	}

	for _, cat := range c.Categories {
		if !slices.Contains(tracker.Categories(), cat) {
			return fmt.Errorf("%w: category %q", ErrConfig, cat)
		}
	}

	return nil
}

// WithLive is a copy of c with the live keys, those tagged live, as disk has them; c stays as it is.
func (c *Config) WithLive(disk *Config) *Config {
	out := *c
	out.Parallel, out.LivePages = disk.Parallel, disk.LivePages
	out.Steps = make(map[string]Step, len(disk.Steps))

	for name, s := range disk.Steps {
		s.Slot, s.Batch = c.Steps[name].Slot, c.Steps[name].Batch
		out.Steps[name] = s
	}

	for name, s := range c.Steps {
		if _, ok := disk.Steps[name]; !ok && (s.Slot != nil || s.Batch != 0) {
			out.Steps[name] = Step{Slot: s.Slot, Batch: s.Batch}
		}
	}

	return &out
}

// IssueSteps are the steps an issue's flow runs, the keys of Steps.
func IssueSteps() []string {
	return []string{tracker.StepTriage, tracker.StepGroom, tracker.StepPlan, tracker.StepMockup, tracker.StepCode,
		tracker.StepChecks, tracker.StepReview, tracker.StepDesign, tracker.StepMake}
}

func btoi(b bool) int {
	if b {
		return 1
	}

	return 0
}

// SettingEntries are the step limits an agent may recommend a value of.
func (*Config) SettingEntries() []string {
	var out []string

	for _, s := range IssueSteps() {
		out = append(out, "steps."+s+".parallel")
	}

	return append(out, "steps."+StepLand+".parallel", "steps."+tracker.StepTriage+".slot",
		"steps."+tracker.StepGroom+".slot", "steps."+StepLand+".batch", "steps."+tracker.StepChecks+".cpus",
		"steps."+tracker.StepChecks+".commands", "steps."+tracker.StepChecks+".memory")
}

// SettingZeros are the keys whose 0 means other than their field's zero tag says.
func (*Config) SettingZeros() map[string]string {
	return map[string]string{"steps." + StepLand + ".parallel": "off"}
}

// BudgetPercent is the budget in effect.
func (c *Config) BudgetPercent() int { return cmp.Or(c.Budget, defaultBudget) }

// Slots is the number of shared slots.
func (c *Config) Slots() int { return cmp.Or(c.Parallel, defaultParallel) }

// ChecksCPUs is a checks run's share of the budget's cores, split between the running checks runs, at most the checks
// step's cpus.
func (c *Config) ChecksCPUs(cores, running int) int {
	share := c.budgetCores(cores) / max(running, 1)
	if most := c.Steps[tracker.StepChecks].CPUs; most > 0 {
		share = min(share, most)
	}

	return max(minCPUs, share)
}

// CommandLimit is the checks step's commands, 0 for no limit.
func (c *Config) CommandLimit() int { return c.Steps[tracker.StepChecks].Commands }

// MemoryLimit is the checks step's memory in GiB, 0 for no limit.
func (c *Config) MemoryLimit() int { return c.Steps[tracker.StepChecks].Memory }

// StepCPUs is the share of the budget's cores, split between the shared slots, of a step session and of main's warm UI
// commands.
func (c *Config) StepCPUs(cores int) int { return max(minCPUs, c.budgetCores(cores)/c.Slots()) }

// TakesSlot says the step takes a shared slot.
func (c *Config) TakesSlot(step string) bool {
	s := c.Steps[step].Slot

	return s == nil || *s
}

// StepLimit is how many of the step may run at once, 0 for no limit of its own; for StepLand, 0 is off.
func (c *Config) StepLimit(step string) int { return c.Steps[step].Parallel }

// Takes says an issue of level name waiting for a slot takes a yielder's between its steps.
func (c *Config) Takes(name string) bool { return c.Of(name).Takes }

// Yields says an issue of level name gives its slot between steps to a waiting taker.
func (c *Config) Yields(name string) bool { return c.Of(name).Yields }

// LandBatch is the most ready issues one checks run on a batch from main lands together; 1 is off.
func (c *Config) LandBatch() int { return cmp.Or(c.Steps[StepLand].Batch, defaultLandBatch) }

// Names are the level names, highest first.
func (c *Config) Names() []string {
	out := make([]string, len(c.Levels))
	for k := range c.Levels {
		out[k] = c.Levels[k].Name
	}

	return out
}

// Known says name is a level of c.
func (c *Config) Known(name string) bool { return slices.Contains(c.Names(), name) }

// Of is the level of an issue whose level is name: the default one for "" or a name c lacks.
func (c *Config) Of(name string) Level {
	if k := c.rank(name); k >= 0 {
		return c.Levels[k]
	}

	return Level{Name: name, Default: true, Yields: true}
}

// Rank is the place of name's level, 0 the highest.
func (c *Config) Rank(name string) int { return max(c.rank(name), 0) }

// Holding are the levels whose holds bar the others' hold h.
func (c *Config) Holding(h string) []string {
	var out []string

	for k := range c.Levels {
		if slices.Contains(c.Levels[k].Holds, h) {
			out = append(out, c.Levels[k].Name)
		}
	}

	return out
}

// Proposable says a creator may propose name.
func (c *Config) Proposable(name string) bool {
	l := c.Of(name)

	return l.Propose == nil || *l.Propose
}

// Compare orders two issues of a queue: the higher level first, then Order.
func (c *Config) Compare(a, b *tracker.Item) int {
	if n := cmp.Compare(c.Rank(a.Level), c.Rank(b.Level)); n != 0 {
		return n
	}

	for _, o := range c.Order {
		var n int

		switch o {
		case OrderCategory:
			n = cmp.Compare(c.categoryRank(a.Category), c.categoryRank(b.Category))
		case OrderID:
			n = cmp.Compare(a.ID, b.ID)
		}

		if n != 0 {
			return n
		}
	}

	return cmp.Compare(a.ID, b.ID)
}

func (c *Config) categoryRank(cat tracker.Category) int {
	if k := slices.Index(c.Categories, cat); k >= 0 {
		return k
	}

	return len(c.Categories)
}

func (c *Config) rank(name string) int {
	if k := slices.IndexFunc(c.Levels, func(l Level) bool { return l.Name == name }); k >= 0 {
		return k
	}

	return slices.IndexFunc(c.Levels, func(l Level) bool { return l.Default })
}

func (c *Config) checkLevels() error {
	defaults := 0

	for k := range c.Levels {
		l := &c.Levels[k]

		switch {
		case l.Name == "":
			return fmt.Errorf("%w: levels[%d] has no name", ErrConfig, k)
		case slices.ContainsFunc(c.Levels[:k], func(o Level) bool { return o.Name == l.Name }):
			return fmt.Errorf("%w: level %q twice", ErrConfig, l.Name)
		case l.Takes && l.Yields:
			return fmt.Errorf("%w: level %s both takes and yields", ErrConfig, l.Name)
		}

		for _, h := range l.Holds {
			if h != HoldTake && h != HoldLand {
				return fmt.Errorf("%w: level %s: hold %q is not take or land", ErrConfig, l.Name, h)
			}
		}

		defaults += btoi(l.Default)
	}

	if defaults != 1 {
		return fmt.Errorf("%w: %d levels are default, one must be", ErrConfig, defaults)
	}

	return nil
}

func (c *Config) checkSlots() error {
	if c.Parallel < 0 {
		return fmt.Errorf("%w: parallel %d may not be negative", ErrConfig, c.Parallel)
	}

	for name, s := range c.Steps {
		if err := checkStep(name, &s); err != nil {
			return err
		}
	}

	return nil
}

func checkStep(name string, s *Step) error {
	switch {
	case name == StepLand:
		return checkLandStep(s)
	case !slices.Contains(IssueSteps(), name):
		return fmt.Errorf("%w: steps.%s is not an issue step: %v", ErrConfig, name, IssueSteps())
	case s.Parallel < 0 || s.Batch != 0:
		return fmt.Errorf("%w: steps.%s: parallel may not be negative, and only land takes batch", ErrConfig, name)
	case s.Slot != nil && !*s.Slot && name != tracker.StepTriage && name != tracker.StepGroom:
		return fmt.Errorf("%w: steps.%s: slot: false is valid only for triage and groom", ErrConfig, name)
	}

	return checkStepCap(name, s)
}

func checkStepCap(name string, s *Step) error {
	if min(s.CPUs, s.Commands, s.Memory) < 0 ||
		(s.CPUs != 0 || s.Commands != 0 || s.Memory != 0) && name != tracker.StepChecks {
		return fmt.Errorf("%w: steps.%s: cpus, commands and memory are 0 or more, and only checks takes them",
			ErrConfig, name)
	}

	return nil
}

func checkLandStep(s *Step) error {
	if s.Parallel < 0 || s.Parallel > 1 || s.Slot != nil || s.Batch < 0 || s.CPUs != 0 || s.Commands != 0 || s.Memory != 0 {
		return fmt.Errorf("%w: steps.%s takes parallel 0 or 1, batch 0 or more and no other key", ErrConfig, StepLand)
	}

	return nil
}

// budgetCores is the budget's part of cores.
func (c *Config) budgetCores(cores int) int { return cores * c.BudgetPercent() / percent }
