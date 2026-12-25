package gate

import (
	"net/url"
	"regexp"
	"slices"
	"strings"
)

// namesSecret reports a resource list that names secrets.
func namesSecret(args []string) bool {
	for _, p := range args {
		for r := range strings.SplitSeq(strings.ToLower(p), ",") {
			if r == "secret" || r == "secrets" || strings.HasPrefix(r, "secret/") || strings.HasPrefix(r, "secrets/") ||
				strings.HasPrefix(r, "secret.") || strings.HasPrefix(r, "secrets.") {
				return true
			}
		}
	}

	return false
}

// glabSecret marks API paths that return credentials.
func glabSecret() []string {
	return []string{
		"variable", "token", "/keys", "deploy_key", "hooks", "secure_files", "integrations", "services", "clusters",
		"remote_mirrors", "runners", "/triggers",
	}
}

// jobTokenScope matches the CI job token settings, whose name holds "token" but which return no credentials.
var jobTokenScope = regexp.MustCompile(`^(/?projects/[^/?#]+)/job_token_scope(/allowlist|/groups_allowlist)?(\?|$)`)

func glabRead() map[string][]string {
	return map[string][]string{
		"mr": {"view", "list", "diff"}, "ci": {"view", "list", "status", "trace", "get"}, "issue": {"view", "list"},
		"release": {"view", "list"}, "repo": {"view"},
	}
}

func glabRegistryWrite() []string {
	return []string{"delete", "del"}
}

func glabScheduleWrite() []string {
	return []string{"create", "delete", "run", "update"}
}

func glabRepoWrite() []string {
	return []string{
		"archive", "clone", "create", "new", "delete", "fork", "mirror", "prune", "publish", "transfer", "update", "members",
		"remote",
	}
}

func glabCIWrite() []string {
	return []string{"cancel", "delete", "run", "run-trig", "trigger", "create", "artifact", "push"}
}

func writeGit() []string {
	return []string{"rm", "mv", "restore", "checkout"}
}

// glabWrite lists the verbs per group that write to GitLab or the local checkout.
func glabWrite() map[string][]string {
	return map[string][]string{
		"mr": {
			"merge", "accept", "close", "reopen", "open", "delete", "del", "update", "note", "rebase", "create", "new", "for",
			"checkout", "revoke", "subscribe", "unsubscribe", "todo", "comment", wordApprove, "unapprove", "sub", "unsub",
		},
		"alias":    {"set", "delete", "import"},
		"ci":       glabCIWrite(),
		"pipe":     glabCIWrite(),
		"pipeline": glabCIWrite(),
		"job":      {"artifact", "push"},
		"issue": {
			"close", "create", "new", "delete", "del", "reopen", "update", "note", "subscribe", "unsubscribe", "comment", "open", "sub",
			"unsub",
		},
		"incident":           {"close", "reopen", "note", "subscribe", "unsubscribe", "comment", "open", "sub", "unsub"},
		"release":            {"create", "new", "delete", "upload", "download"},
		"repo":               glabRepoWrite(),
		"project":            glabRepoWrite(),
		"label":              {"create", "delete", "edit", "new"},
		"milestone":          {"create", "delete", "edit"},
		"schedule":           glabScheduleWrite(),
		"sched":              glabScheduleWrite(),
		"snippet":            {"create", "new"},
		"todo":               {"done"},
		"packages":           {"delete", "upload", "rm", "download", "dl"},
		"container-registry": glabRegistryWrite(),
		"cr":                 glabRegistryWrite(),
		"work-items":         {"create", "delete", "update"},
	}
}

const glabReason = "GitLab writes and secrets stay the user's"

// glabDenied are the groups refused whole: credentials, local state or admin settings.
func glabDenied() []string {
	return []string{
		"variable", "var", "token", "auth", "config", "conf", "deploy-key", "ssh-key", "gpg-key", "securefile", "runner",
		"runner-controller", "cluster", "artifact-registry", "dependency-firewall", "stack", "stacks", "security", "govern",
		"rc", "df", "opentofu", "tf", "terraform", "skills", "duo", "orbit", "mcp",
	}
}

func glabReadMethod(m string) bool {
	m = strings.ToUpper(m)

	return m == "GET" || m == "HEAD"
}

func glabNext(words []word, i int) string {
	if i+1 < len(words) {
		return words[i+1].Text
	}

	return ""
}

