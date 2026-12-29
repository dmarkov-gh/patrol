package patrol

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"patrol/internal/checkprofile"
	"patrol/internal/config"
	"patrol/internal/gate"
	"patrol/internal/proc"
	"patrol/internal/proposal"
	"patrol/internal/settingrows"
	"patrol/internal/tracker"
	build "patrol/internal/version"
	"patrol/internal/web"
)

const baseBinsKept = 3

// Why the defaults were not compared; a build's own text may quote a secret, so none has it.
const (
	failNoReads   = "this patrol reads no settings"
	failDoc       = "config.yml is not read"
	failBaseBuild = "the build of main failed"
	failBaseRead  = "a build did not read config.yml"
)

// descriptive are the keys that only describe.
func descriptive(leaf string) bool { return leaf == "what" || leaf == "icon" || leaf == "owner" }

// compareDefaults sets res's changed defaults of the worktree's build at candidate, run as from, against its main's, or
// why they were not compared; only an interrupted run is an error.
func (p *Patrol) compareDefaults(ctx context.Context, worktree, candidate string, from config.Origin, res *tracker.GateReplay) error {
	start := time.Now()

	changes, failed, err := p.readDefaults(ctx, worktree, candidate, from)
	if err != nil && (errors.Is(err, proc.ErrStopped) || ctx.Err() != nil) {
		return endedBy(ctx, err)
	}

	// Only the build's error is logged: the others may quote config.yml.
	if failed == failBaseBuild && p.board != nil {
		p.board.Sayf("defaults: %v", err)
	}

	res.Defaults, res.DefaultsError, res.DefaultsMS = changes, failed, time.Since(start).Milliseconds()

	return nil
}

// readDefaults are the changes, or what failed and its error.
func (p *Patrol) readDefaults(ctx context.Context, worktree, candidate string, from config.Origin,
) ([]tracker.DefaultChange, string, error) {
	if p.settings.View == nil || p.settings.Mask == nil || p.settings.Secret == nil {
		return nil, failNoReads, nil
	}

	doc, err := os.ReadFile(filepath.Join(p.paths.Root, proposal.ConfigFile))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, failDoc, fmt.Errorf("defaults: %w", err)
	}

	base, err := p.baseBuild(ctx, worktree)
	if err != nil {
		return nil, failBaseBuild, err
	}

	changes, err := p.changedDefaults(ctx, base, candidate, from, doc)
	if err != nil {
		return nil, failBaseRead, err
	}

	return changes, "", nil
}

// baseBuild is a patrol binary in root's bin with the app/ of the main commit the worktree comes from: bin/patrol when
// it has it, else one built once per commit.
func (p *Patrol) baseBuild(ctx context.Context, worktree string) (bin string, err error) {
	out, err := proc.Git(ctx, worktree, "merge-base", "main", "HEAD")
	if err != nil {
		return "", fmt.Errorf("base build: %w", err)
	}

	base := strings.TrimSpace(out)
	binDir := filepath.Join(p.paths.Root, "bin")

	state := p.fileState
	if state == nil {
		state = build.FileState
	}

	running := filepath.Join(binDir, "patrol")
	if rev, dirty, serr := state(running); serr == nil && rev != "" && !dirty {
		if _, derr := proc.Git(ctx, worktree, "diff", "--quiet", rev, base, "--", appDir); derr == nil {
			return running, nil
		}
	}

	bin = filepath.Join(binDir, gate.BaseBinPrefix+base)
	if _, serr := os.Stat(bin); serr == nil {
		now := time.Now()
		_ = os.Chtimes(bin, now, now)

		return bin, nil
	}

	if err = p.buildBase(ctx, worktree, base, bin); err != nil {
		return "", fmt.Errorf("base build of %s: %w", shortRev(base), err)
	}

	sweepBaseBins(binDir)

	return bin, nil
}

