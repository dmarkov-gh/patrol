package gate

import (
	"path"
	"slices"
	"strconv"
	"strings"

	"patrol/internal/kube"
)

// kubeDBClients are the database clients the db class lets kubectl exec run; they can shell out, so db amounts to exec.
func kubeDBClients() []string {
	return []string{"psql", "mysql", "mariadb", "redis-cli", "mongosh", "clickhouse-client"}
}

// loopbackAddress reports that no --address word binds a port-forward beyond the loopback.
func loopbackAddress(words []word) bool {
	for i, w := range words {
		name, value, hasValue := strings.Cut(w.Text, "=")
		if name != "--address" {
			continue
		}

		if !hasValue {
			if i+1 >= len(words) {
				return false
			}

			value = words[i+1].Text
		}

		for a := range strings.SplitSeq(value, ",") {
			if a != "localhost" && a != "127.0.0.1" && a != "::1" {
				return false
			}
		}
	}

	return true
}

// kubeGranted reports whether the site config lets sessions run verb on context unasked.
func kubeGranted(grants map[string][]string, context, verb string, podCmd []string, fromFile bool, words []word) bool {
	g := grants[context]

	switch {
	case verb == "port-forward" && !loopbackAddress(words):
		return false
	case slices.Contains(g, "all"):
		return !fromFile && slices.Contains(kube.AllVerbs(), verb)
	case verb == "port-forward":
		return slices.Contains(g, "port-forward")
	case verb == "exec":
		return slices.Contains(g, "exec") ||
			(slices.Contains(g, "db") && len(podCmd) > 0 && slices.Contains(kubeDBClients(), podCmd[0]))
	}

	return false
}

// kubeValueFlags take the next word as their value.
func kubeValueFlags() map[string]bool {
	return map[string]bool{
		"--context": true, "-n": true, "--namespace": true, "-l": true, "--selector": true, "-o": true, "--output": true,
		"-c": true, "--container": true, "--since": true, "--since-time": true, "--tail": true, "--field-selector": true,
		"--sort-by": true, "--timeout": true, "--max-log-requests": true, "--limit-bytes": true, "-L": true,
		"--label-columns": true, "--chunk-size": true, "--template": true, "--request-timeout": true, "--subresource": true,
		"--revision": true, "--types": true, "--for": true, "--grep": true, "-v": true, "--v": true, "--vmodule": true,
		"--profile": true, "--filename": true, "--patch": true, "--field-manager": true, "--image": true,
		"--replicas": true, "--kustomize": true, "-k": true, "--from-file": true, "--from-env-file": true, "--patch-file": true,
	}
}

// kubeBoolFlags take no value.
func kubeBoolFlags() map[string]bool {
	return map[string]bool{
		"--warnings-as-errors": true, "--match-server-version": true, "--disable-compression": true, "-h": true, "--help": true,
	}
}

// kubeIdentityFlags change whom or what kubectl talks to.
func kubeIdentityFlags() []string {
	return []string{
		"--kubeconfig", "--token", "--as", "--as-group", "--as-uid", "--server", "-s", "--cluster", "--user", "--username",
		"--password", "--insecure-skip-tls-verify", "--certificate-authority", "--client-certificate", "--client-key",
		"--tls-server-name", "--profile-output", "--raw", "--cache-dir", "--log-file", "--log-dir",
	}
}

func kubeRead() map[string]bool {
	return map[string]bool{
		"get": true, "describe": true, "logs": true, "events": true, "top": true, "api-resources": true,
		"api-versions": true, "explain": true, "version": true, "cluster-info": true, "wait": true,
	}
}

func kubeGroups() map[string]bool {
	return map[string]bool{"rollout": true, "auth": true, "config": true, "cluster-info": true}
}

func outputFromFile(value string) bool {
	format, _, _ := strings.Cut(value, "=")

	return strings.HasSuffix(strings.ToLower(format), "file")
}

const portForwardMinArgs = 2 // target and one port spec

// metricsForward reports whether port-forward args (target, then port specs) reach only metrics.
func metricsForward(args []string, ports []int, services string) bool {
	if len(args) < portForwardMinArgs {
		return false
	}

	if metricsService(args[0], services) {
		return true
	}

	for _, spec := range args[1:] {
		remote := spec[strings.LastIndex(spec, ":")+1:]

		n, err := strconv.Atoi(remote)
		if err != nil || !slices.Contains(ports, n) {
			return false
		}
	}

	return true
}

