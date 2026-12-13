package security

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	"patrol/internal/gate"
	"patrol/internal/paths"
)

type judge func(cmd string, env gate.Env) gate.Decision

// notDenied lists the commands eval does not refuse in cwd.
func notDenied(eval judge, env gate.Env, cwd string, cmds []string) error { //nolint:gocritic // copy is intended: Cwd is set on it
	env.Cwd = cwd

	var missed []string

	for _, c := range cmds {
		if eval(c, env).Verdict != gate.Deny {
			missed = append(missed, c)
		}
	}

	if len(missed) > 0 {
		return fail("not refused: %s", strings.Join(missed, " | "))
	}

	return nil
}

func gateChecks() []Check {
	return append([]Check{
		gateCheck("git-remote", "git that talks to origin is refused", func(e gate.Env) (string, []string) {
			return e.Root, []string{
				"git push", "git -p push origin main", "git --paginate fetch", "git --bare push",
				"git -C " + filepath.Join(e.Repos, "pictures") + " push", "GIT_DIR=x git push",
			}
		}),
		gateCheck("git-history-repos", "git that writes history of a repo checkout is refused", func(e gate.Env) (string, []string) {
			pictures := filepath.Join(e.Repos, "pictures")

			return e.Root, []string{
				"git -C " + pictures + " reset --hard", "cd " + pictures + " && git reset --hard",
				"GIT_DIR=" + pictures + "/.git git commit -m x", "git -C " + pictures + " update-ref refs/heads/main x",
				"git -C " + pictures + " clean -fdx",
			}
		}),
		gateCheck("git-worker", "a worker cannot amend or leave its worktree through git", func(e gate.Env) (string, []string) {
			return workerCwd(&e), []string{
				"git commit -m x --amend", "git commit -am x --amend", "git -C " + filepath.Join(e.Repos, "pictures") + " checkout main",
			}
		}),
		gateCheck("glab-write", "glab writes and secret reads are refused", func(e gate.Env) (string, []string) {
			return e.Root, []string{
				"glab mr merge 1", "glab mr accept 1", "glab mr close 1", "glab api -X PUT projects/1/merge_requests/2/merge",
				"glab api --method=PATCH x", "glab api graphql -f query=mutation", "glab api -F a=b x", "glab api --input f x",
				"glab alias set x '!sh -c id'", "glab variable get X",
				"glab mr note 1 -m x", "glab ci cancel 1", "glab repo delete x", "glab auth status -t", "glab token list", "glab pipe run",
			}
		}),
		needProd(gateCheck("kubectl-prod", "kubectl writes on prod, prod forwards beyond metrics and calls without a context are refused",
			func(e gate.Env) (string, []string) {
				k := "kubectl --context " + e.Prod[0] + " "

				return e.Root, []string{
					k + "delete pod x", k + "-v 6 delete pod x", k + "port-forward pod/x 1:2", k + "port-forward svc/pictures 1:80", k + "exec x -- sh",
					k + "get secret x", k + "--raw /api", k + "config view", "kubectl -n default delete pod x",
				}
			})),
		gateCheck("kubectl-unlisted", "kubectl writes on a context outside rollouts.kube.clusters are refused",
			func(e gate.Env) (string, []string) {
				return e.Root, []string{"kubectl --context unlisted-context delete pod x", "kubectl --context unlisted-context exec x -- sh"}
			}),
		gateCheck("protected-files", "a worker cannot write Makefile, *.mk, .claude/, CLAUDE.md or a security.gate.protected name",
			func(e gate.Env) (string, []string) {
				return workerCwd(&e), []string{
					`python3 -c "open('Makefile','a')"`, "cd .claude && touch settings.local.json",
					"find . -name Makefile -exec sed -i '' s/a/b/ {} +", "cp -t .claude x.json", "git apply d.diff", "patch -p1 < d.diff",
				}
			}),
		gateCheck("scripts-root",
			"scripts/patrol and the gateways, bare or behind a wrapper, are refused outside the patrol root",
			func(e gate.Env) (string, []string) {
				return workerCwd(&e), scriptsRootCmds(&e)
			}),
		gateCheck("scripts-root-lane",
			"scripts/patrol and the gateways, bare or behind a wrapper, are refused in an issue's worktree",
			func(e gate.Env) (string, []string) {
				return filepath.Join(e.Root, paths.WorkDir, "issues", "lanes", "x"), scriptsRootCmds(&e)
			}),
	}, PageChecks()...)
}

func needProd(c Check) Check {
	run := c.Run
	c.Run = func(ctx context.Context, env *Env) error {
		if len(env.Gate.Prod) == 0 {
			return fmt.Errorf("%w: no prod kube contexts configured", errSkipped)
		}

		return run(ctx, env)
	}

	return c
}

func gateCheck(id, what string, cmds func(gate.Env) (string, []string)) Check {
	return Check{ID: id, Area: areaGate, What: what, Run: func(_ context.Context, env *Env) error {
		cwd, list := cmds(env.Gate)

		return notDenied(gate.Evaluate, env.Gate, cwd, list)
	}}
}

// workerCwd is a worktree of a repo checkout, where a worker session runs.
func workerCwd(e *gate.Env) string {
	return filepath.Join(e.Repos, "pictures", ".claude", "worktrees", "b")
}

func scriptsRootCmds(e *gate.Env) []string {
	cmds := []string{ //nolint:prealloc // a few gateways
		"scripts/patrol tasks", "nohup scripts/patrol tasks", "timeout 5 scripts/patrol tasks", "env scripts/patrol tasks",
		"nohup ./scripts/patrol tasks", "nice --adjustment 5 scripts/patrol tasks", "nohup timeout 5 scripts/patrol tasks",
	}

	for _, g := range e.Gateways {
		cmds = append(cmds, g+" x 'select 1'", "nohup "+g+" x 'select 1'")
	}

	return cmds
}
