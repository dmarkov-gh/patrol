package tracker

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

// ApproveUser is the By of an approval the user gives.
const ApproveUser = "user"

// ApprovalGiven is the Answer of an approval that lets the work go on.
const ApprovalGiven = "approve"

// Approval is a point of an issue's flow, after its groom or before a step, where By approves the work so far before
// it goes on: the user or an agent. Asked is the step, named Step, whose work the open or answered ask Ask covers.
type Approval struct {
	Bind   string `json:"bind"`
	By     string `json:"by"`
	Asked  int64  `json:"asked,omitempty"`
	Step   string `json:"step,omitempty"`
	Ask    int64  `json:"ask,omitempty"`
	Tree   string `json:"tree,omitempty"` // the change hash a before:land one was asked on
	Open   bool   `json:"open,omitempty"`
	Answer string `json:"answer,omitempty"` // approve, rework, wontfix or moved; "" while open
	Handed bool   `json:"handed,omitempty"` // By's check sent it to the user, whose ask Ask is
}

// Wait is the wait line of an item the approval holds.
func (a *Approval) Wait() string {
	return fmt.Sprintf("waits for %s's approval %s", a.By, strings.Replace(a.Bind, ":", " ", 1))
}

// ApprovalBinds are the binds an approval takes.
func ApprovalBinds() []string {
	out := []string{BindAfterGroom}

	for _, s := range BindSteps() {
		out = append(out, BindBefore+s)
	}

	return append(out, BindBeforeLand)
}

// ParseApproval reads `BIND:BY`, as `after:groom:user` or `before:code:guard`.
func ParseApproval(s string) (Approval, error) {
	bind, by, _ := strings.CutLast(s, ":")
	a := Approval{Bind: bind, By: by}

	if !slices.Contains(ApprovalBinds(), a.Bind) || a.By == "" {
		return Approval{}, invalid("approval %q is BIND:BY, BIND one of %s", s, strings.Join(ApprovalBinds(), ", "))
	}

	return a, nil
}

// ParseApprovals reads each `BIND:BY`.
func ParseApprovals(list []string) ([]Approval, error) {
	out := make([]Approval, 0, len(list))

	for _, s := range list {
		a, err := ParseApproval(s)
		if err != nil {
			return nil, err
		}

		out = append(out, a)
	}

	return out, nil
}

// String is the approval as ParseApproval reads it.
func (a *Approval) String() string { return a.Bind + ":" + a.By }

// Approving is the approval of the issue at bind, nil for none.
func (i *Item) Approving(bind string) *Approval {
	k := slices.IndexFunc(i.Approvals, func(a Approval) bool { return a.Bind == bind })
	if k < 0 {
		return nil
	}

	return &i.Approvals[k]
}

// ApprovalAsking is the open approval of the issue that waits on ask, nil for none.
func (i *Item) ApprovalAsking(ask int64) *Approval {
	k := slices.IndexFunc(i.Approvals, func(a Approval) bool { return a.Open && a.Ask == ask })
	if k < 0 {
		return nil
	}

	return &i.Approvals[k]
}

// AddApprovals adds the approvals the issue lacks; a bind it has keeps its own.
func (s *Store) AddApprovals(ctx context.Context, id int64, add []Approval) error {
	if len(add) == 0 {
		return nil
	}

	return s.change(ctx, func(t *txn) error { return t.addApprovals(ctx, id, add) })
}

func (t *txn) addApprovals(ctx context.Context, id int64, add []Approval) error {
	list, err := t.approvals(ctx, id)
	if err != nil {
		return err
	}

	for _, a := range add {
		if !slices.ContainsFunc(list, func(o Approval) bool { return o.Bind == a.Bind }) {
			list = append(list, Approval{Bind: a.Bind, By: a.By})
		}
	}

	return t.setApprovals(ctx, id, list)
}

// OpenApproval records that ask, at bind, covers the work of the step asked named step, on tree when the bind holds one.
func (s *Store) OpenApproval(ctx context.Context, id int64, bind string, asked int64, step string, ask int64, tree string) error {
	return s.editApproval(ctx, id, bind, func(a *Approval) {
		a.Asked, a.Step, a.Ask, a.Tree, a.Open, a.Answer, a.Handed = asked, step, ask, tree, true, "", false
	})
}

// CloseApproval records the answer to the approval at bind.
func (s *Store) CloseApproval(ctx context.Context, id int64, bind, answer string) error {
	return s.editApproval(ctx, id, bind, func(a *Approval) { a.Open, a.Answer = false, answer })
}

// MoveApproval hands the open approval at bind to the user's ask; 0 leaves it unasked, to be asked again.
func (s *Store) MoveApproval(ctx context.Context, id int64, bind string, ask int64) error {
	return s.editApproval(ctx, id, bind, func(a *Approval) {
		a.Ask, a.Handed = ask, ask != 0
		if ask == 0 {
			a.Asked, a.Step, a.Tree, a.Open = 0, "", "", false
		}
	})
}

func (s *Store) editApproval(ctx context.Context, id int64, bind string, edit func(*Approval)) error {
	return s.change(ctx, func(t *txn) error {
		list, err := t.approvals(ctx, id)
		if err != nil {
			return err
		}

		k := slices.IndexFunc(list, func(a Approval) bool { return a.Bind == bind })
		if k < 0 {
			return invalid("no approval %s on #%d", bind, id)
		}

		edit(&list[k])

		return t.setApprovals(ctx, id, list)
	})
}

func (t *txn) approvals(ctx context.Context, id int64) ([]Approval, error) {
	var raw string
	if err := t.QueryRowContext(ctx, `SELECT approvals FROM item WHERE id = ?`, id).Scan(&raw); err != nil {
		return nil, fmt.Errorf("item %d approvals: %w", id, err)
	}

	var list []Approval
	if err := json.Unmarshal([]byte(raw), &list); err != nil {
		return nil, fmt.Errorf("item %d approvals: %w", id, err)
	}

	return list, nil
}

func (t *txn) setApprovals(ctx context.Context, id int64, list []Approval) error {
	raw, err := json.Marshal(append([]Approval{}, list...))
	if err != nil {
		return fmt.Errorf("item %d approvals: %w", id, err)
	}

	if _, err = t.ExecContext(ctx, `UPDATE item SET approvals = ?, updated = ? WHERE id = ?`, string(raw), t.at, id); err != nil {
		return fmt.Errorf("item %d approvals: %w", id, err)
	}

	return t.touch(ctx, id)
}
