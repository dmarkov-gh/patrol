package tracker

import (
	"bytes"
	"encoding/json"
)

// Store inputs and results that the page never receives; tygo skips this file.

// partSpecJSON has PartSpec's fields and no methods, so a decode through it stays strict.
type partSpecJSON PartSpec

// partSpecWire is PartSpec as stored: a spec from before the rename names its test checks dev_env.
type partSpecWire struct {
	partSpecJSON

	DevEnv []string `json:"dev_env,omitempty"`
}

func (w *partSpecWire) spec() PartSpec {
	p := PartSpec(w.partSpecJSON)
	if p.Test == nil {
		p.Test = w.DevEnv
	}

	return p
}

// UnmarshalJSON also reads a stored dev_env; test wins when both are present.
func (p *PartSpec) UnmarshalJSON(b []byte) error {
	var w partSpecWire
	if err := json.Unmarshal(b, &w); err != nil {
		return err //nolint:wrapcheck // the decoder's own error
	}

	*p = w.spec()

	return nil
}

// DecodeDesignParts reads {"parts": [spec…]}, refusing any other field, a stored dev_env in a part accepted.
func DecodeDesignParts(data []byte) ([]PartSpec, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()

	var d struct {
		Parts []partSpecWire `json:"parts"`
	}

	if err := dec.Decode(&d); err != nil {
		return nil, err //nolint:wrapcheck // the decoder's own error
	}

	out := make([]PartSpec, len(d.Parts))
	for i := range d.Parts {
		out[i] = d.Parts[i].spec()
	}

	return out, nil
}

// shapeJSON has Shape's fields and no methods.
type shapeJSON Shape

// UnmarshalJSON also reads a stored dev_env.
func (s *Shape) UnmarshalJSON(b []byte) error {
	var w struct {
		shapeJSON

		DevEnv bool `json:"dev_env"`
	}

	if err := json.Unmarshal(b, &w); err != nil {
		return err //nolint:wrapcheck // the decoder's own error
	}

	*s = Shape(w.shapeJSON)
	s.Test = s.Test || w.DevEnv

	return nil
}

// NewItem is what filing takes; Kind defaults to issue.
type NewItem struct {
	Kind                            Kind
	Category                        Category
	Origin, Title, Body, Transcript string
	Task, Name, Repo, Branch        string
	Parent                          int64
	FiledBy                         int64 // the issue whose step files this one, with FiledStep that step
	FiledStep                       string
	PlanRef                         string  // the plan item the issue files, `<slug> N`; unique per origin
	Deps                            []int64 // the deps Filed reports
	Siblings                        []int   `json:"-"` // Split only: 1-based positions of earlier parts this one waits on
	Blocks                          []int64 `json:"-"` // Split only: the open issues that wait for this part
	Level, LevelBy                  string  // the creator's level and who set it, Origin when unset; "" the default
	Approvals                       []Approval
	MainRed                         []string // the failed names a main-red fix is filed for
	Flaky                           []string // the flaky names the issue is filed for
	FromPhone                       bool     // the user filed it from a paired phone
	Once                            bool     `json:"-"` // an open issue of the same origin, title and body is returned instead
	Found                           bool     `json:"-"` // set by filing: Once returned that issue
}

// ChainItem is a NewItem of a chain; After names the earlier plan refs or `#ID`s of open issues it waits on.
type ChainItem struct {
	NewItem

	After []string
}

// Filed is what filing recorded for an item: its plan ref and the deps it waits on.
type Filed struct {
	Ref         string
	Deps        []int64
	DroppedDeps []int64 // the deps drop-dep removed from an issue without a groom
}

// Filter picks which items List returns; an empty field picks every value, a Since above zero only ids from it.
type Filter struct {
	Kinds  []Kind
	States []State
	Since  int64
}

// End is how a step ended.
type End struct {
	Result          string
	Output          Output
	Tree            string
	Base            string
	Tokens, Minutes int
	// Model is the model the step ran on, kept over the planned one when set.
	Model string
}

// Blocked is a waiting item whose dep ended without being done; State is "missing" for a deleted dep.
type Blocked struct {
	ID, Dep int64
	State   State
	Cycle   string // the dep cycle ID stands in, "" for a stuck dep
}
