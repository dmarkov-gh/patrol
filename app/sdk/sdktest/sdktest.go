// Package sdktest holds the helpers a feature's tests build their host from.
package sdktest

import (
	"database/sql"

	"patrol/internal/features"
	"patrol/sdk"
)

// OwnStore is a store over db that owns every table, reading from read when given.
func OwnStore(feature string, db *sql.DB, read ...*sql.DB) *sdk.Store {
	ro := db
	if len(read) > 0 {
		ro = read[0]
	}

	return features.NewStore(feature, []sdk.Capability{sdk.CapStoreOwn, sdk.CapStoreRead}, func(string) bool { return true }, db, ro, nil)
}
