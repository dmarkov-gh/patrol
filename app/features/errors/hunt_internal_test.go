package errors

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"patrol/internal/bus"
	"patrol/internal/features"
	"patrol/internal/paths"
	"patrol/internal/store/storetest"
	"patrol/sdk"
	"patrol/sdk/sdktest"
)

type fakeHost struct {
	Host

	db *sql.DB
}

func (h *fakeHost) Store(string) *sdk.Store { return sdktest.OwnStore(Name, h.db) }

func noErr(t *testing.T, err error) {
	t.Helper()

	if err != nil {
		t.Fatal(err)
	}
}

func huntDB(t *testing.T) *sql.DB {
	t.Helper()

	dir := t.TempDir()
	db, err := storetest.Open(t, &paths.Paths{Root: dir, Work: filepath.Join(dir, "_work"), Run: filepath.Join(dir, ".run"),
		DB: filepath.Join(dir, "patrol.db")})
	noErr(t, err)

	return db
}

func pickedText(files []huntFile) string {
	out := make([]string, 0, len(files))
	for _, f := range files {
		out = append(out, fmt.Sprintf("%s:%d-%d", f.path, f.first, f.first+f.lines-1))
	}

	return strings.Join(out, " ")
}

func TestPickHunt(t *testing.T) {
	t.Parallel()

	const (
		week  = int64(7 * 86400)
		limit = 100
		a     = "app/internal/a/"
		b     = "app/internal/b/"
		c     = "app/features/c/"
		ui    = "ui/src/features/x/"
	)

	now := time.Unix(1_000*week, 0)
	ago := func(weeks int64) int64 { return now.Unix() - weeks*week }
	// done is the hunt that ended so weeks ago, its files whole unless an entry says otherwise.
	done := func(weeks int64, result string, files ...huntFile) hunt {
		return hunt{At: ago(weeks), Ended: ago(weeks) + 60, Result: result, Packages: packagesOf(files), files: files}
	}
	whole := func(path string, lines int) huntFile {
		return huntFile{pkg: packageOf(path), path: path, first: 1, lines: lines, done: true}
	}

	for name, tc := range map[string]struct {
		numstat string
		hunts   []hunt
		changes map[string][]int64
		want    string
	}{
		"most changed first, a second that fits": {
			numstat: "60\t0\t" + a + "a.go\n70\t0\t" + b + "b.go\n30\t0\t" + ui + "parts/x.tsx\n",
			changes: map[string][]int64{b + "b.go": {ago(1), ago(2)}, a + "a.go": {ago(1)}},
			want:    b + "b.go:1-70 " + ui + "parts/x.tsx:1-30",
		},
		"no tests, test data, generated files or other kinds": {
			numstat: "9\t0\t" + a + "a_test.go\n9\t0\t" + a + "testdata/x.go\n9\t0\t" + a + "zz_a.go\n9\t0\t" + a + "a.sql\n" +
				"9\t0\t" + ui + "x.test.tsx\n-\t-\t" + a + "a.png\n",
		},
		"a big package by files": {
			numstat: "60\t0\t" + a + "a.go\n60\t0\t" + a + "b.go\n",
			want:    a + "a.go:1-60",
		},
		"the next part of a big package": {
			numstat: "60\t0\t" + a + "a.go\n60\t0\t" + a + "b.go\n",
			hunts:   []hunt{done(1, "clean", whole(a+"a.go", 60))},
			want:    a + "b.go:1-60",
		},
		"a long file by lines": {
			numstat: "250\t0\t" + a + "a.go\n",
			hunts:   []hunt{done(1, "findings", huntFile{pkg: a, path: a + "a.go", first: 1, lines: 100})},
			want:    a + "a.go:101-200",
		},
		"a failed hunt checks nothing": {
			numstat: "60\t0\t" + a + "a.go\n60\t0\t" + a + "b.go\n",
			hunts:   []hunt{done(1, "timeout", whole(a+"a.go", 60))},
			want:    a + "a.go:1-60",
		},
		"never checked before checked": {
			numstat: "90\t0\t" + a + "a.go\n90\t0\t" + b + "b.go\n",
			hunts:   []hunt{done(20, "clean", whole(a+"a.go", 90))},
			changes: map[string][]int64{a + "a.go": {ago(1), ago(2), ago(3)}},
			want:    b + "b.go:1-90",
		},
		"a cold package before a new file in one just hunted": {
			numstat: "90\t0\t" + a + "a.go\n90\t0\t" + a + "new.go\n90\t0\t" + b + "b.go\n",
			hunts:   []hunt{done(1, "clean", whole(a+"a.go", 90))},
			changes: map[string][]int64{a + "new.go": {ago(1), ago(1)}},
			want:    b + "b.go:1-90",
		},
		"all checked: the oldest": {
			numstat: "90\t0\t" + a + "a.go\n90\t0\t" + b + "b.go\n",
			hunts:   []hunt{done(9, "clean", whole(b+"b.go", 90)), done(3, "clean", whole(a+"a.go", 90))},
			want:    b + "b.go:1-90",
		},
		"all checked: the most changed since": {
			numstat: "90\t0\t" + a + "a.go\n90\t0\t" + c + "c.go\n",
			hunts:   []hunt{done(9, "clean", whole(c+"c.go", 90)), done(3, "answer", whole(a+"a.go", 90))},
			changes: map[string][]int64{a + "a.go": {ago(1), ago(1), ago(2)}, c + "c.go": {ago(20), ago(10)}},
			want:    a + "a.go:1-90",
		},
	} {
		if got := pickedText(pickHunt(parseSources("h", tc.numstat), tc.hunts, tc.changes, now, limit)); got != tc.want {
			t.Errorf("%s: picked %q, want %q", name, got, tc.want)
		}
	}
}

