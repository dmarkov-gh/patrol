package patrol

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"patrol/internal/area"
	"patrol/internal/bus"
	"patrol/internal/contract"
	"patrol/internal/dispatch"
	"patrol/internal/issueflow"
	"patrol/internal/tracker"
)

// ShipPart is the part's Ship form. A text or a fix finding reworks the part with both as the coder's brief, else the
// part ships with the user's edits of the MR texts and, with draft, keeps the MR in draft; a finding picked neither
// way is accepted.
func (d desk) ShipPart(
	ctx context.Context, id int64, reviewers []string, draft bool, text string, fix, accept []int, mr tracker.MRText,
	images, docs []tracker.Blob,
) error {
	if err := tracker.CheckUploads(images, docs); err != nil {
		return err
	}

	asks, err := d.p.tracker.Asks(ctx, id)
	if err != nil {
		return err
	}

	ask, ship, ok := openAsk(asks, tracker.ActShip)
	if !ok {
		return fmt.Errorf("#%d has no open ask to %s", id, tracker.ActShip)
	}

	fixed, accepted, err := pickFindings(ask.Findings, fix, accept)
	if err != nil {
		return err
	}

	text = strings.TrimSpace(text)

	if text != "" || len(fixed) > 0 {
		return d.p.after(d.rework(ctx, &ask, reworkText(text, fixed), fixed, accepted, uploads(images, docs)), dispatch.JobItemSteps)
	}

	if len(images)+len(docs) > 0 {
		return fmt.Errorf("#%d: files go with a comment", id)
	}

	if rerr := d.p.refuseAmended(ctx, id, tracker.ActShip); rerr != nil {
		return rerr
	}

	if eerr := d.editMRText(ctx, id, mr); eerr != nil {
		return eerr
	}

	serr := d.p.tracker.SetExtra(ctx, id, tracker.AuthorUser, func(x *tracker.Extra) { x.KeepDraft = draft })
	if serr != nil {
		return serr
	}

	names := make([]string, 0, len(reviewers))
	for _, name := range reviewers {
		if name = strings.TrimSpace(name); name != "" {
			names = append(names, name)
		}
	}

	_, err = d.p.tracker.AnswerPicked(ctx, ask.ID, ship.Key, tracker.ReviewerText(names), nil, accepted)

	return d.p.after(err, dispatch.JobItemSteps)
}

// AnswerPicked reworks an issue's Land ask with the findings picked fix; a finding picked neither way is accepted.
func (d desk) AnswerPicked(
	ctx context.Context, ask int64, key, text string, fix, accept []int, images, docs []tracker.Blob,
) error {
	if err := tracker.CheckUploads(images, docs); err != nil {
		return err
	}

	if err := d.p.mayAnswer(ctx, ask, key); err != nil {
		return err
	}

	id, err := d.p.tracker.AskItem(ctx, ask)
	if err != nil {
		return err
	}

	asks, err := d.p.tracker.Asks(ctx, id)
	if err != nil {
		return err
	}

	k := slices.IndexFunc(asks, func(a tracker.Ask) bool { return a.ID == ask && a.Answered == 0 })
	if k < 0 {
		return fmt.Errorf("ask %d is not open", ask)
	}

	open := asks[k]
	if _, opt, ok := openAsk(asks[k:k+1], tracker.ActReply); !ok || opt.Key != key {
		return fmt.Errorf("ask %d takes picks only with the option that sends it back", ask)
	}

	fixed, accepted, err := pickFindings(open.Findings, fix, accept)
	if err != nil {
		return err
	}

	err = d.rework(ctx, &open, reworkText(strings.TrimSpace(text), fixed), fixed, accepted, uploads(images, docs))

	d.p.stepExited()
	d.p.web.Push()

	return err
}

// rework answers the ask with its reply option, storing the uploads with the answer.
func (d desk) rework(
	ctx context.Context, ask *tracker.Ask, text string, fixed, accepted []contract.Finding, ups []bus.Upload,
) error {
	_, opt, ok := openAsk([]tracker.Ask{*ask}, tracker.ActReply)
	if !ok {
		return fmt.Errorf("ask %d has no option to send it back", ask.ID)
	}

	_, err := d.p.tracker.AnswerPicked(ctx, ask.ID, opt.Key, text, fixed, accepted,
		tracker.Files{Work: d.p.paths.Work, Ups: ups})

	return err
}

