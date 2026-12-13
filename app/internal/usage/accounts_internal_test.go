package usage

import (
	"path/filepath"
	"testing"
	"time"

	"patrol/internal/paths"
	"patrol/internal/store/storetest"
)

func newAccounts(t *testing.T, now *time.Time) *Accounts {
	t.Helper()

	db, err := storetest.Open(t, &paths.Paths{DB: filepath.Join(t.TempDir(), "patrol.db")})
	if err != nil {
		t.Fatal(err)
	}

	return &Accounts{DB: db, Now: func() time.Time { return *now }}
}

func TestAccountsRecord(t *testing.T) {
	t.Parallel()

	now := time.Unix(1794320000, 0)
	a := newAccounts(t, &now)

	if err := a.Record(t.Context(), "work", Limits{Status: "allowed", Windows: []Window{
		{"five_hour", 40, 1794323400, "allowed", 0}, {"seven_day", 10, 1794369600, "allowed", 0}}}); err != nil {
		t.Fatal(err)
	}

	now = now.Add(time.Minute)

	if err := a.Record(t.Context(), "work", Limits{Status: "allowed", Windows: []Window{{"five_hour", 91, 1794323400, "allowed", 0}}}); err != nil {
		t.Fatal(err)
	}

	if err := a.Record(t.Context(), "patrol", Limits{Windows: []Window{{"seven_day", 20, 0, "", 0}}}); err != nil {
		t.Fatal(err)
	}

	got, err := a.Latest(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	if len(got) != 2 || got[0].Key != "patrol" || got[1].Key != "work" {
		t.Fatalf("accounts = %+v, want patrol and work", got)
	}

	work := got[1].Windows
	if len(work) != 2 || work[0].Name != "five_hour" || work[0].Percent != 91 || work[1].Percent != 10 {
		t.Errorf("work windows = %+v, want five_hour 91 and seven_day 10", work)
	}

	if work[0].SeenAt != now.Unix() || work[1].SeenAt != now.Add(-time.Minute).Unix() {
		t.Errorf("window SeenAt = %d and %d, want each window's last report", work[0].SeenAt, work[1].SeenAt)
	}

	// An older observation does not replace a newer one.
	if err = a.Record(t.Context(), "work", Limits{Seen: now.Add(-time.Hour).Unix(), Windows: []Window{{"five_hour", 5, 1794323400, "allowed", 0}}}); err != nil {
		t.Fatal(err)
	}

	if got, _ = a.Latest(t.Context()); got[1].Windows[0].Percent != 91 {
		t.Errorf("an older window replaced the newer: %+v", got[1].Windows)
	}
}

func TestRecordRelogin(t *testing.T) {
	t.Parallel()

	now := time.Unix(1794320000, 0)
	a := newAccounts(t, &now)
	until := now.Add(time.Hour)

	if err := a.Record(t.Context(), "uuid-a", Limits{Status: StatusRejected, Rejected: true, Until: until.Unix(), Windows: []Window{{"five_hour", 100, 0, "", 0}}}); err != nil {
		t.Fatal(err)
	}

	if err := a.Record(t.Context(), "uuid-b", Limits{Status: "allowed", Windows: []Window{{"five_hour", 10, 0, "", 0}}}); err != nil {
		t.Fatal(err)
	}

	got, err := a.Latest(t.Context())
	if err != nil || len(got) != 2 || got[0].Key != "uuid-a" || got[1].Key != "uuid-b" {
		t.Fatalf("Latest = %+v, %v, want uuid-a and uuid-b", got, err)
	}

	if got[0].Windows[0].Percent != 100 || got[1].Windows[0].Percent != 10 {
		t.Errorf("windows = %+v, want each account its own", got)
	}

	if _, ok, _ := a.Rejected(t.Context(), "uuid-a"); !ok {
		t.Error("uuid-a lost its rejection")
	}

	if _, ok, _ := a.Rejected(t.Context(), "uuid-b"); ok {
		t.Error("uuid-b took the rejection of uuid-a")
	}
}

func TestAccountsRejected(t *testing.T) {
	t.Parallel()

	now := time.Unix(1794320000, 0)
	a := newAccounts(t, &now)
	until := now.Add(time.Hour)

	if _, ok, err := a.Rejected(t.Context(), "work"); ok || err != nil {
		t.Fatalf("Rejected before any record = %v, %v", ok, err)
	}

	if err := a.Record(t.Context(), "work", Limits{Status: StatusRejected, Rejected: true, Until: until.Unix()}); err != nil {
		t.Fatal(err)
	}

	if got, ok, _ := a.Rejected(t.Context(), "work"); !ok || !got.Equal(until) {
		t.Errorf("Rejected = %v, %v, want %v, true", got, ok, until)
	}

	// A statusline carries no status and leaves the rejection alone.
	if err := a.Record(t.Context(), "work", Limits{Windows: []Window{{"five_hour", 3, 0, "", 0}}}); err != nil {
		t.Fatal(err)
	}

	if _, ok, _ := a.Rejected(t.Context(), "work"); !ok {
		t.Error("a statusline cleared the rejection")
	}

	now = until.Add(time.Second)

	if _, ok, _ := a.Rejected(t.Context(), "work"); ok {
		t.Error("rejected after its reset time")
	}

	now = now.Add(-time.Hour)

	if err := a.Record(t.Context(), "work", Limits{Status: "allowed"}); err != nil {
		t.Fatal(err)
	}

	if _, ok, _ := a.Rejected(t.Context(), "work"); ok {
		t.Error("an allowed event kept the rejection")
	}
}
