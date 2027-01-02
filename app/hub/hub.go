package hub

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"net/http"
	"path/filepath"
	"reflect"
	"sync"
	"sync/atomic"
	"time"

	log "github.com/go-pkgz/lgr"

	"github.com/umputun/agterm-hub/app/agents"
	"github.com/umputun/agterm-hub/app/agents/claude"
	"github.com/umputun/agterm-hub/app/agterm"
	"github.com/umputun/agterm-hub/app/board"
	"github.com/umputun/agterm-hub/app/config"
	"github.com/umputun/agterm-hub/app/ctl"
	"github.com/umputun/agterm-hub/app/inbox/forge"
	"github.com/umputun/agterm-hub/app/inbox/messages"
	"github.com/umputun/agterm-hub/app/proc"
	"github.com/umputun/agterm-hub/app/sessions"
	"github.com/umputun/agterm-hub/app/setup"
	"github.com/umputun/agterm-hub/app/store"
	"github.com/umputun/agterm-hub/app/summary"
	"github.com/umputun/agterm-hub/app/updates"
	"github.com/umputun/agterm-hub/app/web"
	"github.com/umputun/agterm-hub/app/words"
)

const (
	looksEvery = time.Second
	// judgesAtOnce is how many agents judge at once, over all lists
	judgesAtOnce = 4
	emptyFor     = 5 * time.Minute // without a window until the server ends
	leaveTime    = 10 * time.Second
	againEvery   = 5 * time.Second // between two looks for an agterm that did not answer

	// Record is the file of the record in the state folder
	Record = "hub.db"

	// Origins is the folder of what the user's own texts were made from
	Origins = "built-in"
)

// Runner runs a program to its end and gives what it printed. A proc.Exec is one.
type Runner interface {
	// Run fails with exec.ErrNotFound without the program, and with a proc.ExitError when it failed.
	Run(ctx context.Context, cmd proc.Command) ([]byte, error)
}

// Doer sends a request. An http.Client is one.
type Doer interface {
	Do(req *http.Request) (*http.Response, error)
}

// Params are what a Server works with.
type Params struct {
	Folder  string // the state folder
	Home    string // the home folder of the user
	Machine string // the name of this Mac in the record
	Program string // the hub as the sessions and their hooks call it
	Version string // of this program. A client with another one has the server end, and a newer release takes over by itself
	Config  *config.Config
	Run     Runner                                    // starts gh, glab, git and the models that judge or write a summary
	Client  Doer                                      // asks what has no program
	Pick    func(ctx context.Context) (string, error) // has the user pick a folder, "" for none
	Setup   func(key, socket string) Setup            // the setup for an agterm, with the key the user picked or ""
	// Installed is what setup put into the agents, nil when nobody looks after it
	Installed Installed
	// Looks is the time between two looks at the settings and at what is due at the forges, a second when it is 0
	Looks time.Duration
}

// Server has all windows.
type Server struct {
	Params
	agterms   agterms
	store     *store.Store
	words     *words.Words
	claude    *claude.Agent // gets the hooks
	sessions  *sessions.Sessions
	agents    *agents.Registry
	forges    *forge.Manager
	messages  *messages.Manager
	updates   *updates.Updates
	next      *successor // for watch alone, but for its version
	gate      gate
	origins   *config.Origins
	mine      atomic.Pointer[mine]
	renewing  atomic.Bool
	telling   atomic.Int64 // commands of the user that run for a delivered text
	summaries *summary.Writer
	base      string          // address of the page, without a token
	life      context.Context // ends with the server
	running   sync.WaitGroup  // the windows
	began     float64
	taken     chan struct{} // closed once the recorded hubs were looked for
	stop      func()        // has the server end

	setting sync.Mutex // held while setup is at work
	looking sync.Mutex // held while the files of the user are looked at, or an older look could take back what he just did
	picking sync.Mutex // held while the dialog for a folder is open
	opening sync.Mutex // held while a hub is looked for or made, so that two presses make one

	mu      sync.RWMutex
	windows map[string]*window
	waiting map[string]store.Hub // those whose agterm did not answer yet
	since   time.Time            // when the last window ended, or the server started
}

