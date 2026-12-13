package security

import (
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestSandboxKeysAndDomains(t *testing.T) {
	t.Parallel()

	withKey := func(base, key string) string {
		return strings.Replace(base, `"sandbox": {`, `"sandbox": {`+key+`, `, 1)
	}
	nested := strings.Replace(goodWorker, `"allowedDomains"`, `"allowMachLookup": ["x"], "allowedDomains"`, 1)

	const approved = `"enableWeakerNetworkIsolation": true`

	if err := run(t, "egress", fixtureRepo(t, withKey(goodRoot, approved), withKey(goodWorker, approved))); err != nil {
		t.Errorf("approved key: %v", err)
	}

	if err := run(t, "egress", fixtureRepo(t, goodRoot, withKey(goodWorker, `"enableWeakerNetworkIsolation": false`))); err != nil {
		t.Errorf("false key: %v", err)
	}

	binding := strings.Replace(goodWorker, `"allowedDomains"`, `"allowLocalBinding": true, "allowedDomains"`, 1)
	if err := run(t, "egress", fixtureRepo(t, goodRoot, binding)); err != nil {
		t.Errorf("allowLocalBinding: %v", err)
	}

	for want, workerJSON := range map[string]string{
		"unreviewed sandbox key enableUnsandboxedNetwork": withKey(goodWorker, `"enableUnsandboxedNetwork": true`),
		"unreviewed sandbox key network.allowMachLookup":  nested,
	} {
		if err := run(t, "egress", fixtureRepo(t, goodRoot, workerJSON)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("want %q, got %v", want, err)
		}
	}

	for domain, wantErr := range map[string]bool{"buf.build": false, "*.buf.build": true, "evil.example": true} {
		w := strings.Replace(goodWorker, `["proxy.golang.org"]`, `["proxy.golang.org", "`+domain+`"]`, 1)
		if err := run(t, "egress", fixtureRepo(t, goodRoot, w)); (err != nil) != wantErr {
			t.Errorf("worker domain %s: error %v, want error %t", domain, err, wantErr)
		}
	}
}

func TestAllowWrite(t *testing.T) {
	t.Parallel()

	withWrite := func(base, path string) string {
		return strings.Replace(base, `"filesystem": {`, `"filesystem": {"allowWrite": ["`+path+`"], `, 1)
	}

	const pinned = "~/go/pkg/sumdb"

	if err := run(t, "egress", fixtureRepo(t, withWrite(goodRoot, pinned), goodWorker)); err != nil {
		t.Errorf("rootFile pinned path: %v", err)
	}

	if err := run(t, "egress", fixtureRepo(t, withWrite(goodRoot, "~/other"), goodWorker)); err == nil ||
		!strings.Contains(err.Error(), "new allowWrite path ~/other") {
		t.Errorf("rootFile other path: got %v", err)
	}

	if err := run(t, "egress", fixtureRepo(t, goodRoot, withWrite(goodWorker, pinned))); err == nil ||
		!strings.Contains(err.Error(), "new allowWrite path "+pinned) {
		t.Errorf("worker pinned path: got %v", err)
	}
}

func TestSecretsAt(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	git := func(args ...string) {
		t.Helper()

		cmd := exec.CommandContext(t.Context(), "git", append([]string{"-C", root, "-c", "user.name=t", "-c", "user.email=t@x",
			"-c", "commit.gpgsign=false", "-c", "core.hooksPath=/dev/null"}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}

	git("init", "-q")
	write(t, filepath.Join(root, "a.txt"), "nothing here\n")
	// Split literals keep this file out of the repo's own secrets check.
	gl := "glp" + "at-"
	write(t, filepath.Join(root, "d", "b.txt"), "x\ntoken "+gl+"abcdef\n")
	write(t, filepath.Join(root, "app", "internal", "secret", "secret.go"), gl+"\n")
	git("add", ".")
	git("commit", "-q", "-m", "base")
	write(t, filepath.Join(root, "a.txt"), "AK"+"IAABCDEFGHIJKLMNOP\n")

	got, err := SecretsAt(t.Context(), root, "HEAD")
	if err != nil || !slices.Equal(got, []string{"d/b.txt:2"}) {
		t.Errorf("got %v, %v", got, err)
	}
}
