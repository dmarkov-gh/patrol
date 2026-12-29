package web

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"patrol/internal/cmux"
	"patrol/internal/features"
	"patrol/internal/logs"
	"patrol/internal/roles"
	"patrol/internal/roster"
	"patrol/internal/supervise"
	"patrol/internal/tracker"
	"patrol/internal/vitals"
)

const (
	defaultAddr  = "127.0.0.1:7307"
	issueNewPath = "/patrol/api/issue/new"
	chatNewPath  = "/patrol/api/chat/new"

	tokenBytes = 16
	keyParam   = "k"
	csp        = "frame-ancestors 'none'; default-src 'none'; style-src 'self' 'unsafe-inline'; script-src 'self' 'unsafe-inline'; " +
		"img-src 'self' data: blob:;font-src 'self'; connect-src 'self'; manifest-src 'self'; form-action 'self'; base-uri 'none'"
)

type (
	// Config is the page section.
	Config struct {
		Limits `yaml:",inline"`

		Addr      string   `yaml:"addr"       doc:"the address the page listens on"`
		DBOpen    []string `yaml:"db_open"    doc:"argv the page's Open patrol.db item runs with the database path appended"`
		CmuxHooks string   `yaml:"cmux_hooks" doc:"the file cmux's claude hooks write"`
		// Open serves without a credential and marks the page as a fixture page, for the preview.
		Open bool `yaml:"-"`
		// Key is a preview's one-time key: the page then needs the credential it gives, though it stays Open.
		Key string `yaml:"-"`
		// Epoch is a preview's current hex epoch; a page whose localStorage holds another one clears it.
		Epoch func() string `yaml:"-"`
		// Isolate marks a preview page: its localStorage is per tab and its pending fetches are counted.
		Isolate bool `yaml:"-"`
		// Page is the built page, rooted at its index.html; nil serves none.
		Page fs.FS `yaml:"-"`
		// Manifest is the features' owners the page reads for its journal filters; the App sets it.
		Manifest *features.Manifest `yaml:"-"`
		// Roles is the grant table the page shows the controls and seats of; the App sets it.
		Roles *roles.Table `yaml:"-"`
	}

	Server struct {
		limits Limits
		man    *features.Manifest
		roles  *roles.Table
		addr   string
		port   string
		token  string
		secret string
		open   bool
		locked bool
		epoch  func() string
		// isolate is Config.Isolate.
		isolate bool
		keys    *keyring
		ro      readOnlyView
		tail    tailnet
		phone   *phoneLimit
		// seenAt is the last beat of a page the user was on, in Unix nanoseconds.
		seenAt atomic.Int64
		// onHere hears each such beat; nil hears none.
		onHere func()
		// challenges counts the passkey routes' requests.
		challenges *phoneLimit
		// phoneIssues and phoneComments count an hour's new issues and comments from a phone.
		phoneIssues, phoneComments *phoneLimit

		reviews  Reviews
		ui       string
		page     fs.FS
		root     string
		memory   AgentMemory
		team     []roster.Dept
		config   atomic.Pointer[ConfigView]
		settings func(context.Context, ConfigView) ConfigView
		runtime  func(context.Context) vitals.Reading
		history  func() vitals.Day
		profiles Profiles
		// log takes the warning lines; nil writes os.Stderr.
		log *logs.Logger
		// refusals takes a line per request refused for its credential or key; nil writes none.
		refusals     io.Writer
		tabRefused   func()
		tabRefusedAt atomic.Int64

		dashboard func(Want) Dashboard
		run       func(cmd, arg, id string)
		phoneRun  func(cmd, arg, id string)
		// cmdBoot and cmdSeq make a page command's id: the server's start and a counter.
		cmdBoot string
		cmdSeq  atomic.Int64
		refused func(cmd, text string)
		pageErr func(message, text string)
		desk    Desk
		journal Journal
		ready   func()
		// readJournal is the read pool's journal for the hub, stream, `/journal` and user acts; the writer's serves where none is set.
		readJournal Journal
		// done closes when Run's context ends, so streams let the shutdown through.
		done chan struct{}
		hub  *hub

		deliveries      Deliveries
		subscriptions   Subscriptions
		records         Records
		calls           Calls
		plans           Plans
		jobRuns         JobRuns
		checkRuns       CheckRuns
		tables          Tables
		featureSessions FeatureSessions

		themes    func(context.Context) (light, dark cmux.Theme, err error)
		themeMu   sync.Mutex
		themeAt   time.Time
		themeText string

		// Sup starts the hub and the shutdown; nil only in a CLI process.
		Sup *supervise.Node
	}
)

