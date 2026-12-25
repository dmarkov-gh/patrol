// Package devkube builds the host commands of /devkube from validated arguments; nothing runs through a shell.
package devkube

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"patrol/internal/proc"
)

const (
	verbDeploy   = "deploy"
	verbDown     = "down"
	makefileName = "Makefile"
	flagData     = "-d"
	flagHeader   = "-H"
	argPair      = 2
	flagSet      = "--set"
	flagTools    = "--tools"
	flagFull     = "--full"
	flagVars     = "--vars"
	flagHost     = "--host-path"
	varShell     = "SHELL"
	envValue     = `[A-Za-z0-9_.,:/@+=][A-Za-z0-9_.,:/@+=-]*`
)

var (
	ErrArg = errors.New("bad argument")

	setKey  = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_.,:/+-]*$`)
	setPart = regexp.MustCompile(`^[A-Za-z0-9_.,:/+-]+$`)
	image   = regexp.MustCompile(`^[a-z0-9][A-Za-z0-9_.:/@-]*$`)
	method  = regexp.MustCompile(`^[A-Z]+$`)
	svcPath = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_.]*/[A-Za-z0-9_]+$`)
	varName = regexp.MustCompile(`^[A-Z_][A-Z0-9_]*$`)

	makeTarget = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]*$`)
	deployment = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)
	// makeValue is a make variable value no shell or make expansion can act on, and no option.
	makeValue  = regexp.MustCompile(`^(?:[A-Za-z0-9_.,:/@+=][A-Za-z0-9_.,:/@+=-]*)?$`)
	header     = regexp.MustCompile(`^[A-Za-z0-9-]+: [^\r\n]*$`)
	headerName = regexp.MustCompile(`^[A-Za-z0-9-]+$`)
	envLine    = regexp.MustCompile(`^([A-Z_][A-Z0-9_]*)[ \t]*[?:]?=[ \t]*` +
		`((?:` + envValue + `)?|"(?:` + envValue + `)?"|'(?:` + envValue + `)?')$`)
	envSetLine = regexp.MustCompile(`^([A-Z_][A-Z0-9_]*)[ \t]*[?:]?=[ \t]*("[^"']*"|'[^"']*')$`)
)

type (
	// Config is the devkube section.
	Config struct {
		Ports   Ports               `yaml:"ports"  doc:"the localhost ports a devkube forward may use"`
		Values  string              `yaml:"values" doc:"the helm values file --tools deploys with"`
		Full    string              `yaml:"full"   doc:"the repo's full helm values file --full deploys with; empty refuses --full"`
		Vars    map[string][]string `yaml:"vars"   doc:"make variables NAME=VALUE per repo that devkube deploy --vars passes"`
		Hosts   map[string]Host     `yaml:"hosts"  doc:"per UI repo: the repo whose devkube its test step runs on"`
		Queries map[string]Query    `yaml:"queries" doc:"each a fixed database read: target, service, args and sql with each {arg} in quotes"`

		Makefile  Makefile `yaml:"makefile"   doc:"the targets and variables of the repos' Makefiles that devkube runs and sets"`
		RetryWait string   `yaml:"retry_wait" doc:"the deployment a deploy's retry waits for first; empty waits for none"`

		LeaseMaxAge time.Duration `yaml:"lease_max_age" doc:"how long a namespace lease holds before the next claim may take it"`
		ClaimGrace  time.Duration `yaml:"claim_grace"   doc:"how long a part's fresh lease counts as live before its test step opens"`

		UIReadyTimeout time.Duration `yaml:"ui_ready_timeout" doc:"how long devkube wait and ui up wait for a UI build or a deploy"`
		DownTimeout    time.Duration `yaml:"down_timeout" doc:"how long taking a part's devkube down may run"`

		ToolsAuth ToolsAuth `yaml:"tools_auth" doc:"the dev login of devkube http --tools-auth"`
		Sign      Sign      `yaml:"sign"       doc:"the body signature of devkube http --sign"`
	}

	// Makefile names what patrol runs and sets in the Makefile of a repo with a devkube.
	Makefile struct {
		Up         string `yaml:"up"          doc:"the target that creates the devkube anew"`
		Deploy     string `yaml:"deploy"      doc:"the target that deploys into it"`
		Down       string `yaml:"down"        doc:"the target that takes it down"`
		Namespace  string `yaml:"namespace"   doc:"the variable that holds its namespace"`
		Service    string `yaml:"service"     doc:"the variable that holds the repo's service name"`
		Values     string `yaml:"values"      doc:"the variable --tools and --full set to a helm values file"`
		HostPath   string `yaml:"host_path"   doc:"the variable --host-path sets to true"`
		UpArgs     string `yaml:"up_args"     doc:"the variable with the helm args of up, which --set adds to"`
		DeployArgs string `yaml:"deploy_args" doc:"the variable with the helm args of deploy, which --set adds to"`
	}

	// Sign is the HMAC-SHA256 signature of a request body.
	Sign struct {
		Header string `yaml:"header" doc:"the header that carries the hex signature; empty with an empty secret refuses --sign"`
		Secret string `yaml:"secret" doc:"the HMAC key" secret:"true"`
	}

	// Query is one fixed SELECT: Service names the database, Args the values a caller gives, in order, SQL the statement
	// with each arg written as '{arg}'.
	Query struct {
		Target  string   `yaml:"target"  doc:"the db.targets entry it runs on"`
		Service string   `yaml:"service" doc:"the service whose database it reads"`
		Args    []string `yaml:"args"    doc:"the names of the values a caller gives, in order"`
		SQL     string   `yaml:"sql"     doc:"one SELECT, each arg written as '{arg}'"`
	}

	Ports struct {
		First int `yaml:"first" doc:"the first port of the range"`
		Last  int `yaml:"last"  doc:"the last port of the range"`
	}
)

// DefaultConfig is what the devkube section decodes over.
//
//nolint:mnd // the section's defaults
func DefaultConfig() *Config {
	return &Config{
		Ports:       Ports{First: 18080, Last: 18099},
		LeaseMaxAge: LeaseMaxAge, ClaimGrace: ClaimGrace, UIReadyTimeout: UIReadyTimeout, DownTimeout: DownTimeout,
		ToolsAuth: ToolsAuth{TTL: 15 * time.Minute},
		Makefile: Makefile{
			Up: "devkube-up", Deploy: "devkube-deploy", Down: "devkube-down", Namespace: "DEVKUBE_NAMESPACE", Service: "DEVKUBE_SERVICE",
			Values: "DEVKUBE_VALUES", HostPath: "DEVKUBE_HOST_PATH", UpArgs: "DEVKUBE_UP_ARGS", DeployArgs: "DEVKUBE_DEPLOY_ARGS",
		},
	}
}

// Targets are the targets up, deploy and down run, in that order.
func (m *Makefile) Targets() []string { return []string{m.Up, m.Deploy, m.Down} }

func (m *Makefile) variables() []string {
	return []string{m.Namespace, m.Service, m.Values, m.HostPath, m.UpArgs, m.DeployArgs}
}

func (m *Makefile) validate() error {
	for _, t := range m.Targets() {
		if !makeTarget.MatchString(t) {
			return fmt.Errorf("%w: makefile: %q is not a make target", ErrArg, t)
		}
	}

	for _, v := range m.variables() {
		if !varName.MatchString(v) || systemVar(v) {
			return fmt.Errorf("%w: makefile: %q is not a variable patrol may set", ErrArg, v)
		}
	}

	return nil
}

// DownTimeout is the default of down_timeout.
const DownTimeout = 20 * time.Minute

// Down is how long taking a part's devkube down may run; nil or unset: DownTimeout.
func (c *Config) Down() time.Duration {
	if c == nil || c.DownTimeout <= 0 {
		return DownTimeout
	}

	return c.DownTimeout
}

// UIReadyTimeout is the default of ui_ready_timeout.
const UIReadyTimeout = 10 * time.Minute

// UIReady is how long a wait for a UI build or a deploy may run; nil or unset: UIReadyTimeout.
func (c *Config) UIReady() time.Duration {
	if c == nil || c.UIReadyTimeout <= 0 {
		return UIReadyTimeout
	}

	return c.UIReadyTimeout
}

// MaxAge is the lease age past which a claim may take the namespace; nil or unset: LeaseMaxAge.
func (c *Config) MaxAge() time.Duration {
	if c == nil || c.LeaseMaxAge <= 0 {
		return LeaseMaxAge
	}

	return c.LeaseMaxAge
}

// Grace is the age under which a part's lease is live before its test step opens; nil or unset: ClaimGrace.
func (c *Config) Grace() time.Duration {
	if c == nil || c.ClaimGrace <= 0 {
		return ClaimGrace
	}

	return c.ClaimGrace
}

func (c *Config) Validate() error {
	if err := validatePlaces(c); err != nil {
		return err
	}

	if err := c.Makefile.validate(); err != nil {
		return err
	}

	if c.RetryWait != "" && !deployment.MatchString(c.RetryWait) {
		return fmt.Errorf("%w: retry_wait %q is not a deployment name", ErrArg, c.RetryWait)
	}

	if err := validateVars(c.Vars, &c.Makefile); err != nil {
		return err
	}

	if err := c.ToolsAuth.validate(); err != nil {
		return err
	}

	if err := c.Sign.validate(); err != nil {
		return err
	}

	if err := c.validateQueries(); err != nil {
		return err
	}

	return validateHosts(c.Hosts)
}

func validatePlaces(c *Config) error {
	if c.LeaseMaxAge < 0 || c.ClaimGrace < 0 {
		return fmt.Errorf("%w: lease_max_age and claim_grace are not negative", ErrArg)
	}

	if c.Ports.First <= 0 || c.Ports.Last < c.Ports.First || c.Ports.Last > 65535 {
		return fmt.Errorf("%w: ports: first above 0, last from first to 65535", ErrArg)
	}

	if c.Values != "" && !filepath.IsLocal(c.Values) {
		return fmt.Errorf("%w: values %q is not a path in the worktree", ErrArg, c.Values)
	}

	if c.Full != "" && !filepath.IsLocal(c.Full) {
		return fmt.Errorf("%w: full %q is not a path in the worktree", ErrArg, c.Full)
	}

	return nil
}

// validate never prints a value: a swapped header and secret would print the secret.
func (s *Sign) validate() error {
	switch {
	case (s.Header == "") != (s.Secret == ""):
		return fmt.Errorf("%w: sign: set both header and secret, or neither", ErrArg)
	case s.Header != "" && !headerName.MatchString(s.Header):
		return fmt.Errorf("%w: sign: header is not a header name", ErrArg)
	}

	return nil
}

// Signing is the section --sign signs with.
func (c *Config) Signing() (*Sign, error) {
	if c.Sign.Header == "" {
		return nil, fmt.Errorf("%w --sign: kind.devkube.sign is empty", ErrArg)
	}

	return &c.Sign, nil
}

// mac is the lowercase hex HMAC-SHA256 of body.
func (s *Sign) mac(body string) string {
	h := hmac.New(sha256.New, []byte(s.Secret))
	_, _ = h.Write([]byte(body))

	return hex.EncodeToString(h.Sum(nil))
}

func validateHosts(hosts map[string]Host) error {
	for _, repo := range slices.Sorted(maps.Keys(hosts)) {
		h := hosts[repo]

		if !filepath.IsLocal(repo) {
			return fmt.Errorf("%w: hosts %q is not a repo path under REPOS", ErrArg, repo)
		}

		if err := h.Validate(); err != nil {
			return err
		}
	}

	return nil
}

// systemVar: name is a variable make itself acts on.
func systemVar(name string) bool { return name == "MAKEFLAGS" || name == "MAKE" || name == varShell }

// reservedVar: name is a make variable patrol sets or the lease relies on.
func (m *Makefile) reservedVar(name string) bool {
	return systemVar(name) || slices.Contains(m.variables(), name)
}

func validateVars(vars map[string][]string, mk *Makefile) error {
	for _, repo := range slices.Sorted(maps.Keys(vars)) {
		if !filepath.IsLocal(repo) {
			return fmt.Errorf("%w: vars %q is not a repo path under REPOS", ErrArg, repo)
		}

		for _, v := range vars[repo] {
			name, val, ok := strings.Cut(v, "=")

			switch {
			case !ok || !varName.MatchString(name):
				return fmt.Errorf("%w: vars %s: %q is not NAME=VALUE", ErrArg, repo, v)
			case mk.reservedVar(name):
				return fmt.Errorf("%w: vars %s: %s is set by patrol", ErrArg, repo, name)
			case !makeValue.MatchString(val):
				return fmt.Errorf("%w: vars %s: value of %s is not shell-inert", ErrArg, repo, name)
			}
		}
	}

	return nil
}

// varsArgs is repo's entry of vars when asked is set.
func varsArgs(vars map[string][]string, repo string, asked bool) ([]string, error) {
	if !asked {
		return nil, nil
	}

	if len(vars[repo]) == 0 {
		return nil, fmt.Errorf("%w flag %s: kind.devkube.vars has no entry for %q", ErrArg, flagVars, repo)
	}

	return vars[repo], nil
}

// String is the range as the help names it.
func (p Ports) String() string { return fmt.Sprintf("%d-%d", p.First, p.Last) }

func bad(what, v string) error { return fmt.Errorf("%w %s: %q", ErrArg, what, v) }

// PrintRule goes in a second -f file; the system make 3.81 has no --eval.
const PrintRule = "devkube-print-%: ; @printf \"%s\\n\" \"$($*)\"\n"

// PrintTarget is the make target that prints variable name.
func PrintTarget(name string) string { return "devkube-print-" + name }

// Make is the argv of `devkube up|deploy|down W [--tools|--full] [--host-path] [--vars] [--set k=v]…`; W, a known worktree
// of repo. --set reads the Makefile's default of the args variable via read; --vars appends repo's kind.devkube.vars.
func (c *Config) Make(verb, w, repo string, args []string, read func(name string) (string, error)) ([]string, error) {
	mk := &c.Makefile

	target := map[string]string{"up": mk.Up, verbDeploy: mk.Deploy, verbDown: mk.Down}[verb]
	if target == "" {
		return nil, bad("verb", verb)
	}

	f, err := parseMakeFlags(verb, args)
	if err != nil {
		return nil, err
	}

	argv := makeArgv(w, target)

	file, err := valuesFile(c, f.values)
	if err != nil {
		return nil, err
	}

	if file != "" {
		argv = append(argv, mk.Values+"="+file)
	}

	if slices.Contains(f.deploy, flagHost) {
		argv = append(argv, mk.HostPath+"=true")
	}

	vars, err := varsArgs(c.Vars, repo, slices.Contains(f.deploy, flagVars))
	if err != nil {
		return nil, err
	}

	argv = append(argv, vars...)

	if len(f.sets) > 0 {
		name := mk.UpArgs
		if verb == verbDeploy {
			name = mk.DeployArgs
		}

		def, rerr := read(name)
		if rerr != nil {
			return nil, rerr
		}

		argv = append(argv, name+"="+strings.TrimSpace(strings.ReplaceAll(def, "$", "$$")+" "+strings.Join(f.sets, " ")))
	}

	return argv, nil
}

// valuesFile is the helm values file the --tools or --full in flags names, "" for none.
func valuesFile(c *Config, flags []string) (string, error) {
	switch {
	case len(flags) > 1:
		return "", fmt.Errorf("%w flags %s: use one", ErrArg, strings.Join(flags, " "))
	case len(flags) == 0:
		return "", nil
	case flags[0] == flagTools && c.Values == "":
		return "", fmt.Errorf("%w flag --tools: kind.devkube.values is empty", ErrArg)
	case flags[0] == flagTools:
		return c.Values, nil
	case c.Full == "":
		return "", fmt.Errorf("%w flag --full: kind.devkube.full is empty", ErrArg)
	}

	return c.Full, nil
}

// WithHeld is a deploy's flags led by the up's sets (helm takes the last --set of a key), trailed by its --tools or --full.
func WithHeld(verb string, args []string, tools, full bool, sets []string) []string {
	if verb != verbDeploy {
		return args
	}

	out := make([]string, 0, len(args)+2*len(sets)+1)

	for _, s := range sets {
		out = append(out, flagSet, s)
	}

	out = append(out, args...)

	if !slices.Contains(args, flagTools) && !slices.Contains(args, flagFull) {
		switch {
		case tools:
			out = append(out, flagTools)
		case full:
			out = append(out, flagFull)
		}
	}

	return out
}

// SetOperands is the operand of each --set in args.
func SetOperands(args []string) []string {
	var out []string

	for i := 0; i+1 < len(args); i++ {
		if args[i] == flagSet {
			out = append(out, args[i+1])
			i++
		}
	}

	return out
}

// MakeTarget is the argv of `make W TARGET [NAME=VALUE]…` for a target in allowed; a var's value must be shell-inert.
func MakeTarget(w, target string, allowed, vars []string) ([]string, error) {
	if !slices.Contains(allowed, target) {
		list := "none"
		if len(allowed) > 0 {
			list = strings.Join(allowed, ", ")
		}

		return nil, fmt.Errorf("%w make target: %q (allowed: %s)", ErrArg, target, list)
	}

	for _, v := range vars {
		if _, val, _ := strings.Cut(v, "="); !makeValue.MatchString(val) {
			return nil, bad("make variable value", v)
		}
	}

	return makeArgv(w, target, vars...), nil
}

func makeArgv(w, target string, vars ...string) []string {
	return append([]string{"make", "-C", w, "-f", makefileName, target}, vars...)
}

type makeFlags struct {
	values []string // --tools and --full
	deploy []string // --host-path and --vars
	sets   []string
}

func parseMakeFlags(verb string, args []string) (makeFlags, error) {
	var f makeFlags

	for rest := args; len(rest) > 0; {
		arg := rest[0]
		rest = rest[1:]

		switch arg {
		case flagTools, flagFull:
			f.values = append(f.values, arg)
		case flagHost, flagVars:
			if verb != verbDeploy {
				return makeFlags{}, bad("flag", arg)
			}

			f.deploy = append(f.deploy, arg)
		case flagSet:
			if err := checkSetFlag(verb, rest); err != nil {
				return makeFlags{}, err
			}

			f.sets = append(f.sets, "--set "+rest[0])
			rest = rest[1:]
		default:
			return makeFlags{}, bad("flag", arg)
		}
	}

	return f, nil
}

// checkSetFlag refuses a --set on down and one whose operand, the head of rest, is missing or malformed.
func checkSetFlag(verb string, rest []string) error {
	if verb == verbDown || len(rest) == 0 {
		return bad("flag", flagSet)
	}

	return checkSet(rest[0])
}

func checkSet(set string) error {
	k, v, ok := strings.Cut(set, "=")
	if !ok || !setKey.MatchString(k) || !setPart.MatchString(v) {
		return bad("--set", set)
	}

	return nil
}

// CheckMake refuses a worktree where make would read another makefile or a .env the Makefiles include could run code.
func CheckMake(w string) error {
	entries, err := os.ReadDir(w)
	if err != nil {
		return bad("worktree", w)
	}

	if merr := otherMakefile(w, entries); merr != nil {
		return merr
	}

	data, err := os.ReadFile(filepath.Join(w, ".env"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}

	if err != nil {
		return fmt.Errorf("read .env: %w", err)
	}

	inherited := inheritedEnv()

	for i, l := range strings.Split(string(data), "\n") {
		if err := envCheck(strings.TrimSuffix(l, "\r"), inherited); err != nil {
			return fmt.Errorf("%w .env line %d: %q", ErrArg, i+1, l)
		}
	}

	return nil
}

// CheckMakeRun vets the clone s before make runs outside the sandbox: Makefile, *.mk and symlinks (bar node_modules,
// vendor) match checkout r or base, a Makefile or *.mk also followed or applied[rel]'s SHA-256; a differing .env* passes envCheck.
func CheckMakeRun(ctx context.Context, s, r string, base, followed Base, applied map[string][]string) error {
	entries, err := os.ReadDir(s)
	if err != nil {
		return bad("worktree", s)
	}

	if merr := otherMakefile(s, entries); merr != nil {
		return merr
	}

	names, err := checkMakeSources(s, r, base, followed, applied)
	if err != nil {
		return err
	}

	inherited := inheritedEnv()

	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".env") && !strings.HasSuffix(e.Name(), ctmplSuffix) {
			if eerr := checkEnvFile(ctx, s, r, e, base, inherited, names); eerr != nil {
				return eerr
			}
		}
	}

	return nil
}

