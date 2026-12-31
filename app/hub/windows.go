package hub

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"path/filepath"

	log "github.com/go-pkgz/lgr"

	"github.com/umputun/agterm-hub/app/agterm"
	"github.com/umputun/agterm-hub/app/board"
	"github.com/umputun/agterm-hub/app/images"
	"github.com/umputun/agterm-hub/app/screen"
	"github.com/umputun/agterm-hub/app/sessions"
	"github.com/umputun/agterm-hub/app/store"
	"github.com/umputun/agterm-hub/app/transcript"
	"github.com/umputun/agterm-hub/app/web"
)

// window is one agterm window with a hub.
type window struct {
	*board.Window
	server *Server
	hub    store.Hub
	token  string
	life   context.Context // until its hub ends
	end    context.CancelFunc
	ended  chan struct{}
}

// resume takes up the recorded hubs whose session is still there. One whose agterm does not answer is looked for again.
func (s *Server) resume(ctx context.Context) {
	s.opening.Lock()
	defer s.opening.Unlock()
	for _, h := range s.waitingFor() {
		if s.at(h.Window) != nil {
			s.await(h, false)
			continue
		}
		there, err := s.there(ctx, h)
		if there {
			s.restored(ctx, h)
			continue
		}
		s.await(h, err != nil && unanswered(err))
		if err != nil && !unanswered(err) {
			log.Printf("[DEBUG] no hub in window %s: %v", h.Window, err)
		}
	}
}

func (s *Server) restored(ctx context.Context, h store.Hub) {
	w, err := s.start(ctx, h)
	if err != nil {
		log.Printf("[WARN] take up window %s: %v", h.Window, err)
		return
	}
	w.Restore(w.life)
	s.running.Go(func() { s.run(w) })
}

// there tells whether the session of a hub is in its agterm.
func (s *Server) there(ctx context.Context, h store.Hub) (bool, error) {
	tree, err := s.agterms.at(h.Socket).Tree(ctx, h.Window)
	if err != nil {
		return false, err //nolint:wrapcheck // agterm says it well
	}
	_, ok := tree.Session(h.Session)
	return ok, nil
}

// unanswered tells whether agterm gave no answer, which says nothing about its windows.
func unanswered(err error) bool {
	_, refused := errors.AsType[*agterm.RefusedError](err)
	return !refused
}

// start makes the board of a window that has none. The caller holds opening, and has it run once its page is being put
// in place, or its first round would write to a supervisor that is about to be started again.
func (s *Server) start(ctx context.Context, h store.Hub) (*window, error) {
	stale, key := h.URL, token()
	h.URL = s.base + key
	// a server that ended in the middle of an answer cannot say how it went
	if err := s.store.LoseAnswers(ctx, h.Window); err != nil {
		return nil, err //nolint:wrapcheck // the record says what it did
	}
	if err := s.store.SaveHub(ctx, h); err != nil {
		return nil, err //nolint:wrapcheck // the record says what it did
	}
	client := s.agterms.at(h.Socket)
	life, end := context.WithCancel(s.life)
	w := &window{server: s, hub: h, token: key, life: life, end: end, ended: make(chan struct{})}
	w.Window = board.New(board.Params{Hub: h, Store: s.store, Agterm: client, Logs: s.logs, Hooks: s.broker,
		Dialogs:  screen.New(panes{sessions.Terminal(client), client}, board.Turns{Logs: s.logs, Hooks: s.broker}, s.path("claims")),
		Sessions: s.sessions, Center: s.sessions.Center(h, h.URL, stale), Items: s.forges, Summaries: s.summaries,
		Images: images.New(filepath.Join(s.path("images"), h.Window), s.Home), Words: s.words, Settings: s.Config.Settings, Now: now, Since: s.began,
		FindLog: s.findLog, ReadFacts: s.readFacts, Account: s.account,
		Others: func() []*board.Window { return s.beside(h) }, Finder: reveal, AgtermSettings: filepath.Join(s.Home, agtermSettings)})
	s.mu.Lock()
	s.windows[h.Window] = w
	delete(s.waiting, h.Window)
	s.mu.Unlock()
	return w, nil
}

func (s *Server) run(w *window) {
	defer close(w.ended)
	err := w.Run(w.life)
	gone := w.life.Err() == nil
	w.end()
	// a second board of the window would work on the same tasks
	w.Wait()
	s.mu.Lock()
	delete(s.windows, w.hub.Window)
	s.since = now()
	if errors.Is(err, board.ErrAway) {
		// an agterm that is started again brings its sessions back
		s.waiting[w.hub.Window] = w.hub
	}
	s.mu.Unlock()
	s.forges.Leave(w.hub.Window)
	if gone {
		log.Printf("[INFO] the hub of window %s ended: %v", w.hub.Window, err)
	}
}

