package patrol

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"patrol/internal/config"
	"patrol/internal/confine"
	"patrol/internal/dashboard"
	"patrol/internal/issueflow"
	"patrol/internal/paths"
	"patrol/internal/proposal"
	"patrol/internal/tracker"
)

const (
	heldConfig = "old: 1\na: 1\nb: 1\nc: 1\n"
	cardValue  = "v4lue"
	cardConfig = heldConfig + "new: " + cardValue + "\n"
)

// oldBuild is a build stub whose `config check -f FILE` refuses a config holding key at its root and quotes it.
func oldBuild(key, name string) string {
	return "#!/bin/sh\n# " + name + "\n[ \"$3\" = -f ] || exit 0\ngrep -q '^" + key + ":' \"$4\" || exit 0\ncat \"$4\" >&2\nexit 1\n"
}

// logOf is what p logs from now on, its board's lines included.
func logOf(p *Patrol) *bytes.Buffer {
	var buf bytes.Buffer

	p.board.SetLogger(slog.New(slog.NewTextHandler(&buf, nil)))

	return &buf
}

// wantNowhere fails when text is in the log, a proposal's note, an event or a message.
func wantNowhere(t *testing.T, p *Patrol, logged *bytes.Buffer, text string) {
	t.Helper()

	if strings.Contains(logged.String(), text) {
		t.Errorf("the log holds %q:\n%s", text, logged)
	}

	for _, q := range []string{`SELECT count(*) FROM proposal WHERE instr(note, ?)`, `SELECT count(*) FROM event WHERE instr(text || payload, ?)`,
		`SELECT count(*) FROM delivery WHERE instr(body || coalesce(blocks, ''), ?)`} {
		var n int

		noErr(t, p.db.QueryRowContext(t.Context(), q, text).Scan(&n))

		if n != 0 {
			t.Errorf("%s: %d rows hold %q", q, n, text)
		}
	}
}

// cardPatrol is mainPatrol whose running bin/patrol refuses the key new, with the open values card of the landed issue
// 7 that sets it; the reload's build refuses only the key refused.
func cardPatrol(t *testing.T, refused string) (p *Patrol, cfg string, id int64) {
	t.Helper()

	p, _, _ = mainPatrol(t)
	p.SetProposals(proposal.New(p.db), func(*proposal.Proposal) proposal.Hooks { return proposal.Hooks{} })
	cfg = filepath.Join(p.paths.Root, proposal.ConfigFile)
	writeBin(t, p, "patrol", oldBuild("new", "running"))
	writeConfig(t, cfg, heldConfig)

	id = openCard(t, p, 7, cardConfig)

	p.buildFn = func(_ context.Context, tmp string) error {
		return os.WriteFile(tmp, []byte(oldBuild(refused, "new build")), 0o755)
	}

	return p, cfg, id
}

// openCard is the open values card the landed issue leaves for config.yml as it is now.
func openCard(t *testing.T, p *Patrol, issue int64, data string) int64 {
	t.Helper()

	ctx := t.Context()

	_, seen, err := proposal.Current(p.paths.Root, proposal.ConfigFile)
	noErr(t, err)

	pr, err := p.proposals.Add(ctx, &proposal.Draft{Author: "coder", Issue: issue, Target: proposal.Plain, Root: p.paths.Root,
		Path: proposal.ConfigFile, Why: "key", Data: []byte(data)})
	noErr(t, err)
	noErr(t, p.proposals.SetCheck(ctx, pr.ID, "tree", seen, true))
	noErr(t, p.proposals.Landed(ctx, issue, "abc"))

	return pr.ID
}

// userApplies is the page's Apply of the card.
func userApplies(t *testing.T, p *Patrol, id int64) *proposal.Proposal {
	t.Helper()

	_, seen, err := proposal.Current(p.paths.Root, proposal.ConfigFile)
	noErr(t, err)

	running := func(ctx context.Context, _ *proposal.Proposal, data []byte) error { return p.CheckRunning(ctx, data) }

	_, err = p.proposals.Apply(t.Context(), id, seen, proposal.Hooks{Running: running})
	noErr(t, err)

	pr, err := p.proposals.Get(t.Context(), id)
	noErr(t, err)

	return pr
}

