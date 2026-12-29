package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"patrol/internal/config"
	"patrol/internal/confine/confinetest"
	"patrol/internal/gate"
	"patrol/internal/remote"
	"patrol/internal/sandboxset"
	"patrol/internal/session"
)

// inSession is read before TestMain unsets the variable.
var inSession = os.Getenv(session.Env) != ""

// judgeArgs has this test binary judge the calls on its stdin from its working directory, as a patrol build does.
var judgeArgs = []string{"audit", "judge"}

// A build of worktree code judges in the sandbox as it does outside, the LAN name included, and never reads the key.
func TestConfinedJudgeAgrees(t *testing.T) {
	t.Parallel()

	root, _ := judgeRoot(t)
	lan := lanDirOf(filepath.Join(root, sandboxset.TasksDir))

	if _, err := remote.LANMake(lan, "lan-mac.local", time.Now()); err != nil {
		t.Fatal(err)
	}

	bin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}

	lane := filepath.Join(root, "_work", "issues", "lanes", "i1")
	env := &gate.Snapshot{Cwd: lane, ChatTree: lane, Lane: lane}

	in, err := json.Marshal([]gate.Call{
		{ID: 1, Session: "chat-agent-coder", Command: "git status", Env: env},
		{ID: 2, Session: "chat-agent-coder", Command: "git push", Env: env},
		{ID: 3, Session: "chat-agent-coder", Command: "curl https://lan-mac.local/patrol", Env: env},
	})
	if err != nil {
		t.Fatal(err)
	}

	judge := func(from config.Origin) []gate.Verdict {
		t.Helper()

		out, rerr := config.RunBuild(t.Context(), bin, root, from, in, judgeArgs...)
		if rerr != nil {
			t.Fatal(rerr)
		}

		var got []gate.Verdict
		if uerr := json.Unmarshal(out, &got); uerr != nil {
			t.Fatalf("%v: %s", uerr, out)
		}

		return got
	}

	own := judge(config.Own())
	if len(own) != 3 || own[0].Verdict == gate.Deny || own[1].Verdict != gate.Deny || own[2].Verdict != gate.Deny || own[2].Reason != gate.WebMsg {
		t.Fatalf("own verdicts %+v", own)
	}

	confinetest.Need(t, inSession)

	box, err := sandboxset.Box(root, nil)
	if err != nil {
		t.Fatal(err)
	}

	from := config.Worktree(box, remote.LANLeaf(lan))
	if got := judge(from); !reflect.DeepEqual(got, own) {
		t.Errorf("confined %+v, own %+v", got, own)
	}

	for name, read := range map[string]bool{"leaf.pem": true, "leaf.key": false} {
		path := filepath.Join(lan, name)
		if _, err := os.Stat(path); err != nil {
			t.Fatal(err)
		}

		if _, err := config.RunBuild(t.Context(), "/bin/cat", root, from, nil, path); (err == nil) != read {
			t.Errorf("%s: %v, want it read %t", name, err, read)
		}
	}
}