// Paths in the state folder.
func (p Params) path(name string) string { return filepath.Join(p.Folder, name) }

// Socket is where the server of a state folder listens.
func Socket(folder string) string { return filepath.Join(folder, "hub.sock") }

// Run serves until the context ends, or until no window has had a hub for a while. The caller has the Lock
// of the state folder. It is ErrNewer when the caller has to start the program anew, which is a newer one by then.
func Run(ctx context.Context, p Params) (err error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	s := &Server{
		Params:  p,
		life:    ctx,
		stop:    cancel,
		windows: map[string]*window{},
		waiting: map[string]store.Hub{},
		taken:   make(chan struct{}),
		since:   time.Now(),
		began:   store.Now(),
		next:    &successor{Params: p},
		gate:    gate{begun: map[string]time.Time{}},
	}
	if err = s.open(ctx); err != nil {
		return err
	}
	defer func() { err = errors.Join(err, s.close()) }()

	pages, err := (&net.ListenConfig{}).Listen(ctx, "tcp", "127.0.0.1:0")
	if err != nil {
		return fmt.Errorf("open a port for the page: %w", err)
	}
	s.base = "http://" + pages.Addr().String() + "/?t="
	page, err := web.NewPage(filepath.Join(p.Home, agtermSettings), s.pageSettings)
	if err != nil {
		return errors.Join(err, pages.Close())
	}
	socket, err := ctl.Listen(ctx, Socket(p.Folder))
	if err != nil {
		return errors.Join(err, pages.Close())
	}
	// a hook that asks before its window is there has to hear that there is a hub
	hubs, err := s.store.Hubs(ctx)
	if err != nil {
		return errors.Join(err, socket.Close(), pages.Close())
	}
	for _, h := range hubs {
		s.await(h, true)
	}
	log.Printf("[INFO] agterm-hub %s runs at %s", p.Version, s.base)

	ends := make(chan error, 3)
	var parts sync.WaitGroup
	part := func(run func() error) { parts.Go(func() { ends <- run() }) }
	part(func() error {
		params := web.Params{
			Windows:     s.byToken,
			Page:        page,
			Preferences: preferences{s.origins, s.words, s.Home, s.lookAtMine},
			Updates:     news{s},
		}
		return web.New(params).Run(ctx, pages)
	})
	part(func() error { return ctl.Serve(ctx, socket, s) })
	part(func() error { return s.watch(ctx) })
	parts.Go(func() { s.tellFacts(ctx) })
	parts.Go(func() { s.summaries.Run(ctx) })
	parts.Go(func() { s.updates.Serve(ctx) })
	parts.Go(func() { s.renew(ctx) })
	err = <-ends
	cancel()
	limit := leaveTime
	if errors.Is(err, ErrNewer) {
		limit = handTime
	}
	s.leave(&parts, limit)
	for {
		select {
		case more := <-ends:
			err = errors.Join(err, more)
		default:
			return err
		}
	}
}

// leave gives what is at work some time to end, such as a session that is being opened.
func (s *Server) leave(parts *sync.WaitGroup, limit time.Duration) {
	done := make(chan struct{})
	go func() {
		parts.Wait()
		s.running.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(limit):
		log.Printf("[WARN] the server ends while something is still at work")
	}
}

