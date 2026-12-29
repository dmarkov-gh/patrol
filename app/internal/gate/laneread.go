package gate

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

const laneReadMsg = "patrol policy: a read in the step's own lane, run in a subshell"

const keyDisableSandbox = "dangerouslyDisableSandbox"

// readTool is what a lane read lets one tool take: flags and values are its short option letters without and with a
// value; long are whole option words, one ending in `=` holding its value; longValues take the next word as theirs.
type readTool struct {
	flags, values string
	long          []string
	longValues    []string
	args          int  // what its operands are: argPaths, argSearch, argSed, argText or argEcho
	maxPaths      int  // 0: any number
	digits        bool // `-N` is a count, as in `head -5`
}

const (
	argPaths  = iota // every operand is a path
	argSearch        // a pattern, then paths; with -e or rg --files, paths only
	argSed           // a script, then paths; with -e, paths only
	argText          // every operand is a text
	argEcho          // every word is a text, options too
)

const (
	toolCat   = "cat"
	toolLs    = "ls"
	toolEgrep = "egrep"
	toolFgrep = "fgrep"
	toolCut   = "cut"
	toolSed   = "sed"
	toolHead  = "head"
	toolTail  = "tail"
	toolWc    = "wc"
	toolNl    = "nl"
	toolSort  = "sort"
	toolUniq  = "uniq"
	toolTr    = "tr"
	flagFiles = "--files"
	flagGlob  = "--glob"
)

func readTools() map[string]readTool {
	count := readTool{values: "nc", digits: true}
	grep := readTool{
		flags: "nrlLhHoiEFPcvwxqs", values: "mABCe", long: []string{"--include=", "--exclude=", "--exclude-dir="},
		args: argSearch,
	}

	return map[string]readTool{
		toolCat: {flags: "n"}, toolHead: count, toolTail: count,
		toolWc: {flags: "lwcm"}, toolNl: {long: []string{"-ba"}}, toolLs: {flags: "la1htrSRdT"},
		toolGrep: grep, toolEgrep: grep, toolFgrep: grep,
		cmdRg: {
			flags: "nliFwvco", values: "mABCgte", long: []string{flagFiles, flagGlob + "="}, longValues: []string{flagGlob},
			args: argSearch,
		},
		toolCut: {values: "cdf"}, toolSort: {flags: "rnuVf", values: "kt"}, toolUniq: {flags: "cdui", maxPaths: 1},
		toolTr: {flags: "dsc", args: argText}, wordEcho: {args: argEcho}, toolSed: {flags: "nE", values: "e", args: argSed},
	}
}

// laneReadDecision allows a top-level lane read with the command it runs instead; no verdict for any other call.
func laneReadDecision(c *call, env *Env, nested bool) Decision {
	if nested {
		return Decision{}
	}

	text, ok := laneRead(c, env)
	if !ok {
		return Decision{}
	}

	return Decision{Verdict: Allow, Reason: laneReadMsg, Command: text}
}

// laneRead is the command an issue coder's read-only `cd LANE_DIR && …` or `cd /dev/null; …` call runs instead: built
// from the parsed words in a subshell, every argument quoted and every glob expanded by the gate.
func laneRead(c *call, env *Env) (string, bool) {
	if !env.HoldLane || !env.RootStep || env.StepLane == "" || env.Unsandboxed {
		return "", false
	}

	rc, ok := laneWords(c)
	if !ok || len(rc.Cmds) < 2 {
		return "", false
	}

	dir, ok := laneCd(rc.Cmds, env.StepLane)
	if !ok {
		return "", false
	}

	s := laneScope{dir: dir, lane: env.StepLane}

	var b strings.Builder

	b.WriteString("( ")

	if dir != "" {
		b.WriteString("cd " + shellQuote(dir) + " || exit; ")
	}

	for i, sc := range rc.Cmds[1:] {
		if i > 0 {
			if !restateSep(sc.Sep, sc) {
				return "", false
			}

			b.WriteString(sepText(sc.Sep))
		}

		args, ok := s.read(sc)
		if !ok {
			return "", false
		}

		b.WriteString(sc.Words[0].Text)

		for _, a := range args {
			b.WriteString(" " + shellQuote(a))
		}
	}

	b.WriteString(" )")

	return b.String(), true
}

