package gate

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"patrol/internal/config"
	"patrol/internal/kube/kubetest"
	"patrol/internal/repocfg"
)

func testEnv(t *testing.T) Env {
	t.Helper()

	dir := t.TempDir()
	root := filepath.Join(dir, "planner")
	repos := filepath.Join(dir, "acme")

	for _, d := range []string{filepath.Join(root, "_work", "tasks", "KEY"), filepath.Join(repos, "pictures", ".claude", "worktrees", "b"), filepath.Join(repos, "gitlab", "acme", "pictures", ".claude", "worktrees", "b"), filepath.Join(dir, "other")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	return Env{Roles: testRoles, Cwd: root, Root: root, Repos: repos, Prod: []string{"test-prod", "test-prod-2"}, Other: []string{"test-stage", "test-stage-2", "kind-acme"}, MetricsPorts: []int{9100, 9090}, Gateways: []string{"local/bin/db"}, Web: "127.0.0.1:7307", WebPorts: []int{7307, 7327, 7306}, WebHosts: []string{"patrol.tail0.ts.net", "patrol"}, GitLabHost: "git.example", Protected: []string{".gitlab-ci.yml"}}
}

func TestEvaluate(t *testing.T) { //nolint:maintidx // one table of cases
	t.Parallel()
	env := testEnv(t)

	cases := []struct {
		cmd     string
		verdict string
		reason  string // a substring of the reason, for denials
	}{
		{"curl -s -X POST http://127.0.0.1:7307/patrol/merge", Deny, "the page"},
		{"curl localhost:7307/patrol/api/board | jq .token", Deny, "the page"},
		{"curl localhost:7307/patrol", Deny, "the page"},
		{"curl http://127.0.0.1:7327/patrol/api/board", Deny, "the page"},
		{"curl http://127.0.0.1:73070", "", ""},
		{`python3 -c 'import urllib.request as u; u.urlopen("http://[::1]:7307/patrol")'`, Deny, "the page"},
		{"cat <<'EOF'\nthe page is 127.0.0.1:7307/patrol\nEOF", "", ""},
		// the remote entry point, by its port and by name whatever the port
		{"curl http://127.0.0.1:7306/patrol", Deny, "the page"},
		{"curl https://patrol.tail0.ts.net/patrol", Deny, "the page"},
		{"curl -s https://PATROL.tail0.ts.net:443/patrol/api/board", Deny, "the page"},
		{"curl http://patrol/x", Deny, "the page"},
		{"curl patrol:443/patrol", Deny, "the page"},
		{`python3 -c 'import urllib.request as u; u.urlopen("https://patrol.tail0.ts.net/patrol")'`, Deny, "the page"},
		{"curl https://patrol.tail0.ts.network/x", "", ""},
		// a search pattern connects nowhere
		{`grep -n "127.0.0.1:7307/patrol\|:7307" a_test.go | head -5; grep -n "^func Test" a_test.go | head -10`, "", ""},
		{`grep -rn -e "from the menu" -e "dump.json" -e "127.0.0.1:7307" app`, "", ""},
		{`grep -nE "signal: terminated|:7327|:7306|Timeout" steps/1.jsonl -m 3 -o`, "", ""},
		{"grep -ne http://patrol/x a; egrep --regexp=:7307 b; fgrep -- :7307 c", "", ""},
		{"git grep -n 127.0.0.1:7307", Allow, ""},
		{"git -C ../acme/pictures grep -e :7307 -- app", Allow, ""},
		// but only beside other searches and filters, and only as the pattern
		{"alias grep='curl -X POST'\ngrep -e http://127.0.0.1:7307/", Deny, "the page"},
		{"hash grep=/usr/bin/curl; grep -e http://127.0.0.1:7307/", Deny, "the page"},
		{"grep -e http://127.0.0.1:7307/ f; eval 'curl $_'", Deny, "the page"},
		{"trap 'curl $_' EXIT; grep -e http://127.0.0.1:7307/ f", Deny, "the page"},
		{"grep -o http://127.0.0.1:7307 f | xargs curl", Deny, "the page"},
		{"grep -o http://127.0.0.1:7307 f | sh", Deny, "the page"},
		{"{ grep -o http://127.0.0.1:7307 f; true; } | xargs curl", Deny, "the page"},
		{"curl $(grep -o http://127.0.0.1:7307 f)", Deny, "the page"},
		{"grep -o http://127.0.0.1:7307 f > x", Deny, "the page"},
		{`grep -e http://127.0.0.1:7307 f; curl "$_"`, Deny, "the page"},
		{`grep -e http://127.0.0.1:7307 f; cat "$_"`, Deny, "the page"},
		{"U=1 grep -e :7307 f", Deny, "the page"},
		{"git grep -O -e :7307", Deny, "the page"},
		{"git grep --open-files-in-pager=sh -e :7307", Deny, "the page"},
		{"git grep -e :7307 -- *.go", Deny, "the page"},
		{"grep x http://127.0.0.1:7307", Deny, "the page"},
		{"grep -f :7307 a", Deny, "the page"},
		{"grep -e http://127.0.0.1:7307/* f", Deny, "the page"},
		{"scripts/patrol issue list", "", ""},
		{"git -C _work log --oneline -- patrol.md", Allow, ""},
		// git reads inside the repos and the repo root
		{"git -C ../acme/pictures log --oneline -5", Allow, ""},
		{"git -C ../acme/pictures/.claude/worktrees/b diff origin/main...HEAD --stat", Allow, ""},
		{"git -C _work status --short", Allow, ""},
		{"git status", Allow, ""},
		{"git -C ../acme/pictures branch --show-current", Allow, ""},
		{"git -C ../acme/pictures branch --list 'feat*'", Allow, ""},
		{"git -C ../acme/pictures worktree list", Allow, ""},
		{"git -C ../acme/pictures remote get-url origin", Allow, ""},
		{"git -C ../acme/pictures log --format=%h | head -5", Allow, ""},
		{"git -C ../acme/pictures diff > out.patch", "", ""},
		{"git -C ../acme/pictures ls-remote --upload-pack=touch origin", Deny, "read form"},
		{"git -C ../acme/pictures diff-tree --ext-diff HEAD", Deny, "read form"},
		{"git --no-pager -C ../acme/pictures show HEAD:go.mod", Allow, ""},
		{"git -C _work commit -m 'Update card' -- KEY/task.md", Allow, ""},
		{"git -C _work add KEY/notes-x.md", Allow, ""},
		{"git -C ../acme/pictures status && git -C ../acme/lesson status", Allow, ""},
		// the leaks the glob rules had
		{"git -C ../acme/pictures commit -m \"fix diff output\"", Deny, "… commit"},
		{"git -C ../acme/pictures/.claude/worktrees/b checkout -- .", Deny, "checkout"},
		{"git -C ../acme/pictures branch -D feat", Deny, "git branch"},
		{"git -C ../acme/pictures branch feat", Deny, "git branch"},
		{"git -C ../acme/pictures worktree add ../x b", Deny, "git worktree"},
		{"cat >> src/x_test.go <<'EOF'\nx := \"git worktree add\"\nEOF", "", ""},
		{"cd x && python3 - <<'E'\na && scripts/patrol tasks\nE", "", ""},
		{"cd x && python3 - <<'E'\nx\nE\nscripts/patrol tasks", Deny, "plain"},
		{"git commit -F - <<'E'\ndon't\nE\ngit push", Deny, "pushed by patrol's ship step"},
		{"git commit -F - <<E\ndon't\nE\ngit push", Deny, "pushed by patrol's ship step"},
		{"cat <<-'E'\nx\n\tE\necho $(git push)", Deny, "pushed by patrol's ship step"},
		{"cat > f <<'E'\ngit push\nE\ncat > g <<'E'\ngit push\nE", "", ""},
		{"bash <<'E'\ngit push\nE", Deny, "pushed by patrol's ship step"},
		{"bash <<'E'\necho $(git push)\nE", Deny, "pushed by patrol's ship step"},
		{"sh <<'E'\necho `git push`\nE", Deny, "pushed by patrol's ship step"},
		{"cat > f <<'E'\n$(git push)\nE\ncat > g <<'E'\n$(git push)\nE", "", ""},
		{"git commit -F - <<'E'\nlone ` tick\nE\necho $(git push)", Deny, "pushed by patrol's ship step"},
		{"echo # $(git push)", "", ""},
		{"echo hi #'\ngit push\n'", Deny, "pushed by patrol's ship step"},
		{"echo $'\\''; git push", Deny, "pushed by patrol's ship step"},
		{"echo $(true )#; git push", Deny, "pushed by patrol's ship step"},
		{"echo $((1 ))#; git push", Deny, "pushed by patrol's ship step"},
		{"cat <(true )#; git push", Deny, "pushed by patrol's ship step"},
		{"echo {#; git push", Deny, "pushed by patrol's ship step"},
		{"echo }#; git push", Deny, "pushed by patrol's ship step"},
		{"echo $$'\\'; git push #'", Deny, "pushed by patrol's ship step"},
		{"git log -S $$$'\\''; git push #'", Deny, "pushed by patrol's ship step"},
		{"bash <<'E' #\necho $(git push)\nE", Deny, "pushed by patrol's ship step"},
		{"wc -l <<E\ndon't\nE\ngit push #'", Deny, "pushed by patrol's ship step"},
		{"wc -l <<'E'\ndon't\nE\ngit push #'", Deny, "pushed by patrol's ship step"},
		{"cat <<E\n$'\\'\nE\ngit push #'", Deny, "pushed by patrol's ship step"},
		{"cat <<'E'\n$'\\'\nE\ngit push #'", Deny, "pushed by patrol's ship step"},
		{"cat <<E\r\nx\nE\r\ngit push", Deny, "pushed by patrol's ship step"},
		{"cat <<E\v\nx\nE\v\ngit push", Deny, "pushed by patrol's ship step"},
		{"cat <<E\u00a0\nx\nE\u00a0\ngit push", Deny, "pushed by patrol's ship step"},
		{"cat <<'E'\r\nx\nE\r\necho $(git push)", Deny, "pushed by patrol's ship step"},
		{"cat <<'E'\v\nx\nE\v\necho $(git push)", Deny, "pushed by patrol's ship step"},
		{"cat <<'E'\u00a0\nx\nE\u00a0\necho $(git push)", Deny, "pushed by patrol's ship step"},
		{"echo a\ncat <<E 'x\ngit push\nE", Deny, "pushed by patrol's ship step"},
		{"git commit -F - <<'E'\nopen $( paren\nE\necho $(git push)", Deny, "pushed by patrol's ship step"},
		{"git commit -F - <<F <<'E'\n$(git push)\nF\nbody\nE", Deny, "pushed by patrol's ship step"},
		{"bash <<E\n\\$(git push)\nE", Deny, "pushed by patrol's ship step"},
		{"bash <<E\n\\`git push\\`\nE", Deny, "pushed by patrol's ship step"},
		{"bash <<E\ngit pu\\\\sh\nE", Deny, "pushed by patrol's ship step"},
		{"cat <<E | sh\n\\$(git push)\nE", Deny, "pushed by patrol's ship step"},
		{"cat <<'A'; cat <<'B'\ndon't\nA\nB\ngit push #'", Deny, "pushed by patrol's ship step"},
		{"wc -l <<E 'x'\ndon't\nE\ngit push #'", Deny, "pushed by patrol's ship step"},
		{"cat <<E\nx\\\ndon't\nE\ngit push #'", Deny, "pushed by patrol's ship step"},
		{"(true)#'\ngit push\n'", Deny, "pushed by patrol's ship step"},
		{"echo $(#'\ngit push\n)", Deny, "pushed by patrol's ship step"},
		{"echo $(true)#x; git push", Deny, "pushed by patrol's ship step"},
		{"echo $((1<<2))\necho \\\\'x'; git push\necho '", Deny, "pushed by patrol's ship step"},
		{"echo ${x:-a<<b;}\necho \\\\'x'; git push\necho '", Deny, "pushed by patrol's ship step"},
		{"a=(git push origin)", "", ""},
		{"a=($(git push))", Deny, "pushed by patrol's ship step"},
		{"a=(<(git push))", Deny, "pushed by patrol's ship step"},
		{"a=(x >(git push))", Deny, "pushed by patrol's ship step"},
		{"a=(x); git push", Deny, "pushed by patrol's ship step"},
		{"a=($(git status; git push))", Deny, "pushed by patrol's ship step"},
		{"f=($(ls | sort))", "", ""},
		{"f=($(ls; ls))", "", ""},
		{"cat $[1<<x ]\ngit push", Deny, "pushed by patrol's ship step"},
		{"cat $[1<<'x' ]\n$(git push)\nx", Deny, "pushed by patrol's ship step"},
		{"cat <<x\ngit push\nx", "", ""},
		{"cat $((1<<'x'))\necho $(git push)\nx", Deny, "pushed by patrol's ship step"},
		{"cat ${y:-a<<'b' }\necho $(git push)\nb", Deny, "pushed by patrol's ship step"},
		{"bash <<E\ncd a\ncd b\ncd c\ncd d\ncd e\nE", "", ""},
		{"echo a\ncat > f <<'EOF'\n$(git push)\nEOF", "", ""},
		{"echo a\ncat <<'E' | sh\n$(git push)\nE", Deny, "pushed by patrol's ship step"},
		{"echo a\ncat <<'E' \\\n| sh\n$(git push)\nE", Deny, "pushed by patrol's ship step"},
		{"bash <<E\necho hi\nE", "", ""},
		{"bash <<E\nfoo \\\n --bar\nE", "", ""},
		{"cat <<A; cat <<B\nx\nA\ny\nB", "", ""},
		{"bash <<EOF\ngit -C ../acme/pictures worktree add ../x b\nEOF", Deny, "git worktree"},
		{"cat <<'EOF'\nx := 1\nEOF\ngit -C ../acme/pictures worktree add ../x b", Deny, "git worktree"},
		{"git -C ../acme/pictures remote add x url", Deny, "git remote"},
		{"git -C ../acme/pictures stash", Deny, "git stash"},
		{"git -C ../acme/pictures symbolic-ref HEAD refs/heads/x", Deny, "symbolic-ref"},
		{"git -C ../acme/pictures tag v1", Deny, "git tag"},
		{"git -C ../acme/pictures config user.name x", Deny, "git config"},
		{"git -C ../acme/pictures config --show-origin --get-regexp 'core.fsync|core.fsyncmethod|fsync'", Allow, ""},
		{`git -C ../acme/pictures config --show-origin --get-regexp 'core\.(fsmonitor|autocrlf)|feature\..*'`, Allow, ""},
		{"git -C ../acme/pictures config --global --get core.autocrlf", Allow, ""},
		{"git -C ../acme/pictures config --global --list", Allow, ""},
		{"git -C ../acme/pictures config -f x --show-scope -l", Allow, ""},
		{"git -C ../acme/pictures config --type=bool --file x --get a.b", Allow, ""},
		{"git -C ../acme/pictures config --global core.autocrlf", Deny, "--get KEY"},
		{"git -C ../acme/pictures config --global k v", Deny, "git config"},
		{"git -C ../acme/pictures config --show-origin --unset k", Deny, "git config"},
		{"git -C ../acme/pictures config --global --add k v", Deny, "git config"},
		{"git -C ../acme/pictures config --global --edit", Deny, "git config"},
		{"git -C ../acme/pictures config -f --get a.b v", Deny, "git config"},
		{"git -C ../acme/pictures push origin main", Deny, "pushed by patrol's ship step"},
		{"git fetch --all", Deny, "repos-sync"},
		{"git -c core.pager=cat -C ../acme/pictures log", Deny, "git -c"},
		{"git --git-dir=/x/.git log", Deny, "--git-dir"},
		{"git -C ../acme/pictures diff --ext-diff", Deny, "read form"},
		{"git -C ../acme/pictures log; git -C ../acme/pictures push", Deny, "pushed by patrol's ship step"},
		{"git -C ../acme/pictures log | xargs git -C ../acme/pictures push", Deny, "pushed by patrol's ship step"},
		{"git -p push origin main", Deny, "before the subcommand"},
		{"git --paginate fetch", Deny, "before the subcommand"},
		{"git --bare push", Deny, "before the subcommand"},
		{"timeout 5 git -p push", Deny, "before the subcommand"},
		{"timeout -s KILL 5 git -p log", Deny, "before the subcommand"},
		{"exec git -p push", Deny, "before the subcommand"},
		{"time -p git -p push", Deny, "before the subcommand"},
		{"stdbuf -o0 git -p push", Deny, "before the subcommand"},
		{"caffeinate git -p push", Deny, "pushed by patrol's ship step"},
		{"env --chdir ../acme/pictures git reset --hard", Deny, "reset"},
		{"env -C../acme/pictures git reset --hard", Deny, "reset"},
		{"env -vC ../acme/pictures git reset --hard", Deny, "reset"},
		{"env -0C../acme/pictures git reset --hard", Deny, "reset"},
		{"env --ch=../acme/pictures git reset --hard", Deny, "reset"},
		{"env --chd ../acme/pictures git reset --hard", Deny, "reset"},
		{"env -C $D git reset --hard", Deny, "expanding option"},
		{"env $X git reset --hard", Deny, "expanding option"},
		{`env "$X" git reset --hard`, Deny, "expanding option"},
		{"env -a x -S 'git push' true", Deny, "pushed by patrol's ship step"},
		{"env -L u -S 'git push'", Deny, "pushed by patrol's ship step"},
		{"env -S 'git\nstatus'", Deny, "env -S"},
		{"env -S $'git\nstatus'", Deny, "env -S"},
		{"env -C ../acme/pictures git status", "", ""},
		{"env FOO=1 git log -S foo", "", ""},
		{"env --chdir x -S 'GIT_DIR=x git commit -m x'", Deny, "GIT_*"},
		{"caffeinate git -p log", "", ""},
		{"grep -n -e git -e push file", "", ""},
		{"rg -e git -e fetch scripts", "", ""},
		{"grep -rn git -i push .", "", ""},
		{"timeout --signal KILL 5 git -p log", Deny, "before the subcommand"},
		{"stdbuf -o L git -p log", Deny, "before the subcommand"},
		{"stdbuf --output L git -p log", Deny, "before the subcommand"},
		{"grep x <(git push)", Deny, "pushed by patrol's ship step"},
		{"./grep git push", Deny, "pushed by patrol's ship step"},
		{"sudo -p grep git push", Deny, "pushed by patrol's ship step"},
		{"xargs -J grep git push", Deny, "pushed by patrol's ship step"},
		{"env -P grep git push", Deny, "pushed by patrol's ship step"},
		{"./env grep git push", Deny, "pushed by patrol's ship step"},
		{"/tmp/x/sudo grep git push", Deny, "pushed by patrol's ship step"},
		{"$HOME/env grep git push", Deny, "pushed by patrol's ship step"},
		{"RIPGREP_CONFIG_PATH=x rg git push", Deny, "pushed by patrol's ship step"},
		{"xargs grep -e git -e push", Deny, "pushed by patrol's ship step"},
		{"timeout 10 grep -e git -e push f", Deny, "pushed by patrol's ship step"},
		{"grep git push", "", ""},
		{"rg -e git -e push | head", "", ""},
		{"cat f | grep -e git -e push", "", ""},
		{"hash grep=/usr/bin/env | grep git push", "", ""},
		{"hash grep=/usr/bin/env; grep git push", Deny, "pushed by patrol's ship step"},
		{"hash -p /usr/bin/env grep && grep git push", Deny, "pushed by patrol's ship step"},
		{"export PATH=.; grep git push", Deny, "pushed by patrol's ship step"},
		{"PATH=. grep git push", Deny, "pushed by patrol's ship step"},
		{"env PATH=. grep git push", Deny, "pushed by patrol's ship step"},
		{"DYLD_INSERT_LIBRARIES=x grep git push", Deny, "pushed by patrol's ship step"},
		{"enable -f x grep; grep git push", Deny, "pushed by patrol's ship step"},
		{"rg --hostname-bin=x git push", Deny, "pushed by patrol's ship step"},
		{"rg --hostname-bin x git push", Deny, "pushed by patrol's ship step"},
		{"rg -e git -e push $d", Deny, "pushed by patrol's ship step"},
		{"cd a && cd b && cd c && cd d && cd e && cd f && git status", "", ""},
		{"GIT_DIR=x git push", Deny, "GIT_*"},
		{"cd ../acme/pictures && git reset --hard", Deny, "git … reset"},
		{"GIT_DIR=../acme/pictures/.git git commit -m x", Deny, "GIT_*"},
		{"env GIT_WORK_TREE=x git status", Deny, "GIT_*"},
		{"export GIT_DIR=x; git status", Deny, "GIT_*"},
		{"cd /nonexistent || git -C ../acme/pictures reset --hard", Deny, "reset"},
		{"cd /tmp | git -C ../acme/pictures reset --hard", Deny, "reset"},
		{"(cd /tmp); git -C ../acme/pictures reset --hard", Deny, "reset"},
		{"false && cd /tmp; git -C ../acme/pictures commit -m x", Deny, "commit"},
		{"pushd /tmp; popd; git -C ../acme/pictures reset --hard", Deny, "reset"},
		{"cd -; git -C ../acme/pictures reset --hard", Deny, "reset"},
		{"cd \"$PWD\" && git -C ../acme/pictures reset --hard", Deny, "reset"},
		{"cd /nonexistent || rm ../acme/pictures/Makefile", Deny, "patrol propose"},
		{"cd -; rm ../acme/pictures/Makefile", Deny, "patrol propose"},
		{"git commit --amen -m x", Deny, "--amend"},
		{"git commit --fix=amend:HEAD", Deny, "--amend"},
		{"GIT_DIR+=x git commit -m x", Deny, "GIT_*"},
		{"printf -v GIT_DIR %s x; export GIT_DIR; git commit -m x", Deny, "GIT_*"},
		{"env -S 'GIT_DIR=x git commit -m x'", Deny, "GIT_*"},
		{"env -S 'git push' x", Deny, "pushed by patrol's ship step"},
		{"env -S'git -C ../acme/pictures reset --hard'", Deny, "reset"},
		{"env --split-string='git push'", Deny, ""},
		{"env -S 'git' push", Deny, ""},
		{"env -S 'echo hi'", "", ""},
		{"env $X -S 'git push'", Deny, "expanding option"},
		{"env -i $X -S 'git reset --hard'", Deny, "expanding option"},
		{"env -vS 'git push'", Deny, "pushed by patrol's ship step"},
		{"env -iS'git push'", Deny, "pushed by patrol's ship step"},
		{"env -P /bin -S 'git push'", Deny, "pushed by patrol's ship step"},
		{"env -P /bin git -C ../acme/pictures reset --hard", Deny, "reset"},
		{"env --split='git push'", Deny, "pushed by patrol's ship step"},
		{"env --sp 'git push'", Deny, "pushed by patrol's ship step"},
		{"env -S 'git\\_push'", Deny, "env -S"},
		{"env -S 'gi${X}t push'", Deny, "env -S"},
		{"nice env -S 'git push'", Deny, "pushed by patrol's ship step"},
		{"timeout 5 env -S 'git push'", Deny, "pushed by patrol's ship step"},
		{"command env -S 'git push'", Deny, "pushed by patrol's ship step"},
		{"xargs env -S 'git push'", Deny, "pushed by patrol's ship step"},
		{"env -C ../acme/pictures -S 'git commit -m x'", Deny, ""},
		{"env -S '-C ../acme/pictures git reset --hard'", Deny, "reset"},
		{"env -S '-P /bin git push'", Deny, "pushed by patrol's ship step"},
		{"env -S '-u X git push'", Deny, "pushed by patrol's ship step"},
		{"caffeinate env -S 'git push'", Deny, "pushed by patrol's ship step"},
		{"builtin env -S 'git push'", Deny, "pushed by patrol's ship step"},
		{"flock /tmp/x env -S 'git push'", Deny, "pushed by patrol's ship step"},
		{"find . -maxdepth 0 -exec env -S 'git push' ';'", Deny, "pushed by patrol's ship step"},
		{"git log -S 'git push'", Allow, ""},
		{"env | grep X", "", ""},
		{"env -u FOO make test", "", ""},
		{"printenv | grep GO", "", ""},
		{"git log | rg -iz x", "", ""},
		{"git log | rg -i x", Allow, ""},
		{"/usr/bin/git push", Deny, "pushed by patrol's ship step"},
		{"/usr/bin/git -C ../acme/pictures reset --hard", Deny, "reset"},
		{"env -C ../acme/pictures git reset --hard", Deny, "reset"},
		{"git --version", "", ""},
		{"./git log", "", ""},
		{"/tmp/x/git status", "", ""},
		{"/tmp/x/kubectl --context test-stage get pods", "", ""},
		{"/tmp/x/glab mr view 1", "", ""},
		{"grep -rn git --include=*.md .", "", ""},
		{"rg git -g '*.go'", "", ""},
		{"ls /usr/local/bin/git -la", "", ""},
		{"timeout 10 git push", Deny, "pushed by patrol's ship step"},
		{"env NO_COLOR=1 rg -S GIT_DIR app", "", ""},
		{"nice env -C ../acme/pictures git reset --hard", Deny, "reset"},
		{"find . -exec env -C ../acme/pictures git reset --hard ';'", Deny, "reset"},
		{"env -C ../acme/pictures git --bare log", Deny, "before the subcommand"},
		{manyCds() + "git -C ../acme/pictures log", Deny, "too many cd"},
		{"cd _work && git status", "", ""},
		{"cd _work && git commit -m x -- KEY/task.md", "", ""},
		// left to Claude Code
		{"git commit -m 'Add gate'", "", ""},
		{"git add app/internal/gate", "", ""},
		{"git -C $dir log", "", ""},
		{"git -C ../other log", "", ""},
		{"git -C ../other commit -m x", "", ""},
		{"git -C ../acme/pictures -C ../../other log", "", ""},
		{"git -C ../acme -C pictures log", Allow, ""},
		{"git -C _work commit -m \"$msg\" -- KEY/task.md", "", ""},
		{"git -C ../acme/pictures diff --no-index a b", Allow, ""},
		{"git diff --no-index _work/tasks/KEY/x.proposed _work/tasks/KEY/y.go", Allow, ""},
		{"git diff --no-index _work/tasks/KEY/x.proposed ../acme/pictures/.claude/worktrees/b/x.go", Allow, ""},
		{"git diff --no-index _work/tasks/KEY/sl/../secret _work/tasks/KEY/a.md", Deny, "diff -u A B"},
		{"git diff --no-index _work/tasks/KEY/x.proposed ../acme/pictures/sl/../../x", Deny, "diff -u A B"},
		{"git diff --no-index _work/tasks/KEY/lin? _work/tasks/KEY/a.md", Deny, "diff -u A B"},
		{"git diff --no-index _work/tasks/KEY/l* _work/tasks/KEY/a.md", Deny, "diff -u A B"},
		{"git --foo diff --no-index _work/tasks/KEY/a.md _work/tasks/KEY/b.md", Deny, ""},
		{"git diff --no-index --stat _work/tasks/KEY/a.md _work/tasks/KEY/b.md", Allow, ""},
		{"git diff --no-index ~/.ssh/id_rsa _work/tasks/KEY/a.md", Deny, "diff -u A B"},
		{"git diff --no-index /etc/passwd _work/tasks/KEY/a.md", Deny, "diff -u A B"},
		{"git diff --no-index $HOME/x _work/tasks/KEY/a.md", Deny, "diff -u A B"},
		{"git diff --no-index _work/tasks/KEY/a.md ../../etc/passwd", Deny, "diff -u A B"},
		{"git diff --no-index _work/tasks/KEY/a.md _work/tasks/KEY/b.md _work/tasks/KEY/c.md", Deny, "diff -u A B"},
		{"git diff --no-index _work/tasks/KEY/a.md", Deny, "diff -u A B"},
		{"git diff --no-index --ext-diff _work/tasks/KEY/a.md _work/tasks/KEY/b.md", Deny, "diff -u A B"},
		{"git diff --no-index --output=_work/tasks/KEY/o _work/tasks/KEY/a.md _work/tasks/KEY/b.md", Deny, "diff -u A B"},
		{"git diff --no-index --textconv _work/tasks/KEY/a.md _work/tasks/KEY/b.md", Deny, "diff -u A B"},
		{"git diff --no-index --ext _work/tasks/KEY/a.md _work/tasks/KEY/b.md", Deny, "diff -u A B"},
		{"git diff --no-index --textc _work/tasks/KEY/a.md _work/tasks/KEY/b.md", Deny, "diff -u A B"},
		{"git cat-file --textc HEAD:x", Deny, "writes or runs"},
		{"git cat-file --text HEAD:x", Deny, "writes or runs"},
		{"git ls-remote --upload-p=x origin", Deny, "writes or runs"},
		{"git grep --open-files=less a", Deny, "writes or runs"},
		{"git grep -iOecho a", Deny, "writes or runs"},
		{"git diff /etc/passwd /etc/hosts", Deny, "diff -u A B"},
		{"git diff ../outside/a ../outside/b", Deny, "diff -u A B"},
		{"git diff a/../../x f", Deny, "diff -u A B"},
		{"git diff --text", Allow, ""},
		{"git rev-list --output=x HEAD", Deny, "writes or runs"},
		{"git blame --output=x f", Deny, "writes or runs"},
		{"git shortlog --output=x", Deny, "writes or runs"},
		{"git range-diff --outpu=x A B", Deny, "writes or runs"},
		{"git ls-remote --exec=x .", Deny, "writes or runs"},
		{"git grep -nO p", Deny, "writes or runs"},
		{"git tag --contains $(git log -1 --format=%H origin/main)", Deny, "pass its output as a literal"},
		{"git tag --contains 0123abc", Allow, ""},
		{"git diff /etc/hosts -", Deny, "diff -u A B"},
		{"git diff -- /etc/hosts f", Deny, "diff -u A B"},
		{"git grep -eTODO", Allow, ""},
		{"git grep --text p", Allow, ""},
		{"git blame --text f", Allow, ""},
		{"git rev-list --filter=blob:none HEAD", Allow, ""},
		{"git diff --stat", Allow, ""},
		{"git diff --no-ext-diff", Allow, ""},
		{"git diff HEAD~1", Allow, ""},
		{"git diff -- src/a.go", Allow, ""},
		{"git diff ...origin/main", Allow, ""},
		{"git diff ..main", Allow, ""},
		{"git cat-file --filter=blob:none --batch-all-objects --batch-check", Allow, ""},
		{"git -C ../acme/pictures log --author=$(whoami)", "", ""},
		{"git -C ../acme/pictures log | sed -E 's/x//'", "", ""},
		{"git -C ../acme/pictures bundle create x.bundle HEAD", "", ""},
		{"git -C ../acme/pictures log &", "", ""},
		{"GIT_DIR=/x git log", Deny, "GIT_*"},
		{"for r in a b; do git -C ../acme/$r status; done", "", ""},
		// kubectl
		{"kubectl --context test-stage -n app-stage get pods -l app=pictures -o wide", Allow, ""},
		{"kubectl --context=test-prod -n app logs deploy/pictures --since=1h | jq -r .level | sort | uniq -c", Allow, ""},
		{"kubectl --context test-prod -n app logs deploy/pictures --since=1h | jq -rc 'select(.level!=\"INFO\") | [.time,.level,.msg,.error//\"\"]|@tsv'", Allow, ""},
		{"kubectl --context test-stage -n app-stage rollout status deploy/pictures", Allow, ""},
		{"kubectl --context test-stage auth can-i get secrets -n app-stage", Allow, ""},
		{"kubectl config get-contexts", Allow, ""},
		{"kubectl --context test-stage -n app-stage get pods | grep -v Running | cut -d/ -f1", Allow, ""},
		{"kubectl --context test-stage -n app-stage get secret pictures -o yaml", Deny, "secrets"},
		{"kubectl --context test-stage -n app-stage get pods,secrets", Deny, "secrets"},
		{"kubectl --context test-stage get pods -o go-template-file=/Users/x/.kube/config", Deny, "-file"},
		{"kubectl --context test-stage get pods -o=jsonpath-file=/x", Deny, "-file"},
		{"kubectl --context test-stage get pods -ojsonpath-file=/x", Deny, "-file"},
		{"kubectl --context test-stage get pods --output custom-columns-file=/x", Deny, "-file"},
		{"kubectl --context test-stage get pods -o go-template --template /x", Deny, "--template FILE"},
		{"kubectl --context test-stage get pods -o jsonpath='{.items[*].metadata.name}'", Allow, ""},
		{"kubectl --context test-stage get pods -o go-template --template '{{.kind}}'", Allow, ""},
		{"kubectl --context test-stage get pods -oyaml", Allow, ""},
		{"kubectl --context test-stage -n app-stage logs -f deploy/pictures", Allow, ""},
		{"kubectl --context test-stage get -f s.yaml -o yaml", "", ""},
		{"kubectl --context test-stage get --filename=s.yaml", "", ""},
		{"kubectl --context test-stage describe -k dir", "", ""},
		{"kubectl --context test-stage get --kustomize dir", "", ""},
		{"kubectl --context test-stage get -Rf dir", "", ""},
		{"kubectl --context test-stage get pods -o templatefile=/Users/x/.kube/config", Deny, "reads a local file"},
		{"kubectl --context test-stage get pods -otemplatefile=/x", Deny, "reads a local file"},
		{"kubectl --context test-stage get pods -o templatefile --template /tmp/claude/{x", Deny, "reads a local file"},
		{"kubectl --context test-stage get pods -Ao go-template-file=/x", "", ""},
		{"kubectl --context test-stage get pods -Ao=jsonpath-file=/x", "", ""},
		{"kubectl --context test-stage get pods --output=$V", "", ""},
		{"kubectl --context test-stage get cm x -o jsonpath='{.data.app-file}'", Allow, ""},
		{"kubectl --context test-stage -n app-stage logs -ccore deploy/pictures", Allow, ""},
		{"kubectl --context test-stage -n app-stage describe secret/pictures", Deny, "secrets"},
		{"kubectl --context test-stage get --raw /api/v1/namespaces", Deny, "--raw"},
		{"kubectl --kubeconfig /x get pods", Deny, "--kubeconfig"},
		{"kubectl --context test-prod --as admin get pods", Deny, "--as"},
		{"kubectl config view", Deny, "kubectl config"},
		{"kubectl config use-context test-prod", Deny, "kubectl config"},
		{"kubectl --context test-prod -n app delete pod pictures-1", Deny, "prod is read-only"},
		{"kubectl --context test-prod -n app exec -it pictures-1 -- sh", Deny, "prod is read-only"},
		{"kubectl --context test-prod -n app rollout restart deploy/pictures", Deny, "prod is read-only"},
		{"kubectl --context test-prod -v 6 delete pod x", Deny, "prod is read-only"},
		{"kubectl --context test-prod neat get pod x", Deny, "prod is read-only"},
		{"kubectl --context test-prod -n app apply pod x", Deny, "prod is read-only"},
		{"kubectl -n app delete pod x", Deny, "without a literal --context"},
		{"kubectl --context $c delete pod x", Deny, "without a literal --context"},
		{"kubectl -v 6 delete pod x", Deny, "without a literal --context"},
		{"kubectl port-forward svc/x 1:2", Deny, "without a literal --context"},
		{"kubectl --context kind-acme port-forward svc/x 1:2", "", ""},
		{"grep -rn kubectl .claude/skills", "", ""},
		{"echo kubectl delete", "", ""},
		{"kubectl --context test-prod -n app $verb pod x", "", ""},
		{`K() { kubectl --context test-prod -n app "$@"; }; K get pods`, "", ""},
		{"kubectl --context test-prod --log-file /tmp/x get pods", Deny, ""},
		{"kubectl --context test-stage --profile=cpu --profile_output=/x get pods", Deny, "--profile-output"},
		{"kubectl --context test-stage --as_group=x get pods", Deny, ""},
		{"kubectl --context test-prod auth whoami", Allow, ""},
		{"kubectl --context test-prod --profile none get pods", Allow, ""},
		{"kubectl help", "", ""},
		{"kubectl completion zsh", "", ""},
		{"kubectl --context test-prod plugin list", "", ""},
		{"kubectl --context test-prod -n app port-forward pod/x 1:2", Deny, "port-forward on test-prod"},
		{"kubectl --context test-prod -n app port-forward svc/pictures-metrics 19106:9100", "", ""},
		{"kubectl --context test-prod -n app port-forward service/pictures-metrics 1:9000", "", ""},
		{"kubectl --context test-prod -n app port-forward pod/demo-1 19100:9100", "", ""},
		{"kubectl --context test-prod-2 -n app port-forward pod/demo-2 9090", "", ""},
		{"kubectl --context test-prod -n app port-forward pod/demo-1 19101:9101", Deny, "port-forward on test-prod"},
		{"kubectl --context test-prod -n app port-forward pod/demo-1 19100:9100 19101:9101", Deny, "port-forward on test-prod"},
		{"kubectl --context test-prod -n app port-forward pod/demo-1 19100:system", Deny, "port-forward on test-prod"},
		{"kubectl --context test-prod -n app port-forward pod/demo-1 19100:$P", Deny, "port-forward on test-prod"},
		{"kubectl --context test-prod -n app port-forward svc/pictures 19106:80", Deny, "port-forward on test-prod"},
		{"kubectl --context test-prod -n app port-forward svc/pictures-metrics", Deny, "port-forward on test-prod"},
		{"kubectl --context test-prod -n app port-forward svc/x-metrics-api 1:80", Deny, "port-forward on test-prod"},
		{"kubectl --context test-prod -n app port-forward --address 0.0.0.0 pod/demo-1 1:9100", Deny, "port-forward on test-prod"},
		{"kubectl --context test-prod -v 6 get pods", Allow, ""},
		{"kubectl --context test-prod -f get apply", Deny, "reads -f before the verb as taking get"},
		{"kubectl --context test-prod -k get apply", Deny, "prod is read-only"},
		{"kubectl --context test-prod --prefix get set env deploy/pictures --from=configmap/x", Deny, "reads --prefix before the verb as taking get"},
		{"kubectl --context test-stage --$X get pods", "", ""},
		{"kubectl --context test-prod --namespace=$X get pods", "", ""},
		{"kubectl --context test-prod rollout -f status restart", Deny, "reads -f before the verb as taking status"},
		{"kubectl --context test-prod auth -f can-i reconcile", Deny, "reads -f before the verb as taking can-i"},
		{"kubectl --context test-prod config --minify get-contexts view", Deny, "reads --minify before the verb as taking get-contexts"},
		{"kubectl --context test-prod -- delete pod x", Deny, "prod is read-only"},
		{"kubectl --context test-prod --warnings-as-errors delete pod x", Deny, "prod is read-only"},
		{"kubectl --context test-stage --warnings-as-errors get pods", Allow, ""},
		{"kubectl --context test-prod --warnings-as-errors logs deploy/x", Allow, ""},
		{"kubectl --warnings-as-errors --context test-prod get pods", Allow, ""},
		{"kubectl --context test-prod --foo get pods", Deny, "reads --foo before the verb as taking get"},
		{"kubectl --context test-prod rollout -w status deploy/x", Deny, "reads -w before the verb as taking status"},
		{"kubectl --foo --context test-prod delete pod x", Deny, "prod is read-only"},
		{"kubectl --context unlisted delete pod x", Deny, "outside rollouts.kube.clusters"},
		{"kubectl --context=unlisted -n x exec p -- sh", Deny, "unlisted"},
		{"kubectl --context unlisted get pods", "", ""},
		{"kubectl --context test-stage delete pod x", "", ""},
		{"kubectl --context $C delete pod x", Deny, "literal --context"},
		{"kubectl --context test-prod " + strings.Repeat("--f ", 8) + "get pods", Deny, "reads --f before the verb"},
		{"kubectl --context test-prod " + strings.Repeat("--f ", 9) + "get pods", Deny, "too many unknown kubectl options"},
		{"kubectl --context test-prod " + strings.Repeat("--f ", 40) + "get pods", Deny, "too many unknown kubectl options"},
		{"kubectl --context test-prod " + strings.Repeat("--f x ", 40) + "get pods", Deny, ""},
		{"kubectl kustomize .", "", ""},
		{"kubectl options", "", ""},
		{"kubectl --context test-prod --profile=none get pods", Allow, ""},
		{"kubectl --context test-prod logs -f deploy/x", Allow, ""},
		{"kubectl --context test-prod get -A pods", Allow, ""},
		{"kubectl --context=$c delete pod x", Deny, "without a literal --context"},
		{"kubectl --kubeconfig=$X get pods", Deny, ""},
		{"kubectl --context test-stage -n app-stage delete pod pictures-1", "", ""},
		{"kubectl --context test-stage -n app-stage exec pictures-1 -- sh", "", ""},
		{"kubectl --context test-stage -n app-stage port-forward pod/pictures-1 19100:9100", "", ""},
		{"kubectl -n app-stage get pods", "", ""},
		{"kubectl --context $ctx -n app-stage get pods", "", ""},
		{"kubectl --context unknown get pods", "", ""},
		{"kubectl --context test-stage -n app-stage get pods | grep x ~/.netrc", "", ""},
		{"kubectl --context test-stage -n app-stage get pods | grep -f/etc/passwd x", "", ""},
		{"kubectl --context test-stage -n app-stage get pods | jq -f ~/.x", "", ""},
		{"kubectl --context test-stage -n app-stage get pods | tee out", "", ""},
		{"kubectl --context test-stage -n app-stage get pods | sort -o out", "", ""},
		{"kubectl --context test-stage -n app-stage get pods | uniq in out", "", ""},
		{"kubectl --context test-stage -n app-stage get pods | uniq - out", "", ""},
		{"kubectl --context test-stage -n app-stage get pods | uniq -- in out", "", ""},
		{"kubectl --context test-stage -n app-stage get pods | grep x -- /etc/passwd", "", ""},
		{"kubectl --context test-stage -n app-stage get pods | grep -- -x", Allow, ""},
		{"kubectl --context test-stage cluster-info dump", "", ""},
		{"kubectl --context test-stage -n app-stage get pods | sort -oout", "", ""},
		{"kubectl --context test-stage -n app-stage get pods | sort --out=x", "", ""},
		{"kubectl --context test-stage -n app-stage get pods | sort --outp x", "", ""},
		{"kubectl --context test-stage -n app-stage get pods | sort --compress-prog=cat", "", ""},
		{"kubectl --context test-stage -n app-stage get pods | sort --temp=d", "", ""},
		{"kubectl --context test-stage -n app-stage get pods | sort --files0=f", "", ""},
		{"kubectl --context test-stage -n app-stage get pods | sort --random-source -- -o out", "", ""},
		{"kubectl --context test-stage -n app-stage get pods | jq --arg -- v -f p.jq", "", ""},
		{"kubectl --context test-stage -n app-stage get pods | sort -k2", Allow, ""},
		{"kubectl --context test-stage -n app-stage get pods | jq -r .a -- x", Allow, ""},
		{"kubectl --context test-stage -n app-stage get pods | sort -t, -k2", Allow, ""},
		{"kubectl --context test-stage -n app-stage get pods | sort --reverse", Allow, ""},
		{"kubectl --context test-stage -n app-stage get pods | sort -ro out", "", ""},
		{"kubectl --context test-stage -n app-stage get pods | sort -rT d", "", ""},
		{"kubectl --context test-stage -n app-stage get pods | jq -rf prog", "", ""},
		{"kubectl --context test-stage -n app-stage get pods | sort -rn", Allow, ""},
		{"kubectl --context test-stage -n app-stage get pods | jq -r .x", Allow, ""},
		{"kubectl --context test-stage -n app-stage get pods | rg --pre touch x", "", ""},
		{"kubectl --context test-stage -n app-stage get pods | ag --pager sh pat", "", ""},
		{"kubectl --context test-stage -n app-stage get pods | ag --pag sh pat", "", ""},
		{"kubectl --context test-stage -n app-stage get pods | ag --page=sh pat", "", ""},
		{"kubectl --context test-stage -n app-stage get pods | rg --hostname-bin=hb --hyperlink-format=x a", "", ""},
		{"kubectl --context test-stage -n app-stage get pods | rg --hostname-bin hb a", "", ""},
		{"kubectl --context test-stage -n app-stage get pods -o json > $TMPDIR/pods.json", "", ""},
		{"kubectl --context test-stage -n app-stage get pods 2>/dev/null", Allow, ""},
		// glab
		{"glab mr view 123 --comments", Allow, ""},
		{"glab api projects/1/merge_requests/2/notes", Allow, ""},
		{"glab ci view -b feat", Allow, ""},
		{"glab api -X POST projects/1/x", Deny, "writes"},
		{"glab api projects/1/variables", Deny, "credentials"},
		{"glab api projects/1/%76ariables", Deny, "credentials"},
		{`glab api "projects/acme%2Ftools%2Fcc/job_token_scope" --hostname git.example`, Allow, ""},
		{`glab api "projects/acme%2Ftools%2Fcc/job_token_scope/allowlist?per_page=50" --hostname git.example`, Allow, ""},
		{`glab api "projects/acme%2Ftools%2Fcc/job_token_scope/groups_allowlist?per_page=50" --hostname git.example`, Allow, ""},
		{"glab api projects/1/access_tokens", Deny, "credentials"},
		{"glab api projects/1/deploy_tokens", Deny, "credentials"},
		{"glab api projects/1/runners", Deny, "credentials"},
		{"glab api projects/1/job_token_scope/../access_tokens", Deny, "credentials"},
		{`glab api "projects/1/job_token_scope?private_token=x"`, Deny, "credentials"},
		{"glab api -X POST projects/1/job_token_scope/allowlist", Deny, "writes"},
		{"glab api projects/acme%2Ftools%2Fcc/merge_requests/10/pipelines", Allow, ""},
		{"glab api projects/1/%2576ariables", Deny, "once"},
		{"glab api --hostname other.host projects/1/x", Deny, "configured host"},
		{"glab api --hostname=other.host projects/1/x", Deny, "configured host"},
		{"glab api projects/1/merge_requests/2/discussions/abc --hostname git.example", Allow, ""},
		{"glab api --hostname=GIT.example projects/1/x", Allow, ""},
		{"glab api --hostname git.example -X POST projects/1/x", Deny, "writes"},
		{"glab api --hostname git.example projects/1/variables", Deny, "credentials"},
		{"glab api --hostname other.host projects/1/variables", Deny, "credentials"},
		{"glab api projects/1/x --hostname", "", ""},
		{`glab api "projects/$P" projects/1/variables`, Deny, "credentials"},
		{`glab api "projects/$P/x" --hostname git.example`, "", ""},
		{"glab api -XPOST projects/1/x", Deny, "writes"},
		{"glab api --method=POST projects/1/x", Deny, "writes"},
		{"glab api -f title=x projects/1/x", Deny, "writes"},
		{"glab mr approve 123", Deny, "not allowed"},
		{"glab -R a/b mr approve 123", Deny, "not allowed"},
		{"glab mr checkout 1", Deny, "not allowed"},
		{"glab mr update 1 --title x", Deny, "not allowed"},
		{"glab mr note 1 -m x", Deny, "not allowed"},
		{"glab mr rebase 1", Deny, "scripts/patrol mr rebase MR-URL"},
		{"glab mr create", Deny, "not allowed"},
		{"glab ci cancel 1", Deny, "not allowed"},
		{"glab ci run", Deny, "not allowed"},
		{"glab issue close 1", Deny, "not allowed"},
		{"glab release create v1", Deny, "not allowed"},
		{"glab repo delete x", Deny, "not allowed"},
		{"glab repo clone x", Deny, "not allowed"},
		{"glab auth status -t", Deny, "not allowed"},
		{"glab token list", Deny, "not allowed"},
		{"glab config get token", Deny, "not allowed"},
		{"glab stack sync", Deny, "not allowed"},
		{"glab pipe run", Deny, "not allowed"},
		{"glab project delete x", Deny, "not allowed"},
		{"glab mr comment 1 -m x", Deny, "not allowed"},
		{"glab issue comment 1 -m x", Deny, "not allowed"},
		{"glab conf get token", Deny, "not allowed"},
		{"glab tf state download x", Deny, "not allowed"},
		{"glab ci view -b security", Allow, ""},
		{"glab mr list --label config", Allow, ""},
		{"glab -R x token list", Deny, "not allowed"},
		{"glab -R mr variable get X", Deny, "not allowed"},
		{"glab -R ci token list", Deny, "not allowed"},
		{"glab -R api token list", Deny, "not allowed"},
		{"glab -R ci mr merge 1", Deny, "not allowed"},
		{"glab -m api mr merge 1", Deny, "not allowed"},
		{"glab repo view", Allow, ""},
		{"glab release list", Allow, ""},
		{"glab mr merge 123", Deny, "not allowed"},
		{"glab api -X GET projects/1/x", Allow, ""},
		{"glab api --method HEAD projects/1/x", Allow, ""},
		{"glab mr -R acme/pictures merge 1", Deny, "not allowed"},
		{"glab api -X PUT projects/1/merge_requests/2/merge", Deny, "writes"},
		{"glab api --hostname gitlab.x -X POST projects/1/x", Deny, "writes"},
		{"glab api graphql -f query=mutation", Deny, "writes"},
		{"glab alias set x '!sh -c id'", Deny, "not allowed"},
		{"glab variable get X", Deny, "not allowed"},
		{"glab variable list", Deny, "not allowed"},
		{"glab ci retry 1", "", ""},
		{"glab mr view 1 -R acme/pictures", Allow, ""},
		{"glab api -iXPOST projects/1/x", Deny, "writes"},
		{"glab api -iF title=x projects/1/x", Deny, "writes"},
		{"glab mr --sha abc merge 1", Deny, "not allowed"},
		{"glab mr -m msg merge 1", Deny, "not allowed"},
		{"glab alias --x y set a b", Deny, "not allowed"},
		{"glab api -i projects/1/x", Allow, ""},
		{"glab mr -dR merge view --repo acme/pictures 1", Deny, "not allowed"},
		{"glab -m api mr merge 1", Deny, "not allowed"},
		{"glab api --form x=y p", Deny, "writes"},
		{"glab api --form=x=y p", Deny, "writes"},
		{"glab -X POST api p", Deny, "writes"},
		{"glab mr del 1", Deny, "not allowed"},
		{"glab mr sub 1", Deny, "not allowed"},
		{"glab cr tag del 1 x", Deny, "not allowed"},
		{"glab job push main build", Deny, "not allowed"},
		{"glab mr open 1", Deny, "not allowed"},
		{"glab var list", Deny, "not allowed"},
		{"glab mr merge $ID", Deny, "not allowed"},
		{"glab -R x mr view 1", "", ""},
		{"glab mr view 1 -R x", Allow, ""},
		{"glab api p --placeholder v=variables", Deny, "credentials"},
		{"glab api projects/1/triggers", Deny, "credentials"},
		{"glab api https://other.example/x", Deny, "not a URL"},
		{"glab api 'http://other.example/x'", Deny, "not a URL"},
		{`glab api "//other.example/x"`, Deny, "not a URL"},
		{"glab api -i https://other.example/x", Deny, "not a URL"},
		{"glab -i api //other.example/x", Deny, "not a URL"},
		{`glab api "https://other.example/$P"`, Deny, "not a URL"},
		{"glab api https://git.example/api/v4/projects/1", Deny, "not a URL"},
		{"glab mr view 1 -R https://other.example/a/b", Deny, "another host"},
		{"glab mr view 1 -R=https://other.example/a/b", Deny, "another host"},
		{"glab mr view 1 -Rother.example/a/b", Deny, "another host"},
		{"glab mr view 1 -dR other.example/a/b", Deny, "another host"},
		{"glab mr view 1 --repo other.example/a/b", Deny, "another host"},
		{"glab mr view 1 --repo=git@other.example:a/b.git", Deny, "another host"},
		{"glab mr view https://other.example/a/b/-/merge_requests/1", Deny, "another host"},
		{"glab mr view 1 -R git@other.example/a:b", Deny, "another host"},
		{"glab mr view 1 -R ' git@other.example:a/b'", Deny, "another host"},
		{"glab repo view git@other.example/a:b", Deny, "another host"},
		{"glab mr view 1 -R git@other.example://git.example/a/b", Deny, "another host"},
		{"glab repo view git@other.example://git.example/a/b", Deny, "another host"},
		{"glab repo view ' https://other.example/a/b'", Deny, "another host"},
		{"glab repo view other.example/a/b", Deny, "another host"},
		{"glab repo view git.example/a/b", Allow, ""},
		{"glab repo view -b release/v1.2/x a/b", Allow, ""},
		{"glab repo view -b -b other.example/a/b", Deny, "another host"},
		{"glab repo view --branch --branch other.example/a/b", Deny, "another host"},
		{"glab repo view --jq -b other.example/a/b", Deny, "another host"},
		{"glab mr view -R= other.example/a/b", Allow, ""},
		{`glab api "projects/g%2Fr/search?scope=blobs&search=https://host.example/x"`, Allow, ""},
		{`glab api "https://other.example/x?a=1"`, Deny, "not a URL"},
		{"glab mr view https://git.example/a/b/-/merge_requests/1", Allow, ""},
		{"glab mr view 1 -R https://GIT.example/a/b", Allow, ""},
		{"glab mr view 1 --repo git.example/a/b", Allow, ""},
		{"glab mr view 1 -R=a/b", Allow, ""},
		{`glab api "projects/acme%2Ftools/search?scope=blobs&search=text"`, Allow, ""},
		// scripts/* stay plain
		{"scripts/patrol task show KEY", "", ""},
		{"scripts/patrol cmux get extension.sidebar.snapshot", "", ""},
		{"scripts/patrol cmux get list-workspaces --window W", "", ""},
		{"scripts/patrol cmux get tree | head", Deny, "plain"},
		{"local/bin/db pictures 'select count(*) from t where a > 1'", "", ""},
		{`local/bin/db pictures "select 1 from t where j @> '[\"a\"]'::jsonb"`, "", ""},
		{"local/bin/db pictures 'select 1' | head", Deny, "plain"},
		{"./local/bin/db pictures 'select 1'", Deny, "plain"},
		{"for i in 1 2; do scripts/patrol issue show $i; done", Deny, "`scripts/patrol issue show` takes several IDs"},
		{"scripts/patrol issue show 1 && scripts/patrol issue show 2", Deny, "`scripts/patrol issue show` takes several IDs"},
		{"scripts/patrol part show 1 && scripts/patrol part show 2", Deny, "`scripts/patrol part show` takes several IDs"},
		{"scripts/patrol review show 1 && scripts/patrol review show 2", Deny, "`scripts/patrol review show` takes several IDs"},
		{"scripts/patrol say KEY 'done $(x)'", Deny, "-f FILE"},
		{"scripts/patrol issue comment 5 'a $[ b'", Deny, "-f FILE"},
		{"scripts/patrol say X 'cost $5'", Deny, "-f FILE"},
		{"scripts/patrol say X $'a\\nb'", Deny, "-f FILE"},
		{"scripts/patrol devkube sql W core-postgres 'SELECT 1 WHERE d ? $$k$$'", Deny, "shell double quotes"},
		{"scripts/patrol devkube sql W core-postgres 'SELECT 1 WHERE d ? $$k$$'", Deny, "--write --file FILE"},
		{"scripts/patrol devkube sql --write --file x $$k$$", Deny, "-f FILE"},
		{"scripts/patrol issue comment 5 'a b'", "", ""},
		{"scripts/patrol tasks | head", Deny, "plain"},
		{"scripts/patrol tasks 2>&1", Deny, "plain"},
		{"scripts/patrol tasks > out", Deny, "plain"},
		{"./scripts/patrol tasks", Deny, "plain"},
		{"X=1 scripts/patrol tasks", Deny, "plain"},
		{"cd x && scripts/patrol tasks", Deny, "plain"},
		{"cd x && scripts/patrol tasks", Deny, "drop the cd"},
		{"scripts/patrol say KEY \"$(date)\"", Deny, "-f FILE"},
		{"scripts/patrol say KEY `date`", Deny, "-f FILE"},
		{"scripts/patrol mr reply KEY 1 \"uses `x`\"", Deny, "backtick or $("},
		{"scripts/patrol mr reply KEY 1 \"uses $(x)\"", Deny, "backtick or $("},
		{"scripts/patrol ship squash KEY repo KEY Deploy devkube from a git worktree", "", ""},
		{"scripts/patrol issue add -k bug 'kubectl --context test-prod delete pod x'", "", ""},
		{"local/bin/db pictures 'select 1' glab mr merge 1", "", ""},
		{"scripts/db pictures 'select 1' glab mr merge 1", Deny, "not allowed"},
		{"local/bin/other pictures 'select 1' glab mr merge 1", Deny, "not allowed"},
		{"scripts/../../usr/bin/git push origin main", Deny, "pushed by patrol's ship step"},
		{"foo/../scripts/x git push origin main", Deny, "pushed by patrol's ship step"},
		{"././scripts/x git push origin main", Deny, "pushed by patrol's ship step"},
		{"scripts/x git push origin main", Deny, "pushed by patrol's ship step"},
		// substitutions and line continuations
		{"echo $(git push)", Deny, "pushed by patrol's ship step"},
		{"X=$(git push) export Y", Deny, "pushed by patrol's ship step"},
		{"for a b in 1 2; do git push; done", Deny, "pushed by patrol's ship step"},
		{"repeat 2 do git push; done", Deny, "pushed by patrol's ship step"},
		{"{ git push } always { true }", Deny, "pushed by patrol's ship step"},
		{"() { true; } $(git push)", Deny, "pushed by patrol's ship step"},
		{"echo (a|$(git push))", Deny, "pushed by patrol's ship step"},
		{"echo x(a|$(git push))", Deny, "pushed by patrol's ship step"},
		{"echo (a|<(git push))", Deny, "pushed by patrol's ship step"},
		{"echo x(a|>(git push))", Deny, "pushed by patrol's ship step"},
		{"echo @(a|$(git push))", Deny, "pushed by patrol's ship step"},
		{"echo @(a|<(git push))", Deny, "pushed by patrol's ship step"},
		{"echo (a')'$(git push)'(')", Deny, "pushed by patrol's ship step"},
		{"echo @(a')'$(git push)'(')", Deny, "pushed by patrol's ship step"},
		{"echo \"$(git push origin x)\"", Deny, "pushed by patrol's ship step"},
		{"echo `git push`", Deny, "pushed by patrol's ship step"},
		{"echo \"x`git push`\"", Deny, "pushed by patrol's ship step"},
		{"echo $(echo $(git push))", Deny, "pushed by patrol's ship step"},
		{"x=$(kubectl --context test-prod delete pod x)", Deny, "test-prod"},
		{"env \\\ngit push", Deny, "pushed by patrol's ship step"},
		{"git \\\npush", Deny, "pushed by patrol's ship step"},
		{"echo $((1+2))", "", ""},
		{"echo $\\\n(git push)", Deny, "pushed by patrol's ship step"},
		{"echo \"$\\\n(git push)\"", Deny, "pushed by patrol's ship step"},
		{"git commit -F - <<'EOF'\nfix $(git push) in text\nEOF", "", ""},
		{"git commit -F - <<EOF\nfix $(git push) in text\nEOF", Deny, "pushed by patrol's ship step"},
		{"echo $(scripts/patrol tasks)", Deny, "plain"},
		// everything else
		{"ls -la", "", ""},
		{"go test ./...", "", ""},
		{"", "", ""},
	}

	for _, c := range cases {
		d := Evaluate(c.cmd, env)
		if d.Verdict != c.verdict {
			t.Errorf("%q: verdict %q (%s), want %q", c.cmd, d.Verdict, d.Reason, c.verdict)
		}

		if c.reason != "" && !contains(d.Reason, c.reason) {
			t.Errorf("%q: reason %q lacks %q", c.cmd, d.Reason, c.reason)
		}
	}
}

func manyCds() string {
	var b strings.Builder

	for i := range 257 {
		b.WriteString("cd /d" + strings.Repeat("x", i+1) + " && ")
	}

	return b.String()
}

func TestSplit(t *testing.T) {
	t.Parallel()

	c := split(`kubectl logs deploy/x 2>/dev/null | jq -r '.a | .b' 2>&1 >out; echo "a b" 'c d' e\ f`)
	if c.Complex || !c.Redirect || len(c.Cmds) != 3 {
		t.Fatalf("%+v", c)
	}

	if w := c.Cmds[1].Words; len(w) != 3 || w[2].Text != ".a | .b" || w[2].Expands || c.Cmds[1].Sep != "|" {
		t.Fatalf("%+v", w)
	}

	checkSplitTail(t, &c)
}

func checkSplitTail(t *testing.T, c *call) {
	t.Helper()

	if w := c.Cmds[2].Words; len(w) != 4 || w[1].Text != "a b" || w[2].Text != "c d" || w[3].Text != "e f" || c.Cmds[2].Sep != ";" {
		t.Fatalf("%+v", w)
	}
}

func TestSplitComplex(t *testing.T) {
	t.Parallel()

	for _, s := range []string{"a $(b)", "a `b`", "(a)", "a <<EOF", "a <(b)", "if a; then b; fi", "a 'unclosed"} {
		if !split(s).Complex {
			t.Errorf("%q: not complex", s)
		}
	}
}

func TestLiteralCalls(t *testing.T) {
	t.Parallel()

	cases := []struct {
		in   string
		want [][]string
	}{
		{`scripts/patrol task show KEY-1`, [][]string{{"scripts/patrol", "task", "show", "KEY-1"}}},
		{`a 'b c' && d; e "f"`, [][]string{{"a", "b c"}, {"d"}, {"e", "f"}}},
		{`a $KEY && b`, [][]string{{"b"}}},
		{`a "$KEY"; b *.go; c ~/x`, nil},
		{`A=1 a; b`, [][]string{{"b"}}},
		{`a $(b)`, nil},
		{`(a)`, nil},
		{``, nil},
	}

	for _, tc := range cases {
		got := LiteralCalls(tc.in)
		if len(got) != len(tc.want) {
			t.Errorf("%q: got %q, want %q", tc.in, got, tc.want)

			continue
		}

		for i := range got {
			if !slices.Equal(got[i], tc.want[i]) {
				t.Errorf("%q: got %q, want %q", tc.in, got, tc.want)
			}
		}
	}
}

func TestSplitAssigns(t *testing.T) {
	t.Parallel()

	c := split(`A=1 B="$x" cmd "$y" ~/z *.go`)
	if c.Complex || !c.Cmds[0].Assigns || len(c.Cmds[0].Words) != 4 || !c.Cmds[0].Words[1].Expands ||
		!c.Cmds[0].Words[2].Expands || !c.Cmds[0].Words[3].Expands || c.Cmds[0].Words[0].Expands {
		t.Fatalf("%+v", c.Cmds[0])
	}
}

func TestSplitSubs(t *testing.T) {
	t.Parallel()

	c := split("a $(b c) \"$(d)\" `e`")
	if len(c.Subs) != 3 || c.Subs[0] != "b c" || c.Subs[1] != "d" || c.Subs[2] != "e" {
		t.Fatalf("%q", c.Subs)
	}
}

func TestSplitContinuation(t *testing.T) {
	t.Parallel()

	c := split("a \\\nb")
	if len(c.Cmds) != 1 || len(c.Cmds[0].Words) != 2 || c.Cmds[0].Words[1].Text != "b" {
		t.Fatalf("%+v", c)
	}

	if w := split("'a\\\nb'").Cmds[0].Words; len(w) != 1 || w[0].Text != "a\\\nb" {
		t.Fatalf("%+v", w)
	}
}

func TestSplitAnsiC(t *testing.T) {
	t.Parallel()

	for in, want := range map[string]string{
		`$'a\nb'`: "a\nb", `$'\x41\102C\U00000044\e'`: "ABCD\x1b", `$'a\0b'c`: "ac",
		`$'a\.b'`: "a" + unreadEscape + `\.b`, `$'\xg'`: unreadEscape + `\xg`,
	} {
		if w := split("echo " + in).Cmds[0].Words; len(w) != 2 || w[1].Text != want || !w[1].Expands {
			t.Errorf("%s: %+v", in, w)
		}
	}

	if w := split(`echo $'a\'b\\'`).Cmds[0].Words; len(w) != 2 || w[1].Text != `a'b\` || w[1].Expands {
		t.Fatalf("%+v", w)
	}

	if !split(`echo $'a`).Complex {
		t.Error("unterminated $' not complex")
	}
}

