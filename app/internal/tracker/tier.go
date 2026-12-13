package tracker

import (
	"cmp"
	"fmt"
	"slices"
)

const (
	ModelHaiku = "haiku"
	ModelFable = "fable"
)

// models and efforts are the bound ladders, lowest first.
var (
	models  = []string{ModelHaiku, ReviewSonnet, ReviewOpus, ModelFable} //nolint:gochecknoglobals // read-only order
	efforts = []string{"low", "medium", "high", "xhigh", "max"}          //nolint:gochecknoglobals // read-only order

	modelRank  = rank(models...)  //nolint:gochecknoglobals // read-only order
	effortRank = rank(efforts...) //nolint:gochecknoglobals // read-only order
)

func Models() []string { return slices.Clone(models) }

func EffortLevels() []string { return slices.Clone(efforts) }

// Tier is a model and an effort.
type Tier struct {
	Model  string `json:"model,omitempty" yaml:"model"`
	Effort string `json:"effort,omitempty" yaml:"effort"`
}

func (t Tier) String() string {
	if t.Effort == "" {
		return t.Model
	}

	return t.Model + "/" + t.Effort
}

// Bound is the least and the most a staffed role runs at; an empty field leaves that side open.
type Bound struct {
	Floor   Tier `json:"floor"`
	Ceiling Tier `json:"ceiling"`
}

// Bounds are by role: architect, coder, reviewer.
type Bounds map[string]Bound

// Check says what is wrong with a bound: a value off the ladder, or a floor above its ceiling.
func (b Bound) Check() error {
	for _, c := range []struct {
		rank   map[string]int
		lo, hi string
	}{{modelRank, b.Floor.Model, b.Ceiling.Model}, {effortRank, b.Floor.Effort, b.Ceiling.Effort}} {
		for _, v := range []string{c.lo, c.hi} {
			if _, ok := c.rank[v]; v != "" && !ok {
				return fmt.Errorf("%w: %q is not one of the bound levels", ErrInvalid, v)
			}
		}

		if c.lo != "" && c.hi != "" && c.rank[c.lo] > c.rank[c.hi] {
			return fmt.Errorf("%w: floor %s is above ceiling %s", ErrInvalid, c.lo, c.hi)
		}
	}

	return nil
}

// Holds tells whether t is within the bound; a value off the ladder is not bounded.
func (b Bound) Holds(t Tier) bool {
	return clamp(modelRank, t.Model, b.Floor.Model, b.Ceiling.Model) == t.Model &&
		clamp(effortRank, t.Effort, b.Floor.Effort, b.Ceiling.Effort) == t.Effort
}

// Clamp is t with each side set within the bound.
func (b Bound) Clamp(t Tier) Tier {
	return Tier{
		Model:  clamp(modelRank, t.Model, b.Floor.Model, b.Ceiling.Model),
		Effort: clamp(effortRank, t.Effort, b.Floor.Effort, b.Ceiling.Effort),
	}
}

func clamp(r map[string]int, v, lo, hi string) string {
	if _, ok := r[v]; !ok {
		return v
	}

	if _, ok := r[lo]; ok && r[v] < r[lo] {
		return lo
	}

	if _, ok := r[hi]; ok && r[v] > r[hi] {
		return hi
	}

	return v
}

// model is the asked model when it is on the ladder, else def, within the role's bound.
func (b Bounds) model(role, def, asked string) string {
	if _, ok := modelRank[asked]; ok {
		def = asked
	}

	bd := b[role]

	return clamp(modelRank, def, bd.Floor.Model, bd.Ceiling.Model)
}

// effort is the asked effort within the role's bound, "" for the agent's configured one.
func (b Bounds) effort(role, asked string) string {
	if _, ok := effortRank[asked]; !ok {
		return ""
	}

	bd := b[role]

	return clamp(effortRank, asked, bd.Floor.Effort, bd.Ceiling.Effort)
}

func (b Bound) String() string {
	return fmt.Sprintf("%s–%s at %s–%s", cmp.Or(b.Floor.Model, "any"), cmp.Or(b.Ceiling.Model, "any"),
		cmp.Or(b.Floor.Effort, "any"), cmp.Or(b.Ceiling.Effort, "any"))
}
