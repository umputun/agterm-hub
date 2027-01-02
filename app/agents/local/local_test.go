package local

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/agents"
)

var asked = agents.Prompt{Text: "the rules", Input: []byte(`{"b":2}`), Schema: `{"type":"object"}`, Model: "small", Limit: time.Minute}

func serves(t *testing.T, status int, body string) Headless {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	return Headless{URL: srv.URL + "/v1"}
}

func TestHeadless_AsksForJSONWithoutTools(t *testing.T) {
	home := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(home, "key"), []byte("k1\n"), 0o600))
	var got map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/v1/chat/completions", r.URL.Path)
		assert.Equal(t, "Bearer k1", r.Header.Get("Authorization"))
		assert.NoError(t, json.NewDecoder(r.Body).Decode(&got))
		_, _ = io.WriteString(w, `{"choices":[{"message":{"role":"assistant","content":"{\"a\":1}"}}]}`)
	}))
	defer srv.Close()
	said, err := Headless{URL: srv.URL + "/v1/", KeyFile: "~/key", Home: home}.Ask(t.Context(), asked)
	require.NoError(t, err)
	assert.JSONEq(t, `{"a":1}`, string(said))
	assert.Equal(t, "small", got["model"])
	assert.NotContains(t, got, "tools")
	assert.Equal(t, []any{map[string]any{"role": "system", "content": "the rules"}, map[string]any{"role": "user", "content": `{"b":2}`}}, got["messages"])
	assert.Equal(t, map[string]any{"type": "json_schema", "json_schema": map[string]any{"name": "answer", "strict": true, "schema": map[string]any{"type": "object"}}}, got["response_format"])
	assert.Equal(t, map[string]any{"enable_thinking": false}, got["chat_template_kwargs"])
}

func TestHeadless_TellsAServerThatIsDownFromOneThatRefuses(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		status     int
		down       bool
	}{
		{"no room for the model", "a secret", http.StatusInsufficientStorage, true},
		{"a wrong key", "a secret", http.StatusUnauthorized, false},
		{"no JSON", "a secret", http.StatusOK, false},
		{"no choice", `{"choices":[]}`, http.StatusOK, false},
		{"an answer that is no JSON", `{"choices":[{"message":{"content":"a secret"}}]}`, http.StatusOK, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := serves(t, tc.status, tc.body).Ask(t.Context(), asked)
			require.Error(t, err)
			assert.Equal(t, tc.down, errors.Is(err, ErrDown))
			assert.NotContains(t, err.Error(), "secret")
		})
	}
	srv := httptest.NewServer(http.NotFoundHandler())
	srv.Close()
	_, err := Headless{URL: srv.URL}.Ask(t.Context(), asked)
	require.ErrorIs(t, err, ErrDown)
	stopped, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = Headless{URL: srv.URL}.Ask(stopped, asked)
	require.ErrorIs(t, err, context.Canceled)
	assert.NotErrorIs(t, err, ErrDown)
}

func TestHeadless_IsDownWhenTheAnswerTakesTooLongAndNotWithAWrongAddress(t *testing.T) {
	released := make(chan struct{})
	slow := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-released }))
	defer slow.Close()
	defer close(released)
	short := asked
	short.Limit = 20 * time.Millisecond
	_, err := Headless{URL: slow.URL}.Ask(t.Context(), short)
	require.ErrorIs(t, err, ErrDown)

	untrusted := httptest.NewTLSServer(http.NotFoundHandler())
	defer untrusted.Close()
	_, err = Headless{URL: untrusted.URL}.Ask(t.Context(), asked)
	require.Error(t, err)
	assert.NotErrorIs(t, err, ErrDown)
}

// a refusal in the handshake comes as the same type of error as a broken connection
func TestHeadless_AServerThatRefusesTheHandshakeIsNotDown(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer listener.Close()
	go func() {
		conn, failed := listener.Accept()
		if failed != nil {
			return
		}
		defer conn.Close()
		_, _ = conn.Read(make([]byte, 4096))
		_, _ = conn.Write([]byte{21, 3, 3, 0, 2, 2, 40})
	}()
	_, err = Headless{URL: "https://" + listener.Addr().String()}.Ask(t.Context(), asked)
	require.ErrorContains(t, err, "handshake failure")
	assert.NotErrorIs(t, err, ErrDown)
}

// a server closes a connection nobody uses, and a question sent at that moment failed without being ErrDown
func TestHeadless_HasAConnectionOfItsOwnForEachQuestion(t *testing.T) {
	var opened atomic.Int32
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"{}"}}]}`)
	}))
	srv.Config.ConnState = func(_ net.Conn, state http.ConnState) {
		if state == http.StateNew {
			opened.Add(1)
		}
	}
	srv.Start()
	defer srv.Close()
	for range 2 {
		_, err := Headless{URL: srv.URL}.Ask(t.Context(), asked)
		require.NoError(t, err)
	}
	assert.Equal(t, int32(2), opened.Load())
}

func TestHeadless_FollowsNoRedirect(t *testing.T) {
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("the question went on to another server") }))
	defer other.Close()
	srv := httptest.NewServer(http.RedirectHandler(other.URL, http.StatusTemporaryRedirect))
	defer srv.Close()
	_, err := Headless{URL: srv.URL}.Ask(t.Context(), asked)
	require.Error(t, err)
}

func TestHeadless_AsksNothingWhenItIsNotSetUp(t *testing.T) {
	up := serves(t, http.StatusOK, `{"choices":[{"message":{"content":"{}"}}]}`)
	noModel := asked
	noModel.Model = ""
	_, err := up.Ask(t.Context(), noModel)
	require.Error(t, err)
	_, err = Headless{}.Ask(t.Context(), asked)
	require.Error(t, err)
	up.KeyFile = filepath.Join(t.TempDir(), "gone")
	_, err = up.Ask(t.Context(), asked)
	require.ErrorIs(t, err, os.ErrNotExist)
	up.KeyFile = "/dev/zero"
	_, err = up.Ask(t.Context(), asked)
	require.ErrorIs(t, err, errNoKey)
}

// a key of two lines made the request fail as if the server were down, and the text went to the fallback
func TestHeadless_AKeyThatCannotBeSentIsNoServerThatIsDown(t *testing.T) {
	for _, key := range []string{"", "\n", "one\ntwo"} {
		up := serves(t, http.StatusOK, `{"choices":[{"message":{"content":"{}"}}]}`)
		up.KeyFile = filepath.Join(t.TempDir(), "key")
		require.NoError(t, os.WriteFile(up.KeyFile, []byte(key), 0o600))
		_, err := up.Ask(t.Context(), asked)
		require.Error(t, err, "%q", key)
		assert.NotErrorIs(t, err, ErrDown, "%q", key)
	}
}
