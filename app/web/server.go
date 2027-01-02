package web

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"regexp"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"time"

	log "github.com/go-pkgz/lgr"
	"github.com/go-pkgz/rest"
	"github.com/go-pkgz/routegroup"

	"github.com/umputun/agterm-hub/app/board"
	"github.com/umputun/agterm-hub/app/board/mail"
	"github.com/umputun/agterm-hub/app/board/questions"
	"github.com/umputun/agterm-hub/app/board/tasks"
	"github.com/umputun/agterm-hub/app/inbox"
	"github.com/umputun/agterm-hub/app/store"
)

const (
	bodyMax  = 128 << 10
	imageMax = 10 << 20
)

//go:generate moq -out mocks/window.go -pkg mocks -skip-ensure -fmt goimports . Window

// Windows finds the agterm window of a page by its token, compared in constant time.
type Windows func(token string) (Window, bool)

// Window is all the page can ask of its window. What the user has to read comes as store.RefusedError.
type Window interface {
	reader
	texts
	picks
	cards
	places
	items
	start
}

type reader interface {
	State(ctx context.Context, q board.StateQuery) (any, error)
	Details(ctx context.Context, task int64) (any, error)
	Skills(ctx context.Context, task int64) ([]board.Skill, error)
	Limits(ctx context.Context) (any, error)
	Item(ctx context.Context, item inbox.ID) (any, error)
	ItemPicture(ctx context.Context, item inbox.ID, address string) (board.Picture, error)
	Image(name string) (board.Picture, bool)
	Place(ctx context.Context) (store.Place, error)
}

type start interface {
	// SetupPlan is what setup would change on this Mac and what is missing for it, with a key other than the usual one.
	SetupPlan(ctx context.Context, key string) (any, error)
	// RunSetup does it when the plan still is the one with this hash.
	RunSetup(ctx context.Context, key, plan string) error
	// PickFolder lets the user pick a folder with projects for the settings, which name it as it is returned, "" for none.
	PickFolder(ctx context.Context) (folder string, err error)
}

type texts interface {
	SaveImage(ctx context.Context, data []byte) (path string, err error)
	Send(ctx context.Context, req mail.Send) (store.Entry, error)
	SaveDraft(ctx context.Context, draft store.Draft) error
	TakeBack(ctx context.Context, entry int64, unasked bool) (store.Draft, error)
	SendOffered(ctx context.Context, entry int64, conversation string, need int64) error
	Separate(ctx context.Context, entry int64) (int64, error)
	DropOffered(ctx context.Context, entry int64) error
	HideSaid(ctx context.Context, entry int64) error
	SeeChat(ctx context.Context, chat, line int64) error
	ClearChat(ctx context.Context, chat int64) error
}

type picks interface {
	StartAgain(ctx context.Context, task int64) error
	GoOn(ctx context.Context, picked []int64) []tasks.Refusal
	TakeOff(ctx context.Context, done []tasks.Done, gone []int64) []tasks.Refusal
	Drop(ctx context.Context, task int64) error
	Stop(ctx context.Context, picked []tasks.Stop, pick string) []tasks.Refusal
	StopOne(ctx context.Context, task tasks.Stop, pick string) error
	See(ctx context.Context, task, line int64) error
	Leave(ctx context.Context, task, result int64) error
	Snooze(ctx context.Context, picked []int64, length string) []tasks.Refusal
	Flag(ctx context.Context, task int64, on bool) error
	ShowTask(ctx context.Context, task int64) error
	OpenSession(ctx context.Context, task int64) error
	OpenFiles(ctx context.Context, task int64) error
	Jump(ctx context.Context, task int64) error
	OpenProject(ctx context.Context, project string) error
}

type cards interface {
	// TakeOver has the task ask the user when autopilot is about to answer it.
	TakeOver(task int64)
	// Answered brings a snoozed task back.
	Answered(ctx context.Context, task int64)
	Answer(ctx context.Context, req questions.Answer) (result string, err error)
	Press(ctx context.Context, task int64, key string, choice int) (result string, err error)
	CloseCard(ctx context.Context, req questions.Close) error
	OpenReview(ctx context.Context, req questions.OnReview) error
	Decide(ctx context.Context, req questions.OnReview) error
	Approve(ctx context.Context, req questions.OnReview) error
	PutAside(ctx context.Context, req questions.OnReview) error
	SwitchPilot(ctx context.Context, on bool) error
	ConfirmPilot(ctx context.Context) error
	ChoosePilot(ctx context.Context, task int64, on bool) (late bool, err error)
	ChoosePilots(ctx context.Context, picked []int64, on bool) []tasks.Refusal
	RestartClock(task int64)
}