func (p *Patrol) buildBase(ctx context.Context, repo, sha, bin string) error {
	tmp, err := os.MkdirTemp("", "patrol-base-*")
	if err != nil {
		return fmt.Errorf("export dir: %w", err)
	}

	defer func() { _ = os.RemoveAll(tmp) }()

	bctx, cancel := context.WithTimeout(ctx, gateBuildTimeout)
	defer cancel()

	dir, err := checkprofile.Export(bctx, repo, sha, tmp, "base")
	if err != nil {
		return err
	}

	buildFn := p.gateBuild
	if buildFn == nil {
		buildFn = config.Build
	}

	out := bin + ".tmp"
	defer func() { _ = os.Remove(out) }()

	if err = buildFn(bctx, filepath.Join(dir, appDir), out); err != nil {
		return endedBy(bctx, err)
	}

	if err = os.Rename(out, bin); err != nil {
		return fmt.Errorf("keep the binary: %w", err)
	}

	return nil
}

// sweepBaseBins keeps the base binaries used last.
func sweepBaseBins(binDir string) {
	found, _ := filepath.Glob(filepath.Join(binDir, gate.BaseBinPrefix+"*"))

	used := map[string]time.Time{}

	for _, f := range found {
		if st, err := os.Stat(f); err == nil {
			used[f] = st.ModTime()
		}
	}

	kept := slices.SortedFunc(maps.Keys(used), func(a, b string) int { return used[b].Compare(used[a]) })
	for _, f := range kept[min(len(kept), baseBinsKept):] {
		_ = os.Remove(f)
	}
}

// defaultRow is a row of one build's view; raw is its key with list indexes, key has the entries' names for them.
type defaultRow struct {
	web.ConfigRow

	feature, raw, key string
}

// defaultRows are v's rows by `section.key`, a list entry named by its name row.
func defaultRows(v *web.ConfigView) map[string]defaultRow {
	raw := settingrows.ViewRows(v)
	out := map[string]defaultRow{}

	for _, sec := range v.Sections {
		for i := range sec.Rows {
			r := &sec.Rows[i]

			key := namedKey(raw, sec.Name, r.Key)
			if _, taken := out[sec.Name+"."+key]; taken {
				key = r.Key
			}

			out[sec.Name+"."+key] = defaultRow{ConfigRow: *r, feature: sec.Name, raw: r.Key, key: key}
		}
	}

	return out
}

func namedKey(rows map[string]web.ConfigRow, section, key string) string {
	var out strings.Builder

	done := 0

	for i := 0; i < len(key); i++ {
		if key[i] != '[' {
			continue
		}

		end := i + strings.IndexByte(key[i:], ']')
		if end < i {
			break
		}

		entry := key[i+1 : end]
		if name, ok := rows[section+"."+key[:end+1]+".name"]; ok && name.Value != "" && name.Value != settingrows.Redacted {
			entry = name.Value
		}

		out.WriteString(key[done:i] + "[" + entry + "]")
		done, i = end+1, end
	}

	out.WriteString(key[done:])

	return out.String()
}

// defaultSide is one build's view; bin is that build, run as from.
type defaultSide struct {
	bin  string
	from config.Origin
	rows map[string]defaultRow
}

// entriesUnder names the list entries of rows under key, nil when rows has none.
func entriesUnder(rows map[string]defaultRow, key string) []string {
	var out []string

	for _, k := range slices.Sorted(maps.Keys(rows)) {
		rest, ok := strings.CutPrefix(k, key+"[")
		if !ok {
			continue
		}

		if name, _, found := strings.Cut(rest, "]"); found && !slices.Contains(out, name) {
			out = append(out, name)
		}
	}

	return out
}

// newEntry says key lies in a list entry that rows lacks.
func newEntry(rows map[string]defaultRow, key string) bool {
	for i := range len(key) {
		if key[i] == ']' && !holdsDefault(rows, key[:i+1]) {
			return true
		}
	}

	return false
}