func checkEnvFile(ctx context.Context, s, r string, e os.DirEntry, base Base, inherited map[string]string,
	names map[string]bool,
) error {
	if !e.Type().IsRegular() {
		return fmt.Errorf("%w %s is not a regular file", ErrArg, e.Name())
	}

	data, err := os.ReadFile(filepath.Join(s, e.Name()))
	if err != nil {
		return fmt.Errorf("read %s: %w", e.Name(), err)
	}

	want, rerr := os.ReadFile(filepath.Join(r, e.Name()))
	same := rerr == nil && bytes.Equal(data, want) || baseHolds(base, e.Name(), false, data)

	lines := strings.Split(string(data), "\n")

	known := inherited
	if !same {
		known = withGoDefaults(ctx, lines, inherited)
	}

	for i, l := range lines {
		k, v, _ := strings.Cut(l, "=")
		if key := strings.Trim(k, " \t?:"); names[key] {
			return fmt.Errorf("%w %s line %d: %s names an include", ErrArg, e.Name(), i+1, key)
		}

		l = strings.TrimSuffix(l, "\r")

		if !same && !envSameAsInherited(l, known) && (envCheck(l, inherited) != nil || envValueUnsafe(l, v)) {
			return fmt.Errorf("%w %s line %d: %q", ErrArg, e.Name(), i+1, l)
		}
	}

	return nil
}

