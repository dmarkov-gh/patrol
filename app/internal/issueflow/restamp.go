package issueflow

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"patrol/internal/flow"
	"patrol/internal/proc"
)

const (
	migrationsDir = "app/internal/store/migrations/"
	stampLayout   = "20060102150405"
)

var migrationName = regexp.MustCompile(`^(\d{14})_[a-z0-9_]+\.sql$`)

// addedMigration captures the stem of a migration a patch adds.
var addedMigration = regexp.MustCompile(`(?m)^diff --git \S*?` + regexp.QuoteMeta(migrationsDir) +
	`(\d{14}_[a-z0-9_]+)\.sql \S+\nnew file mode `)

// stampless is patch with the stamp of each migration it adds replaced wherever its stem occurs.
func stampless(patch string) string { return stampReplacer(patch).Replace(patch) }

// stampReplacer replaces the stamp of each migration patch adds wherever its stem occurs.
func stampReplacer(patch string) *strings.Replacer {
	added := addedMigration.FindAllStringSubmatch(patch, -1)
	stems := make([]string, 0, len(added)+len(added)) // old, new, …

	for _, m := range added {
		stems = append(stems, m[1], "STAMP"+m[1][len(stampLayout):])
	}

	return strings.NewReplacer(stems...)
}

// moveTexts word a clean move onto main: its event, the files after it and the comment a rename adds.
type moveTexts struct{ event, files, note string }

// movedOnto restamps a lane cleanly moved onto main, records the move and returns ErrMoved.
func (r *Runner) movedOnto(ctx context.Context, id int64, wt, main string, texts *moveTexts) error {
	renamed, err := r.restamp(ctx, wt, main)
	if err != nil {
		return err
	}

	// The renames go before the file list: the event's text is cut at its end.
	if err = r.t.Rebased(ctx, id, texts.event+andRenamed(renamed)+texts.files); err != nil {
		r.errorf(ctx, "runner-note", err, "#%d: rebase event: %v", id, err)
	}

	if renamed != "" {
		r.note(ctx, id, texts.note+andRenamed(renamed))
	}

	return ErrMoved
}

// restampConflict restamps a lane left in conflict and posts said with what it renamed, also when the restamp fails.
func (r *Runner) restampConflict(ctx context.Context, id int64, wt, main, said string) error {
	renamed, err := r.restamp(ctx, wt, main)
	r.note(ctx, id, said+andRenamed(renamed))

	return err
}

// restampCoded restamps the lane's added migrations at the end of its code step and posts what it renamed; unmerged
// files and a missing worktree leave it alone.
func (r *Runner) restampCoded(ctx context.Context, id int64) error {
	wt := r.Worktree(id)
	if !r.addsMigration(wt) || len(r.unmerged(ctx, wt)) > 0 {
		return nil
	}

	if _, err := proc.Git(ctx, wt, "add", "-A"); err != nil {
		return err
	}

	main, err := r.settledMain(ctx)
	if err != nil {
		return err
	}

	renamed, err := r.restamp(ctx, wt, main)
	if err != nil || renamed == "" {
		return err
	}

	r.note(ctx, id, "Restamped at the end of the code step: "+renamed)

	return nil
}

// addsMigration says wt holds a migration file the root checkout lacks, by the files alone.
func (r *Runner) addsMigration(wt string) bool {
	entries, err := os.ReadDir(filepath.Join(wt, migrationsDir))
	if err != nil {
		return false
	}

	return slices.ContainsFunc(entries, func(e fs.DirEntry) bool {
		_, err = os.Stat(filepath.Join(r.paths.Root, migrationsDir, e.Name()))

		return migrationName.MatchString(e.Name()) && err != nil
	})
}

// andRenamed appends what restamp renamed to a rebase's text.
func andRenamed(renamed string) string {
	if renamed == "" {
		return ""
	}

	return "; " + renamed
}

