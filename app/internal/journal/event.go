package journal

import "encoding/json"

// Event is one journal row. It names each entity it concerns, so it shows on all their timelines.
type Event struct {
	Seq     int64           `json:"seq"`
	At      int64           `json:"at"`
	Kind    string          `json:"kind"`
	Actor   string          `json:"actor"`
	Text    string          `json:"text,omitempty"`
	Item    int64           `json:"item,omitempty"`
	Step    int64           `json:"step,omitempty"`
	Task    string          `json:"task,omitempty"`
	Session string          `json:"session,omitempty"`
	Payload json.RawMessage `json:"payload,omitempty"`
	// Deliveries are the messages the event caused, filled only by a Query with Deliveries.
	Deliveries []Delivery `json:"deliveries,omitempty"`
}

// Delivery is one message an event caused: who got it, how, and where it stands.
type Delivery struct {
	ID           int64  `json:"id"`
	Recipient    string `json:"recipient"`
	Channel      string `json:"channel"`
	Transport    string `json:"transport"`
	Conversation string `json:"conversation,omitempty"`
	Attempts     int64  `json:"attempts"`
}
