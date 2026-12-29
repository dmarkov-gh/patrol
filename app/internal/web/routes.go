package web

import (
	"crypto/subtle"
	"errors"
	"net/http"
	"strings"

	"patrol/internal/features"
)

const (
	commandRoute = "POST /patrol/{cmd}"
	appRoute     = "GET /patrol"
	assetsRoute  = "GET /patrol/assets/"
	themeRoute   = "GET /patrol/theme.css"
	entryRefused = "not served on this entry point"
)

// route is one mux pattern and the entry points that serve it; commandRoute takes its command's.
type route struct {
	pattern string
	entries features.Entries
	h       http.HandlerFunc
}

func (s *Server) routes() []route {
	// local: phone access, the page's own posts, and board and dump, which carry the desktop's page token.
	local := features.Entries{features.EntryLoopback}
	// phone: the page as a paired phone reads and posts it; remote.go and passkey.go check each post.
	phone := features.Entries{features.EntryLoopback, features.EntryTailnet}
	tailnet := features.Entries{features.EntryTailnet}

	return []route{
		{"POST " + pairPath, local, s.pairStart},
		{"POST " + approvePath, local, s.pairApprove},
		{"POST " + cancelPath, local, s.pairCancel},
		{"POST " + forgetPath, phone, s.deviceForget},
		{"POST " + claimPath, tailnet, s.pairClaim},
		{"POST " + pollPath, tailnet, s.pairPoll},
		{"POST " + webauthnOptionsPath, tailnet, s.onDevice(s.passkeyOptions)},
		{"POST " + webauthnRegisterPath, tailnet, s.onDevice(s.passkeyRegister)},
		{"POST " + webauthnChallengePath, tailnet, s.onDevice(s.passkeyChallenge)},
		{"POST " + pushSubscribePath, tailnet, s.onDevice(s.pushSubscribe)},
		{"POST " + pushTestPath, phone, s.pushTest},
		{"POST " + herePath, phone, s.here},
		{appRoute, phone, s.showApp},
		{assetsRoute, phone, s.asset},
		{themeRoute, phone, s.themeCSS},
		{"GET /patrol/api/board", local, s.boardJSON},
		{"GET /patrol/api/dump", local, s.dumpJSON},
		{"GET /patrol/api/card/{name}", phone, s.cardJSON},
		{"GET " + streamPath, phone, s.stream},
		{"GET /patrol/api/journal", phone, s.journalJSON},
		{"GET /patrol/api/deliveries", phone, s.deliveriesJSON},
		{"GET /patrol/api/deliveries/window", phone, s.deliveryWindowJSON},
		{"GET /patrol/api/subscriptions", phone, s.subscriptionsJSON},
		{"GET /patrol/api/subscriptions/window", phone, s.subscriptionWindowJSON},
		{"GET /patrol/api/record/{table}/{id}", phone, s.recordJSON},
		{"GET /patrol/api/record/{table}/{id}/in/{src}/{col}", phone, s.recordInJSON},
		{"GET /patrol/api/calls", phone, s.callsJSON},
		{"GET /patrol/api/plans", phone, s.plansJSON},
		{"GET /patrol/api/tables", phone, s.tablesJSON},
		{"GET /patrol/api/tables/{table}", phone, s.tableRowsJSON},
		{"GET /patrol/api/job-runs", phone, s.jobRunsJSON},
		{"GET /patrol/api/check-runs", phone, s.checkRunsJSON},
		{"GET /patrol/api/feature/{name}/sessions", phone, s.featureSessionsJSON},
		{"GET /patrol/api/task/{key}", phone, s.taskJSON},
		{"GET /patrol/api/task/{key}/file/{name}", phone, s.fileText},
		{"GET /patrol/api/task/{key}/diff", phone, s.diffJSON},
		{"GET /patrol/api/research/{slug}/file/{name}", phone, s.researchFile},
		{"GET /patrol/api/prompt", phone, s.promptText},
		{"GET /patrol/api/agent/{name}/memory", phone, s.memoryList},
		{"GET /patrol/api/agent/{name}/memory/file", phone, s.memoryText},
		{"GET /patrol/api/config", phone, s.configJSON},
		{"GET /patrol/api/runtime", phone, s.runtimeJSON},
		{"GET /patrol/api/runtime/history", phone, s.runtimeHistoryJSON},
		{"GET /patrol/api/profiles", phone, s.profilesJSON},
		{"GET /patrol/api/profiles/{name}", phone, s.profileJSON},
		{"POST /patrol/api/page-error", local, s.pageError},
		{"POST /patrol/api/ask/{id}", phone, s.askAnswer},
		{"POST /patrol/api/instruction", phone, s.instructionPost},
		{"POST /patrol/api/instruction/edit", phone, s.instructionEdit},
		{"POST /patrol/api/instruction/note", phone, s.instructionNote},
		{"POST /patrol/api/instruction/approve", phone, s.instructionApprove},
		{"POST /patrol/api/instruction/reject", phone, s.instructionReject},
		{"POST /patrol/api/instruction/delete", phone, s.instructionDelete},
		{"POST " + issueNewPath, phone, s.issueNew},
		{"POST " + chatNewPath, phone, s.chatNew},
		{"GET /patrol/api/issue/{id}/file/{aid}", phone, s.issueFile},
		{"GET /patrol/api/issue/{id}/diff", phone, s.issueDiff},
		{"GET /patrol/api/issue/{id}", phone, s.issueView},
		{"GET /patrol/api/issue/{id}/banter", phone, s.issueBanter},
		{"GET /patrol/api/area/{agent}/banter", phone, s.areaBanter},
		{"GET /patrol/api/area/{agent}/figure/{name}", phone, s.healthFigure},
		{"GET /patrol/api/item/{id}/docs/{kind}", phone, s.itemDocs},
		{"POST /patrol/api/task/{key}/comment", phone, s.taskComment},
		{"POST /patrol/api/task/{key}/ask/{id}", phone, s.taskAsk},
		{"GET /patrol/api/task/{key}/shared/{name}", phone, s.sharedFile},
		{"POST " + issueCommentPath, phone, s.issueComment},
		{"POST /patrol/api/area/{agent}/say", phone, s.areaSay},
		{"GET /patrol/api/area/message/{id}/file/{n}", phone, s.areaFile},
		{"GET /patrol/api/delivery/{id}/file/{n}", phone, s.deliveryFile},
		{commandRoute, local, s.commandPost},
		{"GET /patrol/api/review/{id}", phone, s.reviewJSON},
		{"GET /patrol/api/review/{id}/diff", phone, s.reviewDiff},
		{"POST /patrol/api/part/{id}/post", phone, s.partPost},
		{"POST /patrol/api/part/{id}/ship", phone, s.partShip},
		{"POST /patrol/api/review/{id}/post", phone, s.withReviews(s.post)},
		{"POST /patrol/api/review/{id}/finding/{n}", phone, s.withReviews(s.finding)},
	}
}

