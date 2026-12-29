package tracker

import (
	"encoding/json"
	"fmt"

	"patrol/internal/bus"
)

// askOfQuestion is the ask a question row of an item reads as.
func askOfQuestion(x *bus.Question) (Ask, error) {
	a := Ask{ID: x.ID, Item: x.Item, Step: x.Step, At: x.At, Question: x.Body, Answered: x.Answered, AnswerKey: x.AnswerKey,
		AnswerText: x.ReplyText, Tree: x.ReplyTree, By: x.ReplySender, PicksOnly: x.ReplyPicksOnly}

	if x.Land != "" {
		a.Land = json.RawMessage(x.Land)
	}

	if err := json.Unmarshal([]byte(x.Options), &a.Options); err != nil {
		return Ask{}, fmt.Errorf("ask %d: %w", a.ID, err)
	}

	if x.ReplyBasis != "" {
		if err := json.Unmarshal([]byte(x.ReplyBasis), &a.Basis); err != nil {
			return Ask{}, fmt.Errorf("ask %d basis: %w", a.ID, err)
		}
	}

	if x.Findings != "" {
		if err := json.Unmarshal([]byte(x.Findings), &a.Findings); err != nil {
			return Ask{}, fmt.Errorf("ask %d findings: %w", a.ID, err)
		}
	}

	return a, nil
}
