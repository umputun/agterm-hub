package hub

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/config"
	"github.com/umputun/agterm-hub/app/ctl"
	"github.com/umputun/agterm-hub/app/hub/mocks"
	"github.com/umputun/agterm-hub/app/proc"
	"github.com/umputun/agterm-hub/app/store"
	"github.com/umputun/agterm-hub/app/updates"
)

const (
	older = "v1.2.0-abc1234-20260102T150405"
	newer = "v1.3.0-abc1235-20260203T150405"
)

type noNetwork struct{}

func (noNetwork) Do(*http.Request) (*http.Response, error) { return nil, errors.New("no network") }

// saysVersion runs a program whose file is what it says of itself.
type saysVersion struct {
	asked int
	while func() // it is asked
}

func (s *saysVersion) Run(_ context.Context, cmd proc.Command) ([]byte, error) {
	s.asked++
	if s.while != nil {
		s.while()
	}
	text, err := os.ReadFile(cmd.Args[0])
	if err != nil || string(text) == "blocked" {
		return nil, &proc.ExitError{Code: 1}
	}
	return []byte("agterm-hub " + string(text) + "\n"), nil
}

func (r *rig) installs(version string) {
	r.t.Helper()
	require.NoError(r.t, os.MkdirAll(filepath.Dir(r.Program), 0o700))
	require.NoError(r.t, os.WriteFile(r.Program+"-new", []byte(version), 0o600))
	require.NoError(r.t, os.Rename(r.Program+"-new", r.Program))
}

func releaseRig(t *testing.T) (*rig, *saysVersion) {
	t.Helper()
	r, says := newRig(t), &saysVersion{}
	r.Program, r.Version, r.Run, r.Client = filepath.Join(r.Home, "bin", "agterm-hub"), older, says, noNetwork{}
	r.installs(older)
	return r, says
}

func (r *rig) server() *Server {
	s := &Server{Params: r.Params, next: &successor{Params: r.Params}, gate: gate{begun: map[string]time.Time{}}}
	s.updates = updates.New(updates.Params{Version: r.Version, Program: r.Program, Client: r.Client, Run: r.Run, On: func() bool { return true }, Now: time.Now})
	return s
}

func looksOf(t *testing.T, s *Server, most int) (looks int) {
	t.Helper()
	for looks = 1; looks <= most; looks++ {
		if s.handsOver(t.Context()) {
			return looks
		}
	}
	return 0
}

func (s *Server) isBusy(t *testing.T) bool {
	t.Helper()
	ended := false
	s.stop = func() { ended = true }
	res, err := s.Command(t.Context(), ctl.Request{Name: retire})
	require.NoError(t, err)
	assert.Equal(t, strconv.FormatBool(ended), res)
	if ended {
		s.gate.Unlock()
	}
	return !ended
}

func (s *Server) settingsAre(t *testing.T, text string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(s.Config.Dir(), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(s.Config.Dir(), config.File), []byte(text), 0o600))
}

func TestServer_HandsOverToANewerRelease(t *testing.T) {
	r, says := releaseRig(t)
	s := r.server()
	assert.Zero(t, looksOf(t, s, 20))
	assert.Equal(t, 1, says.asked, "a program that stays is only looked at after that")

	r.installs(newer)
	assert.Equal(t, calmLooks+1, looksOf(t, s, 20))
	assert.Equal(t, 2, says.asked)
	assert.False(t, s.gate.enter())
	assert.Equal(t, "1.3.0", news{s}.News("p", false).(newsOf).Next)
	_, err := s.Command(t.Context(), ctl.Request{Name: ctl.Asks})
	require.ErrorIs(t, err, ctl.ErrNoServer)
}

func TestServer_StaysWithWhatIsNoNewerRelease(t *testing.T) {
	for name, tt := range map[string]struct{ own, there string }{
		"an older one":              {newer, older},
		"the same in another file":  {older, older},
		"a build of somebody’s own": {older, "master-abc1234-20260203T150405"},
		"for a build of your own":   {"unknown", newer},
	} {
		t.Run(name, func(t *testing.T) {
			r, says := releaseRig(t)
			r.Version = tt.own
			s := r.server()
			r.installs(tt.there)
			assert.Zero(t, looksOf(t, s, 3*calmLooks))
			assert.LessOrEqual(t, says.asked, 1)
		})
	}
}

func TestServer_AsksAgainWhatMacOSHasNotLetThroughYet(t *testing.T) {
	r, says := releaseRig(t)
	s := r.server()
	r.installs("blocked")
	assert.Zero(t, looksOf(t, s, 2*againLooks))
	assert.Equal(t, 2, says.asked, "the same file, which can be let through by now")
	require.NoError(t, os.Remove(r.Program))
	assert.Zero(t, looksOf(t, s, calmLooks), "Homebrew has taken the old one away")
	r.installs(newer)
	assert.NotZero(t, looksOf(t, s, 2*calmLooks))
}

