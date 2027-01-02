package forge

import (
	"context"
	"errors"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/umputun/agterm-hub/app/inbox/forge/mocks"
	"github.com/umputun/agterm-hub/app/proc"
)

var (
	errNoLoginHub = &proc.ExitError{Code: 1, Errors: "You are not logged into any GitHub hosts. To log in, run: gh auth login"}
	errNoLoginLab = &proc.ExitError{Code: 1, Errors: labHost + "\n  x " + labHost + " has not been authenticated with glab; run `glab auth login --hostname " + labHost + "` to authenticate"}
)

func TestLookAt_OnlyAMissingLoginOrProgramCounts(t *testing.T) {
	for name, tc := range map[string]struct {
		host string
		err  error
		want error
	}{
		"logged in":         {githubHost, nil, nil},
		"no gh":             {githubHost, &exec.Error{Name: "gh", Err: exec.ErrNotFound}, errNoGh},
		"no glab":           {labHost, &exec.Error{Name: "glab", Err: exec.ErrNotFound}, errNoGlab},
		"signed out of gh":  {githubHost, errNoLoginHub, errGhSignedOut},
		"another account":   {githubHost, &proc.ExitError{Code: 1, Output: []byte("You are not logged into any accounts on github.com")}, errGhSignedOut},
		"signed out of lab": {labHost, errNoLoginLab, errGlabLogin},
		"no token":          {labHost, &proc.ExitError{Code: 1, Errors: "x gitlab.com: API call failed: 401\n! No token found (checked config file)"}, errGlabLogin},
		"an old token":      {labHost, &proc.ExitError{Code: 1, Errors: "x gitlab.com: API call failed: 401"}, nil},
		"no network":        {githubHost, &proc.ExitError{Code: 1, Errors: "Failed to log in to github.com"}, nil},
		"it took too long":  {githubHost, context.DeadlineExceeded, nil},
	} {
		run := &mocks.RunnerMock{RunFunc: func(context.Context, proc.Command) ([]byte, error) { return nil, tc.err }}
		assert.Equal(t, tc.want, lookAt(t.Context(), run, tc.host, time.Second), name)
	}
}

func TestManager_AForgeWhoseToolIsAwayHasNoList(t *testing.T) {
	m := newManagerTest(t)
	m.away = map[string]error{githubHost: errNoLoginHub}
	view := View{Sessions: []string{m.checkout("app", "github.com/owner/app"), m.checkout("lab", labHost+"/group/app")}}
	m.Settle(t.Context(), "w1", view)
	assert.Equal(t, []string{GitLab}, forgesOf(m.state()))
	assert.Equal(t, []string{githubHost, labHost}, m.looked())
	m.tick()
	assert.Empty(t, m.looked())
	assert.Empty(t, m.hub.calls)

	m.away[githubHost] = nil
	m.at = m.at.Add(awayAgain)
	m.tick()
	assert.Equal(t, []string{githubHost}, m.looked())
	assert.Equal(t, []string{GitHub, GitLab}, forgesOf(m.state()))

	m.away[labHost] = &exec.Error{Name: "glab", Err: exec.ErrNotFound}
	m.at = m.at.Add(toolAgain)
	m.tick()
	assert.Equal(t, []string{GitHub}, forgesOf(m.state()))
}

func TestManager_OneGitLabWithALoginIsEnough(t *testing.T) {
	m := newManagerTest(t)
	m.away = map[string]error{"other.example.com": errNoLoginLab}
	other := m.checkout("other", "other.example.com/group/app")
	m.Settle(t.Context(), "w1", View{Sessions: []string{other}})
	assert.Empty(t, m.state())
	m.Settle(t.Context(), "w2", View{Sessions: []string{other, m.checkout("lab", labHost+"/group/app")}})
	assert.Equal(t, []string{GitLab}, forgesOf(m.State(t.Context(), "w2", nil, nil)))
}

func TestManager_AToolIsLookedAtRarely(t *testing.T) {
	m := newManagerTest(t)
	app, lab := m.checkout("app", "github.com/owner/app"), m.checkout("lab", labHost+"/group/app")
	m.Settle(t.Context(), "w1", View{Sessions: []string{app}})
	m.Settle(t.Context(), "w2", View{Sessions: []string{app}})
	assert.Equal(t, []string{githubHost}, m.looked())
	// a round must not wait for the program of a project that opens later
	m.away[labHost] = errNoLoginLab
	m.Settle(t.Context(), "w1", View{Sessions: []string{app, lab}})
	m.wg.Wait()
	assert.Equal(t, []string{labHost}, m.looked())
	assert.Equal(t, []string{GitHub}, forgesOf(m.state()))
	m.away[labHost] = nil
	m.at = m.at.Add(awayAgain)
	m.tick()
	assert.Equal(t, []string{labHost}, m.looked())
	assert.Equal(t, []string{GitHub, GitLab}, forgesOf(m.state()))
	m.at = m.at.Add(toolAgain - awayAgain - time.Second)
	m.tick()
	assert.Empty(t, m.looked())
	m.at = m.at.Add(awayAgain + time.Second)
	m.tick()
	assert.ElementsMatch(t, []string{githubHost, labHost}, m.looked())
}

func TestManager_NamedReposGiveAListOnlyToAWindowAtNoForge(t *testing.T) {
	m := newManagerTest(t)
	set := m.set
	set.Repos = []string{"owner/app"}
	m.Set(set)
	m.Settle(t.Context(), "w1", View{})
	m.tick()
	assert.Equal(t, []string{GitHub}, forgesOf(m.state()))
	lab := m.checkout("lab", labHost+"/group/app")
	m.Settle(t.Context(), "w1", View{Sessions: []string{lab}})
	m.tick()
	assert.Equal(t, []string{GitLab}, forgesOf(m.state()))
	app := m.checkout("app", "github.com/owner/other")
	m.Settle(t.Context(), "w1", View{Sessions: []string{lab, app}})
	m.tick()
	assert.ElementsMatch(t, []string{GitLab, GitHub}, forgesOf(m.state()))
	set.Repos = nil
	m.Set(set)
	m.Settle(t.Context(), "w1", View{})
	assert.Empty(t, m.state())
}

func TestMissing_SaysWhyThereIsNoList(t *testing.T) {
	root := t.TempDir()
	app := checkoutAt(t, filepath.Join(root, "app"), "https://github.com/owner/app.git")
	lab := checkoutAt(t, filepath.Join(root, "lab"), "https://"+labHost+"/group/app.git")
	run := &mocks.RunnerMock{RunFunc: func(_ context.Context, cmd proc.Command) ([]byte, error) {
		if cmd.Args[0] == "gh" {
			return nil, errNoLoginHub
		}
		return nil, errors.New("odd")
	}}
	set := Settings{Hosts: Hosts{GitLab: []string{labHost}}}
	assert.Equal(t, []Gap{{Host: githubHost, Why: "gh is not signed in. Run gh auth login"}}, Missing(t.Context(), run, set, []string{app, lab, root}))
	assert.Empty(t, Missing(t.Context(), run, set, []string{lab}))
	set.Repos = []string{"owner/app"}
	assert.Len(t, Missing(t.Context(), run, set, nil), 1)
}