// envValueUnsafe reports whether the value v of the envCheck-valid line l carries a host path or a mount option.
// A quoted `--set` line is judged per word, so its one `=` per pair is allowed.
func envValueUnsafe(l, v string) bool {
	if m := envSetLine.FindStringSubmatch(l); len(m) == 3 && setWords(m[2][1:len(m[2])-1]) {
		for w := range strings.SplitSeq(m[2][1:len(m[2])-1], " ") {
			k, val, _ := strings.Cut(w, "=")
			if w != flagSet && (pathOrListLike(k) || pathOrListLike(val)) {
				return true
			}
		}

		return false
	}

	v = strings.Trim(strings.TrimSpace(v), `"'`)

	return pathOrListLike(v) || strings.Contains(v, "=")
}

func pathOrListLike(s string) bool {
	return strings.HasPrefix(s, "/") || strings.Contains(s, ",") || strings.Contains(s, "..")
}

// checkMakeSources compares bytes with the checkout's and base's, never refs; it returns the variables `include` lines name.
func checkMakeSources(s, r string, base, followed Base, applied map[string][]string) (map[string]bool, error) {
	names := map[string]bool{}

	err := filepath.WalkDir(s, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return fmt.Errorf("walk %s: %w", s, err)
		}

		rel, rerr := filepath.Rel(s, p)
		if rerr != nil {
			return fmt.Errorf("rel %s: %w", p, rerr)
		}

		if d.IsDir() && rel == ".git" {
			return filepath.SkipDir
		}

		return checkMakeEntry(s, r, rel, d, base, followed, names, applied)
	})
	if err != nil {
		return nil, fmt.Errorf("makefiles of %s: %w", s, err)
	}

	return names, nil
}

