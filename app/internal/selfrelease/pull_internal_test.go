package selfrelease

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
)

func TestReadPull(t *testing.T) {
	t.Parallel()

	const (
		person = `{"author":{"login":%q},"commit":{"author":{"name":%q,"email":%q}}}`
		reply  = "42+ann@users.noreply.github.com"
	)

	head := strings.Repeat("a", 40)
	bob := fmt.Sprintf(person, "bob", "Bob", "bob@example.com")
	ann := fmt.Sprintf(person, "ann", "Ann"+string(rune(0x202e))+" <Doe>", "ann@example.com")

	for name, c := range map[string]struct {
		state, base, commits string
		want                 string // the author, "" for a refused pull request
	}{
		"her commit after another's": {state: "open", base: "main", commits: bob + "," + ann, want: "Ann Doe <ann@example.com>"},
		"only another's commit":      {state: "open", base: "main", commits: bob, want: "ann <" + reply + ">"},
		"a commit of no login": {state: "open", base: "main", want: "ann <" + reply + ">",
			commits: `{"author":null,"commit":{"author":{"name":"Eve","email":"eve@example.com"}}}`},
		"closed":       {state: "closed", base: "main", commits: ann},
		"another base": {state: "open", base: "next", commits: ann},
	} {
		gh := func(_ context.Context, _ string, args ...string) ([]byte, error) {
			if strings.Contains(args[1], "/commits") {
				return []byte("[" + c.commits + "]"), nil
			}

			return fmt.Appendf(nil, `{"title":"Add\na page","state":%q,"html_url":"https://github.com/octo/patrol/pull/7",
				"user":{"login":"ann","id":42},"base":{"ref":%q},"head":{"sha":%q}}`, c.state, c.base, head), nil
		}

		p, err := ReadPull(t.Context(), gh, "/r", 7)

		switch {
		case c.want == "":
			if !errors.Is(err, ErrPull) {
				t.Errorf("%s: %+v, %v; want it refused", name, p, err)
			}
		case err != nil:
			t.Errorf("%s: %v", name, err)
		case fmt.Sprintf("%s <%s>", p.AuthorName, p.AuthorEmail) != c.want || p.Title != "Add a page" || p.Head != head || p.Login != "ann":
			t.Errorf("%s: %+v, want %s", name, p, c.want)
		}
	}
}
