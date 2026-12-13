package bus

// The kinds of a Ref; tygo skips this file, as the Ref prefix would pass for an enum of the Ref struct.
const (
	RefItem     = "item"
	RefTask     = "task"
	RefFile     = "file"
	RefCommit   = "commit"
	RefDelivery = "delivery"
	RefRun      = "run"
	RefMR       = "mr"
)

var refKinds = []string{RefItem, RefTask, RefFile, RefCommit, RefDelivery, RefRun, RefMR} //nolint:gochecknoglobals // the ref kinds