// SetLog sends the warning and refusal lines to l.
func (s *Server) SetLog(l *logs.Logger) { s.log, s.refusals = l, l }

// OnTabRefused calls f, at most once a minute, after the stream of a Dock or Bridge page is refused; set before Run.
func (s *Server) OnTabRefused(f func()) { s.tabRefused = f }

var entryScript = regexp.MustCompile(`<script[^>]*\ssrc="[^"]*/([^"/]+)"`)

// bundleName is the file name of the entry script page's index.html loads; empty when there is none.
func bundleName(page fs.FS) string {
	html, err := fs.ReadFile(page, "index.html")
	if err != nil {
		return ""
	}

	if m := entryScript.FindSubmatch(html); m != nil {
		return string(m[1])
	}

	return ""
}

// LocalPagesOff is the build error by local feature whose own page the build left out; nil when none was.
func LocalPagesOff(page fs.FS) map[string]string {
	if page == nil {
		return nil
	}

	data, err := fs.ReadFile(page, "local-pages-off.json")
	if err != nil {
		return nil
	}

	var off map[string]string
	if json.Unmarshal(data, &off) != nil {
		return nil
	}

	return off
}

var (
	ErrNotLoopback = errors.New("web addr must be loopback")
	ErrConfig      = errors.New("ui config")
)

// DefaultConfig is what the page section decodes over.
func DefaultConfig() *Config {
	return &Config{Addr: defaultAddr, DBOpen: []string{"open"}, //nolint:goconst // macOS open, not a page command
		CmuxHooks: "~/.cmuxterm/claude-hook-sessions.json", Limits: DefaultLimits()}
}

func (c *Config) Initialize() error {
	if rest, ok := strings.CutPrefix(c.CmuxHooks, "~/"); ok {
		home, err := os.UserHomeDir()
		if err != nil {
			return fmt.Errorf("home: %w", err)
		}

		c.CmuxHooks = filepath.Join(home, rest)
	}

	return nil
}

func (c *Config) Validate() error {
	if len(c.DBOpen) == 0 || c.CmuxHooks == "" {
		return fmt.Errorf("%w: db_open and cmux_hooks are required", ErrConfig)
	}

	if err := c.Limits.Validate(); err != nil {
		return err
	}

	_, err := c.Address()

	return err
}

// Address is the configured listen address, which must be loopback.
func (c *Config) Address() (string, error) {
	addr := c.Addr
	if addr == "" {
		addr = defaultAddr
	}

	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return "", fmt.Errorf("web addr %q: %w", addr, err)
	}

	if ip := net.ParseIP(host); host != "localhost" && (ip == nil || !ip.IsLoopback()) {
		return "", fmt.Errorf("%w: %q", ErrNotLoopback, addr)
	}

	return addr, nil
}

// Page offsets from the configured port: the fixture preview, a lane's vite, main's preview beside a lane's and on a dump.
const (
	PreviewPort     = 1
	DevPort         = 2
	MainPreviewPort = 3
	MainDumpPort    = 36
)

// Offset is addr with its port moved by n; addr itself when it has no numeric port.
func Offset(addr string, n int) string {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return addr
	}

	p, err := strconv.Atoi(port)
	if err != nil {
		return addr
	}

	return net.JoinHostPort(host, strconv.Itoa(p+n))
}

