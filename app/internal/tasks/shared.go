package tasks

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"patrol/internal/journal"
)

// A task's shared files sit in _work/tasks/KEY/shared as <unix>-<who>-<name>; the journal event of that second carries the text.
const (
	SharedDir  = "shared"
	WhoYou     = "you"
	WhoPlanner = "planner"

	EventComment = "comment"
	EventShare   = "share"

	MaxSharedMB    = 5
	MaxShared      = MaxSharedMB << 20
	MaxSharedFiles = 12
)

var (
	sharedName = regexp.MustCompile(`^(\d+)-(you|planner)-([A-Za-z0-9][A-Za-z0-9._-]*)$`)
	unsafeRun  = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

	ErrShared = errors.New("bad shared files")
)

type (
	SharedBlob struct {
		Name string
		Data []byte
	}

	SharedFile struct {
		Name  string
		Who   string
		At    int64
		Size  int64
		Image bool
	}
)

func isImage(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".png", ".jpg", ".jpeg", ".gif", ".webp":
		return true
	}

	return false
}

func checkShare(who, text string, blobs []SharedBlob) error {
	switch {
	case who != WhoYou && who != WhoPlanner:
		return fmt.Errorf("%w: who %q", ErrShared, who)
	case len(blobs) > MaxSharedFiles || slices.ContainsFunc(blobs, func(b SharedBlob) bool { return len(b.Data) > MaxShared }):
		return fmt.Errorf("%w: at most %d files of %d MB", ErrShared, MaxSharedFiles, MaxSharedMB)
	case text == "" && len(blobs) == 0:
		return fmt.Errorf("%w: nothing to share", ErrShared)
	}

	return nil
}

// Share stores who's files in the task's shared dir and logs the text they came with; it returns the stored names.
func (t *Tasks) Share(ctx context.Context, key, who, text string, blobs []SharedBlob) ([]string, error) {
	if err := checkShare(who, text, blobs); err != nil {
		return nil, err
	}

	at := t.now().Unix()

	names, err := writeShared(filepath.Join(t.paths.Cards(), key, SharedDir), at, who, blobs)
	if err != nil {
		return nil, err
	}

	kind, actor := EventComment, actorUser
	if who == WhoPlanner {
		kind, actor = EventShare, actorPlanner
	}

	if _, err = journal.Record(ctx, t.db, &journal.Event{At: at, Kind: kind, Actor: actor, Task: key, Text: text}); err != nil {
		return names, fmt.Errorf("log %s: %w", key, err)
	}

	return names, nil
}

func writeShared(dir string, at int64, who string, blobs []SharedBlob) ([]string, error) {
	if len(blobs) == 0 {
		return nil, nil
	}

	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("shared dir: %w", err)
	}

	names := make([]string, 0, len(blobs))

	for k, b := range blobs {
		base := strings.Trim(unsafeRun.ReplaceAllString(filepath.Base(b.Name), "_"), "._")
		if base == "" {
			base = "file-" + strconv.Itoa(k+1)
		}

		name := fmt.Sprintf("%d-%s-%s", at, who, base)
		if slices.Contains(names, name) {
			name = fmt.Sprintf("%d-%s-%d-%s", at, who, k+1, base)
		}

		if err := os.WriteFile(filepath.Join(dir, name), b.Data, 0o600); err != nil {
			return names, fmt.Errorf("share %s: %w", name, err)
		}

		names = append(names, name)
	}

	return names, nil
}

// Shared lists the task's shared files, oldest first.
func (t *Tasks) Shared(key string) []SharedFile {
	entries, _ := os.ReadDir(filepath.Join(t.paths.Cards(), key, SharedDir))

	var out []SharedFile

	for _, e := range entries {
		m := sharedName.FindStringSubmatch(e.Name())
		info, err := e.Info()

		if m == nil || err != nil || !info.Mode().IsRegular() {
			continue
		}

		who := m[2]
		at, _ := strconv.ParseInt(m[1], 10, 64)
		out = append(out, SharedFile{Name: e.Name(), Who: who, At: at, Size: info.Size(), Image: isImage(m[3])})
	}

	slices.SortStableFunc(out, func(a, b SharedFile) int { return int(a.At - b.At) })

	return out
}

// SharedPath is the path of one shared file, or "" for a name that is not one.
func (t *Tasks) SharedPath(key, name string) string {
	if !sharedName.MatchString(name) {
		return ""
	}

	return filepath.Join(t.paths.Cards(), key, SharedDir, name)
}