// restamp renames wt's added migrations past main's newest when one of them is not newer, keeping their order; renamed
// is the old → new pairs and main's newest migration, empty when nothing is renamed. Unmerged files stay unmerged.
func (r *Runner) restamp(ctx context.Context, wt, main string) (renamed string, err error) {
	newest, added, err := r.migrationsSince(ctx, wt, main)
	if err != nil {
		return "", err
	}

	// added is sorted, so its first is its oldest.
	if newest == "" || len(added) == 0 || stampOf(added[0]) > stampOf(newest) {
		return "", nil
	}

	last, err := time.Parse(stampLayout, stampOf(newest))
	if err != nil {
		return "", fmt.Errorf("stamp of main's migration %s: %w", newest, err)
	}

	now := time.Now().UTC().Truncate(time.Second)
	pairs := make([]string, 0, len(added))

	var stems []string // old, new, …

	for _, old := range added {
		next := now
		if !next.After(last) {
			next = last.Add(time.Second)
		}

		last = next
		name := next.Format(stampLayout) + old[len(stampLayout):]

		if _, err = proc.Git(ctx, wt, "mv", "--", migrationsDir+old, migrationsDir+name); err != nil {
			return "", fmt.Errorf("rename migration %s: %w", old, err)
		}

		pairs = append(pairs, old+" → "+name)
		stems = append(stems, strings.TrimSuffix(old, ".sql"), strings.TrimSuffix(name, ".sql"))
	}

	err = rereference(ctx, wt, main, strings.NewReplacer(stems...))
	if err != nil {
		return "", err
	}

	return "renamed migrations " + strings.Join(pairs, ", ") + " (main's newest: " + newest + ")", nil
}

func stampOf(name string) string { return name[:len(stampLayout)] }

// migrationsSince is main's newest migration and, sorted, those wt holds that main lacks, unmerged ones left out.
func (r *Runner) migrationsSince(ctx context.Context, wt, main string) (newest string, added []string, err error) {
	out, err := proc.Git(ctx, wt, "ls-tree", "--name-only", main, "--", migrationsDir)
	if err != nil {
		return "", nil, err
	}

	landed := map[string]bool{}

	for _, p := range flow.NonEmpty(out) {
		if name := path.Base(p); migrationName.MatchString(name) {
			landed[name] = true
			newest = max(newest, name)
		}
	}

	entries, err := os.ReadDir(filepath.Join(wt, migrationsDir))
	if errors.Is(err, fs.ErrNotExist) {
		return newest, nil, nil
	}

	if err != nil {
		return "", nil, fmt.Errorf("migrations: %w", err)
	}

	skip := r.unmerged(ctx, wt)

	for _, e := range entries {
		name := e.Name()
		if migrationName.MatchString(name) && !landed[name] && !slices.Contains(skip, migrationsDir+name) {
			added = append(added, name)
		}
	}

	return newest, added, nil
}

// rereference applies names to the files wt changes against main; a conflict with no markers is left as the pick did.
func rereference(ctx context.Context, wt, main string, names *strings.Replacer) error {
	tracked, err := proc.GitRaw(ctx, wt, "diff", noRenames, "--name-only", "-z", main)
	if err != nil {
		return err
	}

	untracked, err := proc.GitRaw(ctx, wt, "ls-files", "-z", "--others", "--exclude-standard")
	if err != nil {
		return err
	}

	stages, err := proc.UnmergedStages(ctx, wt)
	if err != nil {
		return err
	}

	files := strings.Split(tracked+untracked, "\x00")
	slices.Sort(files)

	for _, p := range slices.Compact(files) {
		if p == "" {
			continue
		}

		changed, rerr := replaceIn(filepath.Join(wt, p), names, stages[p])
		if rerr != nil {
			return rerr
		}

		if changed && stages[p] == nil {
			if _, err = proc.Git(ctx, wt, "add", "--", p); err != nil {
				return err
			}
		}
	}

	return nil
}

// replaceIn applies names to a regular text file and says it changed; blobs are the file's stages when it is unmerged.
func replaceIn(file string, names *strings.Replacer, blobs map[int]string) (bool, error) {
	fi, err := os.Lstat(file)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}

	if err != nil {
		return false, fmt.Errorf("migration references: %w", err)
	}

	if !fi.Mode().IsRegular() {
		return false, nil
	}

	data, err := os.ReadFile(file)
	if err != nil {
		return false, fmt.Errorf("migration references: %w", err)
	}

	binary := bytes.IndexByte(data[:min(len(data), binaryProbe)], 0) >= 0
	if binary || (blobs != nil && needsChoice(blobs, data)) {
		return false, nil
	}

	text := names.Replace(string(data))
	if text == string(data) {
		return false, nil
	}

	if err = os.WriteFile(file, []byte(text), fi.Mode().Perm()); err != nil { //nolint:gosec // a file of the issue's worktree
		return false, fmt.Errorf("migration references: %w", err)
	}

	return true, nil
}
