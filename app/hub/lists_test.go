package hub

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/agterm"
	"github.com/umputun/agterm-hub/app/agterm/agtermtest"
	"github.com/umputun/agterm-hub/app/inbox/forge"
	"github.com/umputun/agterm-hub/app/proc"
)

type notInstalled struct{}

func (notInstalled) Run(_ context.Context, cmd proc.Command) ([]byte, error) {
	return nil, &exec.Error{Name: cmd.Args[0], Err: exec.ErrNotFound}
}

func TestNoLists_AreThoseOfTheOpenProjects(t *testing.T) {
	r := newRig(t)
	r.Run = notInstalled{}
	client := agterm.New(r.app.Socket())
	checkout := func(name, origin string) string {
		folder := filepath.Join(r.Home, name)
		require.NoError(t, os.MkdirAll(filepath.Join(folder, ".git"), 0o700))
		require.NoError(t, os.WriteFile(filepath.Join(folder, ".git", "config"), []byte("[remote \"origin\"]\n\turl = "+origin+"\n"), 0o600))
		return folder
	}
	parent := r.app.AddSession(agtermtest.Session{Cwd: checkout("app", "https://github.com/owner/app.git")})
	r.app.AddSession(agtermtest.Session{Cwd: checkout("lab", "https://gitlab.com/group/app.git"), Parent: parent})
	hub := forge.Gap{Host: "github.com", Why: "The gh command is not installed"}
	assert.Equal(t, []forge.Gap{hub}, NoLists(t.Context(), r.Params, client, r.app.Window()))
	assert.Empty(t, NoLists(t.Context(), r.Params, client, ""))
	require.NoError(t, r.Config.Set("github-repos", new("owner/app")))
	assert.Equal(t, []forge.Gap{hub}, NoLists(t.Context(), r.Params, client, ""))
}