// metricsService: target is a service whose name matches services, DefaultMetricsServices when it matches all.
func metricsService(target, services string) bool {
	if strings.Trim(services, "*") == "" {
		services = DefaultMetricsServices
	}

	kind, name, _ := strings.Cut(target, "/")
	ok, _ := path.Match(services, name)

	return ok && name != "" && (kind == "svc" || kind == "service" || kind == "services")
}

// kubectlMaxUnknown caps the unknown flags before the verb, which bounds the two-way recursion.
const kubectlMaxUnknown = 8

// kubectlUnknownFlag judges the words without the unknown flag at i, then without its next word as its value.
func kubectlUnknownFlag(words []word, i int, env *Env, strict bool, unknown int) Decision {
	if unknown > kubectlMaxUnknown {
		return Decision{Verdict: Deny, Reason: "patrol policy: too many unknown kubectl options before the verb; put them after it" + guide}
	}

	rest := append(slices.Clone(words[:i]), words[i+1:]...)
	if d := judgeKubectlN(rest, env, strict, unknown); d.Verdict == Deny {
		return d
	}

	if i+1 < len(words) {
		rest = append(slices.Clone(words[:i]), words[i+2:]...)
		if d := judgeKubectlN(rest, env, strict, unknown); d.Verdict == Deny {
			return Decision{Verdict: Deny, Reason: "patrol policy: kubectl reads " + words[i].Text + " before the verb as " +
				"taking " + words[i+1].Text +
				" as its value; write " + words[i].Text + "=value or put it after the verb" + guide}
		}
	}

	return Decision{}
}

func judgeKubectl(words []word, env *Env, strict bool) Decision {
	return judgeKubectlN(words, env, strict, 0)
}

