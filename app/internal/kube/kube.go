// Package kube holds the site's kube clusters and the conventions patrol reads its services by.
package kube

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

type (
	Config struct {
		Workload `yaml:"workload" doc:"how a service's pods are found: ReplicaSets labelled SERVICE_LABEL=service"`

		Envs     Envs               `yaml:"envs"     doc:"the env names a branch and a release tag deploy to"`
		Clusters map[string]Cluster `yaml:"clusters" doc:"the kube contexts by name; a cluster without namespaces is not watched"`

		tagSuffix *regexp.Regexp
	}

	// Workload is how a service's pods are found.
	Workload struct {
		ServiceLabel string `yaml:"service_label" doc:"the pod label that names the service"`
		TagSuffix    string `yaml:"tag_suffix"    doc:"cut from an image tag before it is matched to a release tag"`
		Container    string `yaml:"container"     doc:"the app container of a pod; empty takes the first"`
	}

	// Envs name the env a branch deploys to (Stage) and the one a release tag reaches last (Prod).
	Envs struct {
		Stage string `yaml:"stage" doc:"the env a branch deploys to"`
		Prod  string `yaml:"prod"  doc:"the env a release tag reaches last"`
	}

	// Cluster is one kube context.
	Cluster struct {
		Env        string   `yaml:"env"        doc:"the env of the cluster; empty is a context sessions may use that patrol never watches"`
		Namespaces []string `yaml:"namespaces" doc:"the namespaces patrol reads"`
		Prometheus string   `yaml:"prometheus" doc:"the host of the cluster's Prometheus, an expected sandbox domain"`
		Allow      []string `yaml:"allow"      doc:"classes sessions may use unasked beyond reads: logs, port-forward, exec, db, or all alone"`
	}

	// Watched is a cluster of an env with the namespaces patrol reads.
	Watched struct {
		Context    string
		Namespaces []string
	}
)

var (
	ErrConfig = errors.New("kube config")
	envName   = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)
)

// DefaultConfig is what the kube section decodes over.
func DefaultConfig() *Config {
	return &Config{Envs: Envs{Stage: "stage", Prod: "prod"}, ServiceLabel: "app"}
}

func (c *Config) Validate() error {
	if !envName.MatchString(c.Envs.Stage) || !envName.MatchString(c.Envs.Prod) || c.Envs.Stage == c.Envs.Prod {
		return fmt.Errorf("%w: envs.stage and envs.prod must be two lowercase names", ErrConfig)
	}

	if c.ServiceLabel == "" {
		return fmt.Errorf("%w: service_label is required", ErrConfig)
	}

	re, err := regexp.Compile(c.TagSuffix)
	if err != nil {
		return fmt.Errorf("%w: tag_suffix: %w", ErrConfig, err)
	}

	c.tagSuffix = re

	return c.validateClusters()
}

// Prod are the contexts sessions may only read.
func (c *Config) Prod() []string {
	return c.contexts(func(cl Cluster) bool { return cl.Env == c.Envs.Prod })
}

// Other are the contexts sessions may use.
func (c *Config) Other() []string {
	return c.contexts(func(cl Cluster) bool { return cl.Env != c.Envs.Prod })
}

// Watched are the clusters of env with namespaces, by context.
func (c *Config) Watched(env string) []Watched {
	out := make([]Watched, 0, len(c.Clusters))

	for _, name := range c.contexts(func(cl Cluster) bool { return cl.Env == env && len(cl.Namespaces) > 0 }) {
		out = append(out, Watched{Context: name, Namespaces: c.Clusters[name].Namespaces})
	}

	return out
}

// Prometheus are the Prometheus hosts of every cluster.
func (c *Config) Prometheus() []string {
	out := make([]string, 0, len(c.Clusters))

	for _, name := range c.contexts(func(cl Cluster) bool { return cl.Prometheus != "" }) {
		out = append(out, c.Clusters[name].Prometheus)
	}

	return out
}

// Tag is an image's tag without the configured suffix.
func (c *Config) Tag(image string) string {
	tag := image[strings.LastIndex(image, ":")+1:]
	if c.tagSuffix == nil {
		return tag
	}

	return c.tagSuffix.ReplaceAllString(tag, "")
}

// Selector is the label selector of service's workloads.
func (c *Config) Selector(service string) string { return c.ServiceLabel + "=" + service }

// Classes of Cluster.Allow; logs is implied everywhere.
const (
	AllowLogs        = "logs"
	AllowPortForward = "port-forward"
	AllowExec        = "exec"
	AllowDB          = "db"
	AllowAll         = "all"
)