func TestHuntSettle(t *testing.T) {
	t.Parallel()

	const (
		clean  = `INSERT INTO area_run (id, area, kind, started, ended, result, tokens) VALUES (7, 'mechanic', 'message', 1, 2, 'clean', 50)`
		found  = `INSERT INTO area_run (id, area, kind, started, ended, result, tokens, outcome) VALUES (7, 'mechanic', 'message', 1, 2, 'findings', 50, '{"issues":[11,12]}')`
		cut    = `INSERT INTO area_run (id, area, kind, started, ended, result, tokens) VALUES (7, 'mechanic', 'message', 1, 2, 'timeout', 50)`
		going  = `INSERT INTO area_run (id, area, kind, started) VALUES (7, 'mechanic', 'message', 1)`
		read   = `UPDATE delivery SET transport = 'read', taken_by_run = 7`
		failed = `UPDATE delivery SET transport = 'failed', taken_by_run = 7`
	)

	for name, tc := range map[string]struct {
		stmts   []string
		want    string // "state run result tokens issues"
		counted bool
	}{
		"queued":           {nil, "queued 0  0 []", false},
		"requeued":         {[]string{cut, `UPDATE delivery SET transport = 'queued', taken_by_run = 7`}, "queued 0  0 []", false},
		"running":          {[]string{going, `UPDATE delivery SET transport = 'delivered', taken_by_run = 7`}, "running 7  0 []", false},
		"clean":            {[]string{clean, read}, "done 7 clean 50 []", true},
		"findings":         {[]string{found, read}, "done 7 findings 50 [11 12]", true},
		"timed out":        {[]string{cut, failed}, "failed 7 timeout 50 []", false},
		"unanswered":       {[]string{clean, failed}, "failed 7 failed 50 []", false},
		"cancelled":        {[]string{`UPDATE delivery SET transport = 'read', reason = 'cancelled'`}, "failed 0 cancelled 0 []", false},
		"refused":          {[]string{clean, read, `UPDATE delivery SET reason = 'refused: no'`}, "failed 7 refused 50 []", false},
		"message is gone":  {[]string{`DELETE FROM delivery`}, "failed 0 gone 0 []", false},
		"read without run": {[]string{`UPDATE delivery SET transport = 'read'`}, "failed 0 gone 0 []", false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			db, ctx := huntDB(t), t.Context()
			file := huntFile{pkg: "app/internal/a", path: "app/internal/a/a.go", first: 1, lines: 9, done: true}
			noErr(t, queueHunt(ctx, db, "abc", []huntFile{file}, time.Unix(100, 0)))

			for _, s := range tc.stmts {
				if _, err := db.ExecContext(ctx, s); err != nil {
					t.Fatalf("%s: %v", s, err)
				}
			}

			noErr(t, huntRunDone(ctx, db, nil))

			hunts, err := readHunts(ctx, db)
			noErr(t, err)

			h := &hunts[0]
			if got := fmt.Sprint(h.State, " ", h.Run, " ", h.Result, " ", h.Tokens, " ", h.Issues); got != tc.want {
				t.Errorf("hunt %q, want %q", got, tc.want)
			}

			if got := readingsOf(hunts)[file.path].checked > 0; got != tc.counted {
				t.Errorf("file checked %v, want %v", got, tc.counted)
			}

			if h.Ended == 0 {
				return
			}

			for _, s := range []string{`DELETE FROM delivery`, `DELETE FROM area_run`} {
				if _, err = db.ExecContext(ctx, s); err != nil {
					t.Fatalf("%s: %v", s, err)
				}
			}

			pruned, err := readHunts(ctx, db)
			noErr(t, err)

			if p := &pruned[0]; p.Run != 0 || p.State != h.State || p.Result != h.Result || p.Tokens != h.Tokens || !slices.Equal(p.Issues, h.Issues) {
				t.Errorf("hunt of a pruned run %+v, want %+v without its run", p.HuntRun, h.HuntRun)
			}
		})
	}
}