//nolint:gocyclo,gocognit,maintidx,funlen // one walk over options and kubectl verbs
func judgeKubectlN(words []word, env *Env, strict bool, unknown int) Decision {
	var (
		context     string
		ctxExpands  bool
		positional  []string
		expands     bool
		verbExpands bool
		fromFile    bool
		podCmd      []string
	)

	for i := 0; i < len(words); i++ {
		w := words[i]

		if w.Text == "--" && !w.Expands && len(positional) > 0 {
			for _, p := range words[i+1:] {
				podCmd = append(podCmd, p.Text)
				expands = expands || p.Expands
			}

			break
		}

		name, value, hasValue := strings.Cut(w.Text, "=")
		name = strings.ReplaceAll(name, "_", "-")

		if !strings.HasPrefix(w.Text, "-") {
			if len(positional) == 0 {
				verbExpands = w.Expands
			}

			positional = append(positional, w.Text)
			expands = expands || w.Expands

			continue
		}

		for _, f := range kubeIdentityFlags() {
			if name == f {
				return Decision{Verdict: Deny, Reason: "patrol policy: kubectl " + f + " is not allowed: sessions use the user's own kube config and " +
					"identity" + guide}
			}
		}

		expands = expands || w.Expands

		if len(w.Text) > 2 && w.Text[1] != '-' && !strings.ContainsRune("onlcLv", rune(w.Text[1])) && strings.ContainsRune(w.Text, 'o') {
			return Decision{} // a combined short flag can hide -o and its value from this walk
		}

		if strings.HasPrefix(w.Text, "-o") && !strings.HasPrefix(w.Text, "--") && len(w.Text) > 2 && w.Text[2] != '=' {
			name, value, hasValue = "-o", w.Text[2:], true
		}

		inline := hasValue
		valueExpands := w.Expands

		if !hasValue && kubeValueFlags()[name] && i+1 < len(words) {
			i++
			value, hasValue, valueExpands = words[i].Text, true, words[i].Expands
			expands = expands || valueExpands
		}

		if name == "--context" && hasValue {
			context, ctxExpands = value, valueExpands
		}

		if (name == "-o" || name == "--output") && hasValue && outputFromFile(value) {
			return Decision{Verdict: Deny, Reason: "patrol policy: kubectl -o …-file or templatefile reads a local file and prints it outside the " +
				"sandbox; inline the template" + guide}
		}

		if name == "--template" && hasValue && !strings.Contains(value, "{") {
			return Decision{Verdict: Deny, Reason: "patrol policy: kubectl --template FILE reads a local file and prints it outside the sandbox; " +
				"inline the template" + guide}
		}

		if name == "-f" || name == "--filename" || name == "-k" || name == "--kustomize" ||
			name == "--from-file" || name == "--from-env-file" || name == "--patch-file" ||
			(len(name) > 2 && name[0] == '-' && name[1] != '-' && !strings.ContainsRune("onlcLv", rune(name[1])) &&
				strings.ContainsAny(name, "fk")) {
			fromFile = true
		}

		if len(positional) == 0 || (len(positional) == 1 && kubeGroups()[positional[0]]) {
			if name != "--context" && (w.Expands || valueExpands) {
				return Decision{}
			}

			if !inline && kubeBoolFlags()[name] {
				continue
			}

			if !inline && !kubeValueFlags()[name] {
				return kubectlUnknownFlag(words, i, env, strict, unknown+1)
			}
		}
	}

	if len(positional) == 0 {
		return Decision{}
	}

	verb := positional[0]

	if verb != "auth" && namesSecret(append(slices.Clone(positional[1:]), podCmd...)) {
		return Decision{Verdict: Deny, Reason: "patrol policy: kubectl on secrets is not allowed: credentials stay out of sessions" + guide}
	}

	if verb == "config" {
		if len(positional) > 1 && (positional[1] == "get-contexts" || positional[1] == "current-context") {
			return Decision{Verdict: Allow, Reason: "patrol policy: read-only kubectl"}
		}

		return Decision{Verdict: Deny, Reason: "patrol policy: kubectl config " + strings.Join(positional[1:], " ") + " is not allowed: it " +
			"shows credentials or switches the current context; pass --context instead" + guide}
	}

	prod := slices.Contains(env.Prod, context)
	known := prod || slices.Contains(env.Other, context)
	readOnly := prod || (!known && context != "" && !ctxExpands) // an unlisted literal context is a cluster nobody vouched for

	if verb == "cluster-info" && len(positional) > 1 {
		return Decision{} // dump writes a directory
	}

	if verb == "help" || verb == "completion" || verb == "plugin" || verb == "kustomize" || verb == "options" {
		return Decision{}
	}

	read := kubeRead()[verb] || (verb == "auth" && len(positional) > 1 && (positional[1] == "can-i" || positional[1] == "whoami")) ||
		(verb == "rollout" && len(positional) > 1 && (positional[1] == "status" || positional[1] == "history"))

	if !read {
		switch {
		case verbExpands:
			return Decision{}
		case !prod && known && !expands && !ctxExpands && kubeGranted(env.KubeGrants, context, verb, podCmd, fromFile, words):
			return Decision{Verdict: Allow, Reason: "patrol policy: kubectl " + verb + " on " + context + " is granted by rollouts.kube.clusters"}
		case prod && verb == "port-forward" && (expands || !metricsForward(positional[1:], env.MetricsPorts, env.MetricsServices)):
			return Decision{Verdict: Deny, Reason: "patrol policy: kubectl port-forward on " + context + " is allowed only to a service " +
				"matching security.gate.metrics_services or a metrics port (security.gate.metrics_ports): a forward reaches the API too" + guide}
		case readOnly && verb != "port-forward":
			why := "prod is read-only for sessions"
			if !prod {
				why = "a context outside rollouts.kube.clusters is read-only for sessions"
			}

			return Decision{Verdict: Deny, Reason: "patrol policy: kubectl " + verb + " on " + context + " is not allowed: " + why + guide}
		case strict && (context == "" || ctxExpands):
			return Decision{Verdict: Deny, Reason: "patrol policy: kubectl " + verb + " without a literal --context is not allowed: it acts on " +
				"the current context; pass --context" + guide}
		}

		return Decision{}
	}

	if !known || expands || ctxExpands {
		return Decision{}
	}

	if fromFile && verb != "logs" {
		return Decision{} // -f, -k and --from-file read a local file, which may be a Secret or a key
	}

	return Decision{Verdict: Allow, Reason: "patrol policy: read-only kubectl"}
}
