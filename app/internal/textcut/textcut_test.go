package textcut_test

import (
	"testing"

	"patrol/internal/textcut"
)

func TestCuts(t *testing.T) {
	t.Parallel()

	for _, c := range []struct{ name, got, want string }{
		{"first line", textcut.FirstLine("\n  раз \nдва"), "раз"},
		{"one line", textcut.OneLine(" раз\n\tдва  три "), "раз два три"},
		{"cut at n", textcut.Cut("буква", 5), "буква"},
		{"cut past n", textcut.Cut("буквы!", 5), "буквы"},
		{"cut to none", textcut.Cut("буква", 0), ""},
		{"ellipsis at n", textcut.Ellipsis("буква", 5), "буква"},
		{"ellipsis past n", textcut.Ellipsis("буквы!", 5), "буквы…"},
		{"fit at n", textcut.Fit("буква", 5), "буква"},
		{"fit past n", textcut.Fit("буквы!", 5), "букв…"},
		{"bytes at n", textcut.Bytes("як", 4), "як"},
		{"bytes inside a rune", textcut.Bytes("як", 3), "я"},
	} {
		if c.got != c.want {
			t.Errorf("%s: %q, want %q", c.name, c.got, c.want)
		}
	}
}
