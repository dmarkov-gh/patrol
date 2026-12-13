package cli

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/alecthomas/kong"

	"patrol/internal/app"
	"patrol/internal/journal"
)

const (
	userActor   = "user"
	outcomeOK   = "ok"
	maxArgRunes = 500
)

// journalCLI records a command marked `write` as `act.PATH` with its outcome; a failure to record is one line on stderr
// and changes neither the command's error nor its exit code.
func journalCLI(c *Ctx, kctx *kong.Context, session string, args []string, runErr error) {
	n := kctx.Selected()
	if n == nil || n.Tag == nil || !n.Tag.Has("write") {
		return
	}

	path := nodePath(n)
	kind := "act." + strings.ReplaceAll(path, " ", ".")
	task, item := actTarget(n)

	if err := recordCLI(c, kind, path, session, task, item, args, runErr); err != nil {
		fmt.Fprintf(os.Stderr, "patrol: journal %s: %v\n", kind, err)
	}
}

// actTarget reads the task key and the item id a command's positionals name: the first set TaskKey, and the first set
// IssueID called `id` (`ask`, `dep` and `into` name other items).
func actTarget(n *kong.Node) (task string, item int64) {
	for _, p := range n.Positional {
		switch v := p.Target.Interface().(type) {
		case TaskKey:
			if task == "" {
				task = string(v)
			}
		case IssueID:
			if item == 0 && p.Name == "id" {
				item = int64(v)
			}
		}
	}

	return task, item
}

func recordCLI(c *Ctx, kind, path, session, task string, item int64, args []string, runErr error) error {
	if c.app != nil {
		return recordAct(c.Context, c.app.Base, kind, path, session, task, item, args, runErr)
	}

	cfg, err := c.Parser()
	if err != nil {
		return err
	}

	base, err := app.OpenBase(c.Root, cfg)
	if err != nil {
		return err
	}

	defer base.Close()

	return recordAct(c.Context, base, kind, path, session, task, item, args, runErr)
}

func recordAct(ctx context.Context, b *app.Base, kind, path, session, task string, item int64, args []string, runErr error) error {
	actor, sess := userActor, ""
	if session != "" {
		actor, sess = journal.By(session)
	}

	outcome := outcomeOK
	if runErr != nil {
		outcome = runErr.Error()
	}

	line := strings.Join(args, " ")
	if r := []rune(line); len(r) > maxArgRunes {
		line = string(r[:maxArgRunes])
	}

	payload := map[string]string{"args": line, "outcome": outcome}

	switch {
	case task != "":
		payload["target"] = "task:" + task
	case item != 0:
		payload["target"] = "item:" + strconv.FormatInt(item, 10)
	}

	e := &journal.Event{Kind: kind, Actor: actor, Session: sess, Task: task, Item: item, Text: path,
		Payload: journal.JSON(payload)}

	_, err := journal.Record(context.WithoutCancel(ctx), b.DB, e)

	return err
}