// ctmplSuffix marks consul-template sources, which make never reads, so CheckMakeRun skips them.
const ctmplSuffix = ".ctmpl"

var (
	includeLine = regexp.MustCompile(`(?m)^[ \t]*-?s?include[ \t]+(.*)$`)
	includeVar  = regexp.MustCompile(`\$[({]([^)}]+)[)}]`)
)

func includable(f string) bool {
	return !strings.HasSuffix(f, ctmplSuffix) &&
		(f == makefileName || strings.HasSuffix(f, ".mk") || strings.HasPrefix(f, ".env"))
}

// collectIncludes adds the variables named by the include lines of the vetted file p to names; a literal operand must
// itself be vetted.
func collectIncludes(p, rel string, names map[string]bool) error {
	data, err := os.ReadFile(p)
	if err != nil {
		return fmt.Errorf("read %s: %w", p, err)
	}

	for _, m := range includeLine.FindAllStringSubmatch(string(data), -1) {
		ops, _, _ := strings.Cut(m[1], "#")

		for f := range strings.FieldsSeq(ops) {
			if strings.Contains(f, "$") {
				for _, v := range includeVar.FindAllStringSubmatch(f, -1) {
					names[v[1]] = true
				}

				continue
			}

			if hasDepsDir(strings.Split(filepath.ToSlash(f), "/")) {
				return fmt.Errorf("%w %s: includes %s from node_modules or vendor", ErrArg, rel, f)
			}

			if !includable(f) {
				return fmt.Errorf("%w %s: includes unvetted %s", ErrArg, rel, f)
			}
		}
	}

	return nil
}

