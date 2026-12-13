package tracker

// State is where an item stands in the flow.
type State string

const (
	StateNew     State = "new"
	StateGroomed State = "groomed"
	StateWaiting State = "waiting"
	StateWorking State = "working"
	StateAsking  State = "asking"
	StateLanded  State = "landed"
	StateDone    State = "done"
	StateWontfix State = "wontfix"
	StateMerged  State = "merged"
)
