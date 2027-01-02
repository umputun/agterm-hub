package hub

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/agterm/agtermtest"
	"github.com/umputun/agterm-hub/app/hub/mocks"
	"github.com/umputun/agterm-hub/app/setup"
)

func TestPlanned_TellsStepsAndWhatIsMissing(t *testing.T) {
	plugin := func(version string) []setup.Change {
		return []setup.Change{
			{Kind: setup.Write, Path: "/s/plugin/a.json", Text: `{"version": "` + version + `"}`, About: "The plugin."},
			{Kind: setup.Write, Path: "/s/plugin/b.json", Text: "b", About: "The plugin."},
			{Kind: setup.SetLine, Path: "/Users/me/keymap.conf", Text: "command x", About: "Opens the page."},
			{Kind: setup.Start, Path: "/Users/me/keymap.conf", Command: setup.Command{Program: "agtermctl", Args: []string{"keymap", "reload", "/Users/me/s"}}, About: "Reads it again."},
			{Kind: setup.Leave, Path: "/Users/me/skill", About: "Another skill has its name."},
		}
	}
	hand := func(about string) setup.Change { return setup.Change{Kind: setup.Manual, About: about} }
	written := setup.Change{Kind: setup.Write, Path: "/s/x", About: "It is written."}
	look := func(plan []setup.Change, err error) func(context.Context) ([]setup.Check, []setup.Change, error) {
		return func(context.Context) ([]setup.Check, []setup.Change, error) {
			return []setup.Check{
				{Name: "agterm", State: setup.OK, Found: "0.50.0"},
				{Name: "Claude Code", State: setup.Fail, Found: "not found", Changes: []setup.Change{hand("Install it.")}},
				{Name: "Plugin", State: setup.Fail, Found: "not installed", Changes: []setup.Change{written}},
				{Name: "Skill in /Users/me/.codex", State: setup.Warn, Found: "another skill", Changes: []setup.Change{written, hand("Rename the one in /c."), hand("Look at it.")}},
				{Name: "Server", State: setup.Warn, Found: "does not run", Changes: []setup.Change{hand("Press the key.")}},
			}, plan, err
		}
	}
	with := &mocks.SetupMock{InspectFunc: look(plugin("1.0.1000000001"), nil)}
	got, err := planned(t.Context(), with, "/Users/me")
	require.NoError(t, err)
	assert.Equal(t, []setupChange{
		{About: "The plugin.", Parts: []setupPart{{"write /s/plugin/a.json", `{"version": "1.0.1000000001"}`}, {"write /s/plugin/b.json", "b"}}},
		{About: "Opens the page.", Parts: []setupPart{{"put a line into ~/keymap.conf", "command x"}, {"run agtermctl keymap reload /Users/me/s", ""}}},
	}, got.Changes)
	assert.Equal(t, []setupChange{{About: "Another skill has its name.", Parts: []setupPart{{What: "~/skill"}}}}, got.Left)
	require.Len(t, got.Missing, 1)
	assert.Equal(t, "Install it.", got.Missing[0].Do)
	require.Len(t, got.Notes, 1)
	assert.Equal(t, "Skill in ~/.codex", got.Notes[0].Name)
	assert.Equal(t, "Rename the one in /c.\n\nLook at it.", got.Notes[0].Do)
	assert.Empty(t, got.Taken)

	hash := func(plan []setup.Change, err error) string {
		with.InspectFunc = look(plan, err)
		next, err := planned(t.Context(), with, "/Users/me")
		require.NoError(t, err)
		return next.Hash
	}
	assert.Equal(t, got.Hash, hash(plugin("1.0.1000000002"), nil), "only the time went on")
	other := plugin("1.0.1000000001")
	other[2].Text = "command y"
	assert.NotEqual(t, got.Hash, hash(other, nil))
	assert.NotEqual(t, got.Hash, hash(plugin("1.0.1000000001")[:4], nil))

	with.InspectFunc = look(nil, &setup.KeyTakenError{Key: "f5", By: "x"})
	got, err = planned(t.Context(), with, "/Users/me")
	require.NoError(t, err)
	assert.Contains(t, got.Taken, "f5 is taken by x")
	with.InspectFunc = look(nil, errors.New("disk"))
	_, err = planned(t.Context(), with, "/Users/me")
	require.ErrorContains(t, err, "disk")
}

// installer is a Mac on which nothing was set up.
type installer struct {
	*mocks.SetupMock
	done    atomic.Bool
	failing atomic.Bool
	picked  atomic.Value // the last key and the socket it is for
	at      string
}

