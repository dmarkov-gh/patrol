package journal

// The kinds the schema's triggers journal; other packages own their own kinds.
const (
	SessionRunning = "session.running"
	SessionEnded   = "session.ended"
	SessionBusy    = "session.busy"
	SessionIdle    = "session.idle"
	Say            = "say"
	SayQueued      = "say.queued"
	SayDelivered   = "say.delivered"
	SayRead        = "say.read"
	SayFailed      = "say.failed"
	SayAnswered    = "say.answered"
	SayClosed      = "say.closed"
	CallAllowed    = "call.allowed"
	CallDenied     = "call.denied"
	CallPassed     = "call.passed"
	CallAnswered   = "call.answered"
)
