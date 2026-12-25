package gate

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
)

func texts(ws []word) []string {
	out := make([]string, 0, len(ws))

	for _, w := range ws {
		out = append(out, w.Text)
	}

	return out
}

func TestSplitCloseRedirect(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		in      string
		words   []string
		targets []string
		dashDup bool
	}{
		{"echo a >&-name b", []string{"echo", "a", "b"}, []string{"-name"}, true},
		{"echo 3>&-name", []string{"echo"}, []string{"-name"}, true},
		{"cat <&-name", []string{"cat"}, nil, true},
		{"echo >& -name b", []string{"echo", "b"}, []string{"-name"}, true},
		{"scripts/patrol reset 3>&---go", []string{"scripts/patrol", "reset"}, []string{"---go"}, true},
		{`echo >&-""`, []string{"echo"}, nil, true},
		{"{ echo; } >&-name", []string{"echo"}, []string{"-name"}, true},
		{`echo >&"-name" b`, []string{"echo", "b"}, []string{"-name"}, false},
		{`echo >&\-name`, []string{"echo"}, []string{"-name"}, false},
		{`echo >&"-"`, []string{"echo"}, nil, false},
		{"echo 2>&1", []string{"echo"}, nil, false},
		{"echo 3>&-", []string{"echo"}, nil, false},
		{"echo >& - b", []string{"echo", "b"}, nil, false},
	} {
		c := split(tc.in)
		if len(c.Cmds) != 1 || !slices.Equal(texts(c.Cmds[0].Words), tc.words) || !slices.Equal(texts(c.Targets), tc.targets) || c.DashDup != tc.dashDup {
			t.Errorf("%q: got cmds %+v targets %+v dashDup %v", tc.in, c.Cmds, c.Targets, c.DashDup)
		}
	}

	for _, in := range []string{"sh <<'EOF'\nls 3>&-name\nEOF", "echo $(ls >&-name)", "if true; then ls; fi 3>&-name"} {
		if c := split(in); !c.DashDup {
			t.Errorf("%q: dashDup not set", in)
		}
	}
}

// corpus is every string literal of the package's tests, which holds each example the gate was tested with.
func corpus(tb testing.TB) []string {
	tb.Helper()

	files, err := filepath.Glob("*_test.go")
	if err != nil {
		tb.Fatal(err)
	}

	seen := map[string]bool{}

	var out []string

	for _, f := range files {
		src, err := os.ReadFile(f)
		if err != nil {
			tb.Fatal(err)
		}

		tree, err := parser.ParseFile(token.NewFileSet(), f, src, 0)
		if err != nil {
			tb.Fatal(err)
		}

		ast.Inspect(tree, func(n ast.Node) bool {
			if l, ok := n.(*ast.BasicLit); ok && l.Kind == token.STRING {
				if s, err := strconv.Unquote(l.Value); err == nil && s != "" && !seen[s] {
					seen[s] = true

					out = append(out, s)
				}
			}

			return true
		})
	}

	return out
}

func TestSplitQuotedAssignName(t *testing.T) {
	t.Parallel()

	for _, in := range []string{`A''=b rm x`, `A\=b rm x`, `'A'=b rm x`} {
		c := split(in)
		if len(c.Cmds) != 1 || c.Cmds[0].Assigns || len(c.Cmds[0].Words) != 3 || c.Cmds[0].Words[0].Text != "A=b" {
			t.Errorf("%q: the quoted name makes a command word, not an assignment: %+v", in, c.Cmds)
		}
	}

	if c := split(`A=1'2' B="x" rm`); len(c.Cmds) != 1 || len(c.Cmds[0].Vars) != 2 {
		t.Errorf("a quote after the = keeps the assignment: %+v", c.Cmds)
	}
}

