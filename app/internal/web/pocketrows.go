package web

import (
	"bytes"
	"cmp"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"maps"
	"slices"
	"strings"

	"patrol/internal/tracker"
)

const (
	tasksKey     = "tasks"
	groupsKey    = "groups"
	areasKey     = "areas"
	proposalsKey = "proposals"
)

// The rows of a pocket stream: only the fields the pocket page reads, each named here, under the JSON names of the
// board's own rows.
type (
	// PocketHead is a leader without its board; Cards are the ids of the cards a phone gets.
	PocketHead struct {
		Role   string  `json:"role"`
		Name   string  `json:"name"`
		Intake bool    `json:"intake"`
		Cards  []int64 `json:"cards"`
	}

	// PocketCard is a steward's open issue or a review that waits for the user's pick.
	PocketCard struct {
		ID        int64            `json:"id"`
		Kind      string           `json:"kind"`
		Category  string           `json:"category"`
		Origin    string           `json:"origin"`
		Title     string           `json:"title"`
		Repo      string           `json:"repo,omitempty"`
		Size      string           `json:"size,omitempty"`
		Created   int64            `json:"created"`
		Updated   int64            `json:"updated"`
		State     string           `json:"state"`
		Waiting   PocketWaiting    `json:"waiting"`
		Attempt   int              `json:"attempt"`
		Column    string           `json:"column,omitempty"`
		Extra     PocketExtra      `json:"extra,omitzero"`
		Held      string           `json:"held,omitempty"`
		HeldFor   []int64          `json:"held_for,omitempty"`
		Frozen    string           `json:"frozen,omitempty"`
		SlotWait  bool             `json:"slot_wait,omitempty"`
		Queue     int              `json:"queue,omitempty"`
		NextStep  string           `json:"next_step,omitempty"`
		Preparing string           `json:"preparing,omitempty"`
		Move      string           `json:"move,omitempty"`
		Landing   bool             `json:"landing,omitempty"`
		Approvals []PocketApproval `json:"approvals,omitempty"`
		Ask       *PocketAsk       `json:"ask,omitempty"`
		Trail     []PocketStep     `json:"trail,omitempty"`
	}

	PocketWaiting struct {
		Reason string `json:"reason,omitempty"`
		Ref    string `json:"ref,omitempty"`
	}

	PocketExtra struct {
		Author string `json:"author,omitempty"`
		Unseen bool   `json:"unseen,omitempty"`
	}

	PocketApproval struct {
		Bind   string `json:"bind"`
		By     string `json:"by"`
		Step   string `json:"step,omitempty"`
		Ask    int64  `json:"ask,omitempty"`
		Open   bool   `json:"open,omitempty"`
		Handed bool   `json:"handed,omitempty"`
	}

	PocketAsk struct {
		ID       int64          `json:"id"`
		Question string         `json:"question"`
		Options  []PocketOption `json:"options"`
		Answered int64          `json:"answered,omitempty"`
	}

	PocketOption struct {
		Key    string `json:"key"`
		Label  string `json:"label"`
		Action string `json:"action,omitempty"`
	}

	PocketStep struct {
		ID      int64  `json:"id"`
		Attempt int    `json:"attempt"`
		Step    string `json:"step"`
		Round   int    `json:"round"`
		Result  string `json:"result,omitempty"`
		Started int64  `json:"started"`
		Ended   int64  `json:"ended,omitempty"`
	}

	// PocketTask is a task's card; PocketPart a part of it with what the part asks the user.
	PocketTask struct {
		Key     string       `json:"key"`
		Summary string       `json:"summary"`
		Stage   string       `json:"stage"`
		Asks    bool         `json:"asks,omitempty"`
		Design  bool         `json:"design,omitempty"`
		Planner bool         `json:"planner,omitempty"`
		Parts   []PocketPart `json:"parts"`
	}

	PocketPart struct {
		ID      int64         `json:"id"`
		Name    string        `json:"name,omitempty"`
		Repo    string        `json:"repo,omitempty"`
		Title   string        `json:"title"`
		State   string        `json:"state"`
		Waiting PocketWaiting `json:"waiting"`
		Asks    []PocketAsk   `json:"asks,omitempty"`
	}

	PocketTaskGroup struct {
		Name  string          `json:"name"`
		Open  bool            `json:"open"`
		Tasks []PocketTaskRow `json:"tasks"`
	}

	PocketTaskRow struct {
		Key      string      `json:"key"`
		Summary  string      `json:"summary"`
		Line     string      `json:"line"`
		Stage    string      `json:"stage,omitempty"`
		Tone     Tone        `json:"tone"`
		Planner  bool        `json:"planner"`
		You      bool        `json:"you,omitempty"`
		Asks     bool        `json:"asks,omitempty"`
		Stopping string      `json:"stopping,omitempty"`
		Chat     string      `json:"chat,omitempty"`
		News     []string    `json:"news"`
		Fresh    bool        `json:"fresh,omitempty"`
		SeenID   int64       `json:"seen_id,omitempty"`
		Can      Cans        `json:"can"`
		Epic     *PocketEpic `json:"epic,omitempty"`
	}

	PocketEpic struct {
		Design bool `json:"design,omitempty"`
	}

	// PocketArea is an area agent's card cut to who the agent is.
	PocketArea struct {
		Area PocketAgent `json:"area"`
	}

	PocketAgent struct {
		Agent   string        `json:"agent"`
		Name    string        `json:"name"`
		Title   string        `json:"title"`
		Critter PocketCritter `json:"critter"`
	}

	PocketCritter struct {
		Kind string `json:"kind"`
		Name string `json:"name,omitempty"`
	}

	// PocketProposal is a proposed file without its patch, hash and stored bytes.
	PocketProposal struct {
		ID     int64  `json:"id"`
		Owner  string `json:"owner"`
		Author string `json:"author"`
		Target string `json:"target"`
		Repo   string `json:"repo,omitempty"`
		Branch string `json:"branch,omitempty"`
		Path   string `json:"path"`
		Why    string `json:"why"`
		State  string `json:"state"`
		Stale  bool   `json:"stale,omitempty"`
	}
)