func (p *Patrol) answerAsk(ctx context.Context, arg string) error {
	head, text, _ := strings.Cut(arg, " -- ")

	idText, verdict, ok := strings.Cut(head, " ")

	id, err := strconv.ParseInt(idText, 10, 64)
	if err != nil || !ok {
		return fmt.Errorf("bad argument %q", arg)
	}

	ask, err := p.areaRuns().AskByID(ctx, id)
	if err != nil {
		return err
	}

	return p.answerStored(ctx, &ask, verdict, text)
}

// AnswerAskWord is `area answer`: an ask an approval waits on also takes approve, rework TEXT and wontfix TEXT.
func (p *Patrol) AnswerAskWord(ctx context.Context, id int64, word, text string) error {
	ask, err := p.areaRuns().AskByID(ctx, id)
	if err != nil {
		return err
	}

	verdict := map[string]string{
		issueflow.Approve: area.VerdictDone, issueflow.Rework: area.VerdictReply, issueflow.Wontfix: area.VerdictRefused,
	}[word]
	if verdict == "" {
		return p.answerStored(ctx, &ask, word, text)
	}

	approval := false

	if ask.Item != 0 {
		i, gerr := p.tracker.Get(ctx, ask.Item)
		if gerr != nil {
			return gerr
		}

		approval = i.ApprovalAsking(id) != nil
	}

	switch given := strings.TrimSpace(text) != ""; {
	case !approval:
		return fmt.Errorf("%w: no approval waits on ask %d: answer done, refused or reply TEXT", area.ErrAreas, id)
	case word == issueflow.Approve && given:
		return fmt.Errorf("%w: approve takes no text: rework TEXT sends it back", area.ErrAreas)
	case word != issueflow.Approve && !given:
		return fmt.Errorf("%w: %s needs a text: area answer %d %s TEXT", area.ErrAreas, word, id, word)
	}

	return p.answerStored(ctx, &ask, verdict, text)
}

// answerStored records the verdict on the ask; an issue's goes through the runner.
func (p *Patrol) answerStored(ctx context.Context, ask *area.StoredAsk, verdict, text string) error {
	answer := func(ctx context.Context) error { return p.areaRuns().Answer(ctx, ask.ID, verdict, text) }
	if ask.Item == 0 {
		return answer(ctx)
	}

	return p.runner.AnswerItemAsk(ctx, ask.Item, ask.ID, ask.Bind, verdict, strings.TrimSpace(text), answer)
}

// Answer records the user's option on an ask, with its uploads, and has the runner act on it now.
func (d desk) Answer(ctx context.Context, ask int64, key, text string, images, docs []tracker.Blob) error {
	if err := tracker.CheckUploads(images, docs); err != nil {
		return err
	}

	if err := d.p.mayAnswer(ctx, ask, key); err != nil {
		return err
	}

	_, err := d.p.tracker.Answer(ctx, ask, key, text, tracker.Files{Work: d.p.paths.Work, Ups: uploads(images, docs)})

	d.p.stepExited()
	d.p.web.Push()

	return err
}

// CommentIssue answers a waiting step ask, else the oldest ask asked now, else holds the issue for the steward.
func (d desk) CommentIssue(ctx context.Context, id int64, text string, images, docs []tracker.Blob, phone bool) (int64, error) {
	if err := tracker.CheckUploads(images, docs); err != nil {
		return 0, err
	}

	asks, err := d.p.tracker.Asks(ctx, id)
	if err != nil {
		return 0, err
	}

	if ask, key := replyOption(asks); ask != 0 {
		return 0, d.Answer(ctx, ask, key, text, images, docs)
	}

	if reply := strings.TrimSpace(text); reply != "" {
		ask, ok, derr := d.p.dueItemAsk(ctx, id)
		if derr != nil {
			return 0, derr
		}

		if ok {
			// The files go first: a failed write leaves the ask open.
			answer := func(ctx context.Context) error {
				owner := tracker.Owner{Ask: ask.ID}
				if aerr := d.p.tracker.Attach(ctx, d.p.paths.Work, id, owner, images, docs); aerr != nil {
					return aerr
				}

				return d.p.areaRuns().Answer(ctx, ask.ID, area.VerdictReply, reply)
			}
			err = d.p.runner.AnswerItemAsk(ctx, id, ask.ID, ask.Bind, area.VerdictReply, reply, answer)

			d.p.web.Push()

			return 0, err
		}
	}

	if strings.TrimSpace(text) == "" && len(images)+len(docs) > 0 {
		text = filesOnly
	}

	var cid int64
	if phone {
		cid, err = d.p.tracker.AddPhoneComment(ctx, id, text)
	} else {
		cid, err = d.p.tracker.AddComment(ctx, id, tracker.AuthorUser, text, 0)
	}

	if err == nil {
		err = d.p.tracker.Attach(ctx, d.p.paths.Work, id, tracker.Owner{Comment: cid}, images, docs)
	}

	d.p.web.Push()

	return cid, err
}

