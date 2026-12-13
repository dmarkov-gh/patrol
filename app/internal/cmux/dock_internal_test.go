package cmux

import "testing"

func TestHasDockPage(t *testing.T) {
	t.Parallel()

	const page = "http://127.0.0.1:8080/patrol"

	tests := []struct {
		name string
		tabs []Surface
		want bool
	}{
		{"none", nil, false},
		{"exact", []Surface{{Dock: "g", URL: page}}, true},
		{"query", []Surface{{Dock: "g", URL: page + "?in=cmux#/tasks"}}, true},
		{"route", []Surface{{Dock: "g", URL: page + "/x"}}, true},
		{"workspace tab", []Surface{{URL: page + "?in=cmux&wide"}}, false},
		{"longer host", []Surface{{Dock: "g", URL: page + "x"}}, false},
		{"other page", []Surface{{Dock: "g", URL: "https://example.com"}}, false},
		{"empty url", []Surface{{Dock: "g"}}, false},
	}

	for _, tt := range tests {
		if got := HasDockPage(tt.tabs, page); got != tt.want {
			t.Errorf("%s: got %v, want %v", tt.name, got, tt.want)
		}
	}
}