func checkMakeEntry(s, r, rel string, d fs.DirEntry, base, followed Base, names map[string]bool,
	applied map[string][]string,
) error {
	name := d.Name()
	isMk := name == makefileName || strings.HasSuffix(name, ".mk")

	if inDeps(rel) {
		return nil
	}

	if d.Type()&fs.ModeSymlink != 0 {
		return sameLink(s, r, rel, base)
	}

	if d.IsDir() || !isMk {
		return nil
	}

	if !d.Type().IsRegular() {
		return fmt.Errorf("%w %s is not a regular file", ErrArg, rel)
	}

	return vetMakefile(s, r, rel, base, followed, names, applied)
}

func vetMakefile(s, r, rel string, base, followed Base, names map[string]bool, applied map[string][]string) error {
	if !appliedBlob(filepath.Join(s, rel), applied[rel]) && !followedBlob(filepath.Join(s, rel), rel, followed) {
		if err := sameBytes(filepath.Join(s, rel), filepath.Join(r, rel), r, rel, base); err != nil {
			return err
		}
	}

	return collectIncludes(filepath.Join(s, rel), rel, names)
}

// appliedBlob: the file p holds bytes the user applied from a proposal.
func appliedBlob(p string, hashes []string) bool {
	if len(hashes) == 0 {
		return false
	}

	data, err := os.ReadFile(p)
	if err != nil {
		return false
	}

	sum := sha256.Sum256(data)

	return slices.Contains(hashes, hex.EncodeToString(sum[:]))
}

// followedBlob: the file p holds the bytes followed has at rel.
func followedBlob(p, rel string, followed Base) bool {
	data, err := os.ReadFile(p)

	return err == nil && baseHolds(followed, rel, false, data)
}

// inDeps: rel is a path inside a node_modules or vendor dir, not the dir itself.
func inDeps(rel string) bool {
	parts := strings.Split(rel, string(filepath.Separator))

	return hasDepsDir(parts[:len(parts)-1])
}

func hasDepsDir(parts []string) bool {
	return slices.ContainsFunc(parts, func(n string) bool { return n == "node_modules" || n == "vendor" })
}

// baseHolds: base has rel as a symlink (link) or a regular file holding exactly got.
func baseHolds(base Base, rel string, link bool, got []byte) bool {
	if base == nil {
		return false
	}

	data, isLink, ok := base(rel)

	return ok && isLink == link && bytes.Equal(data, got)
}

func sameLink(s, r, rel string, base Base) error {
	got, err := os.Readlink(filepath.Join(s, rel))
	if err != nil {
		return fmt.Errorf("read link %s: %w", rel, err)
	}

	if want, rerr := os.Readlink(filepath.Join(r, rel)); (rerr != nil || want != got) && !baseHolds(base, rel, true, []byte(got)) {
		return fmt.Errorf("%w %s: symlink to %s is not in %s", ErrArg, rel, got, r)
	}

	return nil
}

