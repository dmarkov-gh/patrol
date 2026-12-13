package cli

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"patrol/internal/featuregen"
	"patrol/internal/features"
	"patrol/internal/web"
)

func TestFeatureGenerate(t *testing.T) {
	t.Parallel()

	src, err := filepath.Abs("../../features")
	if err != nil {
		t.Fatal(err)
	}

	w := t.TempDir()
	if err = os.MkdirAll(filepath.Join(w, "app", "internal", "featurelist"), 0o750); err != nil {
		t.Fatal(err)
	}

	if err = os.Symlink(src, filepath.Join(w, "app", "features")); err != nil {
		t.Fatal(err)
	}

	if err = generateFeatureList(w); err != nil {
		t.Fatal(err)
	}

	want, err := featuregen.Source(src, "patrol/features")
	if err != nil {
		t.Fatal(err)
	}

	got, err := os.ReadFile(filepath.Join(w, "app", "internal", "featurelist", "zz_features.go"))
	if err != nil {
		t.Fatal(err)
	}

	if !bytes.Equal(got, want) {
		t.Fatal("generated file differs from featuregen.Source")
	}
}

func featureFixture() []web.FeatureRow {
	return []web.FeatureRow{
		{Name: "a", Live: true, Needs: []string{"b", "c"}, LiveChecks: []string{"x"}},
		{Name: "b", Live: true, Needs: []string{"c"}},
		{Name: "c", Live: true, Holder: "work-net", ReadyChecks: []string{"work-net"}, Needs: []string{"a"}},
	}
}

func TestFeatureChain(t *testing.T) {
	t.Parallel()

	chain := featureChain(featureFixture(), "a")
	names := make([]string, 0, len(chain))

	for _, f := range chain {
		names = append(names, f.Name)
	}

	if got := strings.Join(names, ","); got != "a,b,c" {
		t.Errorf("chain = %s, want a,b,c", got)
	}

	if len(featureChain(featureFixture(), "zzz")) != 0 {
		t.Error("unknown name has a chain")
	}
}

func TestFeatureShowPrintsHolderAndChecks(t *testing.T) {
	t.Parallel()

	var out bytes.Buffer

	checks := []web.CheckRow{{Name: "work-net", State: "failing", Output: "no route"}, {Name: "x", State: "ok"}}
	if err := runFeatureShow(&out, "a", featureFixture(), checks, true); err != nil {
		t.Fatal(err)
	}

	for _, want := range []string{"held by: work-net", "ready check work-net: failing (no route)", "live check x: ok"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("missing %q in\n%s", want, out.String())
		}
	}
}

func TestFeatureShowUnknownAndStopped(t *testing.T) {
	t.Parallel()

	var out bytes.Buffer

	var ee exitError
	if err := runFeatureShow(&out, "zzz", featureFixture(), nil, true); !errors.As(err, &ee) || ee.code != exitUsage {
		t.Errorf("unknown: %v", err)
	}

	out.Reset()

	if err := runFeatureShow(&out, "a", featureFixture(), nil, false); err != nil {
		t.Fatal(err)
	}

	if !strings.Contains(out.String(), "not running") || strings.Contains(out.String(), "live check x:") {
		t.Errorf("stopped output:\n%s", out.String())
	}
}

func TestFeatureSwitchGoesThroughThePageCommand(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("PATROL_SESSION", "")

	a := stewardApp(t, "")

	var name string

	for n := range a.Features {
		if features.Switchable(a.Features, n) {
			name = n

			break
		}
	}

	if name == "" {
		t.Skip("no switchable feature in the test app")
	}

	noErr(t, runArgs(t, a, "feature", "off", name))
	noErr(t, runArgs(t, a, "feature", "on", name))

	if got := inboxFiles(t); len(got) != 2 || got[0] != "feature off "+name+"\n" || got[1] != "feature on "+name+"\n" {
		t.Errorf("the inbox holds %q, want the page command both ways", got)
	}

	var n int
	if err := a.DB.QueryRowContext(t.Context(), `SELECT count(*) FROM feature_off`).Scan(&n); err != nil || n != 0 {
		t.Errorf("the CLI wrote the table itself: %d rows, %v", n, err)
	}

	wantUsage(t, "feature off core", runArgs(t, a, "feature", "off", "app"))
}
