// Package disk is the disk service a feature measures, samples and cleans disk use through.
package disk

import (
	"context"
	"time"

	"patrol/internal/diskuse"
	"patrol/internal/features"
)

type (
	// Class is one class of files.
	Class = diskuse.Class
	// Roots are the folders the classes live under.
	Roots = diskuse.Roots
	// Result is one measured class.
	Result = diskuse.Result
	// Sample is one reading of the classes.
	Sample = diskuse.Sample
	// Size is a class's bytes and files.
	Size = diskuse.Size
	// Free is a folder's free and total bytes.
	Free = diskuse.Free
	// Repository keeps the samples.
	Repository = diskuse.Repository
)

// Bytes is the size and count of files.
func Bytes(ctx context.Context, files ...string) (bytes, count int64) {
	return diskuse.Bytes(ctx, files...)
}

// FreeOf is the free space of the disk holding dir.
func FreeOf(dir string) (Free, error) { return diskuse.FreeOf(dir) }

// NewRepository is the samples' repository over db.
func NewRepository(db features.Conn) *Repository {
	return diskuse.NewRepository(features.ServiceDB(db, features.AsOpened))
}

// Past reports whether files exceed budget bytes.
func Past(ctx context.Context, budget int64, files ...string) bool {
	return diskuse.Past(ctx, budget, files...)
}

// TrimGoCache deletes the Go cache files of caches older than age.
func TrimGoCache(ctx context.Context, age time.Duration, now time.Time, caches ...string) (int64, error) {
	return diskuse.TrimGoCache(ctx, age, now, caches...)
}

// Paths are the paths of class c under roots.
func Paths(c *Class, roots *Roots) []string { return diskuse.Paths(c, roots) }

// CleanArgv is the command line that cleans class c under roots.
func CleanArgv(c *Class, roots *Roots) ([]string, error) { return diskuse.CleanArgv(c, roots) }

// TryCleanCaches takes the cache clean's lock in work; unlock releases it.
func TryCleanCaches(work string) (unlock func(), ok bool, err error) {
	return diskuse.TryCleanCaches(work)
}

// Scanner measures the file classes.
type Scanner interface {
	ScanDisk(ctx context.Context) (*Result, error)
	// DiskRoots are the dirs the classes' roots live in.
	DiskRoots() *Roots
	// DeferredCleans are the classes whose clean or trim is still to come.
	DeferredCleans(ctx context.Context, now time.Time) (map[string]bool, error)
}
