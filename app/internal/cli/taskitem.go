package cli

import (
	"fmt"
	"strings"

	"patrol/internal/card"
	"patrol/internal/taskitem"
)

// TaskItemCmd is `task item`: a task's Next checklist.
type TaskItemCmd struct {
	Add  TaskItemAdd   `cmd:"" write:"" help:"files an open Next item; a rollout item names the deploy patrol checks and closes itself once it passes"`
	Done TaskItemClose `cmd:"" write:"" help:"closes a Next item as done"`
	Drop TaskItemDrop  `cmd:"" write:"" help:"closes a Next item as dropped: it no longer applies"`
	List TaskItemList  `cmd:"" help:"prints the task's Next items: id, kind, state and text"`
}

// TaskItemAdd is `task item add`.
type TaskItemAdd struct {
	Key     TaskKey  `arg:"" help:"task key"`
	Rollout []string `help:"files a rollout Next item: ENV,SERVICE or ENV,SERVICE,PART (the part is a branch without the KEY- prefix); the text is its signals" placeholder:"ENV,SERVICE[,PART]"`

	AfterPart []int64 `help:"a part id the item waits for: done is refused until it is merged or closed; repeatable" placeholder:"ID"`
	AfterItem []int64 `help:"a Next item id the item waits for: done is refused while it is open; repeatable" placeholder:"ID"`

	Message
}

// Run prints the new item's id.
func (c *TaskItemAdd) Run(k *Ctx) error {
	if len(c.Text) > 1 {
		return fmt.Errorf("%w: TEXT is one argument, the shell may have cut an unquoted text at # or a newline: "+
			"quote it, or write it to a file under _work/ and pass -f FILE", errUsage)
	}

	a, err := k.App()
	if err != nil {
		return err
	}

	text, err := c.required(a.Paths.Work)
	if err != nil {
		return err
	}

	it := taskitem.Item{Kind: taskitem.KindPlain, Text: strings.Join(strings.Fields(text), " "),
		AfterParts: c.AfterPart, AfterItems: c.AfterItem}

	if c.Rollout != nil {
		if len(c.Rollout) < 2 || len(c.Rollout) > 3 {
			return fmt.Errorf("%w: --rollout ENV,SERVICE[,PART]", errUsage)
		}

		it.Kind, it.Env, it.Service = taskitem.KindRollout, c.Rollout[0], c.Rollout[1]
		it.Part = strings.Join(c.Rollout[2:], "")
	}

	id, err := a.Tasks.AddItem(k.Context, string(c.Key), &it)
	if err != nil {
		return err
	}

	fmt.Println(id)

	return nil
}

// TaskItemClose is `task item done|drop`; the command name says the state.
type TaskItemClose struct {
	Key TaskKey `arg:"" help:"task key"`
	ID  int64   `arg:"" help:"Next item id, as task item list prints it"`
	Why string  `short:"m" help:"why it is closed"`
}

// Run closes the item as done.
func (c *TaskItemClose) Run(k *Ctx) error {
	return c.close(k, taskitem.StateDone)
}

func (c *TaskItemClose) close(k *Ctx, state string) error {
	a, err := k.App()
	if err != nil {
		return err
	}

	return a.Tasks.CloseItem(k.Context, string(c.Key), c.ID, state, taskitem.ByPlanner, c.Why)
}

// TaskItemDrop is `task item drop`.
type TaskItemDrop struct{ TaskItemClose }

// Run closes the item as dropped.
func (c *TaskItemDrop) Run(k *Ctx) error {
	return c.close(k, taskitem.StateDropped)
}

// TaskItemList is `task item list`.
type TaskItemList struct {
	Key TaskKey `arg:"" help:"task key"`
}

// Run prints one line per item.
func (c *TaskItemList) Run(k *Ctx) error {
	a, err := k.App()
	if err != nil {
		return err
	}

	items, err := a.Tasks.Items(k.Context, string(c.Key))
	if err != nil {
		return err
	}

	for i := range items {
		it := &items[i]

		fmt.Println(itemLine(it))
	}

	return nil
}

// itemLine is `#ID kind state text`, with who closed a closed item.
func itemLine(it *taskitem.Item) string {
	state := it.State
	if it.State != taskitem.StateOpen {
		state += " by " + it.ClosedBy
	}

	return fmt.Sprintf("#%d %s %s %s", it.ID, it.Kind, state, card.ItemLine(it))
}
