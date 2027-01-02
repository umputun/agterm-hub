package hub

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/agterm/agtermtest"
	"github.com/umputun/agterm-hub/app/board"
	"github.com/umputun/agterm-hub/app/ctl"
	"github.com/umputun/agterm-hub/app/store"
)

// controlled is a server with its record and nothing that runs. Its windows had no round yet.
func controlled(t *testing.T, windows ...string) *Server {
	t.Helper()
	record, err := store.Open(t.Context(), filepath.Join(t.TempDir(), "hub.db"), "mac")
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, record.Close()) })
	s := &Server{store: record, windows: map[string]*window{}, waiting: map[string]store.Hub{}}
	for _, id := range windows {
		h := store.Hub{Window: id}
		s.windows[id] = &window{hub: h, Window: board.New(board.Params{Hub: h, Store: record})}
	}
	return s
}

func (s *Server) taskOf(t *testing.T, id string) int64 {
	t.Helper()
	task, _, err := s.store.Join(t.Context(), store.Joining{About: "it", Task: store.Task{Window: id, Session: "S of " + id, Pane: "P", Conversation: "C", Title: "it", Source: "session"}})
	require.NoError(t, err)
	return task.ID
}

func TestServer_ControlNamesTheWindowsItCannotRead(t *testing.T) {
	ask := func(s *Server, args ...string) (string, error) {
		return s.control(t.Context(), ctl.Request{Args: args})
	}

	s := controlled(t)
	for _, name := range []string{"tasks", "projects"} {
		said, err := ask(s, name)
		require.NoError(t, err)
		assert.JSONEq(t, `{"`+name+`": [], "missing": []}`, said)
		assert.NotContains(t, said, "null")
	}

	s.waiting["W2"] = store.Hub{Window: "W2"}
	_, err := ask(s, "tasks")
	require.ErrorIs(t, err, ctl.ErrStarting, "no window is there yet")

	away, closed := s.taskOf(t, "W2"), s.taskOf(t, "W3")
	said, err := ask(s, "stop", "99", "1", "2", "1")
	require.NoError(t, err)
	assert.Equal(t, []int64{1, 2}, []int64{away, closed})
	assert.JSONEq(t, `{"tasks": [{"task": 99, "error": "There is no task 99"}, {"task": 1, "error": "`+errAway.Error()+`"},
		{"task": 2, "error": "The agterm window of this task is closed, or has no agterm-hub"}]}`, said)

	s = controlled(t, "W1")
	task := s.taskOf(t, "W1")
	for _, args := range [][]string{{"tasks"}, {"projects"}, {"task", "1"}, {"stop", "99", "1"}, {"send", "1", "hi"},
		{"new", "--project=/p/app", "--title=it", "hi"}} {
		_, err = ask(s, args...)
		require.ErrorIs(t, err, ctl.ErrStarting, "%v", args)
	}
	now, err := s.store.Task(t.Context(), "W1", task)
	require.NoError(t, err)
	assert.Empty(t, now.Stage)
}

func TestServer_ControlOfATaskFromNoWindow(t *testing.T) {
	r := newRig(t)
	require.NoError(t, os.MkdirAll(r.Folder, 0o700))
	record, err := store.Open(t.Context(), r.path(Record), r.Machine)
	require.NoError(t, err)
	require.NoError(t, record.SaveHub(t.Context(), store.Hub{Window: "W2", Session: "H", Socket: filepath.Join(r.Home, "gone.sock")}))
	require.NoError(t, record.Close())
	session := r.app.AddSession(agtermtest.Session{Name: "app", Cwd: r.Home})
	node, _ := r.app.Session(session)
	r.serve()
	r.open("")
	_, err = r.ask(store.Caller{Window: r.app.Window(), Session: session, Pane: node.Left.ID, Conversation: "C1"}, ctl.Add, "Fix the lexer")
	require.NoError(t, err)
	run := func(args ...string) string {
		var said string
		require.Eventually(t, func() bool {
			said, err = r.ask(store.Caller{}, ctl.Control, args...)
			return err == nil && strings.Contains(said, `"task":1`)
		}, patience, 20*time.Millisecond)
		return said
	}
	assert.Contains(t, run("tasks"), `"missing":["W2"]}`)
	assert.Contains(t, run("task", "1"), `"title":"Fix the lexer"`)
	assert.Equal(t, []string{"task 1: Its session is gone. Take it off the list with: ctl remove"}, ctl.Refusals(run("stop", "1")))
}

func TestServer_ControlOpensATaskInTheRightWindow(t *testing.T) {
	r := newRig(t)
	repo := func(name string) string {
		at := filepath.Join(r.Home, name)
		require.NoError(t, os.MkdirAll(filepath.Join(at, ".git"), 0o700))
		require.NoError(t, os.WriteFile(filepath.Join(at, ".git", "HEAD"), nil, 0o600))
		return at
	}
	app, site, tool, neighbor, apart := repo("work/app"), repo("work/site"), repo("tools/tool"), repo("work/neighbor"), repo("tools/other")
	front := r.app.Window()
	r.app.ChangeWindow(front, func(w *agtermtest.Window) { w.Name = "main" })
	behind := r.app.AddWindow(agtermtest.Window{Name: "aside"})
	r.app.AddSession(agtermtest.Session{Name: "app", Workspace: "own", Cwd: app})
	r.app.AddSession(agtermtest.Session{Window: behind, Name: "site", Workspace: "own", Cwd: site})
	r.app.AddSession(agtermtest.Session{Window: behind, Name: "tool", Workspace: "own", Cwd: tool})
	r.serve()
	r.open("")
	_, err := r.ask(store.Caller{Window: behind}, ctl.Open)
	require.NoError(t, err)
	require.Eventually(t, func() bool {
		said, e := r.ask(store.Caller{}, ctl.Control, "projects")
		return e == nil && strings.Contains(said, app) && strings.Contains(said, tool)
	}, patience, 20*time.Millisecond)

	for i, tt := range []struct{ project, window string }{{app, front}, {site, behind}, {neighbor, front}, {apart, behind}} {
		said, e := r.ask(store.Caller{}, ctl.Control, "new", "--project="+tt.project, "--title=fix it", "fix it")
		require.NoError(t, e, tt.project)
		assert.JSONEq(t, fmt.Sprintf(`{"tasks": [{"task": %d}]}`, i+1), said)
		said, e = r.ask(store.Caller{}, ctl.Control, "task", strconv.Itoa(i+1))
		require.NoError(t, e)
		assert.Contains(t, said, `"window":"`+tt.window+`"`, tt.project)
	}
	_, err = r.ask(store.Caller{}, ctl.Control, "new", "--project="+r.Home, "--title=fix it", "fix it")
	require.EqualError(t, err, board.ErrNoProject.Error())

	r.app.ChangeWindow(behind, func(w *agtermtest.Window) { w.Closed = true })
	_, err = r.ask(store.Caller{}, ctl.Control, "new", "--project="+apart, "--title=fix it", "fix it")
	require.EqualError(t, err, errNoWindow.Error())
	_, err = r.ask(store.Caller{}, ctl.Control, "task", "5")
	require.EqualError(t, err, "There is no task 5")
}