func sameBytes(wp, rp, r, rel string, base Base) error {
	got, err := os.ReadFile(wp)
	if err != nil {
		return fmt.Errorf("read %s: %w", wp, err)
	}

	want, err := os.ReadFile(rp)

	switch {
	case err == nil && bytes.Equal(got, want), baseHolds(base, rel, false, got):
		return nil
	case errors.Is(err, os.ErrNotExist):
		return fmt.Errorf("%w %s is not in %s", ErrArg, rel, r)
	case err != nil:
		return fmt.Errorf("read %s: %w", rp, err)
	}

	return fmt.Errorf("%w %s differs from %s", ErrArg, rel, rp)
}

func otherMakefile(w string, entries []os.DirEntry) error {
	for _, e := range entries {
		if n := e.Name(); strings.EqualFold(n, "GNUmakefile") || strings.EqualFold(n, "makefile") && n != makefileName {
			return fmt.Errorf("%w worktree: %s holds %s", ErrArg, w, e.Name())
		}
	}

	return nil
}

func inheritedEnv() map[string]string {
	inherited := map[string]string{}

	for _, kv := range os.Environ() {
		k, v, _ := strings.Cut(kv, "=")
		inherited[k] = v
	}

	return inherited
}

// withGoDefaults adds to inherited the Go cache dirs make derives itself, when a line names one it does not inherit.
func withGoDefaults(ctx context.Context, lines []string, inherited map[string]string) map[string]string {
	if !slices.ContainsFunc(lines, func(l string) bool {
		name, _, _ := strings.Cut(l, "=")
		name = strings.TrimRight(name, " \t?:")
		_, ok := inherited[name]

		return !ok && (name == "GOCACHE" || name == "GOMODCACHE")
	}) {
		return inherited
	}

	known := proc.DefaultGoCaches(ctx)
	if known == nil {
		return inherited
	}

	maps.Copy(known, inherited)

	return known
}

// envSameAsInherited reports whether l sets an inherited variable to the value make already gets, quotes included.
// SHELL, which make ignores from its environment, and the names patrol may override for make never count.
func envSameAsInherited(l string, inherited map[string]string) bool {
	m := envLine.FindStringSubmatch(l)
	if m == nil {
		return false
	}

	n := m[1]
	if n == varShell || n == "PATH" || strings.HasPrefix(n, "MAKE") || strings.HasPrefix(n, "GIT_") ||
		strings.HasPrefix(n, "PATROL_") {
		return false
	}

	v, ok := inherited[n]

	return ok && v == m[2]
}

// setWords reports whether s is `--set K=V` pairs separated by single spaces.
func setWords(s string) bool {
	words := strings.Split(s, " ")
	if len(words)%argPair != 0 {
		return false
	}

	for i := 0; i < len(words); i += argPair {
		if words[i] != flagSet || checkSet(words[i+1]) != nil {
			return false
		}
	}

	return true
}

func envComment(l string) error {
	if strings.HasSuffix(l, "\\") || strings.Contains(l, "\r") {
		return ErrArg
	}

	return nil
}

func envCheck(l string, inherited map[string]string) error {
	if strings.TrimSpace(l) == "" || envSameAsInherited(l, inherited) {
		return nil
	}

	if strings.HasPrefix(l, "#") {
		return envComment(l)
	}

	m := envLine.FindStringSubmatch(l)
	if m == nil {
		m = envSetLine.FindStringSubmatch(l)
		if m == nil {
			return ErrArg
		}

		if !setWords(m[2][1 : len(m[2])-1]) {
			return ErrArg
		}
	}

	n := m[1]
	if _, ok := inherited[n]; ok || n == varShell || strings.HasPrefix(n, "MAKE") {
		return ErrArg
	}

	return nil
}

// CheckImage refuses an image reference docker or kind could read as more than a name.
func CheckImage(img string) error {
	if !image.MatchString(img) {
		return bad("image", img)
	}

	return nil
}

// Port is a forwarded port of the namespace.
func (c *Config) Port(s string) (int, error) {
	p, err := strconv.Atoi(s)
	if err != nil || p < c.Ports.First || p > c.Ports.Last {
		return 0, bad("port", s)
	}

	return p, nil
}

// Grpc is the argv of `buf curl` against a forwarded port.
func (c *Config) Grpc(port, call string, args []string) ([]string, error) {
	p, err := c.Port(port)
	if err != nil {
		return nil, err
	}

	if !svcPath.MatchString(call) {
		return nil, bad("method", call)
	}

	argv := []string{"buf", "curl", "--protocol", "grpc", "--http2-prior-knowledge"}

	for rest := args; len(rest) > 0; rest = rest[argPair:] {
		switch {
		case len(rest) < argPair:
			return nil, bad("flags", strings.Join(args, " "))
		case rest[0] == flagData && !strings.HasPrefix(rest[1], "@"),
			rest[0] == flagHeader && header.MatchString(rest[1]):
			argv = append(argv, rest[0], rest[1])
		default:
			return nil, bad("flags", strings.Join(args, " "))
		}
	}

	return append(argv, fmt.Sprintf("http://localhost:%d/%s", p, call)), nil
}

// Request is a parsed `devkube http` call.
type Request struct {
	Method, URL, Body string
	Headers           []string
	Auth              *ToolsSession
	Sign              *Sign
}

