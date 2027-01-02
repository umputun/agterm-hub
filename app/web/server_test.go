package web

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	log "github.com/go-pkgz/lgr"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/board"
	"github.com/umputun/agterm-hub/app/board/mail"
	"github.com/umputun/agterm-hub/app/board/questions"
	"github.com/umputun/agterm-hub/app/board/tasks"
	"github.com/umputun/agterm-hub/app/config"
	"github.com/umputun/agterm-hub/app/inbox"
	"github.com/umputun/agterm-hub/app/store"
	"github.com/umputun/agterm-hub/app/web/mocks"
)

const testToken = "secret"

func newServer(t *testing.T, win *mocks.WindowMock) *Server {
	t.Helper()
	page, err := NewPage("", func() Settings { return Settings{Clock: 10} })
	require.NoError(t, err)
	cfg, err := config.Load(filepath.Join(t.TempDir(), "agterm-hub"))
	require.NoError(t, err)
	updates := &mocks.UpdatesMock{EnterFunc: func() (func(), bool) { return func() {}, true }}
	return New(Params{Windows: func(token string) (Window, bool) { return win, token == testToken }, Page: page, Preferences: noProblems{cfg.Origins(filepath.Join(t.TempDir(), "built-in"))}, Updates: updates})
}

func ask(s *Server, method, path, body string, header ...string) *httptest.ResponseRecorder {
	sep := "?"
	if strings.Contains(path, "?") {
		sep = "&"
	}
	r := httptest.NewRequest(method, path+sep+"t="+testToken, strings.NewReader(body))
	r.Host = "127.0.0.1:4000"
	for i := 0; i+1 < len(header); i += 2 {
		r.Header.Set(header[i], header[i+1])
	}
	w := httptest.NewRecorder()
	s.http.Handler.ServeHTTP(w, r)
	return w
}

func TestServer_OnlyThePageOfAWindowGetsIn(t *testing.T) {
	win := &mocks.WindowMock{DetailsFunc: func(context.Context, int64) (any, error) { return "in", nil }}
	s := newServer(t, win)
	tests := []struct {
		name, host, token string
		code              int
	}{
		{"own port", "127.0.0.1:4000", testToken, 200},
		{"port of a phone", "127.0.0.1:65535", testToken, 200},
		{"a name", "localhost:4000", testToken, 403},
		{"a name that points here", "evil.example.com:4000", testToken, 403},
		{"no port", "127.0.0.1", testToken, 403},
		{"port 0", "127.0.0.1:0", testToken, 403},
		{"port too high", "127.0.0.1:65536", testToken, 403},
		{"more after the port", "127.0.0.1:4000.example.com", testToken, 403},
		{"wrong token", "127.0.0.1:4000", "other", 403},
		{"no token", "127.0.0.1:4000", "", 403},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, path := range []string{"/api/task", "/nowhere"} {
				r := httptest.NewRequest(http.MethodGet, path+"?t="+tt.token, http.NoBody)
				r.Host = tt.host
				w := httptest.NewRecorder()
				s.http.Handler.ServeHTTP(w, r)
				want := tt.code
				if want == 200 && path == "/nowhere" {
					want = 404
				}
				assert.Equal(t, want, w.Code, path)
				if want != 200 {
					var got map[string]string
					require.NoError(t, json.Unmarshal(w.Body.Bytes(), &got))
					assert.NotEmpty(t, got["error"])
				}
			}
		})
	}
}

func TestServer_AnotherSiteCannotPost(t *testing.T) {
	tests := []struct {
		name   string
		header []string
		code   int
	}{
		{"a program", nil, 200},
		{"the page", []string{"Origin", "http://127.0.0.1:4000", "Sec-Fetch-Site", "same-origin"}, 200},
		{"no site at all", []string{"Sec-Fetch-Site", "none"}, 200},
		{"another site", []string{"Origin", "https://evil.example.com"}, 403},
		{"another port", []string{"Origin", "http://127.0.0.1:4001"}, 403},
		{"another protocol", []string{"Origin", "https://127.0.0.1:4000"}, 403},
		{"a hidden origin", []string{"Origin", "null"}, 403},
		{"an empty origin", []string{"Origin", ""}, 403},
		{"fetched by another site", []string{"Sec-Fetch-Site", "cross-site"}, 403},
		{"fetched by another port", []string{"Origin", "http://127.0.0.1:4000", "Sec-Fetch-Site", "same-site"}, 403},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			win := &mocks.WindowMock{
				DropFunc:    func(context.Context, int64) error { return nil },
				DetailsFunc: func(context.Context, int64) (any, error) { return "in", nil },
			}
			s := newServer(t, win)
			assert.Equal(t, tt.code, ask(s, "POST", "/api/drop", `{"task":7}`, tt.header...).Code)
			assert.Equal(t, tt.code == 200, len(win.DropCalls()) == 1)
			assert.Equal(t, 200, ask(s, "GET", "/api/task", "", tt.header...).Code)
		})
	}
}