func New(cfg *Config, r Reviews) (*Server, error) {
	addr, err := cfg.Address()
	if err != nil {
		return nil, err
	}

	_, port, _ := net.SplitHostPort(addr)

	token, err := randomHex()
	if err != nil {
		return nil, err
	}

	secret, err := randomHex()
	if err != nil {
		return nil, err
	}

	page := cfg.Page
	if page == nil {
		page = embed.FS{}
	}

	limits := cfg.Filled()

	s := &Server{
		ui: bundleName(page), page: page, addr: addr, port: port, token: token, secret: secret, open: cfg.Open,
		keys: newKeyring(limits.KeyLife), ro: readOnlyView{keys: newKeyring(limits.KeyLife)},
		reviews: r, done: make(chan struct{}), themes: cmux.Themes, epoch: cfg.Epoch, isolate: cfg.Isolate, limits: limits,
		cmdBoot: strconv.FormatInt(time.Now().UnixMilli(), 36), man: cfg.Manifest, roles: cfg.Roles,
		phone:         newPhoneLimit(phoneActs, phoneWindow, limitMinute),
		challenges:    newPhoneLimit(phoneChallenges, phoneWindow, limitMinute),
		phoneIssues:   newPhoneLimit(phoneIssueMost, phoneLongWindow, limitIssues),
		phoneComments: newPhoneLimit(phoneCommentMost, phoneLongWindow, limitComments),
	}
	if cfg.Key != "" {
		s.locked = true
		s.keys.add(cfg.Key, limits.PreviewKeyLife)
	}

	s.hub = newHub(s)

	return s, nil
}

func (s *Server) Addr() string { return s.addr }

// SetReviews sets what the review page reads and does.
func (s *Server) SetReviews(r Reviews) { s.reviews = r }

// Run serves until ctx ends.
func (s *Server) Run(ctx context.Context) error {
	ln, err := (&net.ListenConfig{}).Listen(ctx, "tcp", s.addr)
	if err != nil {
		return fmt.Errorf("listen %s: %w", s.addr, err)
	}

	return s.Serve(ctx, ln)
}

// Serve serves on ln until ctx ends.
func (s *Server) Serve(ctx context.Context, ln net.Listener) error {
	if s.ready != nil {
		s.ready()
	}

	srv := s.httpServer(ctx, features.EntryLoopback)

	s.Sup.Go("hub", supervise.Loop, func() { s.hub.run(ctx) })

	s.Sup.Go("shutdown", supervise.Loop, func() {
		<-ctx.Done()
		close(s.done)
		s.shutdown(ctx, srv)
	})

	return serveOn(srv, ln)
}

func (s *Server) httpServer(ctx context.Context, entry features.EntryPoint) *http.Server {
	return &http.Server{
		Handler: s.handler(entry), ReadHeaderTimeout: s.limits.HeaderTimeout,
		// A request in flight outlives ctx until Shutdown ends it.
		BaseContext: func(net.Listener) context.Context { return context.WithoutCancel(ctx) },
	}
}

// shutdown lets srv's requests in flight end for ShutdownTimeout past the ended ctx.
func (s *Server) shutdown(ctx context.Context, srv *http.Server) {
	sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), s.limits.ShutdownTimeout)
	defer cancel()

	_ = srv.Shutdown(sctx)
}

func serveOn(srv *http.Server, ln net.Listener) error {
	err := srv.Serve(ln)
	if err != nil && !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("serve %s: %w", ln.Addr(), err)
	}

	return nil
}

// Reviews is what the review page reads and does: a review by its item id, nil for none; a post of the picked findings
// with their edited texts, saying what it did; a finding's text or status.
type Reviews interface {
	Review(ctx context.Context, id string) (*ReviewDetail, error)
	Post(ctx context.Context, id string, ns []int, texts map[int]string) (string, error)
	SetFinding(ctx context.Context, id string, n int, text, status *string) error
}

