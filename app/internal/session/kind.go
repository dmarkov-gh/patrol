package session

type (
	Kind  string
	State string
)

const (
	KindPlanner Kind = "planner"
	KindRollout Kind = "rollout"
	KindChat    Kind = "chat"
	KindStep    Kind = "step"
)

const (
	StateRunning State = "running"
	StateEnded   State = "ended"
	StateParked  State = "parked"
)
