package diskuse

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"patrol/internal/journal"
)

// CleanWait is how long a class past its budget may wait for its clean before it is reported.
const CleanWait = 24 * time.Hour

// Judged is when Check judges a scan.
type Judged struct {
	Now   time.Time
	Grace time.Duration
	// Pruned is the start of the last prune run of a class; such a class is judged there, without Grace.
	Pruned map[string]time.Time
	// CleanMissed skips the budget rule of the classes a cache clean empties or trims.
	CleanMissed bool
	// CleanBusy skips the same budget rule while a cache clean runs or ended during the scan.
	CleanBusy bool
	// Deferred skips the budget rule of the classes whose clean is still to come.
	Deferred map[string]bool
}

// old says an entry modified at oldest is past c's retention.
func (j *Judged) old(c *Class, oldest time.Time) bool {
	if at, ok := j.Pruned[c.Name]; ok {
		return at.Sub(oldest) > c.Retention
	}

	return j.Now.Sub(oldest) > c.Retention+j.Grace
}

// Check lists the failures of a scan, sorted, one line each, with a class's largest entries as detail lines of its
// budget line. A class without retention skips the age rule, a report-only class the age and budget rules.
func Check(r *Result, classes []Class, largest map[string][]Entry, orphans []int64, at Judged) []string {
	var lines []string

	for i := range r.Classes {
		u, c := &r.Classes[i], classOf(classes, r.Classes[i].Class)
		if c == nil || c.ReportOnly {
			continue
		}

		cleaned := c.Trim > 0 || len(c.Clean) > 0
		if u.Bytes > int64(c.Budget) && !at.Deferred[c.Name] && ((!at.CleanMissed && !at.CleanBusy) || !cleaned) {
			lines = append(lines, budgetLine(c, u.Bytes, largest[c.Name]))
		}

		if oldest := time.Unix(u.OldestAt, 0); c.Retention > 0 && u.OldestAt > 0 && at.old(c, oldest) {
			lines = append(lines, fmt.Sprintf("disk class %s holds files older than its retention %s: the oldest is %s old",
				c.Name, c.Retention, at.Now.Sub(oldest).Truncate(time.Minute)))
		}
	}

	for _, id := range orphans {
		lines = append(lines, fmt.Sprintf("disk dir shared/items/%d has no item row", id))
	}

	for _, u := range r.Unmatched {
		lines = append(lines, fmt.Sprintf("disk bytes in no class: %s holds %s", u.Path, Size(u.Bytes)))
	}

	slices.Sort(lines)

	return lines
}

// budgetLine is a class past its budget with its largest entries as detail lines.
func budgetLine(c *Class, bytes int64, largest []Entry) string {
	var b strings.Builder

	fmt.Fprintf(&b, "disk class %s is past its budget: %s of %s", c.Name, Size(bytes), c.Budget)

	for _, e := range largest {
		b.WriteString("\n" + journal.DetailPrefix + e.Path + " " + Size(e.Bytes).String())
	}

	return b.String()
}

func classOf(classes []Class, name string) *Class {
	for i := range classes {
		if classes[i].Name == name {
			return &classes[i]
		}
	}

	return nil
}
