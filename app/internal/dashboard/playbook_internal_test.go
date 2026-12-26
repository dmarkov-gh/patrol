package dashboard

import (
	"errors"
	"testing"

	"patrol/internal/journal"
	"patrol/internal/web"
)

// usePlaybook is the playbook table of src.
func usePlaybook(t *testing.T, src string) map[string]playbookEntry {
	t.Helper()

	table, err := parsePlaybook([]byte(src))
	if err != nil {
		t.Fatal(err)
	}

	return table
}

func playbookYAML(text string) string {
	return "fixes:\n  - fingerprint: " + journal.Fingerprint(text) + "\n    note: n\n    how: restart it\n    fix: {kind: check, name: docker}\n" +
		"  - fingerprint: abc\n    note: m\n    how: wait\n"
}

func TestPlaybookShipped(t *testing.T) {
	t.Parallel()

	if _, err := parsePlaybook(playbookSource); err != nil {
		t.Fatal(err)
	}

	for name, src := range map[string]string{
		"twice":    "fixes:\n  - {fingerprint: a, how: x}\n  - {fingerprint: a, how: y}\n",
		"no print": "fixes:\n  - {how: x}\n",
		"bad kind": "fixes:\n  - {fingerprint: a, fix: {kind: run, name: x}}\n",
		"no name":  "fixes:\n  - {fingerprint: a, fix: {kind: check}}\n",
	} {
		if _, err := parsePlaybook([]byte(src)); !errors.Is(err, errPlaybook) {
			t.Errorf("%s: %v, want a playbook error", name, err)
		}
	}
}

func TestPlaybookFixMasksDigits(t *testing.T) {
	t.Parallel()

	table := usePlaybook(t, playbookYAML("docker 12 down after 5s"))

	want := web.CauseFix{Kind: "check", Name: "docker", How: "restart it"}
	if got := playbookFix(table, "docker 7 down after 90s"); got != want {
		t.Errorf("fix %+v, want %+v", got, want)
	}

	if got := playbookFix(table, "something else"); got != (web.CauseFix{Kind: "none"}) {
		t.Errorf("unknown text: %+v", got)
	}

	table = usePlaybook(t, "fixes:\n  - {fingerprint: "+journal.Fingerprint("slow")+", how: wait}\n")

	if got := playbookFix(table, "slow"); got != (web.CauseFix{Kind: "none", How: "wait"}) {
		t.Errorf("entry without fix: %+v", got)
	}
}

func TestPlaybookRefreshFix(t *testing.T) {
	t.Parallel()

	table := usePlaybook(t, "fixes:\n  - {fingerprint: "+journal.Fingerprint("slow")+", how: wait, fix: {kind: refresh, name: sessions}}\n")

	want := web.CauseFix{Kind: "refresh", Name: "sessions", How: "wait"}
	if got := playbookFix(table, "slow"); got != want {
		t.Errorf("fix %+v, want %+v", got, want)
	}

	if _, err := parsePlaybook([]byte("fixes:\n  - {fingerprint: a, fix: {kind: refresh}}\n")); !errors.Is(err, errPlaybook) {
		t.Errorf("refresh without a name: %v, want a playbook error", err)
	}
}

func TestShippedPlaybookDiskEntries(t *testing.T) {
	t.Parallel()

	for _, text := range []string{
		"area-logs: 200.5M of 200M", "golangci-lint: 4.0G of 4G", "work-misc: 50.8M of 50M",
		"host-build-go-build: 4.0G of 4G", "item-logs: 3.0G of 3G",
		"area-shots: 800.5M of 800M", "area-shots: 1.1G of 1G", "ask-logs: 310.5M of 300M",
		"item-shots: 1.0G of 1G", "item-shots: 2.0G of 2G",
	} {
		if got := playbookFix(nil, text); got.Kind == "none" || got.How == "" {
			t.Errorf("playbookFix(%q) = %+v, want a fix with a how", text, got)
		}
	}

	if got := playbookFix(nil, "backups: 2.1G of 2G"); got.How == "" {
		t.Errorf("backups over its budget: %+v, want a how", got)
	}
}