// show gives a window its hub, selects that and puts the page there.
func (s *Server) show(ctx context.Context, id, socket, pressed string) error {
	s.opening.Lock()
	defer s.opening.Unlock()
	client := s.agterms.at(socket)
	tree, err := client.Tree(ctx, id)
	if err != nil {
		return fmt.Errorf("read what is open in agterm: %w", err)
	}
	w := s.at(id)
	if w != nil {
		if _, ok := tree.Session(w.hub.Session); !ok {
			// its session was closed a moment ago, which its next round finds out
			w.end()
			<-w.ended
			w = nil
		}
	}
	if w == nil {
		if w, err = s.make(ctx, id, socket, pressed, tree); err != nil {
			return err
		}
		defer s.running.Go(func() { s.run(w) })
	}
	if err = client.SelectSession(ctx, id, w.hub.Session); err != nil {
		return fmt.Errorf("select the hub: %w", err)
	}
	w.Show(w.life)
	return nil
}

// make starts the board of a window, with a new session for the hub when the recorded one is gone.
func (s *Server) make(ctx context.Context, id, socket, pressed string, tree agterm.Tree) (*window, error) {
	h, err := s.store.Hub(ctx, id)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return nil, err //nolint:wrapcheck // the record says what it did
	}
	_, there := tree.Session(h.Session)
	if err != nil || !there {
		from, _ := tree.Session(pressed)
		if h, err = s.sessions.NewCenter(ctx, id, socket, from); err != nil {
			return nil, err //nolint:wrapcheck // it says what it did
		}
	}
	h.Socket = socket
	return s.start(ctx, h)
}

// restore puts the pages of one agterm back, as after its start.
func (s *Server) restore(ctx context.Context, socket string) error {
	s.opening.Lock()
	defer s.opening.Unlock()
	hubs, err := s.store.Hubs(ctx)
	if err != nil {
		return err //nolint:wrapcheck // the record says what it did
	}
	var failed []error
	for _, h := range hubs {
		if h.Socket != socket {
			continue
		}
		there, err := s.there(ctx, h)
		switch {
		case err != nil && unanswered(err):
			failed = append(failed, fmt.Errorf("window %s: %w", h.Window, err))
		case !there:
		case s.at(h.Window) != nil:
			w := s.at(h.Window)
			w.Restore(w.life)
		default:
			s.restored(ctx, h)
		}
	}
	return errors.Join(failed...)
}

func (s *Server) at(id string) *window {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.windows[id]
}

func (s *Server) all() []*window {
	s.mu.RLock()
	defer s.mu.RUnlock()
	res := make([]*window, 0, len(s.windows))
	for _, w := range s.windows {
		res = append(res, w)
	}
	return res
}

// beside are the boards of the other windows in the agterm of a hub.
func (s *Server) beside(h store.Hub) []*board.Window {
	var res []*board.Window
	for _, w := range s.all() {
		if w.hub.Window != h.Window && w.hub.Socket == h.Socket {
			res = append(res, w.Window)
		}
	}
	return res
}

func (s *Server) await(h store.Hub, wait bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if wait {
		s.waiting[h.Window] = h
	} else {
		delete(s.waiting, h.Window)
	}
}

func (s *Server) waitingFor() []store.Hub {
	s.mu.RLock()
	defer s.mu.RUnlock()
	res := make([]store.Hub, 0, len(s.waiting))
	for _, h := range s.waiting {
		res = append(res, h)
	}
	return res
}

// serves tells a hook whether its window has a hub. One that waits for its agterm has, or its waiters would leave.
func (s *Server) serves(id string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	_, waits := s.waiting[id]
	return waits || s.windows[id] != nil
}

func (s *Server) byToken(given string) (web.Window, bool) {
	var res *window
	// all of them are compared, so that the time says nothing
	for _, w := range s.all() {
		if subtle.ConstantTimeCompare([]byte(w.token), []byte(given)) == 1 {
			res = w
		}
	}
	if res == nil {
		return nil, false
	}
	return res, true
}

func (s *Server) findLog(conversation, codex string) (string, bool) {
	return transcript.Find(s.folders(codex), conversation)
}

func (s *Server) readFacts(ctx context.Context, codex string, conversations []string, spans []transcript.Span) (transcript.Facts, bool, error) {
	return transcript.ReadFacts(ctx, transcript.Work{Folders: s.folders(codex), Conversations: conversations, Spans: spans}) //nolint:wrapcheck // it says what it did
}

// folders keeps the Claude logs alongside the Codex home of the task.
func (s *Server) folders(codex string) []string { return folders(s.Config.Settings(), s.Home, codex) }

func (s *Server) account(folder string) string {
	for _, a := range s.Config.Settings().Accounts(s.Home) {
		if a.Folder == folder {
			return a.Name
		}
	}
	return ""
}
