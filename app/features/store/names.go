package store

// The jobs the feature owns.
const (
	JobStorePrune = "store-prune"
	JobBackupDB   = "backup"
	JobDiskSample = "disk"
	JobDiskFree   = "disk-free"
	JobCacheClean = "cache-clean"
)

// CheckDiskFree is the job check the disk-free job feeds: down below disk_free_stop.
const CheckDiskFree = "disk-free"