func TestServer_AsksNoProgramWhileHomebrewIsAtWork(t *testing.T) {
	r, says := releaseRig(t)
	r.Program = filepath.Join(r.Home, "Caskroom", "agterm-hub", "agterm-hub")
	r.installs(older)
	s := r.server()
	found := filepath.Join(t.TempDir(), "updates.json")
	require.NoError(t, os.WriteFile(found, []byte(`{"version":"1.3.0"}`), 0o600))
	s.updates = updates.New(updates.Params{Version: older, Program: r.Program, Path: found, On: func() bool { return true }, Now: time.Now})
	require.NoError(t, s.updates.Install())
	r.installs("blocked")
	assert.Zero(t, looksOf(t, s, 3*calmLooks))
	assert.Zero(t, says.asked)
}

func TestServer_WaitsUntilNothingIsOnItsWay(t *testing.T) {
	for name, tt := range map[string]struct {
		begin, end func(s *Server)
	}{
		"a request":                 {func(s *Server) { s.gate.enter() }, func(s *Server) { s.gate.leave() }},
		"an answer begun in a card": {func(s *Server) { s.gate.says("p", true) }, func(s *Server) { s.gate.says("p", false) }},
		"a command of the user":     {func(s *Server) { s.telling.Add(1) }, func(s *Server) { s.telling.Add(-1) }},
		"a renewal":                 {func(s *Server) { s.renewing.Store(true) }, func(s *Server) { s.renewing.Store(false) }},
		"settings with an error": {
			func(s *Server) { s.settingsAre(t, "nonsense = 1") }, func(s *Server) { s.settingsAre(t, "") },
		},
		"a page that is not there":   {func(s *Server) { s.gate.says("p", true) }, func(s *Server) { s.gate.begun["p"] = time.Now().Add(-begunTime) }},
		"another page has begun one": {func(s *Server) { s.gate.says("p", true); s.gate.says("q", false) }, func(s *Server) { s.gate.says("p", false) }},
	} {
		t.Run(name, func(t *testing.T) {
			r, _ := releaseRig(t)
			s := r.server()
			r.installs(newer)
			tt.begin(s)
			assert.Zero(t, looksOf(t, s, 3*calmLooks))
			assert.True(t, s.isBusy(t), "the key of the hub waits for the same")
			tt.end(s)
			assert.False(t, s.isBusy(t))
			assert.NotZero(t, looksOf(t, s, 2*calmLooks))
		})
	}
	t.Run("he types", func(t *testing.T) {
		r, _ := releaseRig(t)
		s := r.server()
		r.installs(newer)
		for range 3 * calmLooks {
			require.True(t, s.gate.enter())
			s.gate.leave()
			assert.False(t, s.handsOver(t.Context()))
		}
		assert.Equal(t, calmLooks, looksOf(t, s, 2*calmLooks))
	})
}

func TestServer_LeavesNoNewerReleaseBehindWhenItIsToldToEnd(t *testing.T) {
	r, _ := releaseRig(t)
	s := r.server()
	r.installs(newer)
	require.Equal(t, calmLooks+1, looksOf(t, s, 2*calmLooks))
	s.gate.Unlock()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	assert.False(t, s.handsOver(ctx))
	assert.True(t, s.handsOver(t.Context()))
}

func TestServer_ARequestWhileTheProgramIsAskedForItsVersionHoldsItBack(t *testing.T) {
	r, says := releaseRig(t)
	s := r.server()
	r.installs(newer)
	says.while = func() {
		require.True(t, s.gate.enter())
		s.gate.leave()
	}
	assert.Equal(t, 2*calmLooks+2, looksOf(t, s, 3*calmLooks))
}

func TestRun_ANewerReleaseTakesUpTheHubs(t *testing.T) {
	r, _ := releaseRig(t)
	installed := &mocks.InstalledMock{RenewFunc: func(context.Context) error { return nil }, EditedFunc: func() []string { return nil }}
	r.Looks, r.Installed = 5*time.Millisecond, installed
	r.serve()
	page := r.open("")
	require.Eventually(t, func() bool { return len(installed.EditedCalls()) > 0 }, patience, 5*time.Millisecond)
	code, body := get(t, strings.Replace(page, "/?", "/api/update?begun=1&", 1))
	require.Equal(t, http.StatusOK, code)
	assert.JSONEq(t, `{"version":"","now":"1.2.0","notes":"","command":"","step":"","failed":"","next":"","edited":[],"texts":[]}`, body)
	r.installs(newer)
	require.Eventually(t, func() bool {
		_, body := get(t, strings.Replace(page, "/?", "/api/update?begun=1&", 1))
		var got newsOf
		require.NoError(t, json.Unmarshal([]byte(body), &got))
		return got.Next == "1.3.0"
	}, patience, 5*time.Millisecond)
	get(t, strings.Replace(page, "/?", "/api/update?", 1))
	require.ErrorIs(t, r.end(), ErrNewer)
	assert.Len(t, installed.RenewCalls(), 1)

	r.Version = newer
	r.serve()
	require.Eventually(t, func() bool { pages := r.hub().Overlays; return len(pages) == 1 && pages[0].Source != page }, patience, 5*time.Millisecond)
	assert.Len(t, r.app.Requests("session.restart"), 1, "the supervisor goes on")
	_, err := r.ask(store.Caller{Window: r.app.Window()}, ctl.Asks)
	require.NoError(t, err)
}