// reviewFixtures is a preview desk's canned reviews.
type reviewFixtures interface {
	Review(id string) *ReviewDetail
}

func (s *Server) reviewJSON(w http.ResponseWriter, r *http.Request) {
	var (
		rec *ReviewDetail
		err error
	)

	if fx, ok := s.desk.(reviewFixtures); ok && s.reviews == nil {
		rec = fx.Review(r.PathValue("id"))
	} else if s.reviews != nil {
		rec, err = s.reviews.Review(r.Context(), r.PathValue("id"))
	}

	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)

		return
	}

	if rec == nil {
		http.NotFound(w, r)

		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	s.writeJSON(w, rec)
}

// post picks the ticked findings with their edited texts and posts them through the review's flow.
func (s *Server) post(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")

	ns, ok := formNumbers(r.PostForm["n"])
	if !ok {
		http.Error(w, "bad n", http.StatusBadRequest)

		return
	}

	if len(ns) == 0 {
		s.said(w, false, "nothing selected")

		return
	}

	texts := map[int]string{}

	for _, n := range ns {
		if c, has := r.PostForm["comment-"+strconv.Itoa(n)]; has && strings.TrimSpace(c[0]) != "" {
			texts[n] = c[0]
		}
	}

	said, err := s.reviews.Post(r.Context(), id, ns, texts)
	if err != nil {
		s.said(w, false, "error: "+err.Error())

		return
	}

	s.noteUserAct(r.Context(), actPost, onReview+id)
	s.said(w, true, said)
}

// partPost is the part's Post form: parallel thread, body, open and skip fields, one per drafted reply, and the
// answer to the question threads.
func (s *Server) partPost(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	answer := r.PostFormValue("answer")
	replies, ok := formReplies(r.PostForm)

	if err != nil || id <= 0 || !ok || len(answer) > maxSay || !utf8.ValidString(answer) {
		s.answer(w, http.StatusBadRequest, "bad post")

		return
	}

	if s.desk == nil {
		s.answer(w, http.StatusServiceUnavailable, errNoDesk.Error())

		return
	}

	if err = s.desk.PostReplies(r.Context(), id, replies, answer); err != nil {
		s.said(w, false, "error: "+err.Error())

		return
	}

	s.noteUserAct(r.Context(), actPost, "item:"+strconv.FormatInt(id, 10))
	s.said(w, true, "")
}

// partShip is the part's Ship form: the reviewers, the draft switch, the user's text with its files, and the findings
// picked fix and accept.
func (s *Server) partShip(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	text, textOK := formText(r.PostFormValue("text"))
	fix, fixOK := formNumbers(r.PostForm["fix"])
	accept, acceptOK := formNumbers(r.PostForm["accept"])
	reviewers := r.PostForm["reviewers"]
	badName := slices.ContainsFunc(reviewers, func(name string) bool { return !validShort(name) })

	if err != nil || id <= 0 || !fixOK || !acceptOK || !textOK || badName {
		s.answer(w, http.StatusBadRequest, "bad ship")

		return
	}

	if s.desk == nil {
		s.answer(w, http.StatusServiceUnavailable, errNoDesk.Error())

		return
	}

	images, docs, err := uploadedBlobs(r)
	if err != nil {
		s.answer(w, http.StatusBadRequest, err.Error())

		return
	}

	mr, blank, mrOK := formMRText(r.PostForm)
	if !mrOK {
		s.answer(w, http.StatusBadRequest, "bad ship")

		return
	}

	if blank != "" {
		s.said(w, false, "error: the "+blank+" is empty")

		return
	}

	draft := r.PostFormValue("draft") == "true"
	if err = s.desk.ShipPart(r.Context(), id, reviewers, draft, text, fix, accept, mr, images, docs); err != nil {
		s.said(w, false, "error: "+err.Error())

		return
	}

	s.noteUserAct(r.Context(), "answer", "item:"+strconv.FormatInt(id, 10))
	s.said(w, true, "")
}