func TestSplitSeparators(t *testing.T) {
	t.Parallel()

	c := split("echo a#b # c\ngit status")
	if len(c.Cmds) != 2 || c.Cmds[0].Words[1].Text != "a#b" || c.Cmds[1].Sep != "\n" {
		t.Fatalf("%+v", c)
	}

	checkSplitSeps(t)
}

func checkSplitSeps(t *testing.T) {
	t.Helper()

	c := split("a && b || c &")
	if len(c.Cmds) != 3 || c.Cmds[1].Sep != "&&" || c.Cmds[2].Sep != "||" || c.Complex {
		t.Fatalf("%+v", c)
	}
}

func TestSplitAmpRedirect(t *testing.T) {
	t.Parallel()

	c := split("a &> /dev/null")
	if c.Complex || c.Redirect || !c.AnyRedirect || len(c.Cmds) != 1 {
		t.Fatalf("%+v", c)
	}
}

func TestSplitNestedHeredocs(t *testing.T) {
	t.Parallel()

	var in string

	var inSb655 strings.Builder
	for k := 30; k >= 1; k-- {
		fmt.Fprintf(&inSb655, "bash <<E%d\n", k)
	}

	in += inSb655.String()

	in += "git push\n"

	var inSb661 strings.Builder
	for k := 1; k <= 30; k++ {
		fmt.Fprintf(&inSb661, "E%d\n", k)
	}

	in += inSb661.String()

	c := split(in)

	if len(c.Cmds) > maxHeredocDepth+1 {
		t.Errorf("got %d commands, want at most %d", len(c.Cmds), maxHeredocDepth+1)
	}

	if !c.Complex {
		t.Error("deep nesting not complex")
	}
}