// AllVerbs are the cluster-side kubectl verbs the all class allows; cp, proxy, edit, debug and plugins touch local files or binaries.
func AllVerbs() []string {
	return []string{"create", "delete", "apply", "scale", "autoscale", "rollout", "label", "annotate", "patch", "set", "exec",
		"port-forward", "run", "expose", "attach", "wait", "taint", "cordon", "uncordon", "drain", "replace"}
}

// Grants are the classes of each non-prod context, logs included.
func (c *Config) Grants() map[string][]string {
	out := map[string][]string{}

	for _, name := range c.Other() {
		out[name] = withLogs(c.Clusters[name].Allow)
	}

	return out
}

func withLogs(allow []string) []string {
	if slices.Contains(allow, AllowLogs) {
		return slices.Clone(allow)
	}

	return append([]string{AllowLogs}, allow...)
}

// AutoMode are the auto-mode classifier's environment and allow lines for the listed contexts.
func (c *Config) AutoMode() (env, allow []string) {
	names := make([]string, 0, len(c.Clusters))
	for name := range c.Clusters {
		names = append(names, name)
	}

	slices.Sort(names)

	var (
		parts []string
		all   bool
	)

	for _, name := range names {
		classes := c.classes(name)
		parts = append(parts, name+" ("+strings.Join(classes, ", ")+")")

		if slices.Contains(classes, AllowAll) {
			all = true

			allow = append(allow, "On kube context "+name+": kubectl "+strings.Join(AllVerbs(), ", ")+", and passing dev "+
				"credentials as -H values of scripts/patrol devkube http|grpc. "+
				"cp, debug, edit, proxy, plugins and any call reading a local file (-f, -k, --from-file, --from-env-file, --patch-file) "+
				"wait for the user; kubectl on Secret objects stays refused.")

			continue
		}

		line := "On kube context " + name + ": kubectl get, describe and logs, piped or filtered too"
		if slices.Contains(classes, AllowPortForward) {
			line += ", port-forward"
		}

		if slices.Contains(classes, AllowExec) {
			line += ", exec into its pods"
		}

		if slices.Contains(classes, AllowDB) {
			line += ", database clients through kubectl exec"
		}

		allow = append(allow, line+".")
	}

	if len(parts) == 0 {
		return nil, nil
	}

	text := "Kube contexts the user lists in patrol's config, with what sessions may do there unasked: " + strings.Join(parts, ", ") + "."
	if all {
		text += " A context marked all is the user's own disposable dev cluster."
	}

	return []string{text}, allow
}

// classes are what the classifier is told of a context; a prod forward stays metrics-only in the gate.
func (c *Config) classes(name string) []string {
	if c.Envs.Prod != "" && c.Clusters[name].Env == c.Envs.Prod {
		return []string{AllowLogs}
	}

	return withLogs(c.Clusters[name].Allow)
}

func (c *Config) contexts(keep func(Cluster) bool) []string {
	var out []string

	for name, cl := range c.Clusters {
		if keep(cl) {
			out = append(out, name)
		}
	}

	slices.Sort(out)

	return out
}

func (c *Config) validateClusters() error {
	for name, cl := range c.Clusters {
		if name == "" || strings.ContainsAny(name, " \t") {
			return fmt.Errorf("%w: clusters: %q is not a context name", ErrConfig, name)
		}

		if cl.Env != "" && cl.Env != c.Envs.Stage && cl.Env != c.Envs.Prod {
			return fmt.Errorf("%w: clusters.%s: env %q is neither %s nor %s", ErrConfig, name, cl.Env, c.Envs.Stage, c.Envs.Prod)
		}

		if cl.Env == "" && len(cl.Namespaces) > 0 {
			return fmt.Errorf("%w: clusters.%s: namespaces need an env", ErrConfig, name)
		}

		if err := c.validateAllow(name, &cl); err != nil {
			return err
		}
	}

	return nil
}

func (c *Config) validateAllow(name string, cl *Cluster) error {
	for _, a := range cl.Allow {
		if !slices.Contains([]string{AllowLogs, AllowPortForward, AllowExec, AllowDB, AllowAll}, a) {
			return fmt.Errorf("%w: clusters.%s: allow %q is not logs, port-forward, exec, db or all", ErrConfig, name, a)
		}
	}

	if slices.Contains(cl.Allow, AllowAll) && len(cl.Allow) > 1 {
		return fmt.Errorf("%w: clusters.%s: allow all stands alone", ErrConfig, name)
	}

	if cl.Env == c.Envs.Prod && slices.ContainsFunc(cl.Allow, func(a string) bool { return a != AllowLogs && a != AllowPortForward }) {
		return fmt.Errorf("%w: clusters.%s: a prod cluster allows only logs and port-forward (metrics ports only)", ErrConfig, name)
	}

	return nil
}