// handler serves the routes as the entry point entry, which the listener fixes and no request header does.
func (s *Server) handler(entry features.EntryPoint) http.Handler {
	mux := http.NewServeMux()
	served := map[string]features.Entries{}

	for _, rt := range s.routes() {
		mux.HandleFunc(rt.pattern, rt.h)
		served[rt.pattern] = rt.entries
	}

	return s.guard(entry, mux, served)
}

// withReviews answers 404 on a server without reviews, as a preview is.
func (s *Server) withReviews(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.reviews == nil {
			http.NotFound(w, r)

			return
		}

		h(w, r)
	}
}

// guard refuses a rebound DNS name, any request but the shell's without a credential, a route the entry point does not
// serve and a POST that is not the page's own form; the tailnet entry and the view have guards of their own.
func (s *Server) guard(entry features.EntryPoint, mux *http.ServeMux, served map[string]features.Entries) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Content-Security-Policy", csp)

		if entry == features.EntryTailnet {
			s.tailnetGuard(w, r, mux, served)

			return
		}

		if entry == entryView {
			s.viewGuard(w, r, mux)

			return
		}

		if refuseDeviceCookie(w, r) {
			return
		}

		if r.Host != s.addr && r.Host != "localhost:"+s.port {
			http.Error(w, "bad host", http.StatusForbidden)

			return
		}

		s.expireCookies(w, r)

		if s.keyed() && !s.credentialOK(w, r) {
			return
		}

		_, pattern := mux.Handler(r)

		if !s.entriesOf(r, pattern, served).Serves(entry) {
			http.Error(w, entryRefused, http.StatusForbidden)

			return
		}

		if r.Method == http.MethodPost && !s.postOK(w, r) {
			return
		}

		mux.ServeHTTP(w, r.WithContext(withEntry(r.Context(), entry)))
	})
}

// entriesOf are the entry points that serve pattern; a page command's are its command's.
func (s *Server) entriesOf(r *http.Request, pattern string, served map[string]features.Entries) features.Entries {
	if pattern == commandRoute {
		// r.PathValue is empty until the mux serves.
		return s.hub.commands[strings.TrimPrefix(r.URL.Path, "/patrol/")].Entries
	}

	return served[pattern]
}

// postOK checks a POST's origin, upload size and page token; false once it has answered.
func (s *Server) postOK(w http.ResponseWriter, r *http.Request) bool {
	upload := isUpload(r.URL.Path)
	if upload {
		r.Body = http.MaxBytesReader(w, r.Body, maxIssueUpload)
	}

	if r.Header.Get("Origin") != "http://"+r.Host {
		http.Error(w, "forbidden", http.StatusForbidden)

		return false
	}

	if upload && !s.readUpload(w, r) {
		return false
	}

	if subtle.ConstantTimeCompare([]byte(r.PostFormValue("t")), []byte(s.token)) != 1 {
		s.answer(w, http.StatusConflict, "the page was stale (patrol restarted); nothing was done")

		return false
	}

	return true
}

// readUpload parses an upload's form, its body capped at maxIssueUpload by the caller; false once it has answered.
func (s *Server) readUpload(w http.ResponseWriter, r *http.Request) bool {
	var tooBig *http.MaxBytesError

	err := r.ParseMultipartForm(maxIssueUpload)

	switch {
	case errors.As(err, &tooBig):
		s.answer(w, http.StatusRequestEntityTooLarge, "images over 32 MB")

		return false
	case err != nil && !errors.Is(err, http.ErrNotMultipart):
		s.answer(w, http.StatusBadRequest, "the upload could not be read: "+err.Error())

		return false
	}

	return true
}

const commentSuffix = "/comment"

// isUpload: the paths that take multipart files: a new issue or chat, a comment, a task note or answer, an ask answer,
// an agent message.
func isUpload(path string) bool {
	if rest, ok := strings.CutPrefix(path, "/patrol/api/task/"); ok && strings.Contains(rest, "/ask/") {
		return true
	}

	for _, p := range [][2]string{{"/patrol/api/issue/", commentSuffix}, {"/patrol/api/task/", commentSuffix},
		{"/patrol/api/area/", "/say"}} {
		if strings.HasPrefix(path, p[0]) && strings.HasSuffix(path, p[1]) {
			return true
		}
	}

	return path == issueNewPath || path == chatNewPath || strings.HasPrefix(path, "/patrol/api/ask/")
}
