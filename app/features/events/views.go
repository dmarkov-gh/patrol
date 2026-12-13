package events

// Outcome is how one page command ended: ID is the id its post got, At the unix second it ended.
type Outcome struct {
	ID     string `json:"id"`
	Cmd    string `json:"cmd"`
	Target string `json:"target,omitempty"`
	OK     bool   `json:"ok"`
	Error  string `json:"error,omitempty"`
	At     int64  `json:"at"`
}
