package features

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestCommandLine(t *testing.T) {
	t.Parallel()

	long := Field("text", ArgText).Opt()
	long.Max = 5

	cmd := PageCommand("x", Field("id", ArgID), Enum("step", "code", "review"), Pick("model"), Pick("browser", "none", "cmux"),
		Flag("minor"), Field("ids", ArgIDs).Opt(), Field("repos", ArgPaths).Opt(), Field("item", ArgItem).Opt(), Note())
	capped := PageCommand("y", long)
	chat := PageCommand("chat", Pick("model"), Field("text", ArgLine).Opt())

	for _, tc := range []struct {
		c    Command
		args string
		want string // "": refused
	}{
		{cmd, `{"id":7,"step":"code"}`, "7 code"},
		{cmd, `{"step":"code","id":7,"model":"opus","browser":"cmux","minor":true,"note":"why not"}`, "7 code model=opus browser=cmux minor -- why not"},
		{cmd, `{"id":7,"step":"code","minor":false,"note":"  ","model":null}`, "7 code"},
		{cmd, `{"id":7,"step":"code","ids":[1,2],"repos":["a/b","c"],"item":"DEMO-1"}`, "7 code 1 2 a/b,c DEMO-1"},
		{cmd, `{"id":7,"step":"code","item":12}`, "7 code 12"},
		{cmd, `{"id":7,"step":"code","bogus":1}`, ""},
		{cmd, `{"step":"code"}`, ""},
		{cmd, `{"id":"7","step":"code"}`, ""},
		{cmd, `{"id":7.5,"step":"code"}`, ""},
		{cmd, `{"id":7,"step":"plan"}`, ""},
		{cmd, `{"id":7,"step":"code","browser":"chrome"}`, ""},
		{cmd, `{"id":7,"step":"code","minor":"yes"}`, ""},
		{cmd, `{"id":7,"step":"code","note":"a\u0007b"}`, ""},
		{cmd, `{"id":7,"step":"code","model":"opus x"}`, ""},
		{cmd, `{"id":7,"step":"code","ids":[1,-2]}`, ""},
		{cmd, `{"id":7,"step":"code","item":"x y"}`, ""},
		{capped, `{"text":"12345"}`, "-- 12345"},
		{capped, `{"text":"ёёёёёё"}`, ""},
		{chat, `{"model":"opus","text":"a\nb\tc"}`, "model=opus a\nb\tc"},
		{chat, `{"text":"a\u0001"}`, ""},
	} {
		var fields map[string]json.RawMessage
		if err := json.Unmarshal([]byte(tc.args), &fields); err != nil {
			t.Fatal(err)
		}

		got, err := tc.c.Line(fields)
		if tc.want == "" && err == nil || tc.want != "" && (err != nil || got != tc.want) {
			t.Errorf("%s %s = %q, %v; want %q", tc.c.Name, tc.args, got, err, tc.want)
		}

		if err == nil && !strings.ContainsAny(got, "\n\t") && !tc.c.Accepts(got) {
			t.Errorf("%s does not accept %q", tc.c.Name, got)
		}
	}
}