func TestLandCheckOfACard(t *testing.T) {
	t.Parallel()

	p, root := proposalPatrol(t)
	ctx := t.Context()
	cfg := filepath.Join(root, proposal.ConfigFile)
	p.paths = &paths.Paths{Root: root, Work: filepath.Join(t.TempDir(), "_work")}
	p.buildCheck = func(context.Context, string, []byte) error { return errors.New("the land checked the card") }

	writeConfig(t, cfg, heldConfig)

	pr, err := p.proposals.Add(ctx, &proposal.Draft{Author: "coder", Issue: 7, Target: proposal.Plain, Root: root,
		Path: proposal.ConfigFile, Why: "key", Data: []byte(cardConfig)})
	noErr(t, err)

	if err = p.landCheck(ctx, 7, "/lane"); !errors.Is(err, issueflow.ErrStale) {
		t.Fatalf("an unchecked config.yml: %v, want ErrStale", err)
	}

	noErr(t, p.proposals.SetCheck(ctx, pr.ID, "tree", proposal.Sum([]byte(heldConfig)), true))

	if err = p.landCheck(ctx, 7, "/lane"); err != nil {
		t.Fatalf("a card: %v, want the land free of it", err)
	}

	writeConfig(t, cfg, "a: 2\n")

	if err = p.landCheck(ctx, 7, "/lane"); !errors.Is(err, issueflow.ErrStale) {
		t.Errorf("a config.yml changed since its check: %v, want ErrStale", err)
	}
}

func TestAcceptsConfigMasksTheFile(t *testing.T) {
	const refusal = "r3fusal"

	maskErr := errors.New("cannot mask")

	for name, tc := range map[string]struct {
		mask    func([]byte) ([]byte, error)
		build   error
		confine error
		exit    string
		want    bool
		builds  int
	}{
		"accepts":        {mask: func([]byte) ([]byte, error) { return []byte("token: masked\n"), nil }, exit: "0", want: true, builds: 1},
		"refuses":        {mask: func([]byte) ([]byte, error) { return []byte("token: masked\n"), nil }, exit: "1", builds: 1},
		"does not build": {mask: func(b []byte) ([]byte, error) { return b, nil }, build: errors.New("compile error"), builds: 1},
		"cannot mask":    {mask: func([]byte) ([]byte, error) { return nil, maskErr }},
		"not confined":   {mask: func(b []byte) ([]byte, error) { return b, nil }, confine: confine.ErrConfine, builds: 1},
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("PATROL_TEST_TOKEN", "s3cret")

			p, root := proposalPatrol(t)
			p.paths = &paths.Paths{Root: root}
			p.settings.Mask = tc.mask
			p.board = dashboard.NewKeeper("", testManifest(), jobSpecs())
			logged := logOf(p)

			writeConfig(t, filepath.Join(root, proposal.ConfigFile), "token: s3cret\n")

			_, err := p.proposals.Add(t.Context(), &proposal.Draft{Author: "coder", Issue: 7, Target: proposal.Plain, Root: root,
				Path: proposal.ConfigFile, Why: "key", Data: []byte("token: s3cret\nnew: 1\n")})
			noErr(t, err)

			out, builds := t.TempDir(), 0
			seen, env := filepath.Join(out, "seen"), filepath.Join(out, "env")
			script := "#!/bin/sh\ncat \"$4\" > '" + seen + "'\nenv > '" + env + "'\necho " + refusal + " >&2\nexit " + tc.exit + "\n"
			p.settings.By.Build = func(_ context.Context, dir, bin string) error {
				builds++

				if dir != "/lane/app" {
					t.Errorf("built %s, want the lane's app", dir)
				}

				return errors.Join(tc.build, os.WriteFile(bin, []byte(script), 0o700))
			}

			p.settings.By.Check = func(ctx context.Context, bin string, from config.Origin, cfg string) error {
				if reflect.DeepEqual(from, config.Own()) || reflect.DeepEqual(from, config.Origin{}) {
					t.Errorf("the lane's build runs as %+v, want a worktree's", from)
				}

				if tc.confine != nil {
					return tc.confine
				}

				// A session's sandbox takes no second one.
				return p.checkBy(ctx, bin, config.Own(), cfg)
			}

			file, got, err := p.acceptsConfig(t.Context(), "/lane")
			if !errors.Is(err, tc.confine) {
				t.Fatalf("error %v, want %v", err, tc.confine)
			}

			if got != tc.want || builds != tc.builds || file != proposal.Sum([]byte("token: s3cret\n")) {
				t.Errorf("accepted %t of %s after %d builds, want %t after %d", got, file, builds, tc.want, tc.builds)
			}

			wantNowhere(t, p, logged, refusal)

			if tc.exit == "" {
				return
			}

			if data := readBin(t, seen); data != "token: masked\n" {
				t.Errorf("the build read %q, want the masked copy", data)
			}

			wantHostEnv(t, readBin(t, env))
		})
	}
}

