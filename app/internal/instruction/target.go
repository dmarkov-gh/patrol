package instruction

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"patrol/internal/features"
	"patrol/internal/paths"
	"patrol/internal/tracker"
)

// Reader is an agent at Step of an item of Kind or in an area run of kind Run, with none of them in its session, and the
// repos it works in: AllRepos is every repo. AnyPlace reads every target its agent reads.
type Reader struct {
	Agent     string
	Kind      tracker.Kind
	Step, Run string
	Repos     []string

	AllRepos, AnyPlace bool
}

// SetTargets sets the targets an instruction may name.
func (w *Instructions) SetTargets(targets []features.Target) {
	list := slices.Clone(targets)
	w.targets.Store(&list)
}

func (w *Instructions) declared() []features.Target {
	if list := w.targets.Load(); list != nil {
		return *list
	}

	return nil
}

func findTarget(targets []features.Target, id string) *features.Target {
	for i := range targets {
		if targets[i].ID == id {
			return &targets[i]
		}
	}

	return nil
}

// resolve checks a target with its repos and returns the repos by their full paths, each once.
func (w *Instructions) resolve(target string, repos []string) ([]string, error) {
	targets := w.declared()

	t := findTarget(targets, target)
	if t == nil {
		ids := make([]string, len(targets))
		for i := range targets {
			ids[i] = targets[i].ID
		}

		return nil, fmt.Errorf("%w %q; targets: %s", ErrTarget, target, strings.Join(ids, " "))
	}

	var out []string

	for _, r := range repos {
		full, err := checkRepo(w.paths, r)
		if err != nil {
			return nil, err
		}

		if !slices.Contains(out, full) {
			out = append(out, full)
		}
	}

	switch {
	case t.Repos == features.ReposNone && len(out) > 0:
		return nil, fmt.Errorf("%w: target %s takes no field repos", ErrTarget, target)
	case t.Repos == features.ReposRequired && len(out) == 0:
		return nil, fmt.Errorf("%w: target %s needs field repos", ErrTarget, target)
	}

	return out, nil
}

// checkRepo is the full path of a repo under REPOS.
func checkRepo(p *paths.Paths, repo string) (string, error) {
	if repo == "" || filepath.Clean(repo) != repo || filepath.IsAbs(repo) {
		return "", fmt.Errorf("%w: repo %q is no path under the repos dir", ErrTarget, repo)
	}

	full, err := p.Resolve(repo)
	if err != nil {
		return "", fmt.Errorf("%w: %w%s", ErrTarget, err, listCheckouts(p, err))
	}

	return full, nil
}

// listCheckouts names the valid repo paths after a refusal that has not already listed its matches.
func listCheckouts(p *paths.Paths, err error) string {
	if strings.Contains(err.Error(), ": matches ") {
		return ""
	}

	all, cerr := p.Checkouts()
	if cerr != nil || len(all) == 0 {
		return ""
	}

	return "; repos: " + strings.Join(all, " ")
}

// reads reports whether r is one of the target's readers.
func (r *Reader) reads(t *features.Target) bool {
	return slices.ContainsFunc(t.Readers, func(tr features.TargetReader) bool {
		return tr.Agent == r.Agent && (r.AnyPlace || tr.Kind == r.Kind && tr.Step == r.Step && tr.Run == r.Run)
	})
}

// reaches reports whether r reads x, whose target is among targets, and returns the target with the repos that matched, each
// with the task that took it. A live instruction is hidden from a repo it is done in.
func reaches(targets []features.Target, x *Instruction, r *Reader) (via string, ok bool) {
	t := findTarget(targets, x.Target)
	if t == nil || !r.reads(t) {
		return "", false
	}

	if t.Repos == features.ReposNone || t.Repos == features.ReposOptional && len(x.Marks) == 0 {
		return t.ID, true
	}

	via = t.ID

	for _, m := range x.Marks {
		if x.Live() && m.DoneAt != 0 || !r.AllRepos && !slices.Contains(r.Repos, m.Repo) {
			continue
		}

		via, ok = via+" "+m.Repo, true

		if m.Task != "" {
			via += " [taken by " + m.Task + "]"
		}
	}

	if !ok {
		return "", false
	}

	return via, true
}

// For is the instructions of every state reader reads: the standing ones, live first and each oldest first, up to Limit
// bytes, then every live request; an area run's brief lists those FreeFor gives instead. over are the live standing ids
// from the first that did not fit.
func (w *Instructions) For(ctx context.Context, r *Reader) ([]Instruction, []int64, error) {
	all, err := w.ListAll(ctx)
	if err != nil {
		return nil, nil, err
	}

	out, requests, over, _ := pick(all, w.declared(), r)

	return append(out, requests...), over, nil
}

// pick is For over a list; size is the bytes of the standing ones that fit. Live instructions are counted against Limit and
// go over it; proposed and off ones follow within what is left.
func pick(all []Instruction, targets []features.Target, r *Reader) (out, requests []Instruction, over []int64, size int) {
	var (
		rest  []Instruction
		total int
	)

	for i := range all {
		x := all[i]

		via, ok := reaches(targets, &x, r)
		if !ok {
			continue
		}

		x.Via, x.Request = via, findTarget(targets, x.Target).Lifecycle == features.LifecycleRequest

		switch {
		case x.Request && x.Live() && r.Run == "":
			requests = append(requests, x)

			continue
		case x.Request:
			continue
		case !x.Live():
			rest = append(rest, x)

			continue
		}

		total += len(line(&x, WaySession))
		if len(over) > 0 || total > Limit {
			over = append(over, x.ID)

			continue
		}

		out = append(out, x)
		size = total
	}

	if len(over) > 0 {
		return out, requests, over, size
	}

	for i := range rest {
		if n := len(line(&rest[i], WaySession)); size+n <= Limit {
			out = append(out, rest[i])
			size += n
		}
	}

	return out, requests, over, size
}

// Use is the most bytes of standing instructions each agent reads at any of its places over the repos any instruction names
// and over none; over holds the live instructions that miss the limit for any agent, and agentsOver those agents.
func Use(list []Instruction, targets []features.Target) (use map[string]int, over map[int64]bool, agentsOver map[string]bool) {
	use, over, agentsOver = map[string]int{}, map[int64]bool{}, map[string]bool{}

	for _, r := range places(list, targets) {
		_, _, miss, size := pick(list, targets, &r)
		use[r.Agent] = max(use[r.Agent], size)

		for _, id := range miss {
			over[id] = true
			agentsOver[r.Agent] = true
		}
	}

	return use, over, agentsOver
}

// places are the readers the targets name: an area run over every repo, any other over each repo of list and over none.
func places(list []Instruction, targets []features.Target) []Reader {
	var repos []string

	for i := range list {
		for _, m := range list[i].Marks {
			repos = append(repos, m.Repo)
		}
	}

	repos = slices.Compact(slices.Sorted(slices.Values(repos)))

	var (
		seen []features.TargetReader
		out  []Reader
	)

	for i := range targets {
		for _, tr := range targets[i].Readers {
			if slices.Contains(seen, tr) {
				continue
			}

			seen = append(seen, tr)

			out = append(out, Reader{Agent: tr.Agent, Kind: tr.Kind, Step: tr.Step, Run: tr.Run, AllRepos: tr.Run != ""})
			if tr.Run != "" {
				continue
			}

			for _, repo := range repos {
				out = append(out, Reader{Agent: tr.Agent, Kind: tr.Kind, Step: tr.Step, Repos: []string{repo}})
			}
		}
	}

	return out
}
