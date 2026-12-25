//go:build !darwin || !cgo

package machine

// Footprint is unknown without macOS and cgo.
func Footprint(int) (bytes uint64, ok bool) { return 0, false }