func validShort(v string) bool { return len(v) <= maxTarget && utf8.ValidString(v) }

// formText is a posted text trimmed; false when it is too long or not UTF-8.
func formText(v string) (string, bool) {
	v = strings.TrimSpace(v)

	return v, len(v) <= maxSay && utf8.ValidString(v)
}

// formMRText is the edited MR texts, an absent field unchanged and a blank description cleared; blank names a posted
// title with no text.
func formMRText(f url.Values) (mr tracker.MRText, blank string, ok bool) {
	for _, field := range []struct {
		key  string
		into *string
	}{{"subject", &mr.Subject}, {"description", &mr.Description}} {
		if !f.Has(field.key) {
			continue
		}

		v, fine := formText(strings.ReplaceAll(f.Get(field.key), "\r\n", "\n"))
		if !fine {
			return mr, "", false
		}

		switch {
		case v != "":
			*field.into = v
		case field.into == &mr.Subject:
			return mr, "title", true
		default:
			mr.NoDescription = true
		}
	}

	return mr, "", true
}

func formReplies(f url.Values) ([]tracker.Reply, bool) {
	threads, bodies, open, skip := f["thread"], f["body"], f["open"], f["skip"]
	if len(bodies) != len(threads) || len(open) != len(threads) || len(skip) != len(threads) {
		return nil, false
	}

	replies := make([]tracker.Reply, 0, len(threads))

	for k, th := range threads {
		if len(bodies[k]) > maxSay || !utf8.ValidString(bodies[k]) || len(th) > maxTarget || !utf8.ValidString(th) {
			return nil, false
		}

		replies = append(replies, tracker.Reply{Thread: th, Body: bodies[k], Open: open[k] == formTrue, Skip: skip[k] == formTrue})
	}

	return replies, true
}

func formNumbers(vs []string) ([]int, bool) {
	var ns []int

	for _, v := range vs {
		n, err := strconv.Atoi(v)
		if err != nil {
			return nil, false
		}

		ns = append(ns, n)
	}

	return ns, true
}

func (s *Server) finding(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")

	n, err := strconv.Atoi(r.PathValue("n"))
	if err != nil {
		http.NotFound(w, r)

		return
	}

	var (
		text, status *string
		did          []string
	)

	if key := "comment-" + strconv.Itoa(n); r.PostForm.Has(key) || r.PostForm.Has("comment") {
		c := r.PostForm.Get(key)
		if !r.PostForm.Has(key) {
			c = r.PostForm.Get("comment")
		}

		if strings.TrimSpace(c) == "" {
			s.said(w, false, "error: an empty comment")

			return
		}

		text = &c

		did = append(did, "comment edited")
	}

	if r.PostForm.Has("status") {
		st := r.PostForm.Get("status")
		status = &st

		did = append(did, "status "+st)
	}

	if len(did) == 0 {
		s.said(w, false, "nothing to change")

		return
	}

	if err = s.reviews.SetFinding(r.Context(), id, n, text, status); err != nil {
		s.said(w, false, "error: "+err.Error())

		return
	}

	s.said(w, true, fmt.Sprintf("finding %d: %s", n, strings.Join(did, ", ")))
}