func TestHuntDue(t *testing.T) {
	t.Parallel()

	root, db, ctx := t.TempDir(), huntDB(t), t.Context()
	git := func(args ...string) {
		t.Helper()

		argv := append([]string{"-C", root, "-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false"}, args...)
		if out, err := exec.CommandContext(ctx, "git", argv...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}

	git("init", "-q", "-b", "main")

	for _, f := range []string{"app/internal/a/a.go", "app/internal/b/b.go", "app/internal/c/c.go", "app/cmd/d.go"} {
		noErr(t, os.MkdirAll(filepath.Dir(filepath.Join(root, f)), 0o755))
		noErr(t, os.WriteFile(filepath.Join(root, f), []byte("package x\n\nvar a = 1\n"), 0o600))
	}

	git("add", ".")
	git("commit", "-q", "-m", "base")

	e := New(&fakeHost{db: db}, Config{Root: root, Lines: 3})
	run := func(ctx context.Context, step string, want int) []hunt {
		t.Helper()
		noErr(t, e.hunt(ctx))

		hunts, err := readHunts(ctx, db)
		noErr(t, err)

		if len(hunts) != want {
			t.Fatalf("%s: %d hunts, want %d", step, len(hunts), want)
		}

		return hunts
	}
	end := func(id int64) {
		t.Helper()

		if _, err := db.ExecContext(ctx, `INSERT INTO area_run (id, area, kind, started, ended, result) VALUES (?, 'mechanic', 'message', 1, 2, 'clean')`, id); err != nil {
			t.Fatal(err)
		}

		if _, err := db.ExecContext(ctx, `UPDATE delivery SET transport = 'read', taken_by_run = ? WHERE transport = 'queued'`, id); err != nil {
			t.Fatal(err)
		}
	}
	forced := features.WithForced(ctx)

	first := run(ctx, "first", 1)[0]

	msgs, err := bus.MessagesTo(ctx, db, agentMechanic, 10, true, time.Now().Unix())
	noErr(t, err)

	if len(msgs) != 1 || !strings.Contains(msgs[0].Body, "app/internal/a/a.go, lines 1-3") || !strings.Contains(msgs[0].Body, first.Head) {
		t.Fatalf("messages %+v, want one naming the file, its lines and the commit", msgs)
	}

	if id, ok := bus.HuntID(msgs[0].Sender, msgs[0].Body); !ok || id != first.ID {
		t.Errorf("message of hunt %d %v, want %d", id, ok, first.ID)
	}

	run(forced, "a forced run while one is open", 1)
	end(1)
	run(ctx, "within the week", 1)
	run(forced, "a forced run", 2)
	end(2)

	if _, err = db.ExecContext(ctx, `UPDATE hunt SET at = at - ?`, int64(huntEvery/time.Second)+1); err != nil {
		t.Fatal(err)
	}

	hunts := run(ctx, "a week later", 3)
	if got := []string{hunts[0].Packages[0], hunts[1].Packages[0], hunts[2].Packages[0]}; !slices.Equal(got,
		[]string{"app/internal/a", "app/internal/b", "app/internal/c"}) {
		t.Errorf("hunts read %q, want each package in turn", got)
	}

	built, err := e.buildHunt(ctx)
	noErr(t, err)

	v, _ := built.(*HuntView)
	if v.Open == nil || v.Open.ID != 3 || len(v.Checked) != 2 || len(v.Unchecked) != 1 || v.Unchecked[0].Name != "app/internal/c" {
		t.Errorf("view %+v, want hunt 3 open, two packages checked and c not", v)
	}
}