// dueItemAsk is the oldest open ask of the issue shown to the user; a check is its agent's and no ask.
func (p *Patrol) dueItemAsk(ctx context.Context, item int64) (tracker.StepAsk, bool, error) {
	asks, err := p.areaRuns().OpenAsksOfItem(ctx, item)
	if err != nil {
		return tracker.StepAsk{}, false, err
	}

	k := slices.IndexFunc(asks, func(a area.StoredAsk) bool { return !a.Held })
	if k < 0 {
		return tracker.StepAsk{}, false, nil
	}

	return tracker.StepAsk{ID: asks[k].ID, Bind: asks[k].Bind}, true, nil
}

// replyOption is the waiting ask and the key of its reply option; 0 when no ask waits or it has none.
func replyOption(asks []tracker.Ask) (ask int64, key string) {
	for k := range slices.Backward(asks) {
		if asks[k].Answered != 0 {
			continue
		}

		for _, o := range asks[k].Options {
			if o.Action == tracker.ActReply {
				return asks[k].ID, o.Key
			}
		}

		return 0, ""
	}

	return 0, ""
}

// AnswerTask stores the user's answer to the planner's open question and sends it to the planner, which gets it at once while it waits,
// else at its next start.
func (d desk) AnswerTask(ctx context.Context, key string, id int64, option, text string, images, docs []tracker.Blob) error {
	if !taskKey.MatchString(key) {
		return fmt.Errorf("bad key %q", key)
	}

	if err := tracker.CheckUploads(images, docs); err != nil {
		return err
	}

	return d.p.tasks.Answer(ctx, key, id, option, text, uploads(images, docs)...)
}

// tapAsk answers the item's open ask with the option of action, the user's tap.
func (p *Patrol) tapAsk(ctx context.Context, id int64, action, text string) error {
	if err := p.refuseAmended(ctx, id, action); err != nil {
		return err
	}

	asks, err := p.tracker.Asks(ctx, id)
	if err != nil {
		return err
	}

	for k := range slices.Backward(asks) {
		if asks[k].Answered != 0 {
			continue
		}

		for _, o := range asks[k].Options {
			if o.Action == action {
				_, err = p.tracker.Answer(ctx, asks[k].ID, o.Key, strings.TrimSpace(text))

				return err
			}
		}
	}

	return fmt.Errorf("#%d has no open ask to %s", id, action)
}

// openAsk is the newest unanswered ask holding an option of action, and that option.
func openAsk(asks []tracker.Ask, action string) (tracker.Ask, tracker.Option, bool) {
	for k := range slices.Backward(asks) {
		if asks[k].Answered != 0 {
			continue
		}

		if i := slices.IndexFunc(asks[k].Options, func(o tracker.Option) bool { return o.Action == action }); i >= 0 {
			return asks[k], asks[k].Options[i], true
		}
	}

	return tracker.Ask{}, tracker.Option{}, false
}

// pickFindings splits the findings by the picked indices, each in range and picked once; the rest are accepted. A
// routed one is neither and takes no pick.
func pickFindings(all []contract.Finding, fix, accept []int) (fixed, accepted []contract.Finding, err error) {
	seen := map[int]bool{}
	isFix := map[int]bool{}

	for _, picks := range [][]int{fix, accept} {
		for _, n := range picks {
			if n < 0 || n >= len(all) || seen[n] {
				return nil, nil, fmt.Errorf("finding %d: out of range or picked twice", n)
			}

			if all[n].Routed != "" {
				return nil, nil, fmt.Errorf("finding %d is routed to %s", n, all[n].Routed)
			}

			seen[n] = true
		}
	}

	for _, n := range fix {
		isFix[n] = true
	}

	for n := range all {
		switch f := all[n]; {
		case f.Routed != "":
		case isFix[n]:
			fixed = append(fixed, f)
		default:
			accepted = append(accepted, f)
		}
	}

	return fixed, accepted, nil
}

// commandIDKey is the ctx key of a page command's id.
type commandIDKey struct{}

// withCommandID is ctx carrying the id the page's command got, "" for none.
func withCommandID(ctx context.Context, id string) context.Context {
	if id == "" {
		return ctx
	}

	return context.WithValue(ctx, commandIDKey{}, id)
}

// commandID is the id of the page command ctx runs, "" for a line of the sidebar or the inbox.
func commandID(ctx context.Context) string {
	id, _ := ctx.Value(commandIDKey{}).(string)

	return id
}
