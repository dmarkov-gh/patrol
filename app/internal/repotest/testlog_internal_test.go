package repotest

import (
	"strings"
	"testing"
)

func TestTrimTestlog(t *testing.T) {
	t.Parallel()

	temps := []string{"/var/T", "/private/var/T"}

	tests := []struct {
		name      string
		log, want []string
	}{
		{"empty", nil, nil},
		{
			"temp paths under either spelling",
			[]string{"open /var/T", "stat /var/T/a/b", "open /private/var/T/a", "stat /private/var/T", "open /var/T/a b"},
			nil,
		},
		{
			"paths outside the temp dir",
			[]string{"open /var/Tother/a", "stat /var", "open /var/T/../mod/a.go", "open testdata/a", "stat ../b", "getenv /var/T/a"},
			[]string{"open /var/Tother/a", "stat /var", "open /var/T/../mod/a.go", "open testdata/a", "stat ../b", "getenv /var/T/a"},
		},
		{
			"repeats",
			[]string{"getenv HOME", "open /mod/a", "stat /mod/a", "getenv HOME", "open /mod/a", "open b", "open b", "stat /mod/a"},
			[]string{"getenv HOME", "open /mod/a", "stat /mod/a", "open b"},
		},
		{
			"an equal line after a chdir",
			[]string{"open a", "chdir /mod/x", "open a", "open a", "chdir /mod/x", "open a", "chdir /var/T/x"},
			[]string{"open a", "chdir /mod/x", "open a", "chdir /mod/x", "open a", "chdir /var/T/x"},
		},
	}
	for _, tc := range tests {
		if got, want := string(trimTestlog(testlog(tc.log), temps)), string(testlog(tc.want)); got != want {
			t.Errorf("%s: trimTestlog = %q, want %q", tc.name, got, want)
		}
	}
}

// testlog is the file a test binary leaves go test for lines.
func testlog(lines []string) []byte {
	return []byte(strings.Join(append([]string{"# test log"}, lines...), "\n") + "\n")
}