func (r *rig) bare() *installer {
	in := &installer{}
	in.SetupMock = &mocks.SetupMock{
		ReadyFunc: in.done.Load,
		InspectFunc: func(context.Context) ([]setup.Check, []setup.Change, error) {
			return nil, []setup.Change{{Kind: setup.Write, Path: "/s/plugin", About: "The plugin."}}, nil
		},
		ApplyFunc: func(context.Context, []setup.Change) error {
			in.done.Store(true)
			if in.failing.Load() {
				return errors.New("claude broke")
			}
			return nil
		},
	}
	r.Setup = func(key, socket string) Setup {
		if key != "" {
			in.picked.Store(key + " " + socket)
		}
		return in
	}
	return in
}

func (in *installer) plan(t *testing.T) string {
	t.Helper()
	code, body := get(t, in.at)
	require.Equal(t, http.StatusOK, code, body)
	var plan setupPlan
	require.NoError(t, json.Unmarshal([]byte(body), &plan))
	return plan.Hash
}

func (in *installer) run(t *testing.T, hash string) (int, string) {
	t.Helper()
	return post(t, in.at, `{"key":"f5","plan":"`+hash+`","path":"/etc/passwd","changes":[{"kind":"run"}]}`)
}

func TestServer_SetupComesBeforeTheSupervisor(t *testing.T) {
	r := newRig(t)
	in := r.bare()
	stop := r.serve()
	url := r.open("")
	in.at = strings.Replace(url, "/?", "/api/setup?", 1)
	assert.Empty(t, r.app.Requests("session.restart"))
	_, page := get(t, url)
	assert.Contains(t, page, `"setup":true}`)
	hash := in.plan(t)

	code, body := in.run(t, "0"+hash)
	assert.Equal(t, http.StatusConflict, code)
	assert.Contains(t, body, "Something changed")
	assert.Empty(t, in.ApplyCalls())

	in.failing.Store(true)
	code, body = in.run(t, hash)
	assert.Equal(t, http.StatusConflict, code)
	assert.Contains(t, body, "claude broke")
	assert.Equal(t, "f5 "+r.app.Socket(), in.picked.Load())

	require.NoError(t, stop())
	r.app.ChangeSession(r.hub().ID, func(s *agtermtest.Session) { s.Overlays = nil })
	r.serve()
	url = r.page()
	in.at = strings.Replace(url, "/?", "/api/setup?", 1)
	_, page = get(t, url)
	assert.Contains(t, page, `"setup":true}`, "what was cut off is not done")
	assert.Empty(t, r.app.Requests("session.restart"))

	in.failing.Store(false)
	code, body = in.run(t, in.plan(t))
	require.Equal(t, http.StatusOK, code, body)
	assert.Equal(t, []setup.Change{{Kind: setup.Write, Path: "/s/plugin", About: "The plugin."}}, in.ApplyCalls()[1].Plan)
	require.Eventually(t, func() bool { return len(r.app.Requests("session.restart")) == 1 }, patience, 5*time.Millisecond)
	_, page = get(t, url)
	assert.Contains(t, page, `"setup":false}`)
}

func TestServer_SetupIsRefused(t *testing.T) {
	r := newRig(t)
	in := r.bare()
	r.serve()
	in.at = strings.Replace(r.open(""), "/?", "/api/setup?", 1)
	refused := func(why string) {
		t.Helper()
		code, body := in.run(t, in.plan(t))
		assert.Equal(t, http.StatusConflict, code)
		assert.Contains(t, body, why)
		assert.Empty(t, r.app.Requests("session.restart"))
	}
	plan := in.InspectFunc
	in.InspectFunc = func(context.Context) ([]setup.Check, []setup.Change, error) {
		return []setup.Check{{Name: "Login", State: setup.Fail, Changes: []setup.Change{{Kind: setup.Manual, About: "Log in."}}}}, nil, nil
	}
	refused("still missing")
	in.InspectFunc = func(context.Context) ([]setup.Check, []setup.Change, error) {
		return nil, nil, &setup.KeyError{Key: "x", Why: "no"}
	}
	refused("cannot be used")
	in.InspectFunc = plan
	assert.Empty(t, in.ApplyCalls())

	in.ApplyFunc = func(context.Context, []setup.Change) error { return nil }
	refused("did not get what the hub needs")

	begun, end := make(chan struct{}), make(chan struct{})
	in.ApplyFunc = func(context.Context, []setup.Change) error { close(begun); <-end; return errors.New("later") }
	hash, first := in.plan(t), make(chan error, 1)
	go func() {
		_, _, err := request(t.Context(), http.MethodPost, in.at, `{"plan":"`+hash+`"}`)
		first <- err
	}()
	<-begun
	refused("at work already")
	close(end)
	require.NoError(t, <-first)
}
