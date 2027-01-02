package sessions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/agterm/agtermtest"
	"github.com/umputun/agterm-hub/app/config"
	"github.com/umputun/agterm-hub/app/store"
)

func TestUsedNow(t *testing.T) {
	now := float64(time.Now().Unix())
	got := usedNow([]Limit{
		{Name: "used", Used: new(94.9), Resets: new(now + 60), Sampled: new(now - 60)},
		{Name: "its week is over", Used: new(100.0), Resets: new(now - 1), Sampled: new(now - 60)},
		{Name: "no end of its week", Used: new(3.0), Sampled: new(now - 60)},
		{Name: "below nothing", Used: new(-1.0), Sampled: new(now - 60)},
		{Name: "no number"},
		{Name: "a number nobody knows the time of", Used: new(100.0)},
	})
	assert.Equal(t, map[string]float64{"used": 94.9, "its week is over": 0, "no end of its week": 3, "below nothing": 0}, got)
}

func TestSessions_LimitsForThePage(t *testing.T) {
	r := newRig(t)
	r.set.Claude, r.set.LimitsCommand, r.set.AccountFull = []string{"claude", "claude2=~/.claude2"}, "limits", 95
	r.limits = func() (string, error) {
		return `{"accounts":[{"name":"claude","used":97.5,"resets":4000000000,"read":3000000000},
			{"name":"claude2","used":3,"read":3000000000},{"name":"codex","error":"no login"},{"used":4}]}`, nil
	}
	got, err := r.Limits(t.Context())
	require.NoError(t, err)
	text, err := json.Marshal(got)
	require.NoError(t, err)
	assert.JSONEq(t, `{"rows":[{"name":"claude","used":97.5,"resets":4000000000,"sampled":3000000000},
		{"name":"claude2","used":3,"resets":null,"sampled":3000000000},{"name":"codex","used":null,"resets":null,"sampled":null}],
		"full":95,"instead":{"claude":"claude2"}}`, string(text))
	r.set.AccountFull = 0
	r.limits = func() (string, error) { return `{}`, nil }
	got, err = r.Limits(t.Context())
	require.NoError(t, err)
	assert.Equal(t, Limits{Rows: []Limit{}, Full: 100, Instead: map[string]string{}}, got)
	r.set.AccountFull, r.set.Claude = 90, nil
	got, err = r.Limits(t.Context())
	require.NoError(t, err)
	assert.Equal(t, Limits{Rows: []Limit{}, Full: 90, Instead: map[string]string{}}, got)
}

func TestSessions_LimitsThatCannotBeReadSayWhy(t *testing.T) {
	r := newRig(t)
	_, err := r.Limits(t.Context())
	require.EqualError(t, err, "the settings have no command for them")
	r.set.LimitsCommand = "limits"
	r.limits = func() (string, error) { return "", errors.New("exit status 1, no key") }
	_, err = r.Limits(t.Context())
	require.EqualError(t, err, "the command failed: exit status 1, no key")
	r.limits = func() (string, error) { return "97%", nil }
	_, err = r.Limits(t.Context())
	require.ErrorContains(t, err, "the command did not print what docs/limits.md says")
}

func TestSessions_LimitsThatHangAreGivenUp(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := New(Params{Settings: func() config.Settings { return config.Settings{LimitsCommand: "limits"} },
			Run: func(ctx context.Context, _ string) ([]byte, error) { <-ctx.Done(); return nil, ctx.Err() }})
		_, err := s.Limits(t.Context())
		require.EqualError(t, err, "the command took over 10 seconds: context deadline exceeded")
	})
}

func TestSessions_NewTaskStartsOnTheAccountWithRoom(t *testing.T) {
	r := newRig(t)
	app := r.repo(t, "app")
	r.app.AddSession(agtermtest.Session{Cwd: app})
	r.set.Claude, r.set.LimitsCommand = []string{"claude", "claude2=~/.claude2"}, "limits"
	asked := 0
	r.limits = func() (string, error) {
		asked++
		return fmt.Sprintf(`{"accounts":[{"name":"claude","used":99,"read":%d},{"name":"claude2","used":1,"read":1}]}`, time.Now().Unix()), nil
	}
	open := func() string {
		got, err := r.Open(t.Context(), Opening{Place: r.at(), Agent: "claude", Project: app, Title: "Fix"})
		require.NoError(t, err)
		s, _ := r.app.Session(got.Session)
		return s.Left.Foreground[0]
	}
	assert.Equal(t, "claude", open())
	assert.Zero(t, asked, "never switches")
	r.set.AccountFull = 95
	assert.Equal(t, "claude2", open())
	r.limits = func() (string, error) { return "", errors.New("away") }
	assert.Equal(t, "claude", open())
}

func TestSessions_APausedTaskStaysOnItsAccountAndItsAgent(t *testing.T) {
	r := newRig(t)
	app := r.repo(t, "app")
	r.app.AddSession(agtermtest.Session{Cwd: app})
	r.set.Claude, r.set.LimitsCommand, r.set.AccountFull = []string{"claude", "claude2=~/.claude2"}, "limits", 95
	r.limits = func() (string, error) {
		return fmt.Sprintf(`{"accounts":[{"name":"claude","used":99,"read":%d},{"name":"claude2","used":1,"read":1}]}`, time.Now().Unix()), nil
	}
	how := &store.Reopen{Conversation: "abab-1", Launcher: "claude", Cwd: app}
	got, err := r.Open(t.Context(), Opening{Place: r.at(), Agent: "claude", Project: app, Title: "Fix", How: how})
	require.NoError(t, err)
	s, _ := r.app.Session(got.Session)
	assert.Equal(t, "claude", s.Left.Foreground[0], "its log is with that account")

	before := len(r.did())
	_, err = r.Open(t.Context(), Opening{Place: r.at(), Agent: "robot", Project: app, Title: "Fix", How: how})
	require.EqualError(t, err, `no such agent: "robot"`)
	assert.Len(t, r.did(), before, "nothing is opened for it")
	_, err = r.Open(t.Context(), Opening{Place: r.at(), Agent: "claude", Project: app, Title: "Fix"})
	require.NoError(t, err, "other work goes on")
}
