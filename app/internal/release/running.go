package release

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"patrol/internal/card"
	"patrol/internal/kube"
	"patrol/internal/proc"
	"patrol/internal/web"
)

// Runs is what one workload of a service runs; Rolling while not every pod runs its spec ready.
type Runs struct {
	Version string `json:"version"`
	// Tag is the image tag without the arch suffix; deploys are matched to release tags on it.
	Tag     string `json:"-"`
	Commit  string `json:"commit,omitempty"`
	Rolling bool   `json:"rolling,omitempty"`
}

// Running is what each env runs of services, and the task runs of cards; prev are the task runs shown now.
func (p *Releaser) Running(ctx context.Context, cards []card.Card, services map[string]bool,
	prev map[string][]web.RunsRow) (running map[string]map[string][]Runs, runs map[string][]web.RunsRow, err error) {
	var errs []error

	failed := map[string]bool{}
	running = map[string]map[string][]Runs{}

	for _, env := range []string{p.kube.Envs.Stage, p.kube.Envs.Prod} {
		for _, cl := range p.kube.Watched(env) {
			for _, ns := range cl.Namespaces {
				found, nerr := p.namespaceRuns(ctx, cl.Context, ns)
				if nerr != nil {
					errs = append(errs, nerr)
					failed[env] = true

					continue
				}

				addRuns(running, env, found, services)
			}
		}
	}

	runs, rerrs := p.taskRuns(ctx, cards, running, failed, prev, p.repoTags())

	return running, runs, errors.Join(append(errs, rerrs...)...)
}

// kubectlFailing marks a kubectl read as failure-worthy, but not when the network gave no answer.
func kubectlFailing(ctx context.Context) context.Context {
	return proc.Excusing(proc.Failing(ctx, "kubectl-get"), unanswered)
}

// unanswered says the error is the network's silence: the caller's deadline, a failed dial or an unknown host.
func unanswered(err error) bool {
	text := err.Error()

	return errors.Is(err, proc.ErrTimeout) || strings.Contains(text, "no such host") ||
		strings.Contains(text, "dial tcp") && strings.Contains(text, "i/o timeout")
}

func (p *Releaser) namespaceRuns(ctx context.Context, kubeContext, ns string) (map[string][]Runs, error) {
	data, err := proc.Output(kubectlFailing(ctx), "kubectl", "--context", kubeContext, "-n", ns, "get", "rs", "-o", "json")
	if err != nil {
		return nil, fmt.Errorf("kubectl %s %s: %w", kubeContext, ns, err)
	}

	return deployedRuns(data, p.cfg.Labels, p.kube)
}

// addRuns adds what env runs of the wanted services to out, each once.
func addRuns(out map[string]map[string][]Runs, env string, found map[string][]Runs, services map[string]bool) {
	for svc, runs := range found {
		if !services[svc] {
			continue
		}

		if out[svc] == nil {
			out[svc] = map[string][]Runs{}
		}

		for _, r := range runs {
			if !slices.Contains(out[svc][env], r) {
				out[svc][env] = append(out[svc][env], r)
			}
		}
	}
}

// ServiceOf is the project of an MR named `!IID project`, which is the service's app label.
func ServiceOf(name string) string {
	_, svc, _ := strings.Cut(name, " ")

	return svc
}

func runsText(rs []Runs) string {
	parts := make([]string, 0, len(rs))

	for _, r := range rs {
		s := r.Version
		if r.Commit != "" && r.Commit != r.Version {
			s += " " + r.Commit
		}

		if r.Rolling {
			s += " …"
		}

		parts = append(parts, s)
	}

	return cmp.Or(strings.Join(parts, " · "), "—")
}

// deployedRuns is what the workloads run, by their service label.
func deployedRuns(out []byte, l DeployLabels, k *kube.Config) (map[string][]Runs, error) {
	found, err := workloads(out)
	if err != nil {
		return nil, err
	}

	runs := map[string][]Runs{}

	for _, w := range found {
		for _, t := range w.Live {
			r := Runs{Version: t.Labels[l.Version], Commit: t.Labels[l.Commit], Rolling: !w.Settled}

			if image := appImage(t.Containers, k.Container); image != "" {
				r.Tag = k.Tag(image)
				r.Version = cmp.Or(r.Version, r.Tag)
			}

			if app := t.Labels[k.ServiceLabel]; app != "" && !slices.Contains(runs[app], r) {
				runs[app] = append(runs[app], r)
			}
		}
	}

	return runs, nil
}

// appImage is the image of the container named name, else of the first one.
func appImage(cs []container, name string) string {
	for _, c := range cs {
		if c.Name == name {
			return c.Image
		}
	}

	if len(cs) == 0 {
		return ""
	}

	return cs[0].Image
}
