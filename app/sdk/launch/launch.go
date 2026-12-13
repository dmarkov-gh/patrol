// Package launch is the launch service a feature reads the recorded Claude launches through.
package launch

import (
	"patrol/internal/features"
	"patrol/internal/launch"
)

// Store keeps the launches.
type Store = launch.Store

// New is the launch store over db.
func New(db features.Conn) *Store {
	return launch.New(features.ServiceDB(db, features.AsOpened))
}
