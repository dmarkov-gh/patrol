package web

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"patrol/internal/remote"
	"patrol/internal/tracker"
)

const (
	// phoneLong caps in runes the text of a phone's new issue and comment.
	phoneLong = 2000

	fieldText = "text"
	fieldKind = "kind"

	actNewIssue = "new-issue"
)

const (
	errPhoneFields = phoneError("the form is not the one the phone's page sends")
	errPhoneLong   = phoneError("the text is over 2000 characters")
	errPhoneEmpty  = phoneError("the text is empty")
	errPhoneKind   = phoneError("no such kind of issue")
	errPhoneGone   = phoneError("this issue is closed or gone")
)

// phoneForm refuses a form but the one with each of fields once, besides the page token and the passkey's fields.
func phoneForm(form url.Values, fields ...string) error {
	for name := range form {
		if name != remote.FieldPageToken && !strings.HasPrefix(name, remote.PasskeyPrefix) && !slices.Contains(fields, name) {
			return errPhoneFields
		}
	}

	for _, name := range fields {
		if len(form[name]) != 1 {
			return errPhoneFields
		}
	}

	return nil
}

// phoneLongText is the trimmed text of a form that holds it and others alone.
func phoneLongText(form url.Values, others ...string) (string, error) {
	if err := phoneForm(form, append(others, fieldText)...); err != nil {
		return "", err
	}

	text := strings.TrimSpace(form.Get(fieldText))

	switch {
	case !utf8.ValidString(text):
		return "", errPhoneFields
	case text == "":
		return "", errPhoneEmpty
	case utf8.RuneCountInString(text) > phoneLong:
		return "", errPhoneLong
	}

	return text, nil
}

// phoneWrites says the phone may write once more within l; it has answered the request when not.
func (s *Server) phoneWrites(w http.ResponseWriter, r *http.Request, l *phoneLimit) bool {
	dev, ok := deviceIn(r.Context())
	if !ok {
		s.refusePhone(w, r, http.StatusForbidden, errPhoneMac.Error())

		return false
	}

	if s.desk == nil {
		s.answer(w, http.StatusServiceUnavailable, errNoDesk.Error())

		return false
	}

	return s.withinLimit(w, r, l, dev)
}

// phoneIssueNew files an issue the user wrote on the phone.
func (s *Server) phoneIssueNew(w http.ResponseWriter, r *http.Request) {
	text, err := phoneLongText(r.PostForm, fieldKind)
	kind := tracker.Category(r.PostForm.Get(fieldKind))

	if err == nil && !slices.Contains(tracker.Categories(), kind) {
		err = errPhoneKind
	}

	if err != nil {
		s.refusePhone(w, r, http.StatusForbidden, err.Error())

		return
	}

	if !s.phoneWrites(w, r, s.phoneIssues) {
		return
	}

	id, err := s.desk.FilePhoneIssue(r.Context(), kind, text)
	if err != nil {
		fmt.Fprintln(s.log, "web: file a phone's issue:", err)
		s.notePhone(r.Context(), actNewIssue, "", actRefused, "")
		s.answer(w, http.StatusInternalServerError, "the issue was not filed")

		return
	}

	s.notePhone(r.Context(), actNewIssue, onIssue+strconv.FormatInt(id, 10), answerOK, "")
	s.filed(w, id)
}

// phoneIssueComment adds a comment the user wrote on the phone to an open issue.
func (s *Server) phoneIssueComment(w http.ResponseWriter, r *http.Request) {
	text, err := phoneLongText(r.PostForm)

	id, perr := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err == nil && (perr != nil || id <= 0) {
		err = errPhoneGone
	}

	if err != nil {
		s.refusePhone(w, r, http.StatusForbidden, err.Error())

		return
	}

	if !s.phoneWrites(w, r, s.phoneComments) {
		return
	}

	target := onIssue + strconv.FormatInt(id, 10)

	err = s.desk.CommentFromPhone(r.Context(), id, text)
	if err != nil {
		s.notePhone(r.Context(), actComment, target, actRefused, "")
	}

	switch {
	case errors.Is(err, tracker.ErrNoItem), errors.Is(err, tracker.ErrState), errors.Is(err, tracker.ErrInvalid):
		s.refusePhone(w, r, http.StatusForbidden, errPhoneGone.Error())
	case err != nil:
		fmt.Fprintln(s.log, "web: add a phone's comment:", err)
		s.answer(w, http.StatusInternalServerError, "the comment was not added")
	default:
		s.notePhone(r.Context(), actComment, target, answerOK, "")
		s.noteUserAct(r.Context(), actComment, target)
		s.answer(w, http.StatusOK, fmt.Sprintf("issue #%d commented", id))
	}
}

// filed answers a new issue with its id.
func (s *Server) filed(w http.ResponseWriter, id int64) {
	w.Header().Set("Content-Type", "application/json")
	s.writeJSON(w, IssueReply{OK: true, Flash: fmt.Sprintf("issue #%d filed", id), Issue: id})
}
