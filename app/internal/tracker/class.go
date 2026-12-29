package tracker

// ClassState is where a finding class stands; a filed one waits for its issue to land, then for the recount.
type ClassState string

const (
	ClassStateCounted   ClassState = "counted"
	ClassStateSent      ClassState = "sent"
	ClassStateFiled     ClassState = "filed"
	ClassStateResolved  ClassState = "resolved"
	ClassStateReturned  ClassState = "returned"
	ClassStateDismissed ClassState = "dismissed"
)

// ClassIssues is in how many issues a class repeats before supervisor hears of it.
const ClassIssues = 3

// FindingClass is what repeats across issues: Items are the issues of the last 14 days, Issues their count, Before the
// highest count at a send, Was the issue whose rule did not help.
type FindingClass struct {
	ID        int64      `json:"id"`
	Key       string     `json:"key"`
	Kind      string     `json:"kind"`
	Name      string     `json:"name,omitempty"`
	CountOnly bool       `json:"count_only,omitempty"`
	State     ClassState `json:"state"`
	Issues    int        `json:"issues"`
	Before    int        `json:"before,omitempty"`
	Items     []int64    `json:"items,omitempty"`
	Sent      int64      `json:"sent,omitempty"`
	Filed     int64      `json:"filed,omitempty"`
	Was       int64      `json:"was,omitempty"`
	Landed    int64      `json:"landed,omitempty"`
	Why       string     `json:"why,omitempty"`

	message int64
}
