package gate

import (
	"reflect"
	"testing"
)

func TestGroupRefusals(t *testing.T) {
	t.Parallel()

	const (
		cwd  = "patrol policy: the cwd stays /r"
		show = " `scripts/patrol issue show` takes several IDs in one call."
	)

	got := GroupRefusals([]Call{
		{ID: 9, Session: "item:3:coder:1", Reason: cwd + ". Rerun: `git -C /w log`" + guide},
		{ID: 2, Session: "item:4:coder:7", Reason: cwd + guide},
		{ID: 5, Session: "item:4:coder:7", Reason: cwd + ". Rerun without `2>&1`: `ls /w`" + guide},
		{ID: 8, Session: "item:4:reviewer:1", Reason: cwd + guide},
		{ID: 7, Session: "NOTASK-x", Reason: plainMsg + " The cwd already is /r: drop the cd."},
		{ID: 6, Session: "NOTASK-x", Reason: plainMsg + " Run `cd /r` as its own call first." + show},
		{ID: 4, Session: "area:mechanic:3", Reason: "other"},
		{ID: 3, Session: "ask:mechanic:3", Reason: "other" + guide},
		{ID: 1, Session: "someone", Reason: "other"},
	})

	want := []RefusalGroup{
		{Role: "coder", Reason: "the cwd stays /r", IDs: []int64{2, 5, 9}},
		{Role: "mechanic", Reason: "other", IDs: []int64{3, 4}},
		{Role: "planner", Reason: plainMsg, IDs: []int64{6, 7}},
		{Role: "-", Reason: "other", IDs: []int64{1}},
		{Role: "reviewer", Reason: "the cwd stays /r", IDs: []int64{8}},
	}

	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v\nwant %+v", got, want)
	}
}
