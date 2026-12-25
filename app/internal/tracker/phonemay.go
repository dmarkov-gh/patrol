package tracker

import (
	"context"
	"slices"
)

// PhoneError is why a phone may not answer an ask or an option, the one line it shows.
type PhoneError string

func (e PhoneError) Error() string { return string(e) }

// ErrPhoneMoved refuses a land whose change is no longer the one the phone showed.
const ErrPhoneMoved PhoneError = "The change moved after this screen loaded, so nothing landed."

const (
	errPhoneKind     PhoneError = "only an issue's question opens on the phone"
	errPhoneNoOption PhoneError = "the ask has no such option"
	errPhoneMac      PhoneError = "only on the Mac"
	errPhoneDrops    PhoneError = "only on the Mac, it closes the issue"
	errPhoneAccepts  PhoneError = "only on the Mac, it accepts the findings"
	errPhoneReloads  PhoneError = "only on the Mac, it restarts patrol"
)

// LandAsk says the options are a land question's.
func LandAsk(options []Option) bool {
	return slices.ContainsFunc(options, func(o Option) bool { return o.Action == ActLand })
}

// MockupAsk says the ask that follows step is a mockup's approval, not a question of the step.
func MockupAsk(step string, options []Option) bool {
	return step == StepMockup && slices.ContainsFunc(options, func(o Option) bool { return o.Action == ActApprove })
}

// PhoneMay is nil when a phone may answer the ask of an item of kind that follows step with the option key, else a
// PhoneError.
func PhoneMay(kind Kind, step string, options []Option, key string) error {
	if kind != KindIssue {
		return errPhoneKind
	}

	k := slices.IndexFunc(options, func(o Option) bool { return o.Key == key })
	if k < 0 {
		return errPhoneNoOption
	}

	o := &options[k]

	if LandAsk(options) {
		return phoneLand(options, o)
	}

	second := ActContinue
	if step == StepGroom || MockupAsk(step, options) {
		second = ActApprove
	}

	switch o.Action {
	case ActReply, second:
		return nil
	case ActDrop:
		return errPhoneDrops
	case ActAccept:
		return errPhoneAccepts
	}

	return errPhoneMac
}

// phoneLand passes the plain Land alone, and none when the land must reload patrol.
func phoneLand(options []Option, o *Option) error {
	switch {
	case o.Action != ActLand:
		return errPhoneMac
	case o.Switch || slices.ContainsFunc(options, func(x Option) bool { return x.Required }):
		return errPhoneReloads
	}

	return nil
}

// AnswerTree is Answer with a phone's Land, which holds only for the change hash tree the phone showed.
func (s *Store) AnswerTree(ctx context.Context, askID int64, key, tree string) (Option, error) {
	if tree == "" {
		return Option{}, invalid("a phone's land names no tree")
	}

	return s.answer(ctx, askID, &answerOf{by: AuthorUser, key: key, tree: tree})
}