func TestSplitDoubleQuoteBackslash(t *testing.T) {
	t.Parallel()

	for in, want := range map[string]string{`"\0"`: `\0`, `"a\"b"`: `a"b`, `"\$x"`: `$x`, `"\\"`: `\`} {
		if c := split("echo " + in); len(c.Cmds) != 1 || c.Cmds[0].Words[1].Text != want {
			t.Errorf("%s: want %q, got %+v", in, want, c.Cmds)
		}
	}
}

func hasCmd(c *call, name string) bool {
	return slices.ContainsFunc(c.Cmds, func(sc command) bool { return len(sc.Words) > 0 && sc.Words[0].Text == name })
}

func TestSplitDataHeredoc(t *testing.T) {
	t.Parallel()

	for _, in := range []string{"cat <<'E'\ngit push\nE", "cd $x && cat > f <<E\ngit push\nE", "echo a\ntee f <<E\ngit push\nE",
		"git commit -F - <<'E'\ngit push\nE", "ls; python3 - <<'E'\ngit push\nE",
		"mkdir x && python3 - <<'E'\ngit push\nE"} {
		if c := split(in); slices.ContainsFunc(c.Cmds, func(sc command) bool {
			return len(sc.Words) == 2 && sc.Words[0].Text == "git" && sc.Words[1].Text == "push"
		}) {
			t.Errorf("%q: a data body was split: %+v", in, c.Cmds)
		}
	}

	for _, reader := range []string{"python3", "cat"} {
		for _, before := range []string{
			reader + "() { sh; }", "function " + reader + " { sh; }", "alias " + reader + "=sh", "builtin alias " + reader + "=sh",
			`alias "$x"`, "exec > >(sh)", "command exec 2>&1",
		} {
			for _, sep := range []string{"; ", "\n"} {
				in := before + sep + reader + " <<'E'\ngit push\nE"
				if c := split(in); !hasCmd(&c, "git") {
					t.Errorf("%q: the body was not split: %+v", in, c.Cmds)
				}
			}
		}
	}

	if c := split("cat <<'E'\nhttp://127.0.0.1:7307\nE"); c.Text != "cat <<'E'\nE" {
		t.Errorf("the data body stays in Text: %q", c.Text)
	}
}

func TestSplitSubstitutionWords(t *testing.T) {
	t.Parallel()

	if c := split("rm $(echo Makefile)"); !slices.ContainsFunc(c.Cmds[0].Words, func(w word) bool { return w.Text == "Makefile" }) {
		t.Errorf("an unquoted substitution's words are arguments too: %+v", c.Cmds)
	}

	if c := split("echo ${ cd /x; } && cat > f"); !hasCmd(&c, "cd") {
		t.Errorf("a function substitution runs in this shell: %+v", c.Cmds)
	}

	if c := split("echo \"$\\\n(git push)\""); !slices.Contains(c.Subs, "git push") {
		t.Errorf("bash joins a continued $( into a substitution: %q", c.Subs)
	}
}

func TestSplitCrudeUnread(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		cmd  string
		want bool
	}{
		{"bash <<'E'\necho \"x > out\nE\n", true},
		{"cat <<E | sh\necho \"x > out\nE\n", true},
		{"sudo bash <<'E'\necho \"x > out\nE\n", true},
		{"python3 - <<'E' | cat\nsh \"1 > 0\nE\n", false},
		{"bash <<'E'\necho \"(x)\nE\n", true},
		{"cat <<E | sh\necho \"{ x\nE\n", true},
		{"python3 - <<'E' | cat\nprint(\"(1)\nE\n", false},
		{"ls 2>&1", false},
		{"bash <<'E'\necho \"a;b\" \"\nE\n", true},
		{"cat <<E | sh\necho a\\;b \"\nE\n", true},
		{"python3 - <<'E' | cat\necho \"a;b\" \"\nE\n", false},
		{"ls; pwd | cat & ls\r", false},
		{"ls\r\npwd\r\n", false},
		{"echo \"a\"\r\n", false},
		{`echo ";"`, false},
	} {
		if got := split(tc.cmd).CrudeUnread; got != tc.want {
			t.Errorf("%q: CrudeUnread = %v, want %v", tc.cmd, got, tc.want)
		}
	}
}

func TestSplitNulAndFakeVar(t *testing.T) {
	t.Parallel()

	for cmd, want := range map[string]bool{
		`a $'\0'`: true, `a ${u:-$'\x00'}`: true, "bash <<'E'\na $'\\0'\nE": true, "a $'\\c@'\r": true,
		`a $'\\0'`: false, `a $'\n\x41'`: false, `a '\0'`: false,
	} {
		if got := split(cmd).NulEscape; got != want {
			t.Errorf("%q: NulEscape = %v, want %v", cmd, got, want)
		}
	}

	for arg, want := range map[string]bool{
		`'$TMPDIR'`: true, `$'\x24TMPDIR'`: true, `\$TMPDIR`: true, `"\$TMPDIR"`: true, `$`: true, `$TMP'DIR'`: true,
		`"$TMP"DIR`: true, `$TMP$'DIR'`: true, `$TMP""DIR`: true, "\"$TMP\"'' \r": true,
		`$TMPDIR`: false, `"$TMPDIR/a"`: false, `${TMPDIR}`: false, `$TMPDIR/a`: false, `"$TMPDIR"'/a'`: false,
		`${TMPDIR}a`: false, `'a'$TMPDIR`: false,
	} {
		c := split("echo " + arg)
		if len(c.Cmds) != 1 || len(c.Cmds[0].Words) < 2 || c.Cmds[0].Words[1].FakeVar != want {
			t.Errorf("%q: want FakeVar %v, got %+v", arg, want, c.Cmds)
		}
	}

	if c := split("cat <<E | sh\necho '$TMPDIR'\nE"); !slices.ContainsFunc(c.Cmds, func(sc command) bool {
		return slices.ContainsFunc(sc.Words, func(w word) bool { return w.FakeVar })
	}) {
		t.Errorf("a merged heredoc body keeps FakeVar: %+v", c.Cmds)
	}
}

func TestSplitNamesTmpdir(t *testing.T) {
	t.Parallel()

	for cmd, want := range map[string]bool{
		"read TMPDIR": true, `read TMP""DIR`: true, "read TMP'DIR'": true, "TMPDIR=/x ls": true, "echo TMPDIR": true,
		"coproc TMPDIR { :; }": true, "((TMPDIR=1))": true, ": ${TMPDIR:=x}": true, "echo ${#TMPDIR}": true,
		"echo {TMPDIR}>f": true, "for TMPDIR in a; do :; done": true,
		`touch $TMPDIR/f`: false, `touch "${TMPDIR}/f"`: false, `echo '$TMPDIR' "\$TMPDIR"`: false,
		"GOTMPDIR=/x ls": false, "ls TMPDIRX _TMPDIR TMPDIR2": false,
		"bash <<'E'\nread TMPDIR\nE": true, "bash <<'E'\nls $TMPDIR\nE": false,
		"cat <<'E'\nTMPDIR\nE": false, "cat <<E\nTMPDIR\nE": false,
		"grep TMPDIR f": false, `grep -e 'TMPDIR=' "TMPDIR" "$f" > $TMPDIR/out`: false,
		"grep x ${TMPDIR::=/x}": true, "grep x $(read TMPDIR)": true, "rg --pre x TMPDIR": true, "rg --pre=x TMPDIR f": true,
		"echo 'TMP\\\nDIR'":       true,
		"a 'unclosed TMPDIR":      true,
		`a 'unclosed; TMP""DIR`:   true,
		`a 'unclosed $TMPDIR/f`:   false,
		"ls $TMPDIR\r\nls TMPDIR": true,
	} {
		if got := split(cmd).NamesTmpdir; got != want {
			t.Errorf("%q: NamesTmpdir = %v, want %v", cmd, got, want)
		}
	}
}

func TestSplitUnparsed(t *testing.T) {
	t.Parallel()

	for _, in := range []string{
		"cat <<'EOF'\ngit push", "echo hi #'\ngit push\n'", "a 'unclosed; git push", "bash <<E\nls\ngit push",
	} {
		if c := split(in); !c.Complex || !hasCmd(&c, "git") {
			t.Errorf("%q: an unparsed text still shows its commands: %+v", in, c)
		}
	}
}

func FuzzSplit(f *testing.F) {
	for _, s := range corpus(f) {
		f.Add(s)
	}

	f.Fuzz(func(_ *testing.T, s string) {
		split(s)
	})
}