// wantHostEnv fails unless env, printed by a sh script, has HOME and PATH and of the rest only TMPDIR and sh's own.
func wantHostEnv(t *testing.T, env string) {
	t.Helper()

	var got []string

	for l := range strings.Lines(env) {
		key, _, _ := strings.Cut(l, "=")
		if !slices.Contains([]string{"PWD", "OLDPWD", "SHLVL", "_"}, key) {
			got = append(got, key)
		}
	}

	slices.Sort(got)

	if got = slices.DeleteFunc(got, func(k string) bool { return k == "TMPDIR" }); !slices.Equal(got, []string{"HOME", "PATH"}) {
		t.Errorf("the build got %q besides TMPDIR, want HOME and PATH", got)
	}
}

// Neither the land nor a reload whose build takes the new key writes a card the user has not applied.
func TestCardWaitsForApply(t *testing.T) {
	t.Parallel()

	p, cfg, id := cardPatrol(t, "other")

	p.filesLanded(t.Context(), 7)

	_ = p.reload(t.Context()) // the stub exec returns, so the reload ends with its error

	pr, err := p.proposals.Get(t.Context(), id)
	noErr(t, err)

	if got := readBin(t, cfg); got != heldConfig || pr.State != proposal.Open || !pr.Card || pr.AgreedAt != 0 ||
		!strings.Contains(readBin(t, filepath.Join(p.paths.Root, "bin", "patrol")), "# new build") {
		t.Errorf("config.yml %q, card %+v; want the new build and the card as they were", got, pr)
	}
}

func TestReloadWritesAgreedCard(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		refused, now, want, note string
	}{
		"the same file":         {refused: "other", now: heldConfig, want: cardConfig},
		"another key changed":   {refused: "other", now: strings.Replace(heldConfig, "old: 1", "old: 2", 1), want: strings.Replace(cardConfig, "old: 1", "old: 2", 1)},
		"the same key by hand":  {refused: "other", now: heldConfig + "new: 5\n", note: noteMoved},
		"the new build refuses": {refused: "new", now: heldConfig, note: noteRefused},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			p, cfg, id := cardPatrol(t, tc.refused)
			logged := logOf(p)

			if pr := userApplies(t, p, id); pr.AgreedAt == 0 || pr.State != proposal.Open || readBin(t, cfg) != heldConfig {
				t.Fatalf("after Apply %+v, config.yml %q; want the consent kept and the file as it was", pr, readBin(t, cfg))
			}

			writeConfig(t, cfg, tc.now)

			_ = p.reload(t.Context())

			pr, err := p.proposals.Get(t.Context(), id)
			noErr(t, err)

			wantNowhere(t, p, logged, cardValue)

			got := readBin(t, cfg)

			if tc.note == "" {
				if got != tc.want || pr.State != proposal.Applied {
					t.Errorf("config.yml %q, card %+v; want it written", got, pr)
				}

				return
			}

			if got != tc.now || pr.State != proposal.Open || pr.AgreedAt != 0 || pr.Note != tc.note {
				t.Errorf("config.yml %q, card %+v; want the file as it was and the consent taken back", got, pr)
			}
		})
	}
}

