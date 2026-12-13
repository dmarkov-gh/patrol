// Package jobrun is the job-run service a feature reads the recorded job runs through.
package jobrun

import (
	"patrol/internal/features"
	"patrol/internal/jobrun"
)

// Repository keeps the job runs.
type Repository = jobrun.Repository

// NewRepository is the job runs' repository over db.
func NewRepository(db features.Conn) *Repository {
	return jobrun.NewRepository(features.ServiceDB(db, features.AsOpened))
}
