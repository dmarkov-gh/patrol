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
	local := features.Entries{features.EntryLoopback}
	// pocket: what the pocket page reads and posts; phoneact.go and phonepost.go check each post.
	pocket := features.Entries{features.EntryLoopback, features.EntryTailnet}
	tailnet := features.Entries{features.EntryTailnet}

	return []route{
		{"POST " + pairPath, local, s.pairStart},
		{"POST " + approvePath, local, s.pairApprove},
		{"POST " + cancelPath, local, s.pairCancel},
		{"POST " + forgetPath, pocket, s.deviceForget},
		{"POST " + claimPath, tailnet, s.pairClaim},
		{"POST " + pollPath, tailnet, s.pairPoll},
		{"POST " + webauthnOptionsPath, tailnet, s.onDevice(s.passkeyOptions)},
		{"POST " + webauthnRegisterPath, tailnet, s.onDevice(s.passkeyRegister)},
		{"POST " + webauthnChallengePath, tailnet, s.onDevice(s.passkeyChallenge)},
		{appRoute, pocket, s.showApp},
		{assetsRoute, pocket, s.asset},
		{themeRoute, pocket, s.themeCSS},
		{"GET /patrol/api/board", local, s.boardJSON},
		{"GET /patrol/api/dump", local, s.dumpJSON},
		{"GET /patrol/api/card/{name}", local, s.cardJSON},
		{"GET /patrol/api/stream", pocket, s.stream},
		{"GET /patrol/api/journal", local, s.journalJSON},
		{"GET /patrol/api/deliveries", local, s.deliveriesJSON},
		{"GET /patrol/api/deliveries/window", local, s.deliveryWindowJSON},
		{"GET /patrol/api/subscriptions", local, s.subscriptionsJSON},
		{"GET /patrol/api/subscriptions/window", local, s.subscriptionWindowJSON},
		{"GET /patrol/api/record/{table}/{id}", local, s.recordJSON},
		{"GET /patrol/api/record/{table}/{id}/in/{src}/{col}", local, s.recordInJSON},
		{"GET /patrol/api/tables", local, s.tablesJSON},
		{"GET /patrol/api/tables/{table}", local, s.tableRowsJSON},
		{"GET /patrol/api/job-runs", local, s.jobRunsJSON},
		{"GET /patrol/api/check-runs", local, s.checkRunsJSON},
		{"GET /patrol/api/feature/{name}/sessions", local, s.featureSessionsJSON},
		{"GET /patrol/api/task/{key}", local, s.taskJSON},
		{"GET /patrol/api/task/{key}/file/{name}", local, s.fileText},
		{"GET /patrol/api/task/{key}/diff", local, s.diffJSON},
		{"GET /patrol/api/research/{slug}/file/{name}", local, s.researchFile},
		{"GET /patrol/api/prompt", local, s.promptText},
		{"GET /patrol/api/agent/{name}/memory", local, s.memoryList},
		{"GET /patrol/api/agent/{name}/memory/file", local, s.memoryText},
		{"GET /patrol/api/config", local, s.configJSON},
		{"GET /patrol/api/runtime", local, s.runtimeJSON},
		{"GET /patrol/api/runtime/history", local, s.runtimeHistoryJSON},
		{"GET /patrol/api/profiles", local, s.profilesJSON},
		{"GET /patrol/api/profiles/{name}", local, s.profileJSON},
		{"POST /patrol/api/wide", local, s.widePost},
		{"POST /patrol/api/page-error", local, s.pageError},
		{"POST /patrol/api/ask/{id}", pocket, s.askAnswer},
		{"POST /patrol/api/instruction", local, s.instructionPost},
		{"POST /patrol/api/instruction/edit", local, s.instructionEdit},
		{"POST /patrol/api/instruction/note", local, s.instructionNote},
		{"POST /patrol/api/instruction/approve", local, s.instructionApprove},
		{"POST /patrol/api/instruction/reject", local, s.instructionReject},
		{"POST /patrol/api/instruction/delete", local, s.instructionDelete},
		{"POST " + issueNewPath, pocket, s.issueNew},
		{"POST " + chatNewPath, local, s.chatNew},
		{"GET /patrol/api/issue/{id}/file/{aid}", local, s.issueFile},
		{"GET /patrol/api/issue/{id}/diff", local, s.issueDiff},
		{"GET /patrol/api/issue/{id}", local, s.issueView},
		{"GET /patrol/api/issue/{id}/banter", local, s.issueBanter},
		{"GET /patrol/api/phone/issue/{id}", pocket, s.phoneIssue},
		{"GET /patrol/api/phone/issue/{id}/file/{aid}", pocket, s.phoneIssueFile},
		{"GET /patrol/api/area/{agent}/banter", local, s.areaBanter},
		{"GET /patrol/api/item/{id}/docs/{kind}", local, s.itemDocs},
		{"POST /patrol/api/task/{key}/comment", local, s.taskComment},
		{"POST /patrol/api/task/{key}/ask/{id}", pocket, s.taskAsk},
		{"GET /patrol/api/task/{key}/shared/{name}", local, s.sharedFile},
		{"POST " + issueCommentPath, pocket, s.issueComment},
		{"POST /patrol/api/area/{agent}/say", local, s.areaSay},
		{"GET /patrol/api/area/message/{id}/file/{n}", local, s.areaFile},
		{"GET /patrol/api/delivery/{id}/file/{n}", local, s.deliveryFile},
		{commandRoute, local, s.commandPost},
		{"GET /patrol/api/review/{id}", local, s.reviewJSON},
		{"POST /patrol/api/part/{id}/post", local, s.partPost},
		{"POST /patrol/api/part/{id}/ship", local, s.partShip},
		{"POST /patrol/api/review/{id}/post", local, s.withReviews(s.post)},
		{"POST /patrol/api/review/{id}/finding/{n}", local, s.withReviews(s.finding)},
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

// guard refuses a rebound DNS name, a request without the page's cookie, a route the entry point does not serve and a
// POST that is not the page's own form; the tailnet entry asks for a device instead of the Host and the page's cookie.
func (s *Server) guard(entry features.EntryPoint, mux *http.ServeMux, served map[string]features.Entries) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Content-Security-Policy", csp)

		if entry == features.EntryTailnet {
			s.tailnetGuard(w, r, mux, served)

			return
		}

		if refuseDeviceCookie(w, r) {
			return
		}

		if r.Host != s.addr && r.Host != "localhost:"+s.port {
			http.Error(w, "bad host", http.StatusForbidden)

			return
		}

		if (!s.open || s.locked) && !s.cookieOK(w, r, entry) {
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

	if upload {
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
	}

	if subtle.ConstantTimeCompare([]byte(r.PostFormValue("t")), []byte(s.token)) != 1 {
		s.answer(w, http.StatusConflict, "the page was stale (patrol restarted); nothing was done")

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