// One reload writes every agreed card, also when bin/patrol takes them by then.
func TestReloadWritesTwoAgreedCards(t *testing.T) {
	t.Parallel()

	p, cfg, first := cardPatrol(t, "other")
	ctx := t.Context()
	logged := logOf(p)

	writeBin(t, p, "patrol", oldBuild("old", "running"))

	cards := []int64{first, openCard(t, p, 8, strings.Replace(heldConfig, "old: 1", "old: "+cardValue, 1))}

	for _, id := range cards {
		if got := userApplies(t, p, id); !got.Consented() {
			t.Fatalf("after Apply %+v, want the consent kept", got)
		}
	}

	writeBin(t, p, "patrol", oldBuild("other", "running"))

	_ = p.reload(ctx)

	if got, want := readBin(t, cfg), strings.Replace(cardConfig, "old: 1", "old: "+cardValue, 1); got != want {
		t.Errorf("config.yml %q, want both changes %q", got, want)
	}

	for _, id := range cards {
		if got, gerr := p.proposals.Get(ctx, id); gerr != nil || got.State != proposal.Applied {
			t.Errorf("card %+v, %v; want it applied", got, gerr)
		}
	}

	wantNowhere(t, p, logged, cardValue)
}

// A start writes the landed config.yml before its migrations run.
func TestWritePendingConfigOnUnmigratedDB(t *testing.T) {
	t.Parallel()

	p, _, cfg, bin := renamePatrol(t, "new")
	noErr(t, p.buildFn(t.Context(), stagedBuild(bin)))

	for _, col := range []string{"applied_settings", "card", "base_content", "check_tree", "check_file", "agreed_at"} {
		_, err := p.db.ExecContext(t.Context(), `ALTER TABLE proposal DROP COLUMN `+col)
		noErr(t, err)
	}

	var err error

	p.proposals, err = proposal.Unmigrated(t.Context(), p.db)
	noErr(t, err)
	noErr(t, p.writePendingConfig(t.Context(), stagedBuild(bin), nil))

	if got := readBin(t, cfg); got != "new: 1\n" {
		t.Errorf("config.yml %q; want the landed one", got)
	}
}

func TestSettleCards(t *testing.T) {
	t.Parallel()

	for name, reject := range map[string]bool{"applied": false, "rejected": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			p, cfg, id := cardPatrol(t, "other")
			ctx := t.Context()

			writeBin(t, p, "patrol", oldBuild("other", "running"))

			exec1(t, p, `INSERT INTO item (id, created, updated, category, origin, title, state) VALUES (7, 1, 1, 'bug', 'user', 'T', 'landed')`)

			_, err := p.areaRuns().AddItemCheck(ctx, 7, 0, tracker.RoleSteward, &tracker.StepAsk{Text: "look", Bind: tracker.BindAfterLand})
			noErr(t, err)
			noErr(t, p.areaRuns().ArmLanded(ctx, 7))

			// The second card opens once the first is decided and before a tick.
			for _, more := range []string{"", "more: 1\n"} {
				if more != "" {
					id = openCard(t, p, 7, readBin(t, cfg)+more)
				}

				p.settleCards(ctx)

				if list, lerr := p.areaRuns().OpenChecksOfItem(ctx, 7); lerr != nil || len(list) != 1 || list[0].Due != 0 {
					t.Fatalf("checks behind an open card %+v, %v; want one that waits", list, lerr)
				}

				if reject {
					_, err = p.proposals.Reject(ctx, id, "not now")
					noErr(t, err)
				} else {
					userApplies(t, p, id)
				}
			}

			p.settleCards(ctx)

			list, err := p.areaRuns().OpenChecksOfItem(ctx, 7)
			noErr(t, err)

			if reject && len(list) != 0 || !reject && (len(list) != 1 || list[0].Due == 0) {
				t.Errorf("checks %+v once the card was %s", list, name)
			}
		})
	}
}