func TestServer_APanicLeavesTheTokenOutOfTheLog(t *testing.T) {
	var logged bytes.Buffer
	log.Setup(log.Out(&logged), log.Err(&logged))
	defer log.Setup(log.Out(os.Stdout), log.Err(os.Stderr))
	s := newServer(t, &mocks.WindowMock{DetailsFunc: func(_ context.Context, task int64) (any, error) {
		panic(fmt.Sprintf("task %d of /api/task?t=%s broke", task, testToken))
	}})
	assert.Equal(t, 500, ask(s, "GET", "/api/task?id=7", "").Code)
	assert.Contains(t, logged.String(), `GET "/api/task" panicked: task 7 of /api/task?t=TOKEN broke`)
	assert.Contains(t, logged.String(), "server_test.go:")
	assert.NotContains(t, logged.String(), testToken)
}

func TestServer_AnAbortedReplyStaysOne(t *testing.T) {
	s := newServer(t, &mocks.WindowMock{DetailsFunc: func(context.Context, int64) (any, error) { panic(http.ErrAbortHandler) }})
	assert.PanicsWithValue(t, http.ErrAbortHandler, func() { ask(s, "GET", "/api/task?id=7", "") })
}

func TestServer_ThePageRunsItsOwnScriptsAlone(t *testing.T) {
	s := newServer(t, &mocks.WindowMock{PlaceFunc: func(context.Context) (store.Place, error) { return store.NewPlace("W"), nil }})
	seen := map[string]bool{}
	for range 2 {
		w := ask(s, "GET", "/", "")
		require.Equal(t, 200, w.Code)
		assert.Equal(t, "no-referrer", w.Header().Get("Referrer-Policy"))
		policy := regexp.MustCompile(`^script-src 'nonce-(\w{20,})'; object-src 'none'; base-uri 'none'; frame-ancestors 'none'$`).
			FindStringSubmatch(w.Header().Get("Content-Security-Policy"))
		require.Len(t, policy, 2, w.Header())
		assert.Equal(t, 3, strings.Count(w.Body.String(), `<script nonce="`+policy[1]+`">`))
		assert.NotContains(t, w.Body.String(), "<script>")
		seen[policy[1]] = true
	}
	assert.Len(t, seen, 2)
}

func TestServer_AWebAddressOpensAsItIs(t *testing.T) {
	win := &mocks.WindowMock{OpenWebFunc: func(context.Context, string) error { return nil }}
	s := newServer(t, win)
	for i, address := range []string{"https://example.com/100%", "HTTP://example.com/a%zz?q=%", "https://example.com", "http://[::1]:80/", "https://example.com/café#x"} {
		w := ask(s, "POST", "/api/web", `{"url":"`+address+`"}`)
		require.Equal(t, 200, w.Code, w.Body.String())
		assert.Equal(t, strings.Replace(address, "HTTP:", "http:", 1), win.OpenWebCalls()[i].URL)
	}
}

func TestServer_StateIsSentOnce(t *testing.T) {
	count := 1
	var got board.StateQuery
	win := &mocks.WindowMock{StateFunc: func(_ context.Context, q board.StateQuery) (any, error) {
		got = q
		return map[string]int{"tasks": count}, nil
	}}
	s := newServer(t, win)

	first := ask(s, "GET", "/api/state?chat=3&find=a%20b&whole=3&every=1&task=7", "")
	assert.Equal(t, 200, first.Code)
	assert.Equal(t, board.StateQuery{Chat: 3, Find: "a b", Whole: 3, Every: true, Task: 7}, got)
	assert.JSONEq(t, `{"tasks":1}`, first.Body.String())
	tag := first.Header().Get("ETag")

	same := ask(s, "GET", "/api/state", "", "If-None-Match", tag)
	assert.Equal(t, 304, same.Code)
	assert.Empty(t, same.Body.String())
	assert.Equal(t, tag, same.Header().Get("ETag"))

	count = 2
	changed := ask(s, "GET", "/api/state", "", "If-None-Match", tag)
	assert.Equal(t, 200, changed.Code)
	assert.JSONEq(t, `{"tasks":2}`, changed.Body.String())
}