// holdsDefault says rows has a key strictly under key.
func holdsDefault(rows map[string]defaultRow, key string) bool {
	for k := range rows {
		if k != key && settingrows.Within(k, key) {
			return true
		}
	}

	return false
}

// countsAlone says a key only one view has is a changed value, not a new key or entry of the other build.
func (p *Patrol) countsAlone(ctx context.Context, row *defaultRow, full string, other defaultSide) (bool, error) {
	if newEntry(other.rows, full) {
		return false, nil
	}

	known, err := settingrows.ProbeKey(func(doc []byte) error {
		_, rerr := p.settings.ShowBy(ctx, other.bin, other.from, doc)

		return rerr
	}, row.feature+"."+row.raw)

	switch {
	case errors.Is(err, proc.ErrStopped) || ctx.Err() != nil:
		return false, err
	case known == settingrows.KeyUnknown:
		return false, nil
	case known == settingrows.KeyLoads:
		return true, nil
	}

	at := strings.LastIndexByte(full, '.')

	return at > 0 && holdsDefault(other.rows, full[:at]), nil
}

// changedDefaults are the keys whose value main's build at base and the one at candidate, run as from, show otherwise for
// the same doc.
func (p *Patrol) changedDefaults(ctx context.Context, base, candidate string, from config.Origin, doc []byte,
) ([]tracker.DefaultChange, error) {
	sides := [2]defaultSide{{bin: base, from: config.Own()}, {bin: candidate, from: from}}

	for i := range sides {
		v, err := p.settings.ViewBy(ctx, sides[i].bin, sides[i].from, doc)
		if err != nil {
			return nil, err
		}

		sides[i].rows = defaultRows(v)
	}

	was, now := sides[0], sides[1]
	keys := slices.Sorted(maps.Keys(was.rows))

	for k := range now.rows {
		if _, ok := was.rows[k]; !ok {
			keys = append(keys, k)
		}
	}

	slices.Sort(keys)

	var out []tracker.DefaultChange

	for _, full := range keys {
		change, err := p.changedDefault(ctx, full, was, now)
		if err != nil {
			return nil, err
		}

		if change != nil {
			out = append(out, *change)
		}
	}

	return out, nil
}

// emptyList is a view's value of a list with no entries.
const emptyList = "[]"

// changedDefault is the change of the key full, nil for none.
func (p *Patrol) changedDefault(ctx context.Context, full string, was, now defaultSide) (*tracker.DefaultChange, error) {
	leaf, _, _ := strings.Cut(full[strings.LastIndexByte(full, '.')+1:], "[")
	if descriptive(leaf) {
		return nil, nil //nolint:nilnil // no change
	}

	old, had := was.rows[full]
	cur, has := now.rows[full]

	row := cur
	if !has {
		row = old
	}

	before, after := old.Value, cur.Value

	switch {
	case had && has:
	case had && old.Value == emptyList && len(entriesUnder(now.rows, full)) > 0:
		after = "[" + strings.Join(entriesUnder(now.rows, full), ", ") + "]"
	case has && cur.Value == emptyList && len(entriesUnder(was.rows, full)) > 0:
		before = "[" + strings.Join(entriesUnder(was.rows, full), ", ") + "]"
	default:
		other := was
		if had {
			other = now
		}

		counts, err := p.countsAlone(ctx, &row, full, other)
		if err != nil || !counts {
			return nil, err
		}
	}

	if before == after {
		return nil, nil //nolint:nilnil // no change
	}

	builtin := after
	if p.settings.Secret(row.feature+"."+row.raw) || before == settingrows.Redacted || after == settingrows.Redacted {
		before, after, builtin = settingrows.Redacted, settingrows.Redacted, settingrows.Redacted
	}

	return &tracker.DefaultChange{Feature: row.feature, Key: row.key, Was: before, Value: after, Builtin: builtin,
		Doc: cmp.Or(cur.Doc, old.Doc), Zero: cmp.Or(cur.Zero, old.Zero), Store: cmp.Or(cur.Store, old.Store), Set: cur.Set}, nil
}