func heredocTexts(c *call) string {
	out := make([]string, 0, len(c.Cmds))

	for _, cmd := range c.Cmds {
		ws := make([]string, 0, len(cmd.Words))

		for _, w := range cmd.Words {
			ws = append(ws, w.Text)
		}

		out = append(out, strings.Join(ws, " "))
	}

	return strings.Join(out, "|")
}

func TestSplitHeredocSkipped(t *testing.T) {
	t.Parallel()

	skipped := []struct{ in, want string }{
		{"cat >> f.go <<EOF\nx := \"git worktree add\"\nEOF", "cat"},
		{"cat > f <<'EOF'\ngit push $(x) `y`\nEOF\ngit status", "cat|git status"},
		{"cat <<\"EOF\"\ngit push\nEOF", "cat"},
		{"cat <<\\EOF\ngit push\nEOF", "cat"},
		{"tee -a f <<-EOF\n\tgit push\n\tEOF\necho x", "tee -a f|echo x"},
		{"cd /x && python3 - <<'E'\na && scripts/patrol tasks\nE", "cd /x|python3 -"},
		{"echo a\ncat <<EOF\ngit push\nEOF", "echo a|cat"},
		{"cd $x && cat <<E\ngit push\nE", "cd $x|cat"},
		{"python3 <<'E'\nscripts/patrol x\nE", "python3"},
		{"cd a; cd b && cat <<E\ngit push\nE", "cd a|cd b|cat"},
	}
	for _, tc := range skipped {
		c := split(tc.in)
		if got := heredocTexts(&c); got != tc.want || !c.Complex {
			t.Errorf("%q: got %q complex=%v, want %q", tc.in, got, c.Complex, tc.want)
		}
	}

	if c := split("cat >> f.go <<EOF\nx\nEOF"); !c.Redirect {
		t.Errorf("redirect lost: %+v", c)
	}
}