type places interface {
	SavePlace(ctx context.Context, place store.Place) error
	Touched(ctx context.Context) error
	Reveal(ctx context.Context, path string) error
	OpenFile(ctx context.Context, path string) error
	OpenWeb(ctx context.Context, url string) error
	OpenRevmux(ctx context.Context, url string) error
	BringUp(ctx context.Context, task int64, front bool) error
	BroughtUp(wish int64)
}

type items interface {
	CheckList(name string, pressed bool)
	Begin(ctx context.Context, item inbox.ID, text string, pilot int) error
	// ReviewLink starts a review of what a session named.
	ReviewLink(ctx context.Context, item board.Linked) error
	BeginAll(ctx context.Context, items []inbox.ID, text string, pilot int) []tasks.Refusal
	Hide(ctx context.Context, item inbox.ID, changed string, hide bool) error
	SeeItem(ctx context.Context, item inbox.ID, changed string) error
	// PickProject is for a request from a chat, whose project the judge can only guess.
	PickProject(ctx context.Context, item inbox.ID, folder string) error
}

// Params are what a Server works with.
type Params struct {
	Windows     Windows
	Page        *Page
	Preferences Preferences
	Updates     Updates
}

// Server is the one HTTP server of all windows.
type Server struct {
	windows Windows
	page    *Page
	prefs   Preferences
	updates Updates
	http    *http.Server
}

// New makes a server that is not started yet.
func New(p Params) *Server {
	s := &Server{windows: p.Windows, page: p.Page, prefs: p.Preferences, updates: p.Updates}
	s.http = &http.Server{Handler: s.routes(), ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 2 * time.Minute}
	return s
}

// Run serves until the context ends.
func (s *Server) Run(ctx context.Context, listener net.Listener) error {
	done := make(chan error, 1)
	go func() { done <- s.http.Serve(listener) }()
	select {
	case err := <-done:
		return fmt.Errorf("serve the page: %w", err)
	case <-ctx.Done():
	}
	end, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	if err := s.http.Shutdown(end); err != nil {
		return fmt.Errorf("stop serving the page: %w", err)
	}
	return nil
}

func (s *Server) routes() http.Handler {
	r := routegroup.New(http.NewServeMux())
	r.Use(recovered, s.allowed)
	r.NotFoundHandler(func(w http.ResponseWriter, _ *http.Request) { s.fail(w, http.StatusNotFound, errors.New("not found")) })
	r.HandleFunc("GET /{$}", s.home)
	r.Mount("/api").Route(func(r *routegroup.Bundle) {
		r.Use(s.entered)
		s.readRoutes(r)
		s.textRoutes(r)
		s.taskRoutes(r)
		s.questionRoutes(r)
		s.placeRoutes(r)
		s.itemRoutes(r)
		s.settingRoutes(r)
		s.startRoutes(r)
		s.updateRoutes(r)
	})
	return r
}

// recovered answers a panic with an error. Its log leaves out the token, which stands in the query and can stand in the
// value of the panic too.
func recovered(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			err := recover()
			if err == nil {
				return
			}
			if err == http.ErrAbortHandler { //nolint:errorlint // net/http compares the value itself
				panic(err)
			}
			value := fmt.Sprint(err)
			if t := r.URL.Query().Get("t"); t != "" {
				value = strings.ReplaceAll(value, t, "TOKEN")
			}
			log.Printf("[ERROR] %s %q panicked: %s\n%s", r.Method, r.URL.Path, value, debug.Stack())
			http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
		}()
		next.ServeHTTP(w, r)
	})
}

type windowKey struct{}

// window is the one of the page that asks.
func window(r *http.Request) Window { return r.Context().Value(windowKey{}).(Window) }

// ownHost is 127.0.0.1 with a port, which is the group.
var ownHost = regexp.MustCompile(`^127\.0\.0\.1:(\d{1,5})$`)

// allowed lets only a page of the hub in. The port may be another one, since a phone or another Mac forwards the page
// through its own, but never a name, which any website can point at this Mac.
func (s *Server) allowed(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host := ownHost.FindStringSubmatch(r.Host)
		if host == nil {
			s.fail(w, http.StatusForbidden, errors.New("forbidden"))
			return
		}
		port, err := strconv.Atoi(host[1])
		win, ok := s.windows(r.URL.Query().Get("t"))
		if err != nil || port < 1 || port > 65535 || !ok || r.Method == http.MethodPost && foreign(r) {
			s.fail(w, http.StatusForbidden, errors.New("forbidden"))
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), windowKey{}, win)))
	})
}