// ParseHTTP reads `PORT PATH [-X M] [-H 'K: V']… [-d BODY]`.
func (c *Config) ParseHTTP(args []string) (Request, error) {
	if len(args) < argPair {
		return Request{}, bad("arguments", strings.Join(args, " "))
	}

	p, err := c.Port(args[0])
	if err != nil {
		return Request{}, err
	}

	if !strings.HasPrefix(args[1], "/") || strings.HasPrefix(args[1], "//") || strings.ContainsAny(args[1], " \r\n") {
		return Request{}, bad("path", args[1])
	}

	r := Request{URL: fmt.Sprintf("http://localhost:%d%s", p, args[1])}

	if err := r.flags(args[2:]); err != nil {
		return Request{}, err
	}

	if r.Method == "" {
		r.Method = http.MethodGet
		if r.Body != "" {
			r.Method = http.MethodPost
		}
	}

	return r, nil
}

func (r *Request) flags(rest []string) error {
	for len(rest) > 0 {
		if len(rest) < argPair {
			return bad("flag", rest[0])
		}

		flag, v := rest[0], rest[1]
		rest = rest[argPair:]

		switch {
		case flag == "-X" && method.MatchString(v):
			r.Method = v
		case flag == flagHeader && header.MatchString(v):
			r.Headers = append(r.Headers, v)
		case flag == flagData && !strings.HasPrefix(v, "@"):
			r.Body = v
		default:
			return bad("flag", flag+" "+v)
		}
	}

	return nil
}

const (
	maxParallel = 50
	maxRequests = 200
)

func (r *Request) build(ctx context.Context) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, r.Method, r.URL, strings.NewReader(r.Body))
	if err != nil {
		return nil, fmt.Errorf("build request: %w", err)
	}

	for _, h := range r.Headers {
		k, v, _ := strings.Cut(h, ": ")
		req.Header.Add(k, v)
	}

	if r.Auth != nil {
		r.Auth.apply(req)
	}

	if r.Sign != nil {
		req.Header.Set(r.Sign.Header, r.Sign.mac(r.Body))
	}

	// Either header gets a compressed or partial reply the redactor cannot match.
	if r.Auth != nil || r.Sign != nil {
		req.Header.Del("Accept-Encoding")
		req.Header.Del("Range")
	}

	return req, nil
}

// status sends r and returns the status code, -1 when the request fails.
func (r *Request) status(ctx context.Context, client *http.Client) int {
	req, err := r.build(ctx)
	if err != nil {
		return -1
	}

	resp, err := client.Do(req)
	if err != nil {
		return -1
	}

	defer resp.Body.Close()

	_, _ = io.Copy(io.Discard, resp.Body)

	return resp.StatusCode
}