// glabWriteFlag reports whether the dash word at i is an api flag that sends data or a non-read method.
func glabWriteFlag(words []word, i int) bool {
	text := words[i].Text

	if strings.HasPrefix(text, "--") {
		name, v, has := strings.Cut(text, "=")

		switch name {
		case "--field", "--raw-field", "--form", "--input":
			return true
		case "--method":
			if !has {
				v = glabNext(words, i)
			}

			return !glabReadMethod(v)
		}

		return false
	}

	if strings.ContainsAny(text, "fF") {
		return true
	}

	if k := strings.IndexByte(text, 'X'); k > 0 {
		v := strings.TrimPrefix(text[k+1:], "=")
		if v == "" {
			v = glabNext(words, i)
		}

		return !glabReadMethod(v)
	}

	return false
}

func judgeGlab(words []word, host string) Decision { //nolint:gocyclo // dispatch over glab verbs
	var (
		positional []string
		isAPI      bool
		apiWrite   bool
		hostname   bool
		expands    bool
	)

	skip := -1 // index of a configured-host value word

	for i, w := range words {
		if i == skip {
			continue
		}

		if w.Expands {
			expands = true

			continue
		}

		if !strings.HasPrefix(w.Text, "-") {
			positional = append(positional, w.Text)

			continue
		}

		if name, _, _ := strings.Cut(w.Text, "="); name == "--hostname" {
			if s, ok := configuredHost(words, i, host); !ok {
				hostname = true
			} else if s > 0 {
				skip = s
			}

			continue
		}

		apiWrite = apiWrite || glabWriteFlag(words, i)
	}

	var first string
	if len(words) > 0 && !words[0].Expands {
		first = words[0].Text
	}

	_, readGroup := glabRead()[first]
	_, writeGroup := glabWrite()[first]
	group := readGroup || writeGroup
	isAPI = slices.Contains(positional, "api")

	if d := glabDenies(positional, first, group); d.Verdict == Deny {
		return d
	}

	if isAPI && apiWrite {
		return Decision{Verdict: Deny, Reason: "patrol policy: glab api writes are not allowed: post through scripts/patrol mr " +
			"ready|reply|describe, retry a job with glab ci retry; put query parameters in the path" + guide}
	}

	if first == "api" {
		if d := glabAPIPaths(literalWords(words[1:], skip-1)); d.Verdict == Deny {
			return d
		}
	}

	if d := glabForeign(words, host, isAPI); d.Verdict == Deny {
		return d
	}

	if expands || hostname || len(words) == 0 || strings.HasPrefix(words[0].Text, "-") {
		return Decision{}
	}

	if words[0].Text == "api" {
		return Decision{Verdict: Allow, Reason: "patrol policy: read-only glab"}
	}

	if len(words) > 1 && !strings.HasPrefix(words[1].Text, "-") && slices.Contains(glabRead()[words[0].Text], words[1].Text) {
		return Decision{Verdict: Allow, Reason: "patrol policy: read-only glab"}
	}

	return Decision{}
}

// glabForeign refuses a word that sends the token elsewhere: glab sets the auth header on any URL it is given.
func glabForeign(words []word, host string, isAPI bool) Decision {
	deny := func(what string) Decision {
		return Decision{Verdict: Deny, Reason: "patrol policy: glab " + what + guide}
	}

	var args repoArgs

	for i, w := range words {
		text := w.Text

		if path, _, _ := strings.Cut(text, "?"); isAPI && (strings.Contains(path, "://") || strings.HasPrefix(text, "//")) {
			return deny("api on " + text + " is not allowed: give the path, not a URL")
		}

		if v, ok := foreignHostname(words, i, host); ok {
			return deny("--hostname " + v + " is not allowed: only the configured host")
		}

		value, isRepo := args.next(text)
		if otherHost(value, host, isRepo) {
			return deny(value + " is not allowed: it names another host")
		}
	}

	return Decision{}
}

// foreignHostname reports a literal --hostname at words[i] that is not host.
func foreignHostname(words []word, i int, host string) (string, bool) {
	name, v, has := strings.Cut(words[i].Text, "=")
	if name != "--hostname" || host == "" || words[i].Expands {
		return "", false
	}

	if !has && i+1 < len(words) && !words[i+1].Expands {
		v, has = words[i+1].Text, true
	}

	return v, has && !strings.EqualFold(v, host)
}

// repoArgs walks a glab call for the values that can address a repo.
type repoArgs struct {
	repo   bool // the previous word is -R or --repo
	branch bool // the previous word is -b or --branch
	group  bool // past "repo"
	view   bool // past "repo view", whose positional words are repo addresses
	open   bool // the previous word is a flag without "=", which may take this one as its value
}

