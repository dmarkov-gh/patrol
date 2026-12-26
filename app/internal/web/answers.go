package web

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"patrol/internal/bus"
)

// askAnswer is the user's option on an ask; the CLI refuses it in sessions, so no session answers for the user.
func (s *Server) askAnswer(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	key, text := r.PostFormValue("key"), strings.TrimSpace(r.PostFormValue("text"))

	if err != nil || id <= 0 || key == "" || len(text) > maxSay || !utf8.ValidString(text) {
		s.answer(w, http.StatusBadRequest, "bad answer")

		return
	}

	fix, fixOK := formNumbers(r.PostForm["fix"])
	accept, acceptOK := formNumbers(r.PostForm["accept"])

	if !fixOK || !acceptOK {
		s.answer(w, http.StatusBadRequest, "bad finding pick")

		return
	}

	if s.desk == nil {
		s.answer(w, http.StatusServiceUnavailable, errNoDesk.Error())

		return
	}

	// The fix findings are the reply's text, so an empty comment passes.
	checked := text
	if checked == "" && len(fix) > 0 {
		checked = "fix the picked findings"
	}

	if status, msg := s.checkAnswer(r.Context(), id, key, checked); status != http.StatusOK {
		s.answer(w, status, msg)

		return
	}

	images, docs, err := uploadedBlobs(r)
	if err != nil {
		s.answer(w, http.StatusBadRequest, err.Error())

		return
	}

	if len(fix)+len(accept) > 0 {
		err = s.desk.AnswerPicked(r.Context(), id, key, text, fix, accept, images, docs)
	} else {
		err = s.desk.Answer(r.Context(), id, key, text, images, docs)
	}

	s.notePhoneAnswer(r.Context(), onAsk+strconv.FormatInt(id, 10), err)

	if err != nil {
		s.answer(w, answerStatus(err), err.Error())

		return
	}

	s.noteUserAct(r.Context(), "answer", onAsk+strconv.FormatInt(id, 10))

	s.answer(w, http.StatusOK, fmt.Sprintf("ask %d answered %s", id, key))
}

// checkAnswer holds the user's answer to the stored question block as an agent's is: 404 for none, 400 for a refusal.
func (s *Server) checkAnswer(ctx context.Context, id int64, option, text string) (status int, msg string) {
	q, err := s.desk.Question(ctx, id)
	if err != nil {
		return answerStatus(err), err.Error()
	}

	if err = q.Check(bus.Answer{Option: option, Text: text}); err != nil {
		return http.StatusBadRequest, err.Error()
	}

	return http.StatusOK, ""
}

// taskAsk is the user's answer to the planner's open question: an option key, free text, or both.
func (s *Server) taskAsk(w http.ResponseWriter, r *http.Request) {
	key, id, option, text, ok := taskAskForm(r)
	if !ok {
		s.answer(w, http.StatusBadRequest, "bad answer")

		return
	}

	if s.desk == nil {
		s.answer(w, http.StatusServiceUnavailable, errNoDesk.Error())

		return
	}

	if status, msg := s.checkAnswer(r.Context(), id, option, text); status != http.StatusOK {
		s.answer(w, status, msg)

		return
	}

	images, docs, err := uploadedBlobs(r)
	if err != nil {
		s.answer(w, http.StatusBadRequest, err.Error())

		return
	}

	err = s.desk.AnswerTask(r.Context(), key, id, option, text, images, docs)
	s.notePhoneAnswer(r.Context(), onTask+key, err)

	if err != nil {
		s.answer(w, answerStatus(err), err.Error())

		return
	}

	s.noteUserAct(r.Context(), "answer", onTask+key)

	s.answer(w, http.StatusOK, key+": answer sent to the planner")
}

// taskAskForm reads and checks an answer to the planner's question; ok is false for a form that cannot be one.
func taskAskForm(r *http.Request) (key string, id int64, option, text string, ok bool) {
	key = r.PathValue("key")
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	option, text = r.PostFormValue("key"), strings.TrimSpace(r.PostFormValue("text"))

	ok = err == nil && id > 0 && taskKeyArg.MatchString(key) && (option != "" || text != "") &&
		len(option) <= maxTarget && len(text) <= maxSay && utf8.ValidString(text) && utf8.ValidString(option)

	return key, id, option, text, ok
}