// laneWords is c with bare `$`s escaped and `2>/dev/null` dropped while its words stay; false when anything else
// would expand, redirect, group, loop or run in the background.
func laneWords(c *call) (*call, bool) {
	rc := c
	if c.Complex {
		cc := split(escapeDollars(c.Text))
		if cc.Complex || !sameWords(c, &cc) {
			return nil, false
		}

		rc = &cc
	}

	if rc.AnyRedirect {
		cc := split(strings.ReplaceAll(rc.Text, "2>/dev/null", ""))
		if cc.AnyRedirect || !sameWords(rc, &cc) {
			return nil, false
		}

		rc = &cc
	}

	return rc, plainCall(rc)
}

// plainCall: c is simple commands of words, none expanding but by a glob, with no assignment or redirect.
func plainCall(c *call) bool {
	if c.Complex || len(c.Subs) > 0 || c.Group || c.Loop || c.Background || c.HiddenSub || c.ArithAssign ||
		len(c.Coprocs) > 0 {
		return false
	}

	return !slices.ContainsFunc(c.Cmds, func(sc command) bool {
		return sc.Assigns || sc.Redir || sc.Redirects || len(sc.Words) == 0 ||
			slices.ContainsFunc(sc.Words, func(w word) bool { return w.Expands && !w.Glob })
	})
}

// laneCd is the dir of the leading cd: a literal dir within lane chained by `;`, a newline or `&&`, or "" for
// `cd /dev/null` chained by `;` or a newline, after which the cwd stays the root.
func laneCd(cmds []command, lane string) (string, bool) {
	cd, sep := cmds[0], cmds[1].Sep
	if !isCd(cd) || cd.Words[0].Text != wordCd || cd.Words[0].Glob || cd.Words[1].Glob {
		return "", false
	}

	dir := cd.Words[1].Text
	if dir == devNull {
		return "", sep == ";" || sep == "\n"
	}

	if !filepath.IsAbs(dir) || dotDot(dir) || !chainSep(sep) {
		return "", false
	}

	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() || !within(dir, lane) {
		return "", false
	}

	return dir, true
}

func dotDot(p string) bool { return slices.Contains(strings.Split(p, "/"), "..") }

// laneScope is where a lane read runs: dir is the cd's dir, "" after `cd /dev/null`.
type laneScope struct {
	dir, lane string
}

// readOpts is what the options of one command said.
type readOpts struct {
	ops       []int    // the indices of its operands
	scripts   []string // sed's -e scripts
	explicit  bool     // -e or rg --files: every operand is a path
	recursive bool     // grep -r
	files     bool     // rg --files
}

// read is the arguments of one later command of a lane read, its path operands checked and its globs expanded.
func (s *laneScope) read(sc command) ([]string, bool) {
	name, words := sc.Words[0], sc.Words[1:]

	spec, ok := readTools()[name.Text]
	if !ok || name.Glob {
		return nil, false
	}

	if spec.args == argEcho {
		if slices.ContainsFunc(words, func(w word) bool { return w.Glob }) {
			return nil, false
		}

		return wordTexts(words), true
	}

	o, ok := spec.options(words)
	if !ok {
		return nil, false
	}

	paths, ok := spec.pathOps(words, &o)
	if !ok {
		return nil, false
	}

	out := make([]string, 0, len(words))
	given := 0

	for i, w := range words {
		if !slices.Contains(paths, i) {
			if w.Glob {
				return nil, false
			}

			out = append(out, w.Text)

			continue
		}

		got, ok := s.path(w)
		if !ok {
			return nil, false
		}

		given += len(got)
		out = append(out, got...)
	}

	if spec.maxPaths > 0 && given > spec.maxPaths || !s.pathless(sc, &o, given) {
		return nil, false
	}

	return out, true
}

func wordTexts(ws []word) []string {
	out := make([]string, len(ws))
	for i, w := range ws {
		out[i] = w.Text
	}

	return out
}