// foreign tells whether a browser sends a request for another page than one of the hub. A program names no origin.
func foreign(r *http.Request) bool {
	other := func(own ...string) func(string) bool {
		return func(value string) bool { return !slices.Contains(own, value) }
	}
	return slices.ContainsFunc(r.Header.Values("Origin"), other("http://"+r.Host)) ||
		slices.ContainsFunc(r.Header.Values("Sec-Fetch-Site"), other("same-origin", "none"))
}

func (s *Server) home(w http.ResponseWriter, r *http.Request) {
	place, err := window(r).Place(r.Context())
	if err != nil {
		s.refuse(w, r, err)
		return
	}
	nonce := rand.Text()
	page, err := s.page.render(place, nonce)
	if err != nil {
		s.refuse(w, r, err)
		return
	}
	// the address has the token, and a page around this one could take clicks for it. styles have no policy, since agterm
	// puts its own into the page
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Content-Security-Policy", "script-src 'nonce-"+nonce+"'; object-src 'none'; base-uri 'none'; frame-ancestors 'none'")
	s.send(w, "text/html; charset=utf-8", page)
}

// state answers a page that has this very state only with that: it asks every second.
func (s *Server) state(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	query := board.StateQuery{
		Chat:  number(r, "chat"),
		Find:  q.Get("find"),
		Whole: number(r, "whole"),
		Every: q.Get("every") == "1",
		Task:  number(r, "task"),
	}
	state, err := window(r).State(r.Context(), query)
	if err != nil {
		s.refuse(w, r, err)
		return
	}
	body, err := json.Marshal(state)
	if err != nil {
		s.refuse(w, r, fmt.Errorf("write the state: %w", err))
		return
	}
	sum := sha256.Sum256(body)
	tag := `"` + hex.EncodeToString(sum[:]) + `"`
	w.Header().Set("ETag", tag)
	if r.Header.Get("If-None-Match") == tag {
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusNotModified)
		return
	}
	s.send(w, "application/json", body)
}

// final is an error of an answer typed into a session. It says whether something may have been typed there.
type final interface {
	error
	Final() bool
}

// malformedError is a request the page never makes.
type malformedError string

func (e malformedError) Error() string { return string(e) }

// refuse tells the page why something was not done.
func (s *Server) refuse(w http.ResponseWriter, r *http.Request, err error) {
	var refused store.RefusedError
	var missing board.MissingError
	var malformed malformedError
	var typed final
	switch {
	case errors.As(err, &typed):
		s.json(w, http.StatusConflict, map[string]any{"error": typed.Error(), "final": typed.Final()})
	case errors.As(err, &refused):
		s.fail(w, http.StatusConflict, refused)
	case errors.As(err, &missing):
		s.fail(w, http.StatusNotFound, missing)
	case errors.As(err, &malformed):
		s.fail(w, http.StatusBadRequest, malformed)
	default:
		// the address has the token in its query
		log.Printf("[WARN] %s %s failed: %v", r.Method, r.URL.Path, err)
		s.fail(w, http.StatusInternalServerError, err)
	}
}

func (s *Server) fail(w http.ResponseWriter, code int, err error) {
	s.json(w, code, map[string]string{"error": err.Error()})
}

func (s *Server) json(w http.ResponseWriter, code int, data any) {
	w.Header().Set("Cache-Control", "no-store")
	if err := rest.EncodeJSON(w, code, data); err != nil {
		log.Printf("[DEBUG] a reply was not sent: %v", err)
	}
}

func (s *Server) send(w http.ResponseWriter, kind string, data []byte) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Type", kind)
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	if _, err := w.Write(data); err != nil {
		log.Printf("[DEBUG] a reply was not sent: %v", err)
	}
}

// body reads a request whole, as far as it is allowed to go.
func body(r *http.Request, limit int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r.Body, limit+1))
	if err != nil {
		return nil, fmt.Errorf("read the request: %w", err)
	}
	if len(data) == 0 || int64(len(data)) > limit {
		return nil, malformedError("missing or oversized request body")
	}
	return data, nil
}

// number is an argument of the address, 0 for none.
func number(r *http.Request, name string) int64 {
	n, _ := strconv.ParseInt(r.URL.Query().Get(name), 10, 64)
	return n
}
