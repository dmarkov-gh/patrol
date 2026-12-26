package gate

import (
	"os"
	"path/filepath"
	"testing"
)

func TestClassify(t *testing.T) {
	t.Parallel()

	env := testEnv(t)
	env.Gateways = []string{"local/bin/db-dump", "local/bin/pmc"}

	app := filepath.Join(env.Repos, "gitlab", "app")
	tree := filepath.Join(env.Root, "_work", "lanes", "i1")

	for file, body := range map[string]string{
		filepath.Join(env.Root, ".git", "HEAD"):                         "x",
		filepath.Join(env.Root, "_work", ".git", "HEAD"):                "x",
		filepath.Join(app, ".git", "worktrees", "b", "commondir"):       "../..",
		filepath.Join(env.Repos, "gitlab", "app-b", ".git"):             "gitdir: " + filepath.Join(app, ".git", "worktrees", "b"),
		filepath.Join(env.Root, ".git", "worktrees", "i1", "commondir"): "../..",
		filepath.Join(tree, ".git"):                                     "gitdir: " + filepath.Join(env.Root, ".git", "worktrees", "i1"),
	} {
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}

		if err := os.WriteFile(file, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	for _, c := range []struct{ cmd, kind, target string }{
		{"kubectl --context test-stage get pods", KindKubernetes, "test-stage"},
		{"kubectl -n logs --context=test-stage get pods", KindKubernetes, "test-stage"},
		{"kubectl --context test-prod -n x logs deploy/a", KindLogs, "test-prod"},
		{"kubectl --context $CTX get pods", KindKubernetes, ""},
		{"scripts/patrol devkube logs W api --tail 5", KindLogs, "api"},
		{"scripts/patrol devkube sql W api-postgres 'select 1'", KindDatabase, "api-postgres"},
		{"scripts/patrol devkube redis W cache GET k", KindDatabase, "cache"},
		{"scripts/patrol devkube query users a", KindDatabase, "users"},
		{"scripts/patrol devkube status W", KindPatrol, ""},
		{"bin/patrol issue list", KindPatrol, ""},
		{"scripts/patrol db stage/billing 'select 1'", KindDatabase, "stage/billing"},
		{"scripts/patrol db list", KindPatrol, ""},
		{"scripts/patrol db cancel 12", KindPatrol, ""},
		{"./local/bin/db-dump billing out.sql", KindOther, "local/bin/db-dump"},
		{"local/bin/pmc '{}'", KindOther, "local/bin/pmc"},
		{"G=scripts/patrol; $G db prod-core 'select 1'", KindDatabase, "prod-core"},
		{"psql -c 'select 1'", KindDatabase, ""},
		{"glab -R group/app mr list", KindForge, "group/app"},
		{"glab api 'projects/group%2Fapp/merge_requests?per_page=1'", KindForge, "group/app"},
		{`glab api "projects/group%2Fapp/merge_requests/$ID"`, KindForge, "group/app"},
		{"glab mr list --repo=$R", KindForge, ""},
		{"kubectl --context=$CTX logs deploy/a", KindLogs, ""},
		{"cd " + app + " && glab api projects/:fullpath/merge_requests", KindForge, "gitlab/app"},
		{"git -C " + app + " log -1", KindGit, "gitlab/app"},
		{"git -C " + filepath.Join(env.Repos, "gitlab", "app-b") + " status", KindGit, "gitlab/app"},
		{"cd " + app + " && gh pr list", KindForge, "gitlab/app"},
		{"cd $D && git log", KindGit, ""},
		{"git status", KindGit, "patrol"},
		{"git -C " + tree + " status", KindGit, "patrol"},
		{"git -C _work status", KindGit, "patrol/_work"},
		{"git -C /nowhere status", KindGit, ""},
		{"git status && kubectl --context test-stage get pods", KindKubernetes, "test-stage"},
		{"kubectl --context test-stage get pods; git status", KindKubernetes, "test-stage"},
		{"ls && scripts/patrol issue list && git status", KindPatrol, ""},
		{"timeout 5 kubectl --context test-stage get pods", KindKubernetes, "test-stage"},
		{"sh -c 'kubectl --context test-stage logs a'", KindLogs, "test-stage"},
		{"echo $(kubectl --context test-stage get pods)", KindKubernetes, "test-stage"},
		{"if true; then psql; fi", KindDatabase, ""},
		{"ls -la", KindOther, ""},
	} {
		if kind, target := classify(c.cmd, &env); kind != c.kind || target != c.target {
			t.Errorf("%q: %q %q, want %q %q", c.cmd, kind, target, c.kind, c.target)
		}
	}
}
