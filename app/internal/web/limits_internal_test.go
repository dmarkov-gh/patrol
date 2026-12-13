package web

import (
	"testing"
)

// The window a site sets is what the page's lists, banter pages and board payload carry.
func TestWindowFollowsTheConfig(t *testing.T) {
	t.Parallel()

	cfg := &Config{Manifest: testMan, Addr: defaultAddr}
	cfg.Window = 3

	s, err := New(cfg, nil)
	if err != nil {
		t.Fatal(err)
	}

	var d Dashboard

	s.fill(t.Context(), &d, nil)

	if d.Window != 3 {
		t.Errorf("board window %d, want 3", d.Window)
	}

	all := make([]BanterEntry, 5)
	for i := range all {
		all[i] = entryOf(BanterEvent, int64(i+1), int64(i+1))
	}

	page, err := pageOf(all, len(all), "", true, s.limits.Window)
	if err != nil || len(page.Entries) != 3 || page.Window != 3 || page.Before == "" {
		t.Errorf("banter page %+v, %v, want 3 entries of a window of 3 with more below", page, err)
	}

	other, err := New(&Config{Manifest: testMan, Addr: defaultAddr}, nil)
	if err != nil {
		t.Fatal(err)
	}

	if other.limits.Window != DefaultLimits().Window {
		t.Errorf("default window %d, want %d", other.limits.Window, DefaultLimits().Window)
	}
}