type typedError struct{ final bool }

func (typedError) Error() string { return "the prompt changed" }
func (e typedError) Final() bool { return e.final }

func TestServer_SaysWhyItRefused(t *testing.T) {
	tests := []struct {
		name string
		err  error
		code int
		body string
	}{
		{"for the user", fmt.Errorf("drop: %w", store.RefusedError("That task has a session")), 409, `{"error":"That task has a session"}`},
		{"no such task", board.MissingError("There is no task 7 in this window"), 404, `{"error":"There is no task 7 in this window"}`},
		{"something was typed", typedError{final: true}, 409, `{"error":"the prompt changed","final":true}`},
		{"nothing was typed", typedError{}, 409, `{"error":"the prompt changed","final":false}`},
		{"a failure", errors.New("disk full"), 500, `{"error":"disk full"}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			win := &mocks.WindowMock{DropFunc: func(context.Context, int64) error { return tt.err }}
			w := ask(newServer(t, win), "POST", "/api/drop", `{"task":7}`)
			assert.Equal(t, tt.code, w.Code)
			assert.JSONEq(t, tt.body, w.Body.String())
			assert.Equal(t, "no-store", w.Header().Get("Cache-Control"))
		})
	}
}

func TestServer_RefusesWhatThePageNeverSends(t *testing.T) {
	s := newServer(t, &mocks.WindowMock{})
	tests := []struct {
		name, path, body string
		code             int
	}{
		{"no body", "/api/drop", "", 400},
		{"too much", "/api/drop", `{"x":"` + strings.Repeat("a", bodyMax) + `"}`, 400},
		{"no object", "/api/drop", `[1]`, 400},
		{"null", "/api/autopilot", `null`, 400},
		{"no option of a prompt", "/api/press", `{"task":1,"key":"k"}`, 400},
		{"no answer", "/api/answer", `{"task":1,"key":"k"}`, 400},
		{"an address without a host", "/api/web", `{"url":"http://"}`, 400},
		{"an address over two lines", "/api/web", `{"url":"https://a.example\n/x"}`, 400},
		{"a repo with more", "/api/review-link", `{"repo":"a/b/c","kind":"pull","number":1}`, 400},
		{"an address with a space", "/api/web", `{"url":"https://a.example/?q=a b"}`, 400},
		{"an address with a port alone", "/api/web", `{"url":"http://:80"}`, 400},
		{"a repo that leads up", "/api/review-link", `{"repo":"owner/..","kind":"pull","number":1}`, 400},
		{"no kind of item", "/api/review-link", `{"repo":"a/b","kind":"wiki","number":1}`, 400},
		{"no number", "/api/drop", `{"task":"7"}`, 400},
		{"unknown path", "/api/nothing", `{}`, 404},
		{"unknown view", "/api/draft", `{"view":"feedback","text":"a"}`, 400},
		{"an item with a task", "/api/draft", `{"view":"attention","text":"a","task":1}`, 400},
		{"a text to an item", "/api/send", `{"view":"attention","text":"a","item":"forge/1"}`, 400},
		{"a chat with the items", "/api/draft", `{"view":"attention","text":"a","chat":1}`, 400},
		{"a text of no item", "/api/draft", `{"view":"attention","text":"a","item":"forge"}`, 400},
		{"an item in another view", "/api/draft", `{"view":"tasks","text":"a","item":"forge/1"}`, 400},
		{"unknown choice for autopilot", "/api/send", `{"view":"tasks","text":"a","pilot":2}`, 400},
		{"unknown pick", "/api/stop", `{"task":1,"pick":"kill"}`, 400},
		{"unknown time", "/api/snooze", `{"tasks":[1],"length":"3h"}`, 400},
		{"no name of a place", "/api/place", `{"view":"<b>"}`, 400},
		{"no name of a list", "/api/place", `{"view":"tasks","sorted_lists":["a","B 1"]}`, 400},
		{"a relative path", "/api/file", `{"path":"notes.md"}`, 400},
		{"no web address", "/api/web", `{"url":"file:///etc/hosts"}`, 400},
		{"no revmux page", "/api/revmux", `{"url":"http://127.0.0.1:80/ABCDEFGHIJKLMNOPQRSTUVWXYZ/more"}`, 400},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := ask(s, "POST", tt.path, tt.body)
			assert.Equal(t, tt.code, w.Code, w.Body.String())
		})
	}
}

func TestServer_OneTaskAndSeveral(t *testing.T) {
	win := &mocks.WindowMock{
		StartAgainFunc: func(context.Context, int64) error { return nil },
		GoOnFunc:       func(context.Context, []int64) []tasks.Refusal { return nil },
		StopOneFunc:    func(context.Context, tasks.Stop, string) error { return nil },
		StopFunc: func(context.Context, []tasks.Stop, string) []tasks.Refusal {
			return []tasks.Refusal{{Task: 2, Error: "no"}}
		},
		FlagFunc:         func(context.Context, int64, bool) error { return nil },
		ChoosePilotFunc:  func(context.Context, int64, bool) (bool, error) { return true, nil },
		ChoosePilotsFunc: func(context.Context, []int64, bool) []tasks.Refusal { return nil },
		BeginFunc:        func(context.Context, inbox.ID, string, int) error { return nil },
		BeginAllFunc: func(context.Context, []inbox.ID, string, int) []tasks.Refusal {
			return []tasks.Refusal{{Item: "forge/5", Error: "Nothing to send"}}
		},
		PickProjectFunc: func(context.Context, inbox.ID, string) error { return nil },
	}
	s := newServer(t, win)
	tests := []struct{ path, body, want string }{
		{"/api/again", `{"task":1}`, `{"ok":true}`},
		{"/api/again", `{"tasks":[1,2]}`, `{"refused":[]}`},
		{"/api/stop", `{"task":1,"pick":"stop","session":"S","conversation":"C","parent":"P"}`, `{"ok":true}`},
		{"/api/stop", `{"tasks":[{"task":2}],"pick":"pause"}`, `{"refused":[{"task":2,"error":"no"}]}`},
		{"/api/flag", `{"task":3,"on":true}`, `{"ok":true}`},
		{"/api/pilot", `{"task":1,"on":false}`, `{"late":true}`},
		{"/api/pilot", `{"tasks":[],"on":true}`, `{"refused":[]}`},
		{"/api/begin", `{"item":"forge/5","text":""}`, `{"ok":true}`},
		{"/api/begin", `{"items":["forge/5"],"text":" ","pilot":1}`, `{"refused":[{"item":"forge/5","error":"Nothing to send"}]}`},
		{"/api/pick-project", `{"item":"messages/5","project":"/p/app"}`, `{"ok":true}`},
	}
	for _, tt := range tests {
		w := ask(s, "POST", tt.path, tt.body)
		assert.Equal(t, 200, w.Code, tt.path)
		assert.JSONEq(t, tt.want, w.Body.String(), tt.path)
	}
	assert.Equal(t, tasks.Stop{Task: 1, Session: "S", Conversation: "C", Parent: "P"}, win.StopOneCalls()[0].Task)
	require.Len(t, win.FlagCalls(), 1)
	assert.True(t, win.FlagCalls()[0].Task == 3 && win.FlagCalls()[0].On)
	require.Len(t, win.PickProjectCalls(), 1)
	assert.Equal(t, "/p/app", win.PickProjectCalls()[0].Folder)
}

func TestServer_WhatIsDoneInATaskTakesItOverFirst(t *testing.T) {
	var order []string
	fail := false
	win := &mocks.WindowMock{
		TakeOverFunc: func(task int64) { order = append(order, fmt.Sprintf("take over %d", task)) },
		AnswerFunc: func(_ context.Context, req questions.Answer) (string, error) {
			order = append(order, "answer")
			if fail {
				return "", store.RefusedError("An answer is on its way there already")
			}
			return "sent", nil
		},
		AnsweredFunc: func(_ context.Context, task int64) { order = append(order, fmt.Sprintf("answered %d", task)) },
		SendFunc:     func(context.Context, mail.Send) (store.Entry, error) { return store.Entry{ID: 9, Chat: 4}, nil },
		OpenFilesFunc: func(_ context.Context, task int64) error {
			order = append(order, fmt.Sprintf("files of %d", task))
			return nil
		},
	}
	s := newServer(t, win)

	w := ask(s, "POST", "/api/answer", `{"task":7,"key":"k","picks":[{"choices":[1]}]}`)
	assert.JSONEq(t, `{"result":"sent"}`, w.Body.String())
	assert.Equal(t, []string{"take over 7", "answer", "answered 7"}, order)
	assert.Equal(t, []questions.Pick{{Choices: []int{1}}}, win.AnswerCalls()[0].Req.Picks)

	order, fail = nil, true
	assert.Equal(t, 409, ask(s, "POST", "/api/answer", `{"task":7,"key":"k","choice":0}`).Code)
	assert.Equal(t, []string{"take over 7", "answer"}, order)
	assert.Nil(t, win.AnswerCalls()[1].Req.Picks)

	order = nil
	assert.Equal(t, 200, ask(s, "POST", "/api/open-files", `{"task":7}`).Code)
	assert.Equal(t, []string{"take over 7", "files of 7"}, order)

	order = nil
	w = ask(s, "POST", "/api/send", `{"view":"chat","text":"hi","chat":4}`)
	assert.JSONEq(t, `{"chat":4,"entry":9}`, w.Body.String())
	assert.Empty(t, order)
}

func TestServer_BringUpIsInFrontUnlessToldOtherwise(t *testing.T) {
	win := &mocks.WindowMock{BringUpFunc: func(context.Context, int64, bool) error { return nil }}
	s := newServer(t, win)
	ask(s, "POST", "/api/open-task", `{"task":3}`)
	ask(s, "POST", "/api/open-task", `{"task":3,"front":false}`)
	assert.True(t, win.BringUpCalls()[0].Front)
	assert.False(t, win.BringUpCalls()[1].Front)
}

func TestServer_Pictures(t *testing.T) {
	win := &mocks.WindowMock{
		ImageFunc: func(name string) (board.Picture, bool) {
			return board.Picture{Data: []byte("png"), Type: "image/png"}, name == "1-1.png"
		},
		SaveImageFunc: func(_ context.Context, data []byte) (string, error) { return "/pictures/" + string(data), nil },
		ItemPictureFunc: func(context.Context, inbox.ID, string) (board.Picture, error) {
			return board.Picture{Data: []byte("<svg>"), Type: "image/gif"}, nil
		},
	}
	s := newServer(t, win)
	w := ask(s, "GET", "/api/image?name=1-1.png", "")
	assert.Equal(t, "image/png", w.Header().Get("Content-Type"))
	assert.Equal(t, "png", w.Body.String())
	assert.Equal(t, 404, ask(s, "GET", "/api/image?name=../x", "").Code)
	assert.JSONEq(t, `{"path":"/pictures/data"}`, ask(s, "POST", "/api/image", "data").Body.String())
	assert.Equal(t, 400, ask(s, "POST", "/api/image", strings.Repeat("a", imageMax+1)).Code)
	w = ask(s, "GET", "/api/item-image?id=forge/1&at=x", "")
	assert.Equal(t, "nosniff", w.Header().Get("X-Content-Type-Options"))
	assert.Equal(t, "image/gif", w.Header().Get("Content-Type"))
}

func TestServer_RunEndsWithItsContext(t *testing.T) {
	win := &mocks.WindowMock{PlaceFunc: func(context.Context) (store.Place, error) { return store.NewPlace("W"), nil }}
	s := newServer(t, win)
	listener, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- s.Run(ctx, listener) }()

	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+listener.Addr().String()+"/?t="+testToken, http.NoBody)
	require.NoError(t, err)
	res, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer res.Body.Close()
	html, err := io.ReadAll(res.Body)
	require.NoError(t, err)
	assert.Equal(t, 200, res.StatusCode)
	assert.Contains(t, string(html), `"tasks_sorted":true`)

	cancel()
	require.NoError(t, <-done)
}