// pathless refuses after `cd /dev/null` a command that would read the root: a path-less ls, rg --files or grep -r, or a
// path-less search that no pipe feeds.
func (s *laneScope) pathless(sc command, o *readOpts, given int) bool {
	if s.dir != "" || given > 0 {
		return true
	}

	name := sc.Words[0].Text
	search := readTools()[name].args == argSearch

	return name != toolLs && !o.files && !o.recursive && (!search || sc.Sep == "|")
}

// options reads the option words of a command: a search tool takes them anywhere, any other only before its first operand.
func (spec *readTool) options(words []word) (readOpts, bool) {
	var o readOpts

	for i := 0; i < len(words); i++ {
		w := words[i]
		if !strings.HasPrefix(w.Text, "-") || w.Text == "-" {
			o.ops = append(o.ops, i)

			continue
		}

		if w.Glob || len(o.ops) > 0 && spec.args != argSearch {
			return o, false
		}

		var next *word
		if i+1 < len(words) {
			next = &words[i+1]
		}

		opt, ok := spec.option(w.Text, next)
		if !ok {
			return o, false
		}

		if opt.took {
			i++
		}

		o.recursive = o.recursive || spec.args == argSearch && strings.ContainsRune(opt.letters, 'r') && opt.short
		o.files = o.files || w.Text == flagFiles
		o.explicit = o.explicit || o.files || opt.value == 'e'

		if opt.value == 'e' && spec.args == argSed {
			o.scripts = append(o.scripts, opt.val)
		}
	}

	return o, true
}

// pathOps are the indices of the path operands of words, after a search pattern or a sed script it checks.
func (spec *readTool) pathOps(words []word, o *readOpts) ([]int, bool) {
	ops := o.ops

	switch spec.args {
	case argText:
		return nil, true
	case argSearch:
		if !o.explicit && len(ops) > 0 {
			ops = ops[1:]
		}
	case argSed:
		if !o.explicit {
			if len(ops) == 0 {
				return nil, false
			}

			o.scripts = append(o.scripts, words[ops[0]].Text)
			ops = ops[1:]
		}

		if len(o.scripts) == 0 || slices.ContainsFunc(o.scripts, func(s string) bool { return !sedReads(s) }) {
			return nil, false
		}
	}

	return ops, true
}

// readOpt is one option word: its no-value letters, the value letter and its value, took when that is the next word.
type readOpt struct {
	letters string
	value   byte
	val     string
	took    bool
	short   bool
}

// option reads the option word t, next the word after it, if any.
func (spec *readTool) option(t string, next *word) (readOpt, bool) {
	for _, l := range spec.long {
		if t == l || strings.HasSuffix(l, "=") && strings.HasPrefix(t, l) {
			return readOpt{}, true
		}
	}

	if slices.Contains(spec.longValues, t) {
		if next == nil || next.Glob {
			return readOpt{}, false
		}

		return readOpt{value: 'g', val: next.Text, took: true}, true
	}

	if spec.digits && isDigits(t[1:]) {
		return readOpt{}, true
	}

	if strings.HasPrefix(t, "--") {
		return readOpt{}, false
	}

	opt := readOpt{short: true}

	for k := 1; k < len(t); k++ {
		switch {
		case strings.IndexByte(spec.flags, t[k]) >= 0:
			opt.letters += string(t[k])
		case strings.IndexByte(spec.values, t[k]) >= 0:
			opt.value, opt.val = t[k], t[k+1:]
			if opt.val != "" {
				return opt, true
			}

			if next == nil || next.Glob {
				return opt, false
			}

			opt.val, opt.took = next.Text, true

			return opt, true
		default:
			return opt, false
		}
	}

	return opt, true
}

// path is a path operand as the command takes it: `-`, a literal path within the lane, or a glob's matches.
func (s *laneScope) path(w word) ([]string, bool) {
	t := w.Text

	switch {
	case t == "-":
		return []string{t}, true
	case t == "" || dotDot(t) || !filepath.IsAbs(t) && s.dir == "":
		return nil, false
	case w.Glob:
		return s.glob(t)
	}

	abs := t
	if !filepath.IsAbs(abs) {
		abs = filepath.Join(s.dir, t)
	}

	return []string{t}, within(abs, s.lane)
}