// narrowKey is the board value under key as a pocket stream sends it; false drops the key: a card no phone gets, or a
// wide value that does not decode.
func narrowKey(key string, wide json.RawMessage) (json.RawMessage, bool) {
	if card, ok := strings.CutPrefix(key, leadersKey+"/"); ok {
		role, _, _ := strings.Cut(card, "/")

		return narrow(wide, func(c *PocketCard) bool {
			c.Held = heldHead(c.Held)

			return c.onPhone(role)
		})
	}

	switch key {
	case leadersKey:
		return narrow[[]PocketHead](wide, nil)
	case tasksKey:
		return narrow[[]PocketTask](wide, nil)
	case groupsKey:
		return narrow[[]PocketTaskGroup](wide, nil)
	case areasKey:
		return narrow[[]PocketArea](wide, nil)
	case proposalsKey:
		return narrow[[]PocketProposal](wide, nil)
	}

	return wide, true
}

// heldHead is a hold's reason before its first colon, first line only: the rest may hold raw output and paths.
func heldHead(reason string) string {
	if reason == "" {
		return ""
	}

	line, _, _ := strings.Cut(reason, "\n")
	head, _, _ := strings.Cut(line, ":")

	return cmp.Or(strings.TrimSpace(head), "held")
}

// onPhone says a phone gets the card of role's board.
func (c *PocketCard) onPhone(role string) bool {
	switch role {
	case tracker.RoleSteward:
		return (&tracker.Item{State: tracker.State(c.State)}).Open()
	case tracker.RoleInspector:
		return c.Column == tracker.ColPick
	}

	return false
}

func narrow[T any](wide json.RawMessage, keep func(*T) bool) (json.RawMessage, bool) {
	var v T
	if jsonv2.Unmarshal(wide, &v, pageJSON) != nil || keep != nil && !keep(&v) {
		return nil, false
	}

	b, err := encode(v)

	return b, err == nil
}

// pocketValue is a value as the board holds it and as the pocket stream sends it; ok is false for a dropped one.
type pocketValue struct {
	wide, narrow json.RawMessage
	ok           bool
}

// narrowWire puts each key of wire through narrowKey and cuts the heads to the cards that are left. memo holds one
// stream's last values, so an unchanged one is not decoded again.
func narrowWire(wire boardKeys, memo map[string]pocketValue) boardKeys {
	out := make(boardKeys, len(wire))

	for k, wide := range wire {
		was, seen := memo[k]
		if !seen || !bytes.Equal(was.wide, wide) {
			was = pocketValue{wide: wide}
			was.narrow, was.ok = narrowKey(k, wide)
			memo[k] = was
		}

		if was.ok {
			out[k] = was.narrow
		}
	}

	maps.DeleteFunc(memo, func(k string, _ pocketValue) bool { return wire[k] == nil })

	heads, ok := narrow(out[leadersKey], func(hs *[]PocketHead) bool {
		for i := range *hs {
			h := &(*hs)[i]
			h.Cards = slices.DeleteFunc(h.Cards, func(id int64) bool { return out[cardKey(h.Role, id)] == nil })
		}

		return true
	})
	if ok {
		out[leadersKey] = heads
	}

	return out
}