func (s *Server) open(ctx context.Context) error {
	var err error
	if s.store, err = store.Open(ctx, s.path(Record), s.Machine); err != nil {
		return err //nolint:wrapcheck // it says what it did
	}
	s.words = words.New(s.Config, s.Program)
	s.origins = s.Config.Origins(s.path(Origins))
	judges := make(chan struct{}, judgesAtOnce)
	s.forges, err = forge.New(ctx, forge.Options{
		Database: s.path("items.db"),
		Pictures: s.path("pictures"),
		Run:      s.Run,
		Client:   s.Client,
		Settings: s.forgeSettings(),
		Places:   judges,
		Text:     s.Config.Text,
		Drafted:  func() ([]int64, error) { return s.drafted(s.forges.Name()) },
		Now:      now,
	})
	if err != nil {
		return errors.Join(err, s.store.Close())
	}
	s.messages, err = messages.New(ctx, messages.Options{
		Database: s.path("messages.db"),
		Run:      s.Run,
		Settings: s.messageSettings(),
		Places:   judges,
		Text:     s.Config.Text,
		Drafted:  func() ([]int64, error) { return s.drafted(s.messages.Name()) },
		Now:      now,
	})
	if err != nil {
		return errors.Join(err, s.forges.Close(), s.store.Close())
	}
	s.claude = s.coder(&claude.Live{
		Store:  s.store,
		Words:  func(a agents.Agent) claude.Words { return s.words.For(a) },
		Path:   s.path("panes.json"),
		Serves: s.serves,
		Now:    store.Now,
		After:  s.delivered,
	})
	s.agents = agents.NewRegistry(s.claude)
	s.sessions = sessions.New(sessions.Params{
		Agterm:   func(socket string) sessions.Agterm { return s.agterms.at(socket) },
		Agents:   s.agents,
		Settings: s.Config.Settings,
		Words:    s.words,
		Folder:   s.Folder,
		Home:     s.Home,
		Ready:    s.ready,
	})
	s.summaries = summary.New(s.Config, s.summarySettings)
	s.updates = updates.New(updates.Params{
		Version: s.Version,
		Program: s.Program,
		Path:    s.path("updates.json"),
		Client:  s.Client,
		Run:     s.Run,
		On:      func() bool { return s.Config.Settings().LookForUpdates },
		Now:     time.Now,
	})
	return nil
}

func (s *Server) close() error {
	return errors.Join(s.messages.Close(), s.forges.Close(), s.store.Close())
}

// watch does what is due each second, and returns when no window has had a hub for a while or a newer version takes over.
func (s *Server) watch(ctx context.Context) error {
	ticker := time.NewTicker(cmp.Or(s.Looks, looksEvery))
	defer ticker.Stop()
	asked, read := s.forgeSettings(), s.messageSettings()
	settings := newWatched(s.Config, func() {
		if now := s.forgeSettings(); !reflect.DeepEqual(now, asked) {
			asked = now
			s.forges.Set(now)
		}
		if now := s.messageSettings(); !reflect.DeepEqual(now, read) {
			read = now
			s.messages.Set(now)
		}
	})
	s.resume(ctx)
	close(s.taken)
	looked := time.Now()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
		if ctx.Err() != nil {
			return nil
		}
		settings.look()
		s.forges.Tick()
		s.messages.Tick()
		if time.Since(looked) >= againEvery {
			s.resume(ctx)
			looked = time.Now()
		}
		if s.empty() {
			log.Printf("[INFO] no window has a hub any more")
			return nil
		}
		if s.handsOver(ctx) {
			return ErrNewer
		}
	}
}

func (s *Server) empty() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.windows) == 0 && time.Since(s.since) >= emptyFor
}

// tellFacts reads how the finished tasks ran, which can take a while for a long transcript.
func (s *Server) tellFacts(ctx context.Context) {
	ticker := time.NewTicker(2 * cmp.Or(s.Looks, looksEvery))
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		for _, w := range s.all() {
			for more := true; more && ctx.Err() == nil; {
				var err error
				if more, err = w.TellFacts(ctx); err != nil && ctx.Err() == nil {
					log.Printf("[WARN] tell how the tasks of window %s ran: %v", w.hub.Window, err)
				}
			}
		}
	}
}

func token() string {
	data := make([]byte, 32)
	_, _ = rand.Read(data) // it never fails
	return base64.RawURLEncoding.EncodeToString(data)
}

var (
	_ ctl.Handler    = (*Server)(nil)
	_ web.Window     = (*window)(nil)
	_ Setup          = (*setup.Setup)(nil)
	_ forge.Doer     = (*http.Client)(nil)
	_ agents.Agent   = (*claude.Agent)(nil)
	_ board.Agterm   = (*agterm.Client)(nil)
	_ board.Center   = (*sessions.Center)(nil)
	_ board.Lists    = (*forge.Manager)(nil)
	_ board.Forges   = (*forge.Manager)(nil)
	_ board.Sessions = (*sessions.Sessions)(nil)
)