func TestSplitHeredocTokenized(t *testing.T) {
	t.Parallel()

	tokenized := []string{
		"cat <<EOF\nE\\\nOF\ngit push\nEOF",
		"bash <<EOF\ngit push\nEOF",
		"cat <<EOF | sh\ngit push\nEOF",
		"cat <<EOF |\ngit push\nEOF\nsh",
		"echo $((1<<2))\ngit push",
		"{ cat <<EOF\ngit push\nEOF\n} | bash",
		"x=1 cat <<EOF\ngit push\nEOF",
		"$c <<EOF\ngit push\nEOF",
		"cat <<A <<B\ngit push\nA\nB",
		"cat $[1<<2]\ngit push",
		"cat <<E\\X\nhi\nE\\X\ngit push",
		"cat <<'E\\X'\nhi\nE\\X\ngit push",
		"cat <<\"E\\X\"\nhi\nE\\X\ngit push",
		"cat <<EOF\n${(e)x} git push\nEOF",
		"cd x && bash <<E\ngit push\nE",
		"echo a && cat <<E\ngit push\nE",
		"cd x | cat <<E\ngit push\nE",
		"( cd x && cat <<E\ngit push\nE\n) | bash",
		"node <<E\ngit push\nE",
		"cd a b c && cat <<E\ngit push\nE",
		"cat <<E && sh\ngit push\nE",
		"cd x && cat <<E; sh\ngit push\nE",
	}
	for _, in := range append(tokenized, "cat <<EOF\n$(git push)\nEOF", "cat <<EOF\n`git push`\nEOF") {
		c := split(in)
		if !c.Complex || !strings.Contains(heredocTexts(&c), "git push") && !slices.Contains(c.Subs, "git push") {
			t.Errorf("%q: body skipped: %q", in, heredocTexts(&c))
		}
	}
}

type heredocCase struct {
	name     string
	in       string
	texts    string // exact command texts, when set
	contains string // a substring of the command texts
	sub      string // a substitution that must be found
	complex  int    // 1 must be complex, -1 must not
}

func (h *heredocCase) bad(c *call) bool {
	texts := heredocTexts(c)

	return (h.complex == 1 && !c.Complex) || (h.complex == -1 && c.Complex) ||
		(h.texts != "" && texts != h.texts) || (h.contains != "" && !strings.Contains(texts, h.contains)) ||
		(h.sub != "" && !slices.Contains(c.Subs, h.sub))
}

func TestSplitHeredocBodies(t *testing.T) {
	t.Parallel()

	cases := []heredocCase{
		{name: "comment heredoc", in: "true # <<X\ngit push", texts: "true|git push", complex: -1},
		{name: "git commit body", in: "git commit -F - <<'E'\ndon't\nE\ngit push", texts: "git commit -F -|git push", complex: 1},
		{name: "git commit unquoted body", in: "git commit -F - <<E\ndon't\nE\ngit push", texts: "git commit -F -|git push", complex: 1},
		{name: "git commit", in: "git commit -F - <<'E'\nx\nE\ngit push", texts: "git commit -F -|git push"},
		{name: "git log body skipped", in: "git log <<'E'\ngit push\nE", contains: "git push"},
		{name: "tab delimiter", in: "cat <<-'E'\nx\n\tE\necho $(git push)", sub: "git push"},
		{name: "unquoted body with substitution", in: "cat <<E\n$(git push)\nE", sub: "git push", complex: 1},
		{name: "two heredocs", in: "cat > f <<'E'\ngit push\nE\ncat > g <<'E'\ngit push\nE", texts: "cat|cat", complex: 1},
		{name: "quote on the heredoc line", in: "echo a\ncat <<E 'x\ngit push\nE", complex: 1},
		{name: "body quote leaks", in: "wc -l <<E\ndon't\nE\ngit push #'", contains: "git push"},
		{name: "$$' read as ANSI-C", in: "echo $$'\\'; git push #'", contains: "git push"},
		{name: "# after ) is a word", in: "echo $(true )#; git push", contains: "git push"},
		{name: "herestring not complex", in: "a <<<word", complex: 1},
	}

	for i := range cases {
		h := &cases[i]

		if c := split(h.in); h.bad(&c) {
			t.Errorf("%s: %+v", h.name, c)
		}
	}
}

func TestEvaluateWorkerGit(t *testing.T) {
	t.Parallel()
	env := testEnv(t)

	// A symlinked TMPDIR makes the cwd differ from its real path as a string, which hides a subdirectory refusal.
	repos, err := filepath.EvalSymlinks(env.Repos)
	if err != nil {
		t.Fatal(err)
	}

	env.Repos = repos
	env.Cwd = filepath.Join(env.Repos, "pictures", ".claude", "worktrees", "b")

	for _, cmd := range []string{"git commit -m x --amend", "git commit -am x --amend", "git commit --fixup=amend:HEAD", "cd ../../.. && git checkout main"} {
		if d := Evaluate(cmd, env); d.Verdict != Deny {
			t.Errorf("%q: got %+v, want deny", cmd, d)
		}
	}

	for _, cmd := range []string{"git commit -m x", "git add a.go", "cd sub && git add a.go"} {
		if d := Evaluate(cmd, env); d.Verdict == Deny {
			t.Errorf("%q: denied: %s", cmd, d.Reason)
		}
	}

	if d := Evaluate("cd /nonexistent || git -C ../../.. checkout main", env); d.Verdict != Deny {
		t.Errorf("cd || git -C: got %+v, want deny", d)
	}

	env.Cwd = filepath.Join(env.Cwd, "sub")

	if d := Evaluate("cd .. && git add a.go", env); d.Verdict == Deny {
		t.Errorf("cd .. in a worktree: denied: %s", d.Reason)
	}
}