// glob is the sorted matches of pattern, `*` and `?` only, each within the lane; relative ones for a relative pattern.
func (s *laneScope) glob(pattern string) ([]string, bool) {
	if strings.ContainsAny(pattern, `[\`) || strings.Contains(pattern, "**") {
		return nil, false
	}

	abs := pattern
	if !filepath.IsAbs(abs) {
		abs = filepath.Join(s.dir, pattern)
	}

	matches, ok := s.matches(filepath.Clean(abs))
	if !ok || len(matches) == 0 {
		return nil, false
	}

	slices.Sort(matches)

	for i, m := range matches {
		if !within(m, s.lane) {
			return nil, false
		}

		if !filepath.IsAbs(pattern) {
			rel, err := filepath.Rel(s.dir, m)
			if err != nil || strings.HasPrefix(rel, "-") {
				return nil, false
			}

			matches[i] = rel
		}
	}

	return matches, true
}

// matches walks the absolute pattern segment by segment, listing only dirs within the lane.
func (s *laneScope) matches(abs string) ([]string, bool) {
	segs := strings.Split(strings.TrimPrefix(abs, "/"), "/")
	cands := []string{"/"}

	for _, seg := range segs {
		var next []string

		for _, c := range cands {
			found, ok := s.segment(c, seg)
			if next = append(next, found...); !ok || len(next) > candidatesMax {
				return nil, false
			}
		}

		cands = next
	}

	return cands, true
}

// segment is what the pattern segment seg names in dir c; a glob lists c, which must be within the lane.
func (s *laneScope) segment(c, seg string) ([]string, bool) {
	if !strings.ContainsAny(seg, "*?") {
		if _, err := os.Lstat(filepath.Join(c, seg)); err != nil {
			return nil, true
		}

		return []string{filepath.Join(c, seg)}, true
	}

	if !within(c, s.lane) {
		return nil, false
	}

	entries, err := os.ReadDir(c)
	if err != nil {
		return nil, true
	}

	var out []string

	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".") && !strings.HasPrefix(seg, ".") {
			continue
		}

		if ok, _ := filepath.Match(seg, e.Name()); ok {
			out = append(out, filepath.Join(c, e.Name()))
		}
	}

	return out, true
}

var sedRanges = regexp.MustCompile(`^\d+(,(\d+|\$))?p(;\d+(,(\d+|\$))?p)*$`)

// sedReads: script is, whole, line-range prints or one `s` command with flags only from `g i I p` and digits.
func sedReads(script string) bool {
	return sedRanges.MatchString(script) || sedSubst(script)
}

func sedSubst(script string) bool {
	const delims = 3

	if len(script) <= delims || script[0] != 's' || !strings.ContainsRune("!\"#$%&'()*+,-./:;<=>?@[]^_`{|}~", rune(script[1])) {
		return false
	}

	d, seen, i := script[1], 1, 2

	for ; i < len(script) && seen < delims; i++ {
		switch script[i] {
		case '\\':
			i++
		case d:
			seen++
		}
	}

	return seen == delims && strings.Trim(script[min(i, len(script)):], "giIp0123456789") == ""
}

// unsandboxed: the tool input asks to run outside the sandbox, whatever the value.
func unsandboxed(input map[string]json.RawMessage) bool {
	_, ok := input[keyDisableSandbox]

	return ok
}

// laneAnswer is HookAnswer with input, its command replaced by d.Command, as the input the call runs with.
func laneAnswer(d Decision, input map[string]json.RawMessage) map[string]any {
	a := HookAnswer(d)

	in := maps.Clone(input)
	if in == nil {
		in = map[string]json.RawMessage{}
	}

	cmd, _ := json.Marshal(d.Command) //nolint:errchkjson // a string always encodes
	in["command"] = cmd

	out, _ := a["hookSpecificOutput"].(map[string]any)
	out["updatedInput"] = in

	return a
}