func newClient() *http.Client {
	return &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

// DoMany sends total copies of r, parallel at a time, and writes the count per status code, then the transport errors, to out.
func DoMany(ctx context.Context, r *Request, parallel, total int, out io.Writer) error {
	if parallel < 1 || parallel > maxParallel {
		return bad("parallel (1-50)", strconv.Itoa(parallel))
	}

	if total < parallel || total > maxRequests {
		return bad("requests (parallel-200)", strconv.Itoa(total))
	}

	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()

	var (
		wg      sync.WaitGroup
		client  = newClient()
		start   = make(chan struct{})
		jobs    = make(chan struct{}, total)
		results = make(chan int, total)
	)

	for range total {
		jobs <- struct{}{}
	}

	close(jobs)

	for range parallel {
		wg.Go(func() {
			<-start

			for range jobs {
				results <- r.status(ctx, client)
			}
		})
	}

	close(start)
	wg.Wait()
	close(results)

	if writeSummary(out, results)[http.StatusUnauthorized] > 0 && r.Auth != nil {
		return r.Auth.drop()
	}

	return nil
}

// writeSummary prints one line per status code in ascending order, then the failed requests (-1), and returns the counts.
func writeSummary(out io.Writer, results <-chan int) map[int]int {
	counts, failed := map[int]int{}, 0

	for code := range results {
		if code < 0 {
			failed++
		} else {
			counts[code]++
		}
	}

	for _, code := range slices.Sorted(maps.Keys(counts)) {
		_, _ = fmt.Fprintf(out, "%d: %d\n", code, counts[code])
	}

	if failed > 0 {
		_, _ = fmt.Fprintf(out, "error: %d\n", failed)
	}

	return counts
}

// Do sends r and writes the status line, the response headers, an empty line, then the body, to out. With Auth or Sign
// the tokens and the secret print as redacted, and a 401 to a cached session logs in again and resends once.
func Do(ctx context.Context, r *Request, out io.Writer) error {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()

	resp, err := r.send(ctx)
	if err != nil {
		return err
	}

	if resp.StatusCode == http.StatusUnauthorized && r.Auth != nil && r.Auth.cached {
		_ = resp.Body.Close()

		if r.Auth, err = r.Auth.renew(ctx); err != nil {
			return err
		}

		if resp, err = r.send(ctx); err != nil {
			return err
		}
	}
	defer resp.Body.Close()

	if r.Auth != nil || r.Sign != nil {
		return r.writeRedacted(resp, out)
	}

	writeHead(out, resp, resp.Header, resp.Status)

	_, err = io.Copy(out, resp.Body)
	if err != nil {
		return fmt.Errorf("copy response: %w", err)
	}

	return nil
}

// send does one request; with Auth or Sign its error holds nothing the server sent.
func (r *Request) send(ctx context.Context) (*http.Response, error) {
	req, err := r.build(ctx)
	if err != nil {
		return nil, err
	}

	resp, err := newClient().Do(req)
	if err != nil {
		if r.Auth != nil || r.Sign != nil {
			err = safeCause(err)
		}

		return nil, fmt.Errorf("send request: %w", err)
	}

	return resp, nil
}

func writeHead(out io.Writer, resp *http.Response, head http.Header, status string) {
	_, _ = fmt.Fprintln(out, resp.Proto, status)

	for _, k := range slices.Sorted(maps.Keys(head)) {
		for _, v := range head[k] {
			_, _ = fmt.Fprintf(out, "%s: %s\n", k, v)
		}
	}

	_, _ = fmt.Fprintln(out)
}

const redacted = "<redacted>"

func (r *Request) writeRedacted(resp *http.Response, out io.Writer) error {
	hide := r.redactor(resp)
	head := http.Header{}

	for k, values := range resp.Header {
		for _, v := range values {
			if r.Auth != nil && k == "Set-Cookie" {
				v = redacted
			}

			head[k] = append(head[k], hide.Replace(v))
		}
	}

	body, err := io.ReadAll(resp.Body)

	writeHead(out, resp, head, hide.Replace(resp.Status))
	_, _ = io.WriteString(out, hide.Replace(string(body)))

	if err != nil {
		return fmt.Errorf("copy response: %w", safeCause(err))
	}

	return nil
}

// redactor replaces the session's and the response's cookie values, the secret and the signature, longest first.
func (r *Request) redactor(resp *http.Response) *strings.Replacer {
	var secrets []string

	if r.Auth != nil {
		secrets = slices.Collect(maps.Values(r.Auth.Cookies))
		for _, c := range resp.Cookies() {
			secrets = append(secrets, c.Value)
		}
	}

	if r.Sign != nil {
		secrets = append(secrets, r.Sign.Secret, r.Sign.mac(r.Body))
	}

	slices.SortFunc(secrets, func(a, b string) int { return len(b) - len(a) })

	pairs := make([]string, 0, argPair*len(secrets))

	for _, s := range secrets {
		if s != "" {
			pairs = append(pairs, s, redacted)
		}
	}

	return strings.NewReplacer(pairs...)
}

// Resolve is w's real path when it is, or lies behind a symlink to, one of known.
func Resolve(w string, known []string) (string, error) {
	if !filepath.IsAbs(w) || hasDotDot(w) {
		return "", bad("worktree", w)
	}

	resolved, err := filepath.EvalSymlinks(w)
	if err != nil {
		return "", bad("worktree", w)
	}

	for _, k := range known {
		if kr, err := filepath.EvalSymlinks(k); err == nil && kr == resolved {
			return resolved, nil
		}
	}

	return "", fmt.Errorf("%w worktree: %q is not a worktree of a task", ErrArg, w)
}

func hasDotDot(p string) bool {
	return slices.Contains(strings.Split(p, "/"), "..")
}

var (
	queryName  = regexp.MustCompile(`^[a-z0-9-]+$`)
	queryValue = regexp.MustCompile(`^[a-z0-9_-]+$`)
	queryHole  = regexp.MustCompile(`\{[^{}]*\}`)
)

// QueryNames are the configured queries, each with its args, as `NAME ARG…`.
func (c *Config) QueryNames() []string {
	out := make([]string, 0, len(c.Queries))

	for _, name := range slices.Sorted(maps.Keys(c.Queries)) {
		out = append(out, strings.Join(append([]string{name}, c.Queries[name].Args...), " "))
	}

	return out
}

// Query renders the named query with values, one per arg, each a lower-case word.
func (c *Config) Query(name string, values []string) (target, sql string, err error) {
	q, ok := c.Queries[name]
	if !ok {
		return "", "", fmt.Errorf("%w: no query %q; configured: %s", ErrArg, name, strings.Join(c.QueryNames(), "; "))
	}

	if len(values) != len(q.Args) {
		return "", "", fmt.Errorf("%w: query %s takes %s", ErrArg, name, strings.Join(q.Args, " "))
	}

	if q.Target == "" {
		return "", "", fmt.Errorf("%w: query %s: its target is empty", ErrArg, name)
	}

	sql = q.SQL

	for k, v := range values {
		if !queryValue.MatchString(v) {
			return "", "", fmt.Errorf("%w: query %s: %s %q is not a lower-case word", ErrArg, name, q.Args[k], v)
		}

		sql = strings.ReplaceAll(sql, "{"+q.Args[k]+"}", v)
	}

	return q.Target + "/" + q.Service, sql, nil
}

func (c *Config) validateQueries() error {
	for _, name := range slices.Sorted(maps.Keys(c.Queries)) {
		q := c.Queries[name]

		if !queryName.MatchString(name) || !queryName.MatchString(q.Service) {
			return fmt.Errorf("%w: queries: %q and its service %q are lower-case words", ErrArg, name, q.Service)
		}

		if q.Target != "" && !queryName.MatchString(q.Target) {
			return fmt.Errorf("%w: queries %s: target %q is not a lower-case word", ErrArg, name, q.Target)
		}

		used := map[string]bool{}

		for _, hole := range queryHole.FindAllString(q.SQL, -1) {
			arg := hole[1 : len(hole)-1]
			if !slices.Contains(q.Args, arg) || !strings.Contains(q.SQL, "'"+hole+"'") {
				return fmt.Errorf("%w: queries %s: {%s} is not a listed arg written as '{%s}'", ErrArg, name, arg, arg)
			}

			used[arg] = true
		}

		for _, arg := range q.Args {
			if !used[arg] {
				return fmt.Errorf("%w: queries %s: arg %q is not used", ErrArg, name, arg)
			}
		}

		if strings.Count(q.SQL, "{") != len(queryHole.FindAllString(q.SQL, -1)) {
			return fmt.Errorf("%w: queries %s: a stray brace", ErrArg, name)
		}
	}

	return nil
}