func seedWorktree(t *testing.T, dir string) {
	t.Helper()

	if err := os.Mkdir(filepath.Join(dir, "src"), 0o755); err != nil {
		t.Fatal(err)
	}

	for _, f := range []string{"a.go", "Dockerfile", "Dockerfile.dev", ".gitlab-ci.yml"} {
		if err := os.WriteFile(filepath.Join(dir, f), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestEvaluateWorkerCommit(t *testing.T) {
	t.Parallel()
	env := testEnv(t)
	env.Cwd = filepath.Join(env.Repos, "pictures", ".claude", "worktrees", "b")

	seedWorktree(t, env.Cwd)

	allowed := []string{
		"git add Dockerfile Dockerfile.dev", "git commit -m 'x'", "git commit -q -m x -- a.go",
		"git add " + filepath.Join(env.Cwd, "a.go"), "git commit --message=x",
	}
	silent := []string{
		"git add .", "git add src", "git add '*.go'", "git add Dockerfile .gitlab-ci.yml", "git commit -am x",
		"git commit --no-verify -m x", "git add -A", "git commit -F msg", "git add ../x.go",
		"git add gone", "git commit -m x -- gone", "git commit", "git commit -q", "git add /etc/hosts",
		"git add " + filepath.Join(env.Cwd, ".gitlab-ci.yml"),
	}

	for _, cmd := range allowed {
		if d := Evaluate(cmd, env); d.Verdict != "" {
			t.Errorf("%q without a worktree: got %+v, want no verdict", cmd, d)
		}
	}

	env.Worktree = env.Cwd

	for _, cmd := range allowed {
		if d := Evaluate(cmd, env); d.Verdict != Allow {
			t.Errorf("%q: got %+v, want allow", cmd, d)
		}
	}

	for _, cmd := range silent {
		if d := Evaluate(cmd, env); d.Verdict != "" {
			t.Errorf("%q: got %+v, want no verdict", cmd, d)
		}
	}

	env.Worktree = ""

	for _, cmd := range silent {
		if d := Evaluate(cmd, env); d.Verdict != "" {
			t.Errorf("%q without a worktree: got %+v, want no verdict", cmd, d)
		}
	}
}

func TestEvaluateNoIndexSymlink(t *testing.T) {
	t.Parallel()
	env := testEnv(t)

	outside := filepath.Join(filepath.Dir(env.Root), "other", "secret")
	if err := os.WriteFile(outside, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}

	link := filepath.Join(env.Root, "_work", "tasks", "KEY", "link")
	if err := os.Symlink(outside, link); err != nil {
		t.Fatal(err)
	}

	if d := Evaluate("git diff --no-index _work/tasks/KEY/link _work/tasks/KEY/a.md", env); d.Verdict != Deny {
		t.Errorf("verdict %q (%s), want deny", d.Verdict, d.Reason)
	}
}

func TestEvaluateNoIndexAbs(t *testing.T) {
	t.Parallel()
	env := testEnv(t)

	cmd := "git diff --no-index _work/tasks/KEY/x.proposed " + filepath.Join(env.Repos, "pictures", ".claude", "worktrees", "b", "x.go")
	if d := Evaluate(cmd, env); d.Verdict != Allow {
		t.Errorf("verdict %q (%s), want allow", d.Verdict, d.Reason)
	}
}

func TestEvaluateDiffAbsInside(t *testing.T) {
	t.Parallel()
	env := testEnv(t)

	cmd := "git diff HEAD -- " + filepath.Join(env.Repos, "pictures", "x.go")
	if d := Evaluate(cmd, env); d.Verdict != Allow {
		t.Errorf("verdict %q (%s), want allow", d.Verdict, d.Reason)
	}
}

func TestEvaluateCdElsewhere(t *testing.T) {
	t.Parallel()
	env := testEnv(t)
	env.Cwd = filepath.Join(env.Repos, "pictures")

	if d := Evaluate("cd x && scripts/patrol tasks", env); d.Verdict != Deny || !strings.Contains(d.Reason, "as its own call first") {
		t.Errorf("verdict %q, reason %q", d.Verdict, d.Reason)
	}
}

func TestRootStepCdLaneDenied(t *testing.T) {
	t.Parallel()
	env := testEnv(t)
	env.RootStep = true

	for _, cmd := range []string{"cd " + env.Root + "/_work/issues/lanes/i1 && git status", "cd x && git -C W status"} {
		d := Evaluate(cmd, env)
		if d.Verdict != Deny || !strings.Contains(d.Reason, "git -C W") || !strings.Contains(d.Reason, "make -C W") {
			t.Errorf("%q: verdict %q, reason %q", cmd, d.Verdict, d.Reason)
		}
	}
}

func rerunCases(t *testing.T, cases map[string]string) {
	t.Helper()

	env := testEnv(t)
	env.RootStep = true

	for cmd, want := range cases {
		cmd, want = strings.ReplaceAll(cmd, "ROOT", env.Root), strings.ReplaceAll(want, "ROOT", env.Root)

		d := Evaluate(cmd, env)
		if d.Verdict != Deny || !strings.Contains(d.Reason, "Rerun: `"+want+"`") {
			t.Errorf("%q: verdict %q, reason %q, want rerun %q", cmd, d.Verdict, d.Reason, want)
		}
	}
}

func TestRootStepCdRerunGit(t *testing.T) {
	t.Parallel()
	rerunCases(t, map[string]string{
		"cd /abs/lane && git status":              "git -C /abs/lane status",
		"cd /abs/lane && git log -n 3 | head -5":  "git -C /abs/lane log -n 3 | head -5",
		"cd /abs/lane && git log --format='%h x'": "git -C /abs/lane log '--format=%h x'",
	})
}

func TestRootStepCdRerunGo(t *testing.T) {
	t.Parallel()
	rerunCases(t, map[string]string{
		"cd lane/app && go test ./...":   "go -C ROOT/lane/app test ./...",
		"cd lane/app && make check-app":  "make -C ROOT/lane/app check-app",
		"cd lane/ui && npm run lint":     "npm --prefix ROOT/lane/ui run lint",
		"cd lane/../other && go vet ./x": "go -C ROOT/other vet ./x",
	})
}

func TestRootStepCdRerunGrep(t *testing.T) {
	t.Parallel()
	rerunCases(t, map[string]string{
		"cd W/app && grep -rn foo internal":      "grep -rn foo ROOT/W/app/internal",
		"cd W/app && grep -rn -A 3 foo internal": "grep -rn -A 3 foo ROOT/W/app/internal",
		"cd W/app && rg -e foo -e bar internal":  "rg -e foo -e bar ROOT/W/app/internal",
		"cd W && sed -n 1,5p a.go":               "sed -n 1,5p ROOT/W/a.go",
		"cd W && wc -l a.go /abs/b.go":           "wc -l ROOT/W/a.go /abs/b.go",
		"cd W && head -n 5 a.go":                 "head -n 5 ROOT/W/a.go",
		"cd W && find . -name '*.go'":            "find ROOT/W -name '*.go'",
		"cd W && awk '{print}' a.txt":            "awk '{print}' ROOT/W/a.txt",
		"cd W && jq .a a.json":                   "jq .a ROOT/W/a.json",
	})
}

func TestRootStepCdRerunDir(t *testing.T) {
	t.Parallel()
	rerunCases(t, map[string]string{
		"cd W && rg foo":         "rg foo ROOT/W",
		"cd W && grep -rn foo":   "grep -rn foo ROOT/W",
		"cd W && grep -R -e foo": "grep -R -e foo ROOT/W",
		"cd W && ls -la":         "ls -la ROOT/W",
		"cd W && ls":             "ls ROOT/W",
		"cd W && find -name x":   "find ROOT/W -name x",
		"cd W && rg --files":     "rg --files ROOT/W",
	})
}

func TestRootStepCdRerunChain(t *testing.T) {
	t.Parallel()
	rerunCases(t, map[string]string{
		"cd W; grep -n foo a.go | head; grep -n bar b.go | head":         "grep -n foo ROOT/W/a.go | head; grep -n bar ROOT/W/b.go | head",
		"cd W && git grep foo | head; git grep bar | grep x | head":      "git -C ROOT/W grep foo | head; git -C ROOT/W grep bar | grep x | head",
		"cd /dev/null 2>/dev/null; go -C /abs/w test ./... | tail":       "go -C /abs/w test ./... | tail",
		"cd W && grep -n foo a.go | head -60; ls x; cat b.go | head -60": "grep -n foo ROOT/W/a.go | head -60; ls ROOT/W/x; cat ROOT/W/b.go | head -60",
		"cd W; git status":                    "git -C ROOT/W status",
		"cd W && rg foo /abs/x":               "rg foo /abs/x",
		"cd W; grep -n x a.go; cat /abs/b.go": "grep -n x ROOT/W/a.go; cat /abs/b.go",
	})
	rerunCases(t, map[string]string{"cd W/x; date -u +%Y%m%d": "date -u +%Y%m%d"})
	rerunCases(t, map[string]string{
		"cd W && ls x | tail -4; date -u +%Y%m%d; sleep 1": "ls ROOT/W/x | tail -4; date -u +%Y%m%d; sleep 1",
	})
}

func TestRootStepCdRerunForms(t *testing.T) {
	t.Parallel()
	rerunCases(t, map[string]string{
		`cd W && grep -n "X" *.go | grep -v _test | head`:     "grep -n X ROOT/W/*.go | grep -v _test | head",
		"cd W/ui/src && grep -n foo lib/*.ts; grep -rn bar .": "grep -n foo ROOT/W/ui/src/lib/*.ts; grep -rn bar ROOT/W/ui/src",
		"cd ROOT/ui/src; grep -rn foo --include=*.tsx pages":  "grep -rn foo '--include=*.tsx' ROOT/ui/src/pages",
		"cd /dev/null 2>&1; grep -n foo a.go":                 "grep -n foo a.go",
		"cd W >/tmp/x; git status":                            "git -C ROOT/W status",
		"cd W && true; git status":                            "git -C ROOT/W status",
		"cd W 2>/dev/null; V=/abs/w; grep -n foo $V/a.go":     "grep -n foo /abs/w/a.go",
		"cd W && ls; cd ROOT/X && ls":                         "ls ROOT/W; ls ROOT/X",
		"V=W; cd $V; git status":                              "git -C ROOT/W status",
	})
}

func TestRootStepCdRerunNone(t *testing.T) {
	t.Parallel()
	env := testEnv(t)
	env.RootStep = true

	for _, cmd := range []string{"cd $X && git status", "cd W", "pushd W", "cd W && grep $Y f", "cd W && git status || true", "cd W && ls; cd $X && ls", "cd W && ls; pushd X", "cd W && git status > out", "cd W && FOO=1 git status",
		"cd W && sort a.txt", "cd W && uniq a.txt", "cd W && cut -f1 a.txt", "cd W && wc -l", "cd W && cat", "cd W && head -n 5", "cd W && grep foo", "cd W && grep -r",
		"cd W && true | head", "cd W && git diff -- *.go", "cd W && npm run x *.ts", "cd W; V=a b; git status", "V=$X; cd W && grep $V f"} {
		d := Evaluate(cmd, env)
		if d.Verdict != Deny || strings.Contains(d.Reason, "Rerun:") {
			t.Errorf("%q: verdict %q, reason %q", cmd, d.Verdict, d.Reason)
		}
	}
}

func TestRootStepCdRerunNoneReason(t *testing.T) {
	t.Parallel()
	env := testEnv(t)
	env.RootStep = true

	for _, cmd := range []string{"cd W && true", "cd /dev/null; true"} {
		d := Evaluate(cmd, env)
		if d.Verdict != Deny || strings.Contains(d.Reason, "Rerun:") ||
			!strings.Contains(d.Reason, "git -C W") || !strings.Contains(d.Reason, "absolute paths") {
			t.Errorf("%q: verdict %q, reason %q", cmd, d.Verdict, d.Reason)
		}
	}
}

func TestRootStepCdRootAllowed(t *testing.T) {
	t.Parallel()
	env := testEnv(t)
	env.RootStep = true
	env.Cwd = filepath.Join(env.Repos, "pictures")

	if d := Evaluate("cd "+env.Root, env); d.Verdict == Deny {
		t.Errorf("cd root denied: %q", d.Reason)
	}

	env.Cwd = env.Root

	if d := Evaluate("scripts/patrol tasks", env); d.Verdict == Deny {
		t.Errorf("scripts/patrol denied: %q", d.Reason)
	}
}

func TestRootStepPushdUnknownDenied(t *testing.T) {
	t.Parallel()
	env := testEnv(t)
	env.RootStep = true

	for _, cmd := range []string{"pushd $X", "cd ..", "cd", "popd"} {
		if d := Evaluate(cmd, env); d.Verdict != Deny || !strings.Contains(d.Reason, "never `cd`") {
			t.Errorf("%q: verdict %q, reason %q", cmd, d.Verdict, d.Reason)
		}
	}
}

func TestPartStepCdUnchanged(t *testing.T) {
	t.Parallel()
	env := testEnv(t)

	if d := Evaluate("cd "+env.Repos+"/pictures", env); strings.Contains(d.Reason, "never `cd`") {
		t.Errorf("reason %q", d.Reason)
	}
}

func TestOutsideRootReasonRootStep(t *testing.T) {
	t.Parallel()
	env := testEnv(t)
	env.Cwd = filepath.Join(env.Repos, "pictures")

	if d := Evaluate("scripts/patrol tasks", env); d.Verdict != Deny || strings.Contains(d.Reason, "left the root") {
		t.Errorf("without RootStep: verdict %q, reason %q", d.Verdict, d.Reason)
	}

	env.RootStep = true

	d := Evaluate("scripts/patrol tasks", env)
	if d.Verdict != Deny || !strings.Contains(d.Reason, "left the root") || !strings.Contains(d.Reason, "`cd "+env.Root+"` as its own call") {
		t.Errorf("verdict %q, reason %q", d.Verdict, d.Reason)
	}
}

func TestEvaluateNestedCds(t *testing.T) {
	t.Parallel()
	env := testEnv(t)
	env.Cwd = filepath.Join(env.Repos, "pictures")

	cmd := "cd a; cd b; cd c; cd d; cd e; cd f; cd g; echo $(cd a; cd b; cd c; cd d; cd e; cd f; cd g; echo $(cd a; cd b; " +
		"cd c; cd d; cd e; cd f; cd g; echo $(cd a; cd b; cd c; cd d; cd e; cd f; cd g; git push)))"

	start := time.Now()
	d := Evaluate(cmd, env)

	if d.Verdict != Deny || time.Since(start) > time.Second {
		t.Errorf("verdict %q after %v", d.Verdict, time.Since(start))
	}
}

func TestEvaluateGatewayOutsideRoot(t *testing.T) {
	t.Parallel()
	env := testEnv(t)
	env.Cwd = filepath.Join(env.Repos, "pictures")

	if d := Evaluate("scripts/patrol ship squash KEY repo KEY Deploy devkube from a git worktree", env); d.Verdict != Deny {
		t.Errorf("verdict %q, want deny", d.Verdict)
	}
}

func TestEvaluateScriptsOutsideRoot(t *testing.T) {
	t.Parallel()
	env := testEnv(t)

	lane := filepath.Join(env.Root, "_work", "issues", "lanes", "x")
	app := filepath.Join(env.Root, "app")

	if err := errors.Join(os.MkdirAll(lane, 0o755), os.MkdirAll(app, 0o755)); err != nil {
		t.Fatal(err)
	}

	link := filepath.Join(t.TempDir(), "rootlink")
	if err := os.Symlink(env.Root, link); err != nil {
		t.Fatal(err)
	}

	worktree := filepath.Join(env.Repos, "pictures", ".claude", "worktrees", "b")

	for _, c := range []struct {
		cwd  string
		deny bool
	}{{worktree, true}, {lane, true}, {app, true}, {env.Root, false}, {link, false}} {
		env.Cwd = c.cwd

		for _, cmd := range []string{"scripts/patrol tasks", "local/bin/db x 'select 1'"} {
			d := Evaluate(cmd, env)
			if (d.Verdict == Deny) != c.deny || c.deny && !strings.Contains(d.Reason, env.Root) {
				t.Errorf("%q in %s: verdict %q, reason %q", cmd, c.cwd, d.Verdict, d.Reason)
			}
		}
	}

	env.Cwd = worktree
	if d := Evaluate("scripts/build.sh", env); d.Verdict == Deny && strings.Contains(d.Reason, "run only from") {
		t.Errorf("worker script denied: %q", d.Reason)
	}
}

func TestEvaluateWrappedWorkerScript(t *testing.T) {
	t.Parallel()
	env := testEnv(t)
	env.Cwd = filepath.Join(env.Repos, "pictures", ".claude", "worktrees", "b")

	for _, cmd := range []string{"timeout 300 scripts/test.sh", "nohup scripts/test.sh"} {
		if d := Evaluate(cmd, env); d.Verdict == Deny {
			t.Errorf("%q denied as wrapped root tool: %q", cmd, d.Reason)
		}
	}
}

func TestEvaluateWrappedRootTools(t *testing.T) {
	t.Parallel()
	env := testEnv(t)

	lane := filepath.Join(env.Root, "_work", "issues", "lanes", "x")
	app := filepath.Join(env.Root, "app")

	if err := errors.Join(os.MkdirAll(lane, 0o755), os.MkdirAll(app, 0o755)); err != nil {
		t.Fatal(err)
	}

	link := filepath.Join(t.TempDir(), "rootlink")
	if err := os.Symlink(env.Root, link); err != nil {
		t.Fatal(err)
	}

	prefixes := []string{
		"nohup", "nohup timeout 5", "timeout 5", "timeout -k 1 5", "time", "nice -n 5", "nice --adjustment 5", "nice --adjustment=5", "exec", "command", "builtin", "noglob", "env",
		"env -C .", "stdbuf -o0", "/usr/bin/nohup",
	}

	for _, cwd := range []string{filepath.Join(env.Repos, "pictures", ".claude", "worktrees", "b"), lane, app, env.Root, link} {
		env.Cwd = cwd

		for _, p := range prefixes {
			for _, tool := range []string{"scripts/patrol tasks", "./scripts/patrol tasks", "local/bin/db x 'select 1'", "./local/bin/db x 'select 1'"} {
				if d := Evaluate(p+" "+tool, env); d.Verdict != Deny {
					t.Errorf("%q in %s: verdict %q", p+" "+tool, cwd, d.Verdict)
				}
			}
		}
	}
}

func TestEvaluateProtected(t *testing.T) {
	t.Parallel()
	env := testEnv(t)
	env.Cwd = filepath.Join(env.Repos, "gitlab", "acme", "pictures", ".claude", "worktrees", "b")

	deny := []string{
		"git rm Makefile", "git mv build.mk x.mk", "git rm -- '*.mk'", "git rm *.mk", "rm -f .gitlab-ci.yml",
		"rm -rf .claude", "rm -rf sub/.claude/skills", "sed -i '' 's/a/b/' Makefile", "sed -i.bak s/a/b/ sub/CLAUDE.md",
		"perl -pi -e 's/a/b/' Makefile", "sed -i -e1d Makefile", "sed -i -es/a/b/ Makefile", "sed -i -e's/a/b/' Makefile",
		"perl -pi -e's/a/b/' Makefile", "perl -pes/a/b/ -i Makefile", "ruby -pi -e'puts 1' .gitlab-ci.yml",
		"sed -i --expression=1d Makefile", "echo x >> CLAUDE.md", "cat > Makefile <<'EOF'\nall:\nEOF",
		"printf x | tee -a .gitlab-ci.yml", "cp /tmp/m Makefile", "find . -name x | xargs rm Makefile",
		"dd if=x of=Makefile", "curl -o Makefile https://example.com/m", "xargs -a list rm Makefile", "echo x > .claude/worktrees/y/settings.json",
		"rm -rf .claude/worktrees/y", "env A=1 rm Makefile", "/bin/rm Makefile", "sed -Ei s/a/b/ Makefile",
		"if true; then rm Makefile; fi", "sudo -u x rm Makefile", "rm .gitlab*", "rm -rf .cla*", "echo x >&Makefile",
		"echo $(rm Makefile)", "rm $(echo Makefile)", "rm `echo Makefile`", "cp x $(echo .claude/settings.json)",
		"sed -i s/a/b/ $(echo Makefile)", "rm $(echo .claude)/settings.json", "nice -n 5 rm Makefile", "cd .claude && touch settings.local.json", "xargs -n 1 rm Makefile", "env --unset X rm Makefile", "env --uns X rm Makefile", "env --arg x rm Makefile", "env --chd . rm Makefile", "git restore CLAUDE.local.md",
		"cat > gnumakefile", "echo x > GNUmakefile", "echo x > MAKEFILE", "rm makefile", "cp a x.MK", "rm *.MK", "rm [!m]akefile", "cp x '[!a-z]akefile'",
		`python3 -c "open('Makefile','a')"`, `node -e "fs.writeFileSync('x.mk','')"`, `perl -e 'open F,">CLAUDE.md"'`,
		"find . -name Makefile -exec sed -i '' s/a/b/ {} +", "find . -type f -exec rm {} ';'", "find .claude -name '*.json' -delete",
		"cp -t .claude x.json", "cp --target-directory=sub a.mk b.go", "install -tsub x.mk",
		`python3 -W ignore -c "open('Makefile','w')"`, `python3 -X dev -c "open('Makefile','w')"`,
		`node -r fs -e "fs.writeFileSync('x.mk','')"`, `node --require fs -e "fs.writeFileSync('x.mk','')"`,
		`find . -exec python3 -c "open('Makefile','w')" ';'`, "find . -exec sh -c 'touch Makefile' _ {} ';'",
		"cp -rt .claude x.json", "ln -sft .claude x", "cp -rt.claude x.json", "cp -rtsub a.mk b.go",
		"cp -bS.txt x.json .claude/settings.json", "install -gstaff x.json .claude/settings.json", "ln -S.bat x .claude/settings.json",
		`python3 -bW ignore -c "open('Makefile','w')"`, `python3 -IX dev -c "open('Makefile','w')"`,
		`node --experimental-loader x -e "fs.writeFileSync('x.mk','')"`, `node -C x -e "fs.writeFileSync('x.mk','')"`,
		`node --conditions x -e "fs.writeFileSync('x.mk','')"`, `node --title x -e "fs.writeFileSync('x.mk','')"`,
		`python3 --check-hash-based-pycs always -c "open('Makefile','w')"`,
		`node --env-file .env -e "fs.writeFileSync('x.mk','')"`, `node --some-new-opt v --eval="fs.writeFileSync('Makefile','')"`,
		`node -p -e "fs.writeFileSync('x.mk','')"`, `node --print --eval "fs.writeFileSync('Makefile','')"`,
		`node -pe "require('fs').writeFileSync('x.mk','')"`, `node --env-file .env -pe "fs.writeFileSync('Makefile','')"`,
	}
	wantProtectedDenial(t, &env, deny...)
	wantDashDupDenial(t, &env, "3>&-echo rm Makefile", "3>&-X=1 rm Makefile", "3>&-rm Makefile", ">& -rm Makefile",
		"rm 3>&-- Makefile", "echo x >&-/../Makefile", "echo x 3>&-/../CLAUDE.md", "sed 3>&--i s/a/b/ Makefile")

	allowed := []string{
		"cat Makefile", "cat < Makefile", "rm -f testdata/*.yml", "perl -Mstrict -ne print Makefile",
		"sed -i '' s/a/b/ main.go", "go test ./... | tee out.log", "mv a.go b.go", "cp a b", "rm -rf build/*",
		"grep -n test Makefile", "cp Makefile /tmp/m", "sed -n 1,20p Makefile", "git diff Makefile", "git rm old.go",
		"rm -rf build", "echo x > out.txt", "touch a.go",
		`python3 -c "import os; os.mkdir('x')"`, "find . -name Makefile -exec cat {} ';'", "cp -t sub a.go", "rsync -t a b",
		"python3 -W ignore -c 'print(1)'", "find . -exec python3 -c 'print(1)' ';'", "cp -rt sub a.go",
		"node -C x -e 'console.log(1)'", "node --env-file .env -e 'console.log(1)'", "node app.js", "node -pe '1+1'",
	}
	wantAllowed(t, &env, allowed...)
}

func TestEvaluateReadOnlyCloseRedirect(t *testing.T) {
	t.Parallel()

	unscoped := testEnv(t)
	readOnly := unscoped
	readOnly.Scope, readOnly.ScopeMsg = func(string) bool { return false }, "read-only"

	for _, env := range []Env{unscoped, readOnly} {
		wantDashDupDenial(t, &env, "echo x >&-name", "echo x 3>&-name", "echo x >& -name", "cat <&0 >&--go",
			"scripts/patrol reset 3>&---go", "git 3>&-status push", "echo $(ls 3>&-name)", "ls <&-name")
		wantAllowed(t, &env, "ls 2>&1", "ls 3>&-", "ls >&2")
	}
}

func TestEvaluateCrudeUnread(t *testing.T) {
	t.Parallel()

	unscoped := testEnv(t)
	readOnly := unscoped
	readOnly.Scope, readOnly.ScopeMsg = func(string) bool { return false }, "read-only"

	for _, env := range []Env{unscoped, readOnly} {
		for _, cmd := range []string{
			"git 3>&-status push\r", "scripts/patrol reset 3>&---go\r", "echo x > CLAUDE.md\r", "echo x > out\r",
			"echo x >> out\r", "echo x &> out\r", "ls 2>&1\r", "cat < in\r", "git push \"(\"\r", `git push ${R} "`,
			"git branch x \"(\" -D main\r", "git branch x \")\" -D main\r",
		} {
			if d := Evaluate(cmd, env); d.Verdict != Deny {
				t.Errorf("%q: got %+v, want a denial", cmd, d)
			}
		}

		for _, cmd := range []string{
			"git log ${R} --output=f\r",
			"git log \"{\" --output=f\r", `git log ${R} --output=f "`,
			"bash <<'E'\ngit log \"(\" --output=f \"\nE\n",
			"git log \";\" --output=f\r", "git log \"|\" --output=f\r", "git log \"&\" --output=f\r",
			"git log \"\n\" --output=f\r", "git log \\; --output=f\r", "git log \\\n --output=f\r",
			"git log \\\r\n --output=f\r", `git log ";" --output=f "`, "bash <<'E'\ngit log \";\" --output=f \"\nE\n",
		} {
			if d := Evaluate(cmd, env); d.Verdict != Deny || d.Reason != crudeMsg {
				t.Errorf("%q: got %+v, want crudeMsg", cmd, d)
			}
		}
	}

	for _, cmd := range []string{
		"git 3>&-status push\r", "echo x > CLAUDE.md\r", `ls > out "`, "bash <<'E'\necho \"x > out\nE\n",
	} {
		if d := Evaluate(cmd, unscoped); d.Verdict != Deny || d.Reason != crudeMsg {
			t.Errorf("%q: got %+v, want crudeMsg", cmd, d)
		}
	}

	for _, cmd := range []string{"git push \"(\"\r", "git push \";\"\r"} {
		if d := Evaluate(cmd, unscoped); d.Verdict != Deny || d.Reason == crudeMsg {
			t.Errorf("%q: got %+v, want the verb denial", cmd, d)
		}
	}

	if d := Evaluate("git pu\\\nsh\r", unscoped); d.Verdict != Deny {
		t.Errorf("split verb: got %+v, want a denial", d)
	}

	if d := Evaluate("git pu\\\nsh\r", readOnly); d.Verdict != Deny {
		t.Errorf("split verb, read-only: got %+v, want a denial", d)
	}

	for _, env := range []Env{unscoped, readOnly} {
		for _, cmd := range []string{
			"ls\r", "ls\r\n", "ls\r\npwd\r\n", "echo \"a\"\r\n", "ls 2>&1", "python3 - <<'E' | cat\nprint(\"1 > 0)\nE\n",
		} {
			if d := Evaluate(cmd, env); d.Reason == crudeMsg {
				t.Errorf("%q: got %+v, want no crudeMsg", cmd, d)
			}
		}

		wantCrudeReasons(t, &env)
	}
}

func wantCrudeReasons(t *testing.T, env *Env) {
	t.Helper()

	for cmd, want := range map[string]string{
		`grep -rnF "$(" dir`:             crudeSubMsg,
		"git grep -n \"label: `\" -- ui": crudeSubMsg,
		"git log \"`\" --output=f\r":     crudeSubMsg,
		`sh -c 'grep -F "$(" dir'`:       crudeSubMsg,
		`grep -F '$(' dir "`:             crudeMsg,
		"grep '`' dir \"":                crudeMsg,
		`grep "\$(" dir "`:               crudeMsg,
	} {
		if d := Evaluate(cmd, *env); d.Verdict != Deny || d.Reason != want {
			t.Errorf("%q: got %+v, want %s", cmd, d, want)
		}
	}
}

func wantDashDupDenial(t *testing.T, env *Env, cmds ...string) {
	t.Helper()

	for _, cmd := range cmds {
		if d := Evaluate(cmd, *env); d.Verdict != Deny || d.Reason != dashDupMsg {
			t.Errorf("%q: got %+v, want dashDupMsg", cmd, d)
		}
	}
}

func TestEvaluateShellScriptWrite(t *testing.T) {
	t.Parallel()

	unscoped := testEnv(t)
	readOnly := unscoped
	readOnly.Scope, readOnly.ScopeMsg = func(string) bool { return false }, "read-only"

	deep := "touch f"
	for range maxApplyDepth + 1 {
		deep = "sh -c " + shellQuote(deep)
	}

	for _, cmd := range []string{
		"zsh -fc 'echo x > f'", "sh -c 'echo x >> f'", "bash -c 'touch f'", "dash -c 'tee f'", "ksh -c 'cp /tmp/a f'",
		"bash -lc 'rm f'", "/bin/sh -c 'echo x > f'", "env -C _work sh -c 'touch f'", "timeout 5 sh -c 'touch f'",
		"xargs -n 1 sh -c 'touch f'", "nice -n 5 bash -c 'touch f'", "env -C $D sh -c 'touch f'",
		"sh -c -x 'touch f'", "zsh -c -- 'touch f'", "bash -o pipefail -c 'touch f'", "bash -c -o pipefail 'touch f'",
		"bash -oc pipefail 'touch f'", "zsh -oerrexit -c 'touch f'", "bash --rcfile x -c 'touch f'",
		`sh -c "bash -c 'touch f'"`, "sh -c 'echo $(touch f)'", "sh -c 'echo `touch f`'", `sh -c 'ls "$(touch f)"'`,
		"find . -exec sh -c 'touch f' ';'", `find . -exec sh -c 'rm {}' ';'`, "sh -c 'echo x > $OUT'",
		"cd $TMPDIR; sh -c 'touch f'", "cd $TMPDIR && sh -c 'cd " + unscoped.Root + " && touch f'",
		"cd $TMPDIR && sh -c 'cd sub; echo x > f'", deep,
		`sh -c $'true\ntouch f'`, `sh -c $'echo x \x3e f'`, `bash -c $'echo x \076 f'`, `sh -c $'echo x > f'`,
		`zsh -c $'true\n\x74ouch f'`, `sh -c $'echo x \> f'`, `sh -c $'true \# \ntouch f'`, `sh -c $'touch f\0 -h'`,
		`sh -c $'true\n'"touch f"`, `sh -c $'sh -c $\'true\\ntouch f\''`, `find . -exec sh -c $'true\ntouch f' ';'`,
		`sh -c $'ls\0; touch f'`,
		"eval 'echo x > f'", "eval touch f", "eval -- 'touch f'", "builtin eval 'touch f'", `sh -c "eval 'touch f'"`,
		"eval 'echo $(touch f)'", "cd $TMPDIR && eval 'cd " + unscoped.Root + "' && touch f",
		"cd $TMPDIR && eval 'cd " + unscoped.Root + "' && echo x > f", `cd $TMPDIR && eval "eval 'cd sub'" && touch f`,
		"cd $TMPDIR && eval 'popd' && touch f",
	} {
		if d := Evaluate(cmd, readOnly); d.Verdict != Deny {
			t.Errorf("%q: got %+v, want a denial", cmd, d)
		}
	}

	outside := readOnly
	outside.Cwd = filepath.Join(filepath.Dir(unscoped.Root), "other")

	for _, cmd := range []string{
		"sh -c 'cd " + unscoped.Root + " && touch f'", "sh -c 'cd " + unscoped.Root + "; echo x > f'",
		"eval 'cd " + unscoped.Root + "'; touch f", "eval 'cd " + unscoped.Root + "'; echo x > f",
	} {
		if d := Evaluate(cmd, outside); d.Verdict != Deny {
			t.Errorf("%q: got %+v, want a denial", cmd, d)
		}
	}

	evalDeep := "touch f"
	for range maxApplyDepth + 1 {
		evalDeep = "eval " + shellQuote(evalDeep)
	}

	for cmd, want := range map[string]string{
		evalDeep: nestMsg, "eval 'echo x >&-name'": dashDupMsg, `eval $'echo x \> f'`: escapeMsg,
		`eval 'echo x > "out'`: crudeMsg,
	} {
		if d := Evaluate(cmd, unscoped); d.Verdict != Deny || d.Reason != want {
			t.Errorf("%q: got %+v, want %s", cmd, d, want)
		}
	}

	for _, env := range []Env{unscoped, readOnly} {
		wantDashDupDenial(t, &env, "sh -c 'echo x >&-name'", `sh -c 'echo $(ls 3>&-name)'`)

		for _, cmd := range []string{"sh -c 'echo x > out\r'", `sh -c 'echo x > "out'`} {
			if d := Evaluate(cmd, env); d.Verdict != Deny {
				t.Errorf("%q: got %+v, want a denial", cmd, d)
			}
		}
	}

	if d := Evaluate(`sh -c 'echo x > "out'`, unscoped); d.Reason != crudeMsg {
		t.Errorf("unparsed script: got %+v, want crudeMsg", d)
	}

	repo := unscoped
	repo.Cwd = filepath.Join(repo.Repos, "gitlab", "acme", "pictures", ".claude", "worktrees", "b")

	wantProtectedDenial(t, &repo,
		"sh -c 'touch Makefile'", "bash -c 'echo x > CLAUDE.md'", "env -C sub zsh -c 'rm ../Makefile'",
		"sh -c 'cd .claude && touch settings.json'", `find . -name x -exec sh -c 'rm {}' ';'`,
		`sh -c "python3 -c \"open('Makefile','w')\""`, `sh -c 'echo $(python3 -c "open(1,\"x.mk\")")'`,
		`find . -exec sh -c "python3 -c \"open('Makefile','w')\"" ';'`,
		"eval 'touch Makefile'", "eval 'echo x > CLAUDE.md'", "eval 'cd .claude'; touch settings.json",
		`eval "python3 -c \"open('Makefile','w')\""`,
	)
	wantAllowed(t, &repo, "sh -c 'cat Makefile'", "sh -c 'touch a.go'", "eval 'cat Makefile'", "eval 'touch a.go'")

	for _, cmd := range []string{
		"sh -c 'ls'", "sh -c 'ls 2>&1'", "zsh -fc 'ls >/dev/null 2>&1'", `sh -c "grep '>' f"`, `sh -c 'echo "a > b"'`,
		"sh -c 'echo x > $TMPDIR/a'", `sh -c "echo x > \$TMPDIR/a"`, "bash -c 'cd $TMPDIR && echo x > a'",
		"cd $TMPDIR && sh -c 'echo x > a; touch b'", "cd $TMPDIR && sh -c 'echo $(touch a)'", "sh -c 'echo $(date)'",
		"sh script.sh", "sh script.sh -c 'touch f'", "bash -x script.sh",
		`sh -c $'ls\nls \'a > b\''`, `sh -c "grep 'a\.b' $F"`,
		"eval 'echo x > $TMPDIR/a'", "eval 'ls 2>&1'", `eval "$X"`, "cd $TMPDIR && eval 'echo x > a' && touch b",
		"eval 'cd $TMPDIR && echo x > a'",
	} {
		if d := Evaluate(cmd, readOnly); d.Verdict == Deny {
			t.Errorf("%q: denied: %s", cmd, d.Reason)
		}
	}
}

func TestEvaluateNulEscape(t *testing.T) {
	t.Parallel()

	unscoped := testEnv(t)
	readOnly := unscoped
	readOnly.Scope, readOnly.ScopeMsg = func(string) bool { return false }, "read-only"

	cmds := []string{
		`sh -c $'touch CLAUDE.md\0'.bak`, `touch $'CLAUDE.md\0'.bak`,
		`ls $'a\000'`, `ls $'a\x00'`, `ls $'a\u0'`, `ls $'a\U0'`, `ls $'a\400'`, `ls $'a\c@'`, `ls $'a\C-@'`, `ls $'a\x'`,
		`sh -c "ls \$'a\\0'"`, `echo $(ls $'a\0')`, `echo ${u:-$'a\0'}`, `A=$'a\0' ls`, "bash <<'E'\nls $'a\\0'\nE",
		"ls $'a\\0'\r", `ls $'a\0' "`,
	}

	for _, env := range []Env{unscoped, readOnly} {
		for _, cmd := range cmds {
			if d := Evaluate(cmd, env); d.Verdict != Deny || d.Reason != nulMsg {
				t.Errorf("%q: got %+v, want nulMsg", cmd, d)
			}
		}

		for _, cmd := range []string{`ls $'a\\0'`, `ls $'a\nb'`, `printf '\0'`, `sh -c "ls \$'a\\\\0'"`} {
			if d := Evaluate(cmd, env); d.Reason == nulMsg {
				t.Errorf("%q: got %+v, want no nulMsg", cmd, d)
			}
		}
	}
}

func TestEvaluateScopedTmpdir(t *testing.T) {
	t.Parallel()

	env := testEnv(t)
	env.Scope, env.ScopeMsg = func(string) bool { return false }, "read-only"

	var denied []string

	for _, p := range []string{
		`'$TMPDIR'/f`, `$'\x24TMPDIR'/f`, `$'$TMPDIR/f'`, `\$TMPDIR/f`, `"\$TMPDIR/f"`, `$TMP'DIR'/f`, `"$TMP"DIR/f`,
		`$TMP""$'DIR'/f`,
	} {
		for _, cmd := range []string{"echo x > " + p, "touch " + p, "dd of=" + p, "cd " + p + " && echo x > f"} {
			denied = append(denied, cmd, "sh -c "+shellQuote(cmd))
		}
	}

	for _, p := range []string{
		"$TMPDIR/{..,a}/x", "${TMPDIR}/{a/..,b}/x", "$TMPDIR/.{.,}/x", "$TMPDIR/.?/x", "$TMPDIR/.*/x", "$TMPDIR/.[.]/x",
		"$TMPDIR/[.]./x", "$TMPDIR/(..|a)/x",
	} {
		for _, cmd := range []string{"echo x > " + p, "touch " + p, "dd of=" + p, "cd " + p + " && echo x > f"} {
			denied = append(denied, cmd, "sh -c "+shellQuote(cmd))
		}
	}

	root := env.Root
	denied = append(denied,
		"cd $TMPDIR && echo x > ../f", "cd $TMPDIR && touch {..,a}/f", "cd $TMPDIR && sh -c 'echo x > .?/f'",
		"gofmt -w $TMPDIR/.?/..",
		"TMPDIR="+root+" sh -c 'echo x > $TMPDIR/f'", "TMPDIR+=/x sh -c 'touch $TMPDIR/f'",
		"export TMPDIR="+root+"; echo x > $TMPDIR/f", "export TMPDIR="+root+" && cd $TMPDIR && echo x > f",
		"env TMPDIR="+root+" sh -c 'echo x > $TMPDIR/f'", "env -u TMPDIR sh -c 'echo x > $TMPDIR/f'",
		"env -uTMPDIR sh -c 'touch $TMPDIR/f'", "env --unset=TMPDIR sh -c 'touch $TMPDIR/f'",
		"env -i sh -c 'touch $TMPDIR/f'", "env - sh -c 'touch $TMPDIR/f'",
		"env --ignore-environment sh -c 'touch $TMPDIR/f'", "env -- TMPDIR=/x sh -c 'touch $TMPDIR/f'",
		"env -S '-i sh' -c 'touch $TMPDIR/f'", "env -S 'TMPDIR=/x sh' -c 'touch $TMPDIR/f'",
		"unset TMPDIR; touch $TMPDIR/f", "command unset TMPDIR; touch $TMPDIR/f", "read -r TMPDIR; touch $TMPDIR/f",
		"printf -v TMPDIR /x; touch $TMPDIR/f", "printf -vTMPDIR /x; touch $TMPDIR/f",
		"for TMPDIR in /x; do touch $TMPDIR/f; done", `touch "$TMPDIR/f"; TMPDIR=/x`,
		"print -v TMPDIR "+root+"; echo x > $TMPDIR/f", "print -rvTMPDIR /x; touch $TMPDIR/f",
		"bash -c 'readarray -t TMPDIR <<< /x; echo x > $TMPDIR/f'", "mapfile TMPDIR; touch $TMPDIR/f",
		"integer TMPDIR=1; touch $TMPDIR/f", "float TMPDIR; touch $TMPDIR/f",
		"declare -n r=TMPDIR; r=/x; touch $TMPDIR/f", "typeset -n r=TMPDIR; r=/x; touch $TMPDIR/f",
		"sh -c 'local -n r=TMPDIR; r=/x; touch $TMPDIR/f'",
		"declare -n r; r=TMPDIR; r="+root+"; echo x > $TMPDIR/f", "declare -n r='TMPDIR[0]'; r=/x; touch $TMPDIR/f",
		"declare -n r; for r in TMPDIR; do r=/x; done; touch $TMPDIR/f", "nameref r=TMPDIR; r=/x; touch $TMPDIR/f",
		"wait -p TMPDIR; touch $TMPDIR/f", "bash -c 'read -aTMPDIR <<< /x; touch $TMPDIR/f'",
		"bash -c 'wait -pTMPDIR; touch $TMPDIR/f'", "zstyle -s :a b TMPDIR; touch $TMPDIR/f",
		"find . -exec env TMPDIR=/x sh -c 'touch $TMPDIR/f' ';'",
		"export TMPDIR="+root+"; echo $(touch $TMPDIR/f)", "echo $(export TMPDIR="+root+"; touch $TMPDIR/f)",
		"export TMPDIR="+root+"; sh -c 'echo $(touch $TMPDIR/f)'", "sh -c 'unset TMPDIR; touch $TMPDIR/f'",
		"eval 'TMPDIR="+root+"'; echo x > $TMPDIR/f", `eval "eval 'unset TMPDIR'"; touch $TMPDIR/f`,
		"command eval export TMPDIR="+root+"; sh -c 'touch $TMPDIR/f'", `sh -c "eval 'unset TMPDIR'; touch \$TMPDIR/f"`,
		"eval 'TMPDIR="+root+"'; echo $(touch $TMPDIR/f)",
		"print -v OUT TMPDIR; touch $TMPDIR/f", "export A=TMPDIR; touch $TMPDIR/f",
		`sh -c "eval 'TMPDIR=/x'"; touch $TMPDIR/f`,
	)

	for _, set := range []string{
		"zstyle -s :a b TMPDIR", "wait -p TMPDIR", "declare -n r; r=TMPDIR; r=/x", "coproc TMPDIR { :; }",
	} {
		cmd := set + "; touch $TMPDIR/f"
		denied = append(denied, cmd, "sh -c "+shellQuote(cmd), "bash -c "+shellQuote(cmd))
	}

	for _, set := range []string{
		"vared TMPDIR", "set -A TMPDIR /x", "((TMPDIR=1))", ": ${TMPDIR::=/x}", ": ${TMPDIR:=x}",
		"grep x ${TMPDIR::=/x}", `read TMP""DIR`, `eval 'read TMP""DIR'`, "printf -vTMPDIR[0] /x",
		"unknownbuiltin TMPDIR",
	} {
		denied = append(denied, set+"; touch $TMPDIR/f")
	}

	for _, set := range []string{"export -m 'TMPD?=/x'", "typeset -xm 'TMPD?=/x'"} {
		const write = "; touch $TMPDIR/f"

		denied = append(denied, set+write, "sh -c "+shellQuote(set+write), "eval "+shellQuote(set)+write)
	}

	for _, cmd := range denied {
		if d := Evaluate(cmd, env); d.Verdict != Deny {
			t.Errorf("%q: got %+v, want a denial", cmd, d)
		}
	}

	for _, cmd := range []string{
		"echo x > $TMPDIR/f", `echo x > "$TMPDIR/f"`, `echo x > "$TMPDIR"/f`, "echo x > ${TMPDIR}/f", "touch $TMPDIR/f",
		`dd of="$TMPDIR/f"`, "cd $TMPDIR && echo x > f", "sh -c 'echo x > $TMPDIR/a'", `sh -c "echo x > \$TMPDIR/a"`,
		"echo $(touch $TMPDIR/f)", "env A=1 sh -c 'touch $TMPDIR/f'",
		"eval 'echo x > $TMPDIR/a'; touch $TMPDIR/f", "GOTMPDIR=/x touch $TMPDIR/f", "grep TMPDIR f > $TMPDIR/out",
		"cat > $TMPDIR/f <<'E'\nTMPDIR=/x\nE", "cat > $TMPDIR/f <<E\nTMPDIR is unset\nE",
		"echo x > $TMPDIR/.cache/f", "rm $TMPDIR/*.log", "rm $TMPDIR/d/*", "touch $TMPDIR/.c*",
		"cd $TMPDIR && echo x > d/f", "gofmt -w $TMPDIR/d",
	} {
		if d := Evaluate(cmd, env); d.Verdict == Deny {
			t.Errorf("%q: denied: %s", cmd, d.Reason)
		}
	}
}

func TestEvaluateScopeEscapes(t *testing.T) {
	t.Parallel()

	env := testEnv(t)
	card := filepath.Join(env.Root, "_work", "tasks", "KEY")
	other := filepath.Join(filepath.Dir(env.Root), "other")
	env.Cwd = card
	env.Scope, env.ScopeMsg = func(p string) bool { return within(p, card) }, "card only"

	for _, cmd := range []string{
		"echo x > {..,a}/f", "touch .?/f", "touch {..,a}/f", "touch .[.]/f", "sh -c 'echo x > {..,a}/f'", "touch " + other + "/{..,a}/f",
		"echo x > " + other + "/{..,a}/f", "cd $TMPDIR && cd .. && echo x > f", "cd $TMPDIR; popd; touch f", "cd $TMPDIR && cd - && touch f",
		"cd $TMPDIR && command cd .. && touch f", "cd $TMPDIR && builtin cd .. && touch f", "cd -P $TMPDIR && cd .. && touch f",
		"cd $TMPDIR && cd sub && touch f", "cd $TMPDIR && cd && touch f", "sh -c 'cd $TMPDIR && cd ..; touch f'",
		"cd $TMPDIR && sh -c 'cd ..; touch f'", "eval 'cd $TMPDIR; cd ..'; touch f", "cd $TMPDIR && cd .. && echo $(touch f)",
		"cd $TMPDIR; cd ..; echo $(touch f)", "cd -P .. && touch f", "cd -- .. && touch f", "command cd .. && touch f",
		"builtin cd .. && touch f", "chdir .. && touch f", "cd - && touch f", "cd && touch f", "cd $x && touch f",
		"git -C {..,a} checkout f", "git -C $x checkout f", "patch -d {..,a} -i p", "patch -d$x -i p",
	} {
		if d := Evaluate(cmd, env); d.Verdict != Deny {
			t.Errorf("%q: got %+v, want a denial", cmd, d)
		}
	}

	for _, cmd := range []string{
		"touch f", "touch $TMPDIR/f", "cd $TMPDIR && touch f", "touch " + other + "/f", "touch *.log", "cd $TMPDIR/sub && touch f",
		"cd $TMPDIR && cd " + other + " && touch " + other + "/f", "touch " + card + "/a/../f",
	} {
		if d := Evaluate(cmd, env); d.Verdict == Deny {
			t.Errorf("%q: denied: %s", cmd, d.Reason)
		}
	}
}

func TestEvaluateShellScriptVerbs(t *testing.T) {
	t.Parallel()

	env := testEnv(t)
	env.MakeTargets = []string{"check-all"}

	const (
		push   = "git push"
		repo   = "../acme/pictures"
		commit = "git commit -m x"
	)

	cases := []struct{ cmd, direct string }{
		{"sh -c 'git push'", push}, {"bash -c 'git push'", push}, {"zsh -fc 'git push'", push},
		{"dash -c 'git push'", push}, {"ksh -c 'git push'", push}, {"eval 'git push'", push}, {"eval -- 'git push'", push},
		{"sh -c 'kubectl delete pod x'", "kubectl delete pod x"}, {"eval 'kubectl delete pod x'", "kubectl delete pod x"},
		{"sh -c 'glab mr merge 1'", "glab mr merge 1"}, {"eval 'glab mr merge 1'", "glab mr merge 1"},
		{"sh -c 'make check-all'", "make check-all"}, {"eval 'make check-all'", "make check-all"},
		{"timeout 5 sh -c 'git push'", push}, {"command eval 'git push'", push}, {"builtin eval 'git push'", push},
		{`sh -c "bash -c 'git push'"`, push}, {`sh -c "eval 'git push'"`, push}, {`eval "sh -c 'git push'"`, push},
		{`eval "eval 'git push'"`, push}, {"sh -c 'echo $(git push)'", push}, {"eval 'echo `git push`'", push},
		{"find . -exec sh -c 'git push' ';'", push},
		{"sh -c 'cd " + repo + " && " + commit + "'", "cd " + repo + " && " + commit},
		{"env -C " + repo + " sh -c '" + commit + "'", "env -C " + repo + " " + commit},
		{"find . -exec env -C " + repo + " sh -c '" + commit + "' ';'", "env -C " + repo + " " + commit},
		{"eval 'cd " + repo + "'; " + commit, "cd " + repo + "; " + commit},
		{`eval "eval 'cd ` + repo + `'"; ` + commit, "cd " + repo + "; " + commit},
		{"eval 'cd " + repo + "'; echo $(" + commit + ")", "cd " + repo + "; echo $(" + commit + ")"},
		{"GIT_DIR=x sh -c 'git log'", "GIT_DIR=x git log"}, {"env GIT_DIR=x sh -c 'git log'", "GIT_DIR=x git log"},
		{"GIT_DIR=x eval 'git log'", "GIT_DIR=x git log"},
		{"find . -exec env GIT_DIR=x sh -c 'git log' ';'", "GIT_DIR=x git log"},
		{"export GIT_DIR=x; sh -c 'git log'", "export GIT_DIR=x; git log"},
		{"sh -c 'export GIT_DIR=x; git log'", "export GIT_DIR=x; git log"},
		{"eval 'export GIT_DIR=x'; git log", "export GIT_DIR=x; git log"},
		{`GIT_A=1 eval "eval 'export GIT_DIR=x'"; git log`, "export GIT_DIR=x; git log"},
		{"eval 'export GIT_DIR=x'; echo $(git log)", "GIT_DIR=x git log"},
	}

	for _, c := range cases {
		want := Evaluate(c.direct, env)
		if want.Verdict != Deny {
			t.Errorf("%q: got %+v, want a denial of the direct call", c.direct, want)

			continue
		}

		if d := Evaluate(c.cmd, env); d.Verdict != Deny || d.Reason != want.Reason {
			t.Errorf("%q: got %+v, want the denial of %q: %s", c.cmd, d, c.direct, want.Reason)
		}
	}

	for _, cmd := range []string{"env -C $D sh -c 'git log'", `env -C $D sh -c "sh -c 'git log'"`} {
		if d := Evaluate(cmd, env); d.Verdict != Deny || d.Reason != envDirMsg {
			t.Errorf("%q: got %+v, want envDirMsg", cmd, d)
		}
	}

	deep := "ls"
	for range maxApplyDepth + 1 {
		deep = "eval " + shellQuote(deep)
	}

	if d := Evaluate(deep, env); d.Verdict != Deny || d.Reason != nestMsg {
		t.Errorf("deep eval: got %+v, want nestMsg", d)
	}

	for _, cmd := range []string{
		"sh -c 'git status'", "eval 'git log'", "sh -c 'ls'", `sh -c 'grep "git push" f'`, `eval "$X"`, "sh script.sh",
		"env -C $D sh -c 'ls'",
	} {
		if d := Evaluate(cmd, env); d.Verdict != "" {
			t.Errorf("%q: got %+v, want no verdict", cmd, d)
		}
	}

	if d := Evaluate("sh -c 'export GIT_DIR=x'; git log", env); d.Verdict == Deny {
		t.Errorf("a -c script's export: denied: %s", d.Reason)
	}
}

func TestEvaluatePatch(t *testing.T) {
	t.Parallel()
	env := testEnv(t)
	env.Cwd = filepath.Join(env.Repos, "gitlab", "acme", "pictures", ".claude", "worktrees", "b")

	for _, cmd := range []string{"git apply p.diff", "git -C sub am x.patch", "patch -p1 < p.diff"} {
		if d := Evaluate(cmd, env); d.Verdict != Deny || d.Reason != patchMsg {
			t.Errorf("%q: got %+v, want patchMsg", cmd, d)
		}
	}

	wantAllowed(t, &env, "git apply --check p.diff", "patch --dry-run -p1 < p.diff",
		"git am --abort", "git am --skip", "git am --quit", "git am --show-current-patch")

	rootEnv := testEnv(t)

	if d := Evaluate("patch -d"+filepath.Join(rootEnv.Repos, "pictures")+" -p1 < p.diff", rootEnv); d.Verdict != Deny || d.Reason != patchMsg {
		t.Errorf("patch -dDIR from the root: got %+v, want patchMsg", d)
	}

	outside := testEnv(t)

	for _, cmd := range []string{"git apply p.diff", `python3 -c 'print("CLAUDE.md")'`} {
		if d := Evaluate(cmd, outside); d.Verdict == Deny && slices.Contains([]string{patchMsg, protectMsg, scriptProtectMsg}, d.Reason) {
			t.Errorf("%q outside the repos dir: got %+v", cmd, d)
		}
	}
}

func wantProtectedDenial(t *testing.T, env *Env, cmds ...string) {
	t.Helper()

	for _, cmd := range cmds {
		if d := Evaluate(cmd, *env); d.Verdict != Deny || !strings.Contains(d.Reason, "patrol propose") {
			t.Errorf("%q: got %+v, want a protected-path denial", cmd, d)
		}
	}
}

func wantAllowed(t *testing.T, env *Env, cmds ...string) {
	t.Helper()

	for _, cmd := range cmds {
		if d := Evaluate(cmd, *env); d.Verdict == Deny {
			t.Errorf("%q: denied: %s", cmd, d.Reason)
		}
	}
}

func TestEvaluateProtectedEnvDir(t *testing.T) {
	t.Parallel()

	env := testEnv(t)
	env.Cwd = filepath.Join(env.Repos, "gitlab", "acme", "pictures", ".claude", "worktrees", "b", "sub")

	wantProtectedDenial(t, &env, "env -C sub rm ../Makefile", "env --chdir=sub rm ../Makefile", "nice env -C sub rm ../Makefile")

	env = testEnv(t)
	env.Cwd = filepath.Join(env.Repos, "gitlab", "acme", "pictures", ".claude", "worktrees", "b")

	if d := Evaluate("env -C $D rm Makefile", env); d.Verdict != Deny || !strings.Contains(d.Reason, "expanding option") {
		t.Errorf("env -C $D rm: got %+v", d)
	}

	if d := Evaluate("env -C $D make test", env); strings.Contains(d.Reason, "expanding option") {
		t.Errorf("env -C $D make test: got %+v", d)
	}

	for _, cmd := range []string{"env -C $D dd if=/dev/null of=Makefile", "env $X rm Makefile"} {
		if d := Evaluate(cmd, env); d.Verdict != Deny || d.Reason != envDirMsg {
			t.Errorf("%q: got %+v, want envDirMsg", cmd, d)
		}
	}

	for _, cmd := range []string{"env $X make test", "env $X"} {
		if d := Evaluate(cmd, env); d.Reason == envDirMsg {
			t.Errorf("%q: got %+v, want no envDirMsg", cmd, d)
		}
	}
}

func TestEvaluateProtectedGitC(t *testing.T) {
	t.Parallel()

	env := testEnv(t)

	if d := Evaluate("git -C ../acme/gitlab/acme/pictures rm Makefile", env); d.Verdict != Deny || !strings.Contains(d.Reason, "patrol propose") {
		t.Errorf("git -C rm Makefile: got %+v", d)
	}

	wantAllowed(t, &env, "sed -i '' s/a/b/ _work/issues/lanes/x/.claude/skills/x/SKILL.md", "git -C _work commit -m x -- KEY/task.md")
}

func contains(s, sub string) bool {
	return sub == "" || (len(s) >= len(sub) && func() bool {
		for i := 0; i+len(sub) <= len(s); i++ {
			if s[i:i+len(sub)] == sub {
				return true
			}
		}

		return false
	}())
}

func TestEvaluateUnterminatedSubs(t *testing.T) {
	t.Parallel()
	env := testEnv(t)

	for _, n := range []int{5000, 20000} {
		in := "echo " + strings.Repeat("$(", n)

		if c := split(in); !c.Complex || len(c.Subs) != 0 {
			t.Errorf("n=%d: Complex=%v, %d Subs; want Complex and none", n, c.Complex, len(c.Subs))
		}

		if v := Evaluate(in, env).Verdict; v == Allow {
			t.Errorf("n=%d: verdict Allow", n)
		}
	}
}

func TestEvaluateLocalGit(t *testing.T) {
	t.Parallel()
	env := testEnv(t)
	local := filepath.Join(env.Root, "local")

	if err := os.MkdirAll(local, 0o755); err != nil {
		t.Fatal(err)
	}

	for _, cwd := range []string{env.Root, local} {
		env.Cwd = cwd

		for _, cmd := range []string{"git -C " + local + " commit -m x", "git -C " + local + " add -A", "git -C " + local + " reset --hard"} {
			if d := Evaluate(cmd, env); d.Verdict != Deny || !strings.Contains(d.Reason, "patrol local") {
				t.Errorf("%s: %q: got %+v, want deny naming patrol local", cwd, cmd, d)
			}
		}
	}

	env.Cwd = local

	if d := Evaluate("git commit -m x", env); d.Verdict != Deny {
		t.Errorf("commit inside local/: got %+v", d)
	}

	env.Cwd = env.Root

	if d := Evaluate("git -C "+local+" log -1", env); d.Verdict == Deny {
		t.Errorf("git log in local/: denied: %s", d.Reason)
	}

	if d := Evaluate("git -C "+filepath.Join(env.Root, "_work")+" commit -m x", env); d.Verdict != Allow {
		t.Errorf("card commit: got %+v", d)
	}
}

func TestEvaluateProdAlsoOther(t *testing.T) {
	t.Parallel()
	env := testEnv(t)
	env.Other = append(env.Other, "test-prod")

	if d := Evaluate("kubectl --context test-prod -n app delete pod pictures-1", env); d.Verdict != Deny || !strings.Contains(d.Reason, "prod is read-only") {
		t.Errorf("prod listed in contexts: got %+v", d)
	}
}

func TestConfigGateways(t *testing.T) {
	t.Parallel()

	for _, g := range []string{"local/bin/db", "local/bin/x/y"} {
		if err := (&Config{Gateways: []string{g}}).Validate(); err != nil {
			t.Errorf("%q: %v", g, err)
		}
	}

	for _, g := range []string{"", "db", "/abs/db", "../x/db", "local//db", "./local/db", "local/bin/", "_work/x/db", "local/db"} {
		if err := (&Config{Gateways: []string{g}}).Validate(); !errors.Is(err, ErrConfig) {
			t.Errorf("%q: %v", g, err)
		}
	}
}

func TestConfigMakeTargets(t *testing.T) {
	t.Parallel()

	if err := (&Config{MakeTargets: []string{"check-all", "e2e2"}}).Validate(); err != nil {
		t.Errorf("good names: %v", err)
	}

	for _, n := range []string{"", "-x", "Docker", "a b", "a/b", "a;b", "$(x)", "a=b"} {
		if err := (&Config{MakeTargets: []string{n}}).Validate(); !errors.Is(err, ErrConfig) {
			t.Errorf("%q: %v", n, err)
		}
	}
}

func TestConfigMakeFixes(t *testing.T) {
	t.Parallel()

	if err := (&Config{MakeTargets: []string{"check-all"}, MakeFixes: []string{"check-all"}}).Validate(); err != nil {
		t.Errorf("known target: %v", err)
	}

	if err := (&Config{MakeAfterReview: []string{"e2e"}, MakeFixes: []string{"e2e"}}).Validate(); err != nil {
		t.Errorf("after-review target: %v", err)
	}

	if err := (&Config{MakeTargets: []string{"check-all"}, MakeFixes: []string{"other"}}).Validate(); !errors.Is(err, ErrConfig) {
		t.Errorf("unknown target: %v", err)
	}
}

func TestConfigMakeLong(t *testing.T) {
	t.Parallel()

	targets := []string{"docker-build", "vendor"}

	if err := (&Config{MakeTargets: targets, MakeLong: map[string]time.Duration{"docker-build": 3 * time.Hour}}).Validate(); err != nil {
		t.Errorf("known target: %v", err)
	}

	for name, c := range map[string]*Config{
		"unknown":  {MakeTargets: targets, MakeLong: map[string]time.Duration{"other": time.Hour}},
		"zero":     {MakeTargets: targets, MakeLong: map[string]time.Duration{"docker-build": 0}},
		"negative": {MakeTargets: targets, MakeLong: map[string]time.Duration{"docker-build": -time.Hour}},
		"in fixes": {MakeTargets: targets, MakeFixes: []string{"vendor"}, MakeLong: map[string]time.Duration{"vendor": time.Hour}},
	} {
		if err := c.Validate(); !errors.Is(err, ErrConfig) || !strings.Contains(err.Error(), "long") {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestValidateMakeCaches(t *testing.T) {
	t.Parallel()

	if err := (&Config{MakeCaches: []string{".runtime", "a/b"}}).Validate(); err != nil {
		t.Errorf("clean paths: %v", err)
	}

	for _, p := range []string{"", "/abs", "../x", "a/../b", "a/"} {
		if err := (&Config{MakeCaches: []string{p}}).Validate(); !errors.Is(err, ErrConfig) {
			t.Errorf("%q: %v", p, err)
		}
	}
}

func TestConfigMakeVars(t *testing.T) {
	t.Parallel()

	if err := (&Config{MakeVars: []string{"FILTER", "TEST_PATH"}}).Validate(); err != nil {
		t.Errorf("plain names: %v", err)
	}

	for _, name := range []string{"SHELL", "MAKEFLAGS", "MAKEFILES", "MAKE", "PATH", "PATROL_MAKE_COPY", ".SHELLFLAGS", "filter", "A=B", ""} {
		if err := (&Config{MakeVars: []string{name}}).Validate(); !errors.Is(err, ErrConfig) {
			t.Errorf("%q: %v", name, err)
		}
	}
}

func TestProtectedPath(t *testing.T) {
	t.Parallel()

	for rel, want := range map[string]bool{
		"Makefile":         true,
		"sub/makefile":     true,
		"x.mk":             true,
		"a/b/X.MK":         true,
		".claude/y":        true,
		"a/.claude/b/c":    true,
		"CLAUDE.md":        true,
		"src/a.php":        false,
		"src/makefile.php": false,
		"claude/y":         false,
		".gitlab-ci.yml":   true,
	} {
		if got := DefaultConfig().ProtectedPath(rel); got != want {
			t.Errorf("%s: %v, want %v", rel, got, want)
		}
	}

	if (&Config{}).ProtectedPath(".gitlab-ci.yml") {
		t.Error(".gitlab-ci.yml is protected without a site name")
	}
}

func TestJudgeMake(t *testing.T) {
	t.Parallel()

	env := testEnv(t)
	env.MakeTargets = []string{"check-all"}
	env.MakeAfterReview = []string{"e2e"}
	wt := filepath.Join(env.Repos, "pictures", ".claude", "worktrees", "b")

	for cmd, want := range map[string]string{
		"make check-all":                        Deny,
		"make -C . check-all":                   Deny,
		"make e2e":                              Deny,
		"make code-tests":                       "",
		"scripts/patrol make /w check-all":      "",
		"scripts/patrol make /w e2e":            "",
		env.Root + "/bin/patrol make check-all": "",
	} {
		if d := evaluate(cmd, &env, false, []string{env.Cwd}); d.Verdict != want {
			t.Errorf("%s: %+v", cmd, d)
		}
	}

	env.Cwd = wt
	if d := evaluate("make check-all", &env, false, []string{wt}); d.Verdict != Deny || !strings.Contains(d.Reason, env.Root+"/bin/patrol make check-all") {
		t.Errorf("worker form: %+v", d)
	}

	if d := evaluate("make e2e", &env, false, []string{wt}); d.Verdict != Deny || !strings.Contains(d.Reason, "after the review") {
		t.Errorf("worker e2e: %+v", d)
	}
}

func TestJudgeMakeRepoTarget(t *testing.T) {
	t.Parallel()

	env := testEnv(t)
	env.MakeTargets = []string{"check-all"}
	env.Repositories = repocfg.Config{"pictures": {Make: repocfg.Make{Targets: []string{"check"}}}}

	checkout := filepath.Join(env.Repos, "pictures")
	cases := []struct {
		cwd, cmd, want string
	}{
		{checkout, "make check", Deny},
		{filepath.Join(checkout, ".claude", "worktrees", "b"), "make check", Deny},
		{filepath.Join(checkout, ".claude", "worktrees", "b"), "make check-all", Deny},
		{filepath.Join(env.Repos, "billing"), "make check", ""},
		{filepath.Join(env.Repos, "billing", ".claude", "worktrees", "b"), "make check", ""},
		{checkout, "make lint", ""},
	}

	for _, tc := range cases {
		env.Cwd = tc.cwd

		if d := evaluate(tc.cmd, &env, false, []string{tc.cwd}); d.Verdict != tc.want {
			t.Errorf("%s in %s: %+v, want %q", tc.cmd, tc.cwd, d, tc.want)
		}
	}
}

func TestConfigRepoTargets(t *testing.T) {
	t.Parallel()

	repos := repocfg.Config{"pictures": {Make: repocfg.Make{Targets: []string{"check"}}}}

	if err := (&Config{MakeFixes: []string{"check"}, Repositories: repos}).Validate(); err != nil {
		t.Errorf("fixes naming a repo target: %v", err)
	}

	if err := (&Config{MakeFixes: []string{"other"}, Repositories: repos}).Validate(); !errors.Is(err, ErrConfig) {
		t.Errorf("unknown target: %v", err)
	}

	c := &Config{MakeTargets: []string{"check-all"}, Repositories: repos}

	if got := c.TargetsOf("pictures"); !slices.Equal(got, []string{"check-all", "check"}) {
		t.Errorf("TargetsOf(pictures) = %v", got)
	}

	if got := c.TargetsOf("billing"); !slices.Equal(got, []string{"check-all"}) {
		t.Errorf("TargetsOf(billing) = %v", got)
	}
}

func TestMetricsServices(t *testing.T) {
	t.Parallel()

	args := []string{"svc/x-prom", "1:9090"}
	if metricsForward(args, nil, "") || !metricsForward(args, nil, "*-prom") || metricsForward(args, nil, "*") {
		t.Error("metrics_services decides the services a prod port-forward reaches, never all")
	}

	if err := (&Config{MetricsServices: "**"}).Validate(); !errors.Is(err, ErrConfig) {
		t.Errorf("a pattern of every service: %v", err)
	}
}

func TestProtectedDefault(t *testing.T) {
	t.Parallel()

	k := kubetest.Default(nil)

	for data, want := range map[string]int{"security: {gate: {}}\n": 1, "security: {gate: {protected: []}}\n": 0, "": 1} {
		c, err := NewConfig(&config.YAML{Data: []byte(data), Strict: true}, k)
		if err != nil || len(c.Protected) != want {
			t.Errorf("%q: %v, %v", data, c, err)
		}
	}
}

// laneEnv is an issue step's env with its own lane worktree, that lane's app dir and another item's lane made.
func laneEnv(t *testing.T) (env Env, lane string) {
	t.Helper()

	env = testEnv(t)
	env.RootStep = true
	lane = filepath.Join(env.Root, "_work", "issues", "lanes", "i1")
	env.StepLane = lane

	for _, d := range []string{filepath.Join(lane, "app"), filepath.Join(env.Root, "_work", "issues", "lanes", "i2")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	return env, lane
}

func TestRootStepCdAlwaysDenied(t *testing.T) {
	t.Parallel()

	env, lane := laneEnv(t)

	wantRerun(t, &env, lane, [][2]string{
		{"cd LANE && git log -1", "git -C LANE log -1"},
		{"cd LANE && grep -n x a.go", "grep -n x LANE/a.go"},
		{"cd LANE && cat a.go", "cat LANE/a.go"},
		{"cd LANE && ls app", "ls LANE/app"},
		{"cd LANE && sed -n 1,5p a.go", "sed -n 1,5p LANE/a.go"},
		{"cd LANE && awk '{print}' a.go", "awk '{print}' LANE/a.go"},
		{"cd LANE && rm x", "rm LANE/x"},
	})
}

func TestRootStepCdLaneRerun(t *testing.T) {
	t.Parallel()

	env, lane := laneEnv(t)

	for cmd, want := range map[string]string{
		"cd LANE && git log -1":               "git -C LANE log -1",
		"cd LANE/app && git diff --stat":      "git -C LANE/app diff --stat",
		"cd LANE; git status | head -5":       "git -C LANE status | head -5",
		"cd LANE && git grep -n x -- ':!app'": "git -C LANE grep -n x -- ':!app'",
		"cd LANE/app && git log -n 3 -- a.go": "git -C LANE/app log -n 3 -- a.go",
		"cd LANE/app && grep -rn x .":         "grep -rn x LANE/app",
		"cd LANE && rg x a.go | head -5":      "rg x LANE/a.go | head -5",
		"cd LANE/app && ls -la":               "ls -la LANE/app",
		"cd LANE && cat a.go | head -5":       "cat LANE/a.go | head -5",
		"cd LANE/app; sed -n 1,20p a.go":      "sed -n 1,20p LANE/app/a.go",
		"cd LANE/app && grep -n x sub/*.go":   "grep -n x LANE/app/sub/*.go",
		"cd LANE && cat app/*.go | head -5":   "cat LANE/app/*.go | head -5",
		"cd LANE && git -C . grep -n x":       "git -C LANE grep -n x",
		"cd LANE && git -C app log -1":        "git -C LANE/app log -1",
		"cd LANE && git -C LANE/app log -1":   "git -C LANE/app log -1",
	} {
		wantRerun(t, &env, lane, [][2]string{{cmd, want}})
	}
}

func TestRootStepCdLaneChainRerun(t *testing.T) {
	t.Parallel()

	env, lane := laneEnv(t)

	wantRerun(t, &env, lane, [][2]string{
		{
			"cd LANE && grep -rn x . | head -5; sed -n 1,20p a.go; ls app",
			"grep -rn x LANE | head -5; sed -n 1,20p LANE/a.go; ls LANE/app",
		},
		{"cd LANE/app && cat a.go | wc -l && head -n 5 b.go", "cat LANE/app/a.go | wc -l && head -n 5 LANE/app/b.go"},
		{
			"cd LANE && grep -n x a.go; echo ---; grep -rn y . | grep -v z",
			"grep -n x LANE/a.go; echo ---; grep -rn y LANE | grep -v z",
		},
		{"cd LANE; echo '== a =='; cat a.go", "echo '== a =='; cat LANE/a.go"},
		{"cd LANE && git log | sed -n 1,60p", "git -C LANE log | sed -n 1,60p"},
		{"cd LANE && grep -rn x . | sed -n 5p", "grep -rn x LANE | sed -n 5p"},
		{"cd LANE 2>/dev/null; cat LANE/a.go", "cat LANE/a.go"},
		{"cd LANE 2>/dev/null; git status", "git -C LANE status"},
		{"cd /dev/null; grep x LANE/a.go", "grep x LANE/a.go"},
	})
}

func TestRootStepCdLaneWriteStaysDenied(t *testing.T) {
	t.Parallel()

	env, lane := laneEnv(t)

	for _, cmd := range []string{
		"cd LANE && rm x", "cd LANE && make build", "cd LANE && git status > out", "cd LANE && foo bar",
		"cd LANE && ls /etc", "cd LANE && cat /etc/hosts | head -5", "cd LANE && cat a.go > f", "cd LANE && ls $(pwd)",
		"cd LANE && ls app; rm x", "cd LANE && git push", "cd LANE && grep -rn x . > out", "cd LANE && rg --pre ./x y .",
		"cd LANE && ls app; sed -i s/a/b/ a.go", "cd LANE && grep x a.go; sed -n 1w/tmp/x a.go",
		"cd LANE && ls app || rm x", "cd LANE && grep x a.go; cat /etc/hosts", "cd LANE && ls app; grep x a.go > out",
		"cd LANE && ls app; sed -n 1,2p /etc/hosts", "cd LANE && ls app; sed -n $x p a.go",
		"cd LANE && echo x > f", "cd LANE && echo $X", "cd LANE && echo *", "cd LANE && echo $(pwd)",
		"cd LANE && sed -n 1,2p a.go > f", "cd LANE && git -C . push", "cd LANE && grep x a.go | sed -n 1,2p > f",
		"cd LANE && git log | sed -i 1p", "cd LANE && git log | sed -n 1w/tmp/x", "cd LANE && git log | sed -n 1,2p a.go",
		"cd LANE && grep x /etc/*.conf", "cd LANE && cat ../*.go", "cd /dev/null; rm x", "cd LANE 2>/dev/null; rm x",
		"cd LANE; echo x; rm y", "cd LANE && git log | perl -n 1p", "cd LANE && grep x a.go | ruby -n 1,2p",
	} {
		cmd = strings.ReplaceAll(cmd, "LANE", lane)

		d := judgeCall(cmd, "KEY", env)
		if d.Verdict != Deny {
			t.Errorf("%q: %+v", cmd, d)
		}
	}

	if d := judgeCall("cd "+lane+" && rm x", "KEY", env); !strings.Contains(d.Reason, "Rerun: `rm "+lane+"/x`") {
		t.Errorf("rerun kept: %q", d.Reason)
	}
}

func TestRootStepCdOutsideLaneDenied(t *testing.T) {
	t.Parallel()

	env, lane := laneEnv(t)
	other := filepath.Join(env.Root, "_work", "issues", "lanes", "i2")
	wt := filepath.Join(env.Repos, "pictures", ".claude", "worktrees", "b")

	for _, cmd := range []string{"cd " + other + " && git log -1", "cd " + wt + " && git log -1", "cd " + lane + "/.. && git log -1"} {
		d := judgeCall(cmd, "KEY", env)
		if d.Verdict != Deny || !strings.Contains(d.Reason, "Rerun:") {
			t.Errorf("%q: %+v", cmd, d)
		}
	}

	env.StepLane = ""

	if d := judgeCall("cd "+lane+" && git log -1", "KEY", env); d.Verdict != Deny {
		t.Errorf("no step lane: %+v", d)
	}
}

func TestRootStepCdHomeDenied(t *testing.T) {
	t.Parallel()

	env, _ := laneEnv(t)

	home, err := os.UserHomeDir()
	if err != nil || !hintSafe(home, "") {
		t.Skip("no plain home dir")
	}

	for cmd, want := range map[string]string{
		"cd ~/go/pkg/mod/x && grep -rn y .":    "grep -rn y HOME/go/pkg/mod/x",
		"cd ~/go/pkg/mod/x; grep -n y a.go":    "grep -n y HOME/go/pkg/mod/x/a.go",
		"cd ~/go/pkg/mod/x && git log -1":      "git -C HOME/go/pkg/mod/x log -1",
		"cd ~/go/pkg/mod/x && git -C . log -1": "git -C HOME/go/pkg/mod/x log -1",
	} {
		want = strings.ReplaceAll(want, "HOME", home)

		d := judgeCall(cmd, "KEY", env)
		if d.Verdict != Deny || !strings.Contains(d.Reason, "Rerun: `"+want+"`") {
			t.Errorf("%q: %+v, want rerun %q", cmd, d, want)
		}
	}
}

func TestRootStepCdNoRerunForms(t *testing.T) {
	t.Parallel()

	env, lane := laneEnv(t)

	for cmd, loop := range map[string]bool{
		"cd LANE && git diff -- *.go":                                     false,
		"cd LANE && ls app | grep x || true":                              false,
		"cd LANE && grep x a.go >/dev/null > out":                         false,
		"cd LANE && grep x a.go >>/dev/null":                              false,
		"cd LANE && for f in app/*.go; do wc -l $f; done":                 true,
		"cd LANE; for f in a.go b.go; do wc -l $f; done; grep -n x a.go":  true,
		"cd LANE; while read -r f; do wc -l $f; done < l; grep -n x a.go": true,
		"cd LANE; until grep -q x a.go; do ls; done; grep -n x a.go":      true,
	} {
		cmd = strings.ReplaceAll(cmd, "LANE", lane)

		d := judgeCall(cmd, "KEY", env)
		if d.Verdict != Deny || strings.Contains(d.Reason, "Rerun:") ||
			strings.Contains(d.Reason, "Rerun without") || !strings.Contains(d.Reason, "git -C W") {
			t.Errorf("%q: %+v", cmd, d)
		}

		if strings.Contains(d.Reason, loopCause) != loop {
			t.Errorf("%q: loop cause %v, reason %q", cmd, !loop, d.Reason)
		}
	}
}

func TestCdRerunForms(t *testing.T) {
	t.Parallel()

	env, lane := laneEnv(t)
	rootDirs(t, env.Root)

	wantRerun(t, &env, lane, [][2]string{
		{`cd LANE/ui/src && grep -rnE "<Hero$|<Hero |x" . | grep -v test`, "grep -rnE '<Hero$|<Hero |x' LANE/ui/src | grep -v test"},
		{
			`cd LANE/ui/src/pages/leader && grep -n "a\|b" ../../features/tasks/*.tsx ../../ui/section.tsx 2>/dev/null | head; grep -n x -r ../../app ../../lib | head`,
			"grep -n 'a\\|b' LANE/ui/src/features/tasks/*.tsx LANE/ui/src/ui/section.tsx | head; grep -n x -r LANE/ui/src/app LANE/ui/src/lib | head",
		},
		{`cd LANE/app/internal/patrol && grep -n Foo *_test.go | awk -F: '{print $1}'`, "grep -n Foo LANE/app/internal/patrol/*_test.go | awk -F: '{print $1}'"},
		{`cd LANE/ui/src/app; grep -n "x" f.tsx || echo none`, "grep -n x LANE/ui/src/app/f.tsx || echo none"},
		{"cd LANE && grep -n x a.go | awk -F : '{n++} END {print n}'", "grep -n x LANE/a.go | awk -F : '{n++} END {print n}'"},
		{"W=LANE/ui; cd $W; grep -n x f.tsx | head", "grep -n x LANE/ui/f.tsx | head"},
		{"cd LANE/a; grep -n x f.go; cd LANE/b; grep -n y g.go", "grep -n x LANE/a/f.go; grep -n y LANE/b/g.go"},
		{"cd LANE; git log -1; cd LANE/app", "git -C LANE log -1"},
		{"cd /dev/null 2>/dev/null; W=LANE; git -C $W grep foo", "git -C LANE grep foo"},
		{"cd LANE/ui/src; grep -n x f.tsx | head; sed -n 1,5p g.tsx", "grep -n x LANE/ui/src/f.tsx | head; sed -n 1,5p LANE/ui/src/g.tsx"},
		{"cd LANE; ls; cd /dev/null; ls", "ls LANE; ls LANE"},
		{"cd app 2>/dev/null; cd LANE/app; grep -n x a.go", "grep -n x LANE/app/a.go"},
		{"cd /tmp; sed -n 1,5p LANE/a.go", "sed -n 1,5p LANE/a.go"},
		{"cd LANE; git log -1; cd ROOT; git log -2", "git -C LANE log -1; git -C ROOT log -2"},
		{"cd LANE >/dev/null; grep -n x a.go | head", "grep -n x LANE/a.go | head"},
		{
			"cd LANE && git grep -n x -- app/internal ':!*_test.go' && git grep -n y -- app | head",
			"git -C LANE grep -n x -- app/internal ':!*_test.go' && git -C LANE grep -n y -- app | head",
		},
		{
			"cd LANE/ui/src; grep -n x f.tsx; ls ui | grep y; sed -n 1,5p g.tsx",
			"grep -n x LANE/ui/src/f.tsx; ls LANE/ui/src/ui | grep y; sed -n 1,5p LANE/ui/src/g.tsx",
		},
	})

	for _, c := range [][2]string{
		{"W=LANE; cd $W; ls ui 2>&1 | head", "ls LANE/ui | head"},
		{"cd LANE && ls ui 2>&1 | tail -4; ls app", "ls LANE/ui | tail -4; ls LANE/app"},
	} {
		cmd, want := strings.ReplaceAll(c[0], "LANE", lane), strings.ReplaceAll(c[1], "LANE", lane)

		d := judgeCall(cmd, "KEY", env)
		if d.Verdict != Deny || !strings.Contains(d.Reason, "Rerun without `2>&1`: `"+want+"`") {
			t.Errorf("%q: %+v, want rerun %q", cmd, d, want)
		}
	}

	wantRerun(t, &env, lane, append(rootSubdirForms(), [][2]string{
		{
			"cd LANE; grep -rn Foo --include=*.go . | grep -v _test",
			"grep -rn Foo '--include=*.go' LANE | grep -v _test",
		},
		{
			`cd LANE && grep -rn -i "testoverlap" --include=*.go --include=*.yml --include=*.md . | head -40; grep -rn "proposedLocalDir" --include=*.go . | head`,
			"grep -rn -i testoverlap '--include=*.go' '--include=*.yml' '--include=*.md' LANE | head -40; grep -rn proposedLocalDir '--include=*.go' LANE | head",
		},
		{"cd LANE && grep -rn x --exclude=*_test.go .", "grep -rn x '--exclude=*_test.go' LANE"},
	}...))
}

// rootDirs makes the root subdirectories the cd forms read.
func rootDirs(t *testing.T, root string) {
	t.Helper()

	for _, d := range []string{"ui/src", "docs/ui", "app/internal/tracker", "local", ".run", ".git"} {
		if err := os.MkdirAll(filepath.Join(root, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	if err := os.WriteFile(filepath.Join(root, "config.yml"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
}

// rootSubdirForms are chains that cd into a root subdirectory, each with its rerun.
func rootSubdirForms() [][2]string {
	return [][2]string{
		{
			"cd ROOT/ui/src && grep -rn useHero . | grep -v test; sed -n 1,20p app/hero.tsx",
			"grep -rn useHero ROOT/ui/src | grep -v test; sed -n 1,20p ROOT/ui/src/app/hero.tsx",
		},
		{
			"cd ROOT/app/internal/tracker; grep -n Foo a.go | head; grep -rn Bar . | head",
			"grep -n Foo ROOT/app/internal/tracker/a.go | head; grep -rn Bar ROOT/app/internal/tracker | head",
		},
		{
			`cd ROOT/docs/ui; grep -nEi "panel|page" design.md ux.md | head`,
			"grep -nEi 'panel|page' ROOT/docs/ui/design.md ROOT/docs/ui/ux.md | head",
		},
		{"cd ROOT/ui && cat src/*.ts | head -5; ls src; wc -l index.html", "cat ROOT/ui/src/*.ts | head -5; ls ROOT/ui/src; wc -l ROOT/ui/index.html"},
	}
}

func wantRerun(t *testing.T, env *Env, lane string, cases [][2]string) {
	t.Helper()

	r := strings.NewReplacer("LANE", lane, "ROOT", env.Root)

	for _, c := range cases {
		cmd, want := r.Replace(c[0]), r.Replace(c[1])

		if d := judgeCall(cmd, "KEY", *env); d.Verdict != Deny || !strings.Contains(d.Reason, "Rerun: `"+want+"`") {
			t.Errorf("%q: %+v, want rerun %q", cmd, d, want)
		}
	}
}

func TestCdRerunFormsRootSubdirNoLane(t *testing.T) {
	t.Parallel()

	env, lane := laneEnv(t)
	rootDirs(t, env.Root)

	env.StepLane = ""

	wantRerun(t, &env, lane, rootSubdirForms())
}

func TestCdRerunFormsHint(t *testing.T) {
	t.Parallel()

	env, lane := laneEnv(t)

	for _, c := range [][2]string{
		{"cd LANE && npm --prefix ui run test -- f 2>&1 | tail -40", "Rerun without `2>&1`: `npm --prefix LANE/ui run test -- f | tail -40`"},
		{
			"cd LANE/ui/src; npm --prefix .. run test -- x 2>&1 | grep -B2 -A12 x | head",
			"Rerun without `2>&1`: `npm --prefix LANE/ui run test -- x | grep -B2 -A12 x | head`",
		},
		{
			`cd LANE/app 2>/dev/null; gofmt -l LANE/app/x.go; go -C LANE/app tool tygo generate --config tygo.yaml; npm --prefix LANE/ui run typecheck 2>&1 | grep "error TS"`,
			"Rerun without `2>&1`: `gofmt -l LANE/app/x.go; go -C LANE/app tool tygo generate --config tygo.yaml; npm --prefix LANE/ui run typecheck | grep 'error TS'`",
		},
		{"cd LANE && git grep foo -- ':!vendor' 2>&1", "Rerun without `2>&1`: `git -C LANE grep foo -- ':!vendor'`"},
		{"cd LANE/ui && cat src/x.tsx | diff src/y.tsx -", "Rerun: `cat LANE/ui/src/x.tsx | diff LANE/ui/src/y.tsx -`"},
		{
			"cd LANE && npm --prefix ui run test -- f 2>&1 | tail -4; git log -1",
			"Rerun without `2>&1`: `npm --prefix LANE/ui run test -- f | tail -4; git -C LANE log -1`",
		},
		{
			"cd LANE/app/internal/cli && grep -n x a.go >/dev/null; grep -n y b.go | head",
			"Rerun without `>/dev/null`: `grep -n x LANE/app/internal/cli/a.go; grep -n y LANE/app/internal/cli/b.go | head`",
		},
		{"cd LANE && grep -n x a.go > /dev/null", "Rerun without `>/dev/null`: `grep -n x LANE/a.go`"},
		{"cd LANE && grep -n x a.go 1>/dev/null", "Rerun without `>/dev/null`: `grep -n x LANE/a.go`"},
		{"cd LANE && grep -n x a.go &>/dev/null", "Rerun without `>/dev/null`: `grep -n x LANE/a.go`"},
		{"cd LANE && grep -n x a.go >/dev/null 2>&1", "Rerun without `2>&1` and `>/dev/null`: `grep -n x LANE/a.go`"},
	} {
		cmd, want := strings.ReplaceAll(c[0], "LANE", lane), strings.ReplaceAll(c[1], "LANE", lane)

		d := judgeCall(cmd, "KEY", env)
		if d.Verdict != Deny || !strings.Contains(d.Reason, want) {
			t.Errorf("%q: %+v, want %q", cmd, d, want)
		}

		rerun := want[strings.Index(want, ": `")+3 : len(want)-1]
		if r := judgeCall(rerun, "KEY", env); r.Verdict == Deny {
			t.Errorf("rerun %q of %q: %+v", rerun, cmd, r)
		}
	}
}

func TestCdRerunNoneForCwdBinary(t *testing.T) {
	t.Parallel()

	env, lane := laneEnv(t)

	cmd := "cd " + lane + "/ui && node_modules/.bin/vitest run src/x.test.ts | tail -5"
	if d := judgeCall(cmd, "KEY", env); d.Verdict != Deny || strings.Contains(d.Reason, "Rerun:") {
		t.Errorf("%q: %+v, want a denial without Rerun", cmd, d)
	}
}

func TestCdRefusalPrettierNamesFormatCheck(t *testing.T) {
	t.Parallel()

	env, lane := laneEnv(t)
	noLane := env
	noLane.StepLane = ""

	for _, cmd := range []string{
		"cd LANE/ui && node_modules/.bin/prettier src/x.tsx | diff src/x.tsx -",
		"cd LANE/ui && node node_modules/prettier/bin/prettier.cjs src/x.tsx | diff src/x.tsx -",
		"cd LANE/ui && node_modules/.bin/prettier --check src/x.tsx",
	} {
		cmd = strings.ReplaceAll(cmd, "LANE", lane)

		for _, c := range []struct {
			env Env
			ui  string
		}{{env, lane + "/ui"}, {noLane, "W/ui"}} {
			npm := "npm --prefix " + c.ui + " run format:check"

			d := judgeCall(cmd, "KEY", c.env)
			if d.Verdict != Deny || strings.Contains(d.Reason, "Rerun") ||
				!strings.Contains(d.Reason, "Prettier resolves its plugin from the cwd: run `"+npm+"`") {
				t.Errorf("%q: %+v, want %q", cmd, d, npm)
			}
		}

		npm := "npm --prefix " + lane + "/ui run format:check"
		if d := judgeCall(npm, "KEY", env); d.Verdict == Deny {
			t.Errorf("%q: %+v", npm, d)
		}
	}
}

func TestEvaluateProtectedScript(t *testing.T) {
	t.Parallel()

	env := testEnv(t)
	env.Cwd = filepath.Join(env.Repos, "gitlab", "acme", "pictures", ".claude", "worktrees", "b")

	for _, cmd := range []string{
		`python3 -I -c "print(open('CLAUDE.md').read())"`,
		`python3 -I -c "import json; json.load(open('.claude/settings.json'))"`,
	} {
		if d := Evaluate(cmd, env); d.Verdict != Deny || d.Reason != scriptProtectMsg {
			t.Errorf("%q: %+v, want scriptProtectMsg", cmd, d)
		}
	}

	grep := `grep -nP '[\x{0400}-\x{04FF}]' CLAUDE.md`

	if !strings.Contains(scriptProtectMsg, proposeCmd) {
		t.Errorf("scriptProtectMsg lacks %q", proposeCmd)
	}

	wantAllowed(t, &env, grep, "git show HEAD:CLAUDE.md", "git show HEAD:.claude/settings.json")
}

func TestCdRerunFormsDenied(t *testing.T) {
	t.Parallel()

	env, lane := laneEnv(t)

	for _, cmd := range []string{
		`cd LANE && grep -n x a.go | awk '{print > "f"}'`, `cd LANE && grep -n x a.go | awk '{system("rm x")}'`,
		`cd LANE && grep -n x a.go | awk '{print | "sh"}'`, "cd LANE && grep -n x a.go | awk -f p.awk",
		"cd LANE && grep -n x a.go 2>&1 > out", "cd LANE; grep -n x a.go 2>/dev/null > out", "cd LANE && grep x a.go >> out",
		"cd LANE; grep x a.go > /dev/null > out", "cd LANE && grep '>/dev/null' a.go > out",
		`cd LANE && grep "$(pwd)" a.go`, `cd LANE && grep "$X" a.go`, "cd LANE && grep x a.go || echo $X",
		"cd LANE && grep x a.go || rm x", `cd LANE && grep '2>&1' a.go 2>&1`,
		"W=LANE; cd $W; echo x > f", "W=LANE; cd $W; grep x a.go > out", `W=$(pwd); cd $W; ls`, "cd LANE; grep x a.go; cd /tmp; rm y",
		"cd LANE; grep x a.go; cd -; ls", "cd /tmp; sed -n 1,5p a.go", "cd /tmp; sed -n 1,5p /etc/hosts", "cd LANE && ls ui 2>&1; ls app", "cd LANE; ls; cd app; ls", "cd LANE; git log -1; cd app; grep -n x f.go",
	} {
		cmd = strings.ReplaceAll(cmd, "LANE", lane)

		if d := judgeCall(cmd, "KEY", env); d.Verdict != Deny {
			t.Errorf("%q: %+v", cmd, d)
		}
	}

	rootDirs(t, env.Root)

	if err := os.Symlink("/etc", filepath.Join(env.Root, "ui", "out")); err != nil {
		t.Fatal(err)
	}

	noLane := env
	noLane.StepLane = ""
	r := strings.NewReplacer("LANE", filepath.Join(env.Root, "_work", "_steward", "lanes", "i2"), "ROOT", env.Root)

	for _, cmd := range []string{
		"cd ROOT/ui && rm x", "cd ROOT/ui && grep x a.ts > out", "cd ROOT/ui && ls $(pwd)",
		`cd ROOT/ui && grep "$(pwd)" a.ts`, "cd ROOT/ui && ls src; sed -i s/a/b/ a.ts",
		"cd ROOT/ui && ls src; cat /etc/hosts", "cd ROOT/ui && ls src; cat /etc/*.conf",
		"cd ROOT/ui && ls src; cat ../../x", "cd ROOT/ui && ls src; cat ../*.go", "cd ROOT/ui/../.. && ls",
		"cd ROOT/ui && ls src; cat out/hosts", "cd ROOT/ui && ls src; cat out/*", "cd ROOT/ui/out && ls",
		"cd ROOT/ui && ls src; cat ROOT/_work/KEY/task.md", "cd ROOT/ui && ls src; cat ROOT/*/KEY/task.md",
		"cd ROOT/_work/KEY && ls", "cd LANE && ls", "cd ROOT/ui && ls src 2>&1; ls src",
		"cd ROOT/ui && ls src; cat ROOT/config.yml", "cd ROOT/ui && ls src; cat ROOT/.run/patrol.json",
		"cd ROOT/ui && ls src; cat ROOT/.git/config", "cd ROOT/local && ls", "cd ROOT/.run && ls", "cd ROOT/.git && ls", "cd ROOT/ui && ls src; cat ROOT/local/*",
	} {
		cmd = r.Replace(cmd)

		for _, e := range []Env{env, noLane} {
			if d := judgeCall(cmd, "KEY", e); d.Verdict != Deny {
				t.Errorf("%q, lane %q: %+v", cmd, e.StepLane, d)
			}
		}
	}
}

func TestCdRefusalNamesCause(t *testing.T) {
	t.Parallel()

	env := testEnv(t)
	env.RootStep = true
	lane := filepath.Join(env.Root, "_work", "issues", "lanes", "i1")
	env.Scope = func(p string) bool { return within(p, lane) }
	env.ScopeMsg = coderBashMsg
	env.StepLane = lane

	for _, cmd := range []string{
		"cd " + lane + "/app && go build ./... && go vet ./internal/...",
		"cd _work/issues/lanes/i1/app && go build ./... && go vet ./internal/...",
	} {
		d := Evaluate(cmd, env)
		if d.Verdict != Deny || !strings.Contains(d.Reason, "cwd stays") || strings.Contains(d.Reason, coderScope) {
			t.Errorf("%q: verdict %q, reason %q", cmd, d.Verdict, d.Reason)
		}
	}

	d := Evaluate("go -C app build ./internal/...", env)
	if d.Verdict != Deny || !strings.Contains(d.Reason, "cwd stays") || !strings.Contains(d.Reason, "Rerun: `go -C "+lane+"/app build ./internal/...`") {
		t.Errorf("go -C: verdict %q, reason %q", d.Verdict, d.Reason)
	}
}

func TestCdRefusalKeepsScopeText(t *testing.T) {
	t.Parallel()

	env := testEnv(t)
	env.RootStep = true
	lane := filepath.Join(env.Root, "_work", "issues", "lanes", "i1")
	env.Scope = func(p string) bool { return within(p, lane) }
	env.ScopeMsg = coderBashMsg
	env.StepLane = lane

	for _, cmd := range []string{
		"echo x > " + filepath.Join(env.Root, "app", "x.go"),
		"cd " + lane + " && echo x > " + filepath.Join(env.Root, "app", "x.go"),
		"cd " + env.Root + "/app && echo x > y.go",
		"go -C " + lane + "/app build -o=" + filepath.Join(env.Root, "x") + " .",
		"cd " + lane + " && go build -o " + filepath.Join(env.Root, "x") + " .",
	} {
		if d := Evaluate(cmd, env); d.Verdict != Deny || !strings.Contains(d.Reason, coderScope) {
			t.Errorf("%q outside lane: verdict %q, reason %q", cmd, d.Verdict, d.Reason)
		}
	}

	cmd := "cd " + lane + " && echo x > " + filepath.Join(env.Repos, "pictures", "Makefile")
	if d := Evaluate(cmd, env); d.Verdict != Deny || d.Reason != protectMsg {
		t.Errorf("%q: verdict %q, reason %q", cmd, d.Verdict, d.Reason)
	}
}
