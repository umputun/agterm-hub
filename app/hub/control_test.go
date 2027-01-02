package hub

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jessevdk/go-flags"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/agterm/agtermtest"
	"github.com/umputun/agterm-hub/app/board"
	"github.com/umputun/agterm-hub/app/ctl"
	"github.com/umputun/agterm-hub/app/store"
)

func TestParseControl(t *testing.T) {
	tests := []struct {
		line string
		want Controlling
		err  string
	}{
		{"tasks", Controlling{Name: "tasks", Front: true}, ""},
		{"task 12", Controlling{Name: "task", Tasks: []int64{12}, Front: true}, ""},
		{"snooze 12 13 --for 4h", Controlling{Name: "snooze", Tasks: []int64{12, 13}, For: "4h", Front: true}, ""},
		{"task 012", Controlling{Name: "task", Tasks: []int64{12}, Front: true}, ""},
		{"stop 012 08", Controlling{Name: "stop", Tasks: []int64{12, 8}, Front: true}, ""},
		{"stop 12 13", Controlling{Name: "stop", Tasks: []int64{12, 13}, Front: true}, ""},
		{"show --no-front 12", Controlling{Name: "show", Tasks: []int64{12}}, ""},
		{"stop", Controlling{}, "the required argument `TASK (at least 1 argument)` was not provided"},
		{"stop all", Controlling{}, "all is no number of a task"},
		{"task 12 13", Controlling{}, "task does not take 13"},
		{"answer 12 --question 481", Controlling{}, "the text is missing, which is always the last argument"},
		{"answer --question 481 12", Controlling{}, "the text is missing, which is always the last argument"},
		{"snooze 12", Controlling{}, "the required flag `--for' was not specified"},
		{"snooze 12 --for 3h", Controlling{}, "Invalid value `3h' for option `--for'. Allowed values are: 1h, 4h, 8h, 1d, 2d or 1w"},
	}
	for _, tt := range tests {
		got, err := ParseControl(strings.Fields(tt.line))
		if tt.err != "" {
			require.EqualError(t, err, tt.err, tt.line)
			continue
		}
		require.NoError(t, err, tt.line)
		assert.Equal(t, tt.want, got, tt.line)
	}
}

func TestParseControl_ATextIsTheLastArgumentWhateverItLooksLike(t *testing.T) {
	for _, text := range []string{"fix it", "-x", "--help", "--title=b", "--", "TEXT", ""} {
		got, err := ParseControl([]string{"send", "12", text})
		require.NoError(t, err, text)
		assert.Equal(t, Controlling{Name: "send", Tasks: []int64{12}, Front: true, New: board.NewTask{Text: text}}, got)

		got, err = ParseControl([]string{"answer", "12", "--question", "481", text})
		require.NoError(t, err, text)
		assert.Equal(t, Controlling{Name: "answer", Tasks: []int64{12}, Front: true, Question: 481, New: board.NewTask{Text: text}}, got)

		want := Controlling{Name: "new", Front: true, New: board.NewTask{Project: "../app", Title: "a", Text: text}}
		got, err = ParseControl([]string{"new", "--project", "../app", "--title", "a", text})
		require.NoError(t, err, text)
		assert.Equal(t, want, got)
		want.New.Project = "/home/user/app"
		got, err = ParseControl(got.From("/home/user/site", nil))
		require.NoError(t, err, text)
		assert.Equal(t, want, got)
	}
	for _, args := range [][]string{{"send", "--help"}, {"new", "--help"}} {
		_, err := ParseControl(args)
		var help *flags.Error
		require.ErrorAs(t, err, &help)
		assert.Equal(t, flags.ErrHelp, help.Type)
	}
	for _, args := range [][]string{{"send", "12"}, {"answer", "12", "yes"}, {"answer", "12", "--question", "481"}, {"answer", "12", "--question", "x", "yes"}, {"send", "12", "13", "fix it"}, {"new", "--title", "a", "fix it"}, {"new", "--project", "/p", "--title", "a"}} {
		_, err := ParseControl(args)
		require.Error(t, err, "%v", args)
	}
}

func TestParseControl_EachCommandIsInTheDocsAndTheSkill(t *testing.T) {
	_, err := ParseControl([]string{"--help"})
	var help *flags.Error
	require.ErrorAs(t, err, &help)
	_, list, found := strings.Cut(help.Message, "Available commands:\n")
	require.True(t, found)
	names := regexp.MustCompile(`(?m)^ +([a-z]+) `).FindAllStringSubmatch(list, -1)
	require.NotEmpty(t, names)
	for _, page := range []string{"../../docs/commands.md", "../setup/files/SKILL.md"} {
		text, err := os.ReadFile(page)
		require.NoError(t, err)
		for _, name := range names {
			assert.Regexp(t, `ctl `+name[1]+`\b`, string(text), page)
		}
	}
}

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
	_, err = r.ask(store.Caller{Window: r.app.Window(), Session: session, Pane: node.Left.ID, Conversation: "C1"}, Add, "Fix the lexer")
	require.NoError(t, err)
	run := func(args ...string) string {
		var said string
		require.Eventually(t, func() bool {
			said, err = r.ask(store.Caller{}, Control, args...)
			return err == nil && strings.Contains(said, `"task":1`)
		}, patience, 20*time.Millisecond)
		return said
	}
	assert.Contains(t, run("tasks"), `"missing":["W2"]}`)
	assert.Contains(t, run("task", "1"), `"title":"Fix the lexer"`)
	assert.Equal(t, []string{"task 1: Its session is gone. Take it off the list with: ctl remove"}, Refusals(run("stop", "1")))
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
	_, err := r.ask(store.Caller{Window: behind}, Open)
	require.NoError(t, err)
	require.Eventually(t, func() bool {
		said, e := r.ask(store.Caller{}, Control, "projects")
		return e == nil && strings.Contains(said, app) && strings.Contains(said, tool)
	}, patience, 20*time.Millisecond)

	for i, tt := range []struct{ project, window string }{{app, front}, {site, behind}, {neighbor, front}, {apart, behind}} {
		said, e := r.ask(store.Caller{}, Control, "new", "--project="+tt.project, "--title=fix it", "fix it")
		require.NoError(t, e, tt.project)
		assert.JSONEq(t, fmt.Sprintf(`{"tasks": [{"task": %d}]}`, i+1), said)
		said, e = r.ask(store.Caller{}, Control, "task", strconv.Itoa(i+1))
		require.NoError(t, e)
		assert.Contains(t, said, `"window":"`+tt.window+`"`, tt.project)
	}
	_, err = r.ask(store.Caller{}, Control, "new", "--project="+r.Home, "--title=fix it", "fix it")
	require.EqualError(t, err, board.ErrNoProject.Error())

	r.app.ChangeWindow(behind, func(w *agtermtest.Window) { w.Closed = true })
	_, err = r.ask(store.Caller{}, Control, "new", "--project="+apart, "--title=fix it", "fix it")
	require.EqualError(t, err, errNoWindow.Error())
	_, err = r.ask(store.Caller{}, Control, "task", "5")
	require.EqualError(t, err, "There is no task 5")
}