// next returns the value text carries, and whether it is a repo value.
func (a *repoArgs) next(text string) (value string, isRepo bool) {
	flag := strings.HasPrefix(text, "-")
	long := strings.HasPrefix(text, "--")
	value, isRepo = text, a.repo || (a.view && !flag && !a.branch)

	a.repo = false
	// A -b that is itself a value hides nothing: the next word can still be the repo.
	a.branch = !a.open && (text == "--branch" || (flag && !long && strings.IndexByte(text, 'b') == len(text)-1))
	a.open = flag && !strings.Contains(text, "=")
	a.view = a.view || (a.group && text == "view")
	a.group = a.group || text == "repo" || text == "project"

	if !flag {
		return value, isRepo
	}

	name, v, has := strings.Cut(text, "=")

	if long {
		a.repo = name == "--repo" && !has

		return v, name == "--repo"
	}

	if k := strings.IndexByte(text, 'R'); k > 0 {
		value = strings.TrimPrefix(text[k+1:], "=")
		a.repo = value == "" && !has

		return value, true
	}

	return v, false
}

// otherHost reports a URL or scp-like address, or a HOST/OWNER/REPO repo value, whose host is not host.
func otherHost(value, host string, repo bool) bool {
	value = strings.TrimSpace(value) // glab drops surrounding spaces

	if scheme, rest, ok := strings.Cut(value, "://"); ok && scheme != "" && !strings.ContainsAny(scheme, "/ ?=@:") {
		authority := rest
		if k := strings.IndexAny(rest, "/?#"); k >= 0 {
			authority = rest[:k]
		}

		return !strings.EqualFold(authority[strings.LastIndexByte(authority, '@')+1:], host)
	}

	if user, rest, ok := strings.Cut(value, "@"); ok && user != "" && !strings.ContainsAny(user, "/: ") {
		// glab turns the first colon into "/", so the host ends at either.
		if strings.Contains(rest, ":") {
			if at := rest[:strings.IndexAny(rest, "/:")]; !strings.Contains(at, " ") {
				return !strings.EqualFold(at, host)
			}
		}
	}

	parts := strings.Split(strings.TrimLeft(value, "/"), "/")

	return repo && len(parts) > 2 && strings.ContainsAny(parts[0], ".:") && !strings.EqualFold(parts[0], host)
}

// configuredHost: words[i] is --hostname; ok when it names host (skip is then the value word's index, 0 for --hostname=H).
func configuredHost(words []word, i int, host string) (skip int, ok bool) {
	if host == "" {
		return 0, false
	}

	if _, val, eq := strings.Cut(words[i].Text, "="); eq {
		return 0, strings.EqualFold(val, host)
	}

	if i+1 < len(words) && !words[i+1].Expands && strings.EqualFold(words[i+1].Text, host) {
		return i + 1, true
	}

	return 0, false
}

// literalWords drops the expanding words and the one at index skip.
func literalWords(words []word, skip int) []word {
	var out []word

	for i, w := range words {
		if !w.Expands && i != skip {
			out = append(out, w)
		}
	}

	return out
}

// glabDenies refuses a denied glab command, or a write verb after a positional word.
func glabDenies(positional []string, first string, group bool) Decision {
	for i, p := range positional {
		if group && i > 0 {
			break
		}

		if !group && first != "api" && slices.Contains(glabDenied(), p) {
			return Decision{Verdict: Deny, Reason: "patrol policy: glab " + p + " is not allowed: " + glabReason + guide}
		}

		if d := glabWriteVerb(p, positional[i+1:]); d.Verdict == Deny {
			return d
		}
	}

	return Decision{}
}

func glabWriteVerb(group string, verbs []string) Decision {
	for _, verb := range verbs {
		if slices.Contains(glabWrite()[group], verb) {
			if group == "mr" && verb == "rebase" {
				return Decision{Verdict: Deny, Reason: "patrol policy: glab mr rebase is not allowed: use scripts/patrol mr rebase MR-URL" + guide}
			}

			return Decision{Verdict: Deny, Reason: "patrol policy: glab " + group + " " + verb + " is not allowed: " + glabReason + guide}
		}
	}

	return Decision{}
}

// glabAPIPaths refuses a glab api word that is encoded twice or names a secret.
func glabAPIPaths(words []word) Decision {
	for _, w := range words {
		// GitLab decodes the path once, so a twice-encoded one could still hide a secret name.
		plain, err := url.PathUnescape(w.Text)
		if err != nil || strings.Contains(plain, "%") {
			return Decision{Verdict: Deny, Reason: "patrol policy: glab api on " + w.Text + " is not allowed: encode a path once" + guide}
		}

		// Only the endpoint name is cut: the project id and the query are still scanned.
		scanned, err := url.PathUnescape(jobTokenScope.ReplaceAllString(w.Text, "$1$3"))
		if err != nil {
			scanned = plain
		}

		for _, secret := range glabSecret() {
			if strings.Contains(strings.ToLower(scanned), secret) {
				return Decision{Verdict: Deny, Reason: "patrol policy: glab api on " + w.Text + " is not allowed: it returns credentials" + guide}
			}
		}
	}

	return Decision{}
}
