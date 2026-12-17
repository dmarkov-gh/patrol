// Package macsleep measures how long the Mac slept.
package macsleep

import "time"

// Floor is the shortest sleep taken as the cause of a failure.
const Floor = 5 * time.Second

// Since is the wall time since start less the monotonic one, which stops while the Mac sleeps.
func Since(start time.Time) time.Duration {
	return time.Now().Round(0).Sub(start.Round(0)) - time.Since(start)
}