// recipientArg is a member name, a task key or a chat name.
var recipientArg = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]*$`)

// wordArg is a kind or a state of a delivery.
var wordArg = regexp.MustCompile(`^[a-z]+$`)

// queryArg is the first of keys that q holds, 400 (false) when it does not match re.
func queryArg(w http.ResponseWriter, q url.Values, re *regexp.Regexp, keys ...string) (string, bool) {
	var v string

	for _, k := range keys {
		if v = q.Get(k); v != "" {
			break
		}
	}

	if v != "" && !re.MatchString(v) {
		http.Error(w, "bad "+keys[0], http.StatusBadRequest)

		return "", false
	}

	return v, true
}

// itemArg is the positive item id of q's `item`, 0 when empty; 400 (false) on a bad one.
func itemArg(w http.ResponseWriter, q url.Values) (int64, bool) {
	v := q.Get("item")
	if v == "" {
		return 0, true
	}

	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil || n <= 0 {
		http.Error(w, "bad item", http.StatusBadRequest)

		return 0, false
	}

	return n, true
}

// deliveryFilter reads a deliveries query: member (alias recipient), kind, state, item, settled, runs; 400 (false) on a bad one.
func deliveryFilter(w http.ResponseWriter, q url.Values) (DeliveryFilter, bool) {
	member, okMember := queryArg(w, q, recipientArg, "member", "recipient")
	kind, okKind := queryArg(w, q, wordArg, "kind")
	state, okState := queryArg(w, q, wordArg, "state")
	item, okItem := itemArg(w, q)

	if !okMember || !okKind || !okState || !okItem {
		return DeliveryFilter{}, false
	}

	f := DeliveryFilter{Member: member, Kind: kind, State: state, Item: item}

	for name, into := range map[string]*bool{"settled": &f.Settled, "runs": &f.Runs} {
		v := q.Get(name)
		if v == "" {
			continue
		}

		on, err := strconv.ParseBool(v)
		if err != nil {
			http.Error(w, "bad "+name, http.StatusBadRequest)

			return DeliveryFilter{}, false
		}

		*into = on
	}

	return f, true
}

// deliveriesJSON is the deliveries with their history, narrowed by member (alias recipient), kind, state, settled; runs adds steps.
func (s *Server) deliveriesJSON(w http.ResponseWriter, r *http.Request) {
	if s.deliveries == nil {
		http.Error(w, errNoDesk.Error(), http.StatusServiceUnavailable)

		return
	}

	f, ok := deliveryFilter(w, r.URL.Query())
	if !ok {
		return
	}

	rows, err := s.deliveries.Deliveries(r.Context(), f)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)

		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	s.writeJSON(w, rows)
}

// deliveryEntry is a delivery row's place in its window: its time, source and id.
func deliveryEntry(d *DeliveryRow) BanterEntry { return entryOf(d.Source, d.ID, d.At) }

// deliveryCounts are the head chips over the whole filtered list.
func deliveryCounts(rows []DeliveryRow) (c DeliveryCounts) {
	for i := range rows {
		d := &rows[i]

		c.Stuck += flag(d.Stuck)
		c.Failed += flag(d.Source != sourceStep && d.Source != sourceRun && d.State == string(ActStateFailed))
		c.Retrying += flag(!d.Stuck && d.Attempts > 0 && queuedOrDelivered(d))
		c.Open += flag(queuedOrDelivered(d) || d.State == string(ActStateRunning))
	}

	c.Settled = len(rows) - c.Open

	return c
}

func queuedOrDelivered(d *DeliveryRow) bool {
	return d.State == transportQueued || d.State == transportDelivered
}

// flag is 1 for true.
func flag(b bool) int {
	if b {
		return 1
	}

	return 0
}

// deliveryWindowJSON is the newest s.limits.Window rows of deliveriesJSON's list below the cursor `before`, with the total and the counts.
func (s *Server) deliveryWindowJSON(w http.ResponseWriter, r *http.Request) {
	if s.deliveries == nil {
		http.Error(w, errNoDesk.Error(), http.StatusServiceUnavailable)

		return
	}

	q := r.URL.Query()

	f, ok := deliveryFilter(w, q)
	if !ok {
		return
	}

	rows, err := s.deliveries.Deliveries(r.Context(), f)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)

		return
	}

	page, next, err := windowRows(rows, q.Get("before"), s.limits.Window, deliveryEntry)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)

		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	s.writeJSON(w, DeliveryPage{Entries: page, Total: len(rows), Before: next, Window: s.limits.Window, Counts: deliveryCounts(rows)})
}

// subscriptionsJSON is the open and recently closed subscriptions, newest first; item keeps those of that item.
func (s *Server) subscriptionsJSON(w http.ResponseWriter, r *http.Request) {
	if s.subscriptions == nil {
		http.Error(w, errNoDesk.Error(), http.StatusServiceUnavailable)

		return
	}

	item, ok := itemArg(w, r.URL.Query())
	if !ok {
		return
	}

	rows, err := s.subscriptions.Subscriptions(r.Context())
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)

		return
	}

	if item > 0 {
		rows = slices.DeleteFunc(slices.Clone(rows), func(x SubscriptionRow) bool { return x.Item != item })
	}

	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	s.writeJSON(w, rows)
}

const kindSubscription = "subscription"

func subscriptionEntry(s *SubscriptionRow) BanterEntry { return entryOf(kindSubscription, s.ID, s.ID) }

// subscriptionWindowJSON is the newest s.limits.Window rows of subscriptionsJSON's list below the cursor `before`.
func (s *Server) subscriptionWindowJSON(w http.ResponseWriter, r *http.Request) {
	if s.subscriptions == nil {
		http.Error(w, errNoDesk.Error(), http.StatusServiceUnavailable)

		return
	}

	rows, err := s.subscriptions.Subscriptions(r.Context())
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)

		return
	}

	page, next, err := windowRows(rows, r.URL.Query().Get("before"), s.limits.Window, subscriptionEntry)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)

		return
	}

	var counts SubscriptionCounts

	for i := range rows {
		switch rows[i].State {
		case "open":
			counts.Open++
		case string(ActStateFailed):
			counts.Failed++
		default:
			counts.Closed++
		}
	}

	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	s.writeJSON(w, SubscriptionPage{Entries: page, Total: len(rows), Before: next, Window: s.limits.Window, Counts: counts})
}

var jobName = regexp.MustCompile(`^[a-z0-9][a-z0-9_./-]*$`)

const (
	maxJobName = 128
	// JobRunsPage is the runs one job-runs answer holds.
	JobRunsPage = 20
	// CheckRunsPage is the attempts one check-runs answer holds.
	CheckRunsPage = 20
)

// runsJSON answers a runs route: the page read gives of the name in query key below `before`; a nil read is 503.
func (s *Server) runsJSON(w http.ResponseWriter, r *http.Request, key string, read func(context.Context, string, int64) (any, error)) {
	name := r.URL.Query().Get(key)

	var before int64

	if v := r.URL.Query().Get("before"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n < 0 {
			http.Error(w, "bad before", http.StatusBadRequest)

			return
		}

		before = n
	}

	if len(name) > maxJobName || !jobName.MatchString(name) {
		http.Error(w, "bad "+key, http.StatusBadRequest)

		return
	}

	if read == nil {
		http.Error(w, errNoDesk.Error(), http.StatusServiceUnavailable)

		return
	}

	page, err := read(r.Context(), name, before)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)

		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	s.writeJSON(w, page)
}

// checkRunsJSON is a page of one check's attempts, newest first, below the id `before`.
func (s *Server) checkRunsJSON(w http.ResponseWriter, r *http.Request) {
	var read func(context.Context, string, int64) (any, error)
	if s.checkRuns != nil {
		read = func(ctx context.Context, check string, before int64) (any, error) {
			return s.checkRuns.CheckRuns(ctx, check, before)
		}
	}

	s.runsJSON(w, r, "check", read)
}

// jobRunsJSON is a page of one job's finished runs, newest first, below the run id `before`.
func (s *Server) jobRunsJSON(w http.ResponseWriter, r *http.Request) {
	var read func(context.Context, string, int64) (any, error)
	if s.jobRuns != nil {
		read = func(ctx context.Context, job string, before int64) (any, error) {
			return s.jobRuns.JobRuns(ctx, job, before)
		}
	}

	s.runsJSON(w, r, "job", read)
}

var recordTable = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

const maxRecordID = 512

// recordJSON is one row of a schema table with its references.
func (s *Server) recordJSON(w http.ResponseWriter, r *http.Request) {
	table, id := r.PathValue("table"), r.PathValue("id")
	if !recordTable.MatchString(table) || id == "" || len(id) > maxRecordID {
		http.Error(w, "bad record", http.StatusBadRequest)

		return
	}

	if s.records == nil {
		http.Error(w, errNoDesk.Error(), http.StatusServiceUnavailable)

		return
	}

	rec, err := s.records.Record(r.Context(), table, id)

	switch {
	case errors.Is(err, ErrNoRecord):
		http.Error(w, err.Error(), http.StatusNotFound)

		return
	case err != nil:
		http.Error(w, err.Error(), http.StatusInternalServerError)

		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	s.writeJSON(w, rec)
}

// recordInJSON is a page of the rows of src.col that reference a record, newest first, below the `before` key.
func (s *Server) recordInJSON(w http.ResponseWriter, r *http.Request) {
	table, id, src, col := r.PathValue("table"), r.PathValue("id"), r.PathValue("src"), r.PathValue("col")
	before := r.URL.Query().Get("before")

	if !recordTable.MatchString(table) || !recordTable.MatchString(src) || !recordTable.MatchString(col) ||
		id == "" || len(id) > maxRecordID || len(before) > maxRecordID {
		http.Error(w, "bad record", http.StatusBadRequest)

		return
	}

	if s.records == nil {
		http.Error(w, errNoDesk.Error(), http.StatusServiceUnavailable)

		return
	}

	page, err := s.records.RecordIn(r.Context(), table, id, src, col, before)

	switch {
	case errors.Is(err, ErrNoRecord):
		http.Error(w, err.Error(), http.StatusNotFound)

		return
	case err != nil:
		http.Error(w, err.Error(), http.StatusInternalServerError)

		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	s.writeJSON(w, page)
}

// tablesJSON is every schema table with its owner, row count and size.
func (s *Server) tablesJSON(w http.ResponseWriter, r *http.Request) {
	if s.tables == nil {
		http.Error(w, errNoDesk.Error(), http.StatusServiceUnavailable)

		return
	}

	rows, err := s.tables.Tables(r.Context())
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)

		return
	}

	if rows == nil {
		rows = []TableInfo{}
	}

	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	s.writeJSON(w, rows)
}

// tableRowsJSON is a page of one table's rows, newest first, below the `before` key.
func (s *Server) tableRowsJSON(w http.ResponseWriter, r *http.Request) {
	table, before := r.PathValue("table"), r.URL.Query().Get("before")
	if !recordTable.MatchString(table) || len(before) > maxRecordID {
		http.Error(w, "bad table", http.StatusBadRequest)

		return
	}

	if s.tables == nil {
		http.Error(w, errNoDesk.Error(), http.StatusServiceUnavailable)

		return
	}

	page, err := s.tables.TableRows(r.Context(), table, before)

	switch {
	case errors.Is(err, ErrNoRecord):
		http.Error(w, err.Error(), http.StatusNotFound)

		return
	case err != nil:
		http.Error(w, err.Error(), http.StatusInternalServerError)

		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	s.writeJSON(w, page)
}

// featureSessionsJSON is the feature's sessions that ended lately, newest first.
func (s *Server) featureSessionsJSON(w http.ResponseWriter, r *http.Request) {
	if s.featureSessions == nil {
		http.Error(w, errNoDesk.Error(), http.StatusServiceUnavailable)

		return
	}

	name := r.PathValue("name")
	if !featureName.MatchString(name) {
		http.Error(w, "bad feature", http.StatusBadRequest)

		return
	}

	rows, err := s.featureSessions.Ended(r.Context(), name)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)

		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	s.writeJSON(w, rows)
}

// said answers a review post: flash is what happened, ok whether it worked.
func (s *Server) said(w http.ResponseWriter, ok bool, flash string) {
	code := http.StatusOK
	if !ok {
		code = http.StatusUnprocessableEntity
	}

	s.answer(w, code, flash)
}
