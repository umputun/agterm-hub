package hub

import (
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/agterm/agtermtest"
	"github.com/umputun/agterm-hub/app/board"
	"github.com/umputun/agterm-hub/app/config"
	"github.com/umputun/agterm-hub/app/ctl"
	"github.com/umputun/agterm-hub/app/hub/mocks"
	"github.com/umputun/agterm-hub/app/proc"
	"github.com/umputun/agterm-hub/app/store"
)

const patience = 10 * time.Second

// rig is a state folder with a stand-in of agterm, whose panes play the programs that are started in them.
type rig struct {
	Params
	t   *testing.T
	app *agtermtest.App
	end func() error // waits until the server that runs has ended by itself
}

type noPrograms struct{}

func (noPrograms) Run(context.Context, proc.Command) ([]byte, error) {
	return nil, &proc.ExitError{Code: 1}
}

func newRig(t *testing.T) *rig {
	t.Helper()
	// the folder of a test can be too long for the path of a socket
	root, err := os.MkdirTemp("", "hub")
	require.NoError(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	cfg, err := config.Load(filepath.Join(root, "config"))
	require.NoError(t, err)
	r := &rig{t: t}
	r.Params = Params{Folder: filepath.Join(root, "state"), Home: filepath.Join(root, "home"), Machine: "mac", Program: "/bin/agterm-hub",
		Config: cfg, Run: noPrograms{}, Client: http.DefaultClient}
	r.Setup = func(string, string) Setup { return &mocks.SetupMock{ReadyFunc: func() bool { return true }} }
	r.app = agtermtest.Start(t, func(a *agtermtest.App) { a.OnCommand = r.play })
	return r
}

func (r *rig) play(c agtermtest.Command) {
	if c.Cmd != "session.restart" {
		return
	}
	r.app.ChangeSession(c.Session, func(s *agtermtest.Session) {
		s.Left.Foreground, s.Left.Shell, s.Left.Lead = []string{"claude"}, "", "leader"
		s.Left.Screen, s.Left.Cursor = "────────────\n❯ \n────────────\n", 2
	})
}

// run is a server as the program runs it.
func (r *rig) run(ctx context.Context) error {
	l, err := Take(ctx, r.Folder)
	if err != nil {
		return err
	}
	defer l.Release()
	return Run(ctx, r.Params)
}

// serve runs a server until its result is called, which gives what the server ended with.
func (r *rig) serve() (stop func() error) {
	r.t.Helper()
	ctx, cancel := context.WithCancel(r.t.Context())
	ended := make(chan error, 1)
	go func() { ended <- r.run(ctx) }()
	var once bool
	r.end = func() error {
		if once {
			return nil
		}
		once = true
		return <-ended
	}
	end := r.end
	stop = func() error {
		cancel()
		return end()
	}
	r.t.Cleanup(func() { _ = stop() })
	require.Eventually(r.t, func() bool {
		_, err := ctl.Run(ctx, Socket(r.Folder), ctl.Request{Name: ctl.Asks})
		return err == nil
	}, patience, 5*time.Millisecond)
	return stop
}

func (r *rig) ask(by store.Caller, name string, args ...string) (string, error) {
	return ctl.Run(r.t.Context(), Socket(r.Folder), ctl.Request{Name: name, Args: args, Caller: by, Entrypoint: "cli", Socket: r.app.Socket()}) //nolint:wrapcheck // the tests compare it
}

// open presses the key in a session and gives the address of the page once it is there.
func (r *rig) open(pressed string) string {
	r.t.Helper()
	_, err := r.ask(store.Caller{Window: r.app.Window(), Session: pressed}, ctl.Open)
	require.NoError(r.t, err)
	return r.page()
}

func (r *rig) hub() agtermtest.Session {
	all := r.app.Sessions()
	at := slices.IndexFunc(all, func(s agtermtest.Session) bool { return s.Name == "agterm-hub" })
	if at < 0 {
		return agtermtest.Session{}
	}
	return all[at]
}

func (r *rig) page() string {
	r.t.Helper()
	var res string
	require.Eventually(r.t, func() bool {
		pages := r.hub().Overlays
		if len(pages) == 1 {
			res = pages[0].Source
		}
		return len(pages) == 1
	}, patience, 5*time.Millisecond)
	return res
}

func get(t *testing.T, url string) (int, string) {
	t.Helper()
	code, body, err := request(t.Context(), http.MethodGet, url, "")
	require.NoError(t, err)
	return code, body
}

func post(t *testing.T, url, text string) (int, string) {
	t.Helper()
	code, body, err := request(t.Context(), http.MethodPost, url, text)
	require.NoError(t, err)
	return code, body
}

func request(ctx context.Context, method, url, text string) (code int, body string, err error) {
	req, err := http.NewRequestWithContext(ctx, method, url, strings.NewReader(text))
	if err != nil {
		return 0, "", err //nolint:wrapcheck // of a test
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, "", err //nolint:wrapcheck // of a test
	}
	defer res.Body.Close()
	data, err := io.ReadAll(res.Body)
	return res.StatusCode, string(data), err
}

func TestRun_TheKeyOpensOneHubWithItsPage(t *testing.T) {
	r := newRig(t)
	project := r.app.AddSession(agtermtest.Session{Name: "app", Cwd: r.Home, Selected: true})
	r.serve()
	url := r.open(project)
	assert.Equal(t, []any{"claude", true}, []any{r.hub().Left.Foreground[0], r.hub().Selected})

	code, body := get(t, url)
	assert.Equal(t, http.StatusOK, code)
	assert.Contains(t, body, "<title>")
	code, body = get(t, strings.Replace(url, "/?", "/api/state?", 1))
	assert.Equal(t, http.StatusOK, code, body)
	code, _ = get(t, url[:len(url)-3]+"abc")
	assert.Equal(t, http.StatusForbidden, code)

	r.app.Select(project)
	assert.Equal(t, url, r.open(project))
	assert.Len(t, r.app.Requests("session.new"), 1)
	assert.True(t, r.hub().Selected)
	require.ErrorIs(t, r.run(t.Context()), ErrRunning)
}

func TestRun_TheNextServerTakesUpTheHubs(t *testing.T) {
	r := newRig(t)
	stop := r.serve()
	old := r.open("")
	hub := r.hub().ID
	require.NoError(t, stop())
	r.serve()
	require.Eventually(t, func() bool { pages := r.hub().Overlays; return len(pages) == 1 && pages[0].Source != old }, patience, 5*time.Millisecond)
	assert.Equal(t, hub, r.hub().ID)
	assert.Len(t, r.app.Requests("session.new"), 1)
	assert.Len(t, r.app.Requests("session.restart"), 1, "the supervisor goes on")
	code, _ := get(t, r.page())
	assert.Equal(t, http.StatusOK, code)
}

func TestRun_AClosedHubEndsItsWindowAndTheKeyMakesANewOne(t *testing.T) {
	r := newRig(t)
	r.serve()
	r.open("")
	first := r.hub()
	by := store.Caller{Window: r.app.Window(), Session: "S1", Pane: "P1", Conversation: "C1"}
	_, err := r.ask(by, "history")
	require.Error(t, err)
	require.NotEqual(t, errNoHub, err)

	r.app.Close(first.ID)
	r.open("")
	assert.NotEqual(t, first.ID, r.hub().ID)
	r.app.Close(r.hub().ID)
	require.Eventually(t, func() bool {
		_, err := r.ask(by, "history")
		return err == errNoHub //nolint:errorlint // it comes over a socket as it is
	}, patience, 20*time.Millisecond)
}

func TestRun_ARestoreAfterAStartOfAgtermPutsThePageBack(t *testing.T) {
	r := newRig(t)
	r.serve()
	r.open("")
	r.app.ChangeSession(r.hub().ID, func(s *agtermtest.Session) { s.Overlays = nil })
	_, err := r.ask(store.Caller{}, ctl.Restore)
	require.NoError(t, err)
	r.page()
	assert.Len(t, r.app.Requests("session.restart"), 1)
}

func TestServer_AddPutsASessionOnThePageOfItsWindow(t *testing.T) {
	r := newRig(t)
	session := r.app.AddSession(agtermtest.Session{Name: "app", Cwd: r.Home})
	node, _ := r.app.Session(session)
	by := store.Caller{Window: r.app.Window(), Session: session, Pane: node.Left.ID, Conversation: "C1"}
	r.serve()
	said, err := r.ask(by, ctl.Add, "Fix the lexer")
	require.NoError(t, err)
	assert.Empty(t, said, "no window has a hub")

	r.open("")
	said, err = r.ask(by, ctl.Add, "Fix the lexer")
	require.NoError(t, err)
	assert.Contains(t, said, "task 1\n")
	said, err = r.ask(by, "need", "Merge it?", "Yes")
	require.NoError(t, err)
	assert.Contains(t, said, "ok")
	said, err = r.ask(by, ctl.Asks)
	require.NoError(t, err)
	assert.True(t, strings.HasSuffix(said, "\nMerge it?"), said)

	said, err = Look(t.Context(), r.Params, by, "task", []string{"1"})
	require.NoError(t, err)
	assert.Contains(t, said, "Fix the lexer")
	said, err = Look(t.Context(), r.Params, by, "tasks", []string{"lexer"})
	require.NoError(t, err)
	assert.Contains(t, said, "Fix the lexer")

	for _, args := range [][]string{{}, {"a", "--from", "No Name"}, {"a", "--wrong"}} {
		_, err = r.ask(by, ctl.Add, args...)
		var refused store.RefusedError
		require.ErrorAs(t, err, &refused, "%v", args)
	}
}

func TestServer_WindowsBesideAHubAreThoseOfItsAgterm(t *testing.T) {
	s := &Server{windows: map[string]*window{}}
	for _, h := range []store.Hub{{Window: "a", Socket: "/one"}, {Window: "b", Socket: "/one"}, {Window: "c", Socket: "/two"}} {
		s.windows[h.Window] = &window{hub: h, Window: board.New(board.Params{Hub: h})}
	}
	assert.Equal(t, []*board.Window{s.windows["b"].Window}, s.beside(store.Hub{Window: "a", Socket: "/one"}))
	assert.Empty(t, s.beside(store.Hub{Window: "c", Socket: "/two"}))
}

func TestLook_SaysWhenThereIsNothing(t *testing.T) {
	r := newRig(t)
	_, err := Look(t.Context(), r.Params, store.Caller{Window: "W1"}, "tasks", nil)
	require.Equal(t, errNoHub, err)
	stop := r.serve()
	r.open("")
	require.NoError(t, stop())
	_, err = Look(t.Context(), r.Params, store.Caller{Window: "W1"}, "tasks", nil)
	require.Equal(t, errNoHub, err)
	_, err = Look(t.Context(), r.Params, store.Caller{}, "approval", []string{"R1"})
	require.EqualError(t, err, "This review was not approved in the hub")
	_, err = Look(t.Context(), r.Params, store.Caller{Window: r.app.Window()}, "task", []string{"one"})
	require.EqualError(t, err, "Usage: task NUMBER")
}
