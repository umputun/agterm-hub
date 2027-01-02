package updates

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"testing/iotest"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/proc"
	"github.com/umputun/agterm-hub/app/updates/mocks"
)

const running = "v1.2.0-abc1234-20260102T150405"

type rig struct {
	*Updates
	client *mocks.DoerMock
	runner *mocks.RunnerMock
	status atomic.Int32
	answer string
	on     bool
	prefix string
}

func newRig(t *testing.T) *rig {
	t.Helper()
	prefix, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	r := &rig{answer: `{"tag_name": "v1.3.0", "body": "What is new\r\n\r\n- **much**"}`, on: true, prefix: prefix}
	r.status.Store(http.StatusOK)
	r.client = &mocks.DoerMock{DoFunc: func(*http.Request) (*http.Response, error) {
		status := int(r.status.Load())
		if status == 0 {
			return nil, errors.New("no network")
		}
		return &http.Response{StatusCode: status, Status: http.StatusText(status), Body: io.NopCloser(strings.NewReader(r.answer))}, nil
	}}
	r.runner = &mocks.RunnerMock{RunFunc: r.says}
	require.NoError(t, os.Mkdir(filepath.Join(prefix, "bin"), 0o700))
	r.release(t, "1.2.0")
	r.Updates = r.again()
	return r
}

func (r *rig) again() *Updates {
	return New(Params{Version: running, Program: filepath.Join(r.prefix, "bin", "agterm-hub"), Path: filepath.Join(r.prefix, "updates.json"),
		Client: r.client, Run: r.runner, On: func() bool { return r.on }, Now: time.Now})
}

// says runs a program whose file is its version, and a brew that does nothing.
func (r *rig) says(_ context.Context, cmd proc.Command) ([]byte, error) {
	if len(cmd.Args) != 2 {
		return nil, nil
	}
	text, err := os.ReadFile(cmd.Args[0])
	if err != nil || string(text) == "broken" {
		return nil, &proc.ExitError{Code: 137}
	}
	return []byte("agterm-hub v" + string(text) + "-abc1234-20260102T150405\n"), nil
}

func (r *rig) release(t *testing.T, version string) {
	t.Helper()
	file, link := filepath.Join(r.prefix, "Caskroom", "agterm-hub", version, "agterm-hub"), filepath.Join(r.prefix, "bin", "agterm-hub")
	require.NoError(t, os.MkdirAll(filepath.Dir(file), 0o700))
	require.NoError(t, os.WriteFile(file, []byte(version), 0o600))
	_ = os.Remove(link)
	require.NoError(t, os.Symlink(file, link))
}

func (r *rig) serve(t *testing.T, u *Updates) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	go u.Serve(ctx)
	t.Cleanup(cancel)
	synctest.Wait()
}

func TestUpdates_AskOnceADay(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		r.serve(t, r.Updates)
		assert.Equal(t, State{Version: "1.3.0", Now: "1.2.0", Notes: "What is new\n\n- **much**"}, r.State())
		require.Len(t, r.client.DoCalls(), 1)
		req := r.client.DoCalls()[0].Req
		assert.Equal(t, latest, req.URL.String())
		assert.Equal(t, http.Header{"Accept": {"application/vnd.github+json"}, "User-Agent": {"agterm-hub"}}, req.Header)

		next := r.again()
		r.serve(t, next)
		assert.Equal(t, "1.3.0", next.State().Version)
		time.Sleep(23 * time.Hour)
		synctest.Wait()
		assert.Len(t, r.client.DoCalls(), 1, "also over a restart")
	})
}

func TestUpdates_AskAgainAfterADayAndSoonerAfterAFailure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		r.status.Store(0)
		r.serve(t, r.Updates)
		time.Sleep(50 * time.Minute)
		synctest.Wait()
		assert.Len(t, r.client.DoCalls(), 1)
		r.status.Store(http.StatusOK)
		time.Sleep(20 * time.Minute)
		synctest.Wait()
		assert.Len(t, r.client.DoCalls(), 2)
		time.Sleep(25 * time.Hour)
		synctest.Wait()
		assert.Len(t, r.client.DoCalls(), 3)
	})
}

func TestUpdates_AnAnswerWithNoReleaseIsTheOneOfTheDay(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		r.serve(t, r.Updates)
		r.status.Store(http.StatusForbidden)
		time.Sleep(47 * time.Hour)
		synctest.Wait()
		assert.Len(t, r.client.DoCalls(), 2)
		assert.Equal(t, "1.3.0", r.again().State().Version, "what was found stays")
	})
}

func TestUpdates_ALookThatTheEndOfTheServerCutOffIsNoLook(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		ctx, cancel := context.WithCancel(t.Context())
		r.client.DoFunc = func(*http.Request) (*http.Response, error) {
			cancel()
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(iotest.ErrReader(context.Canceled))}, nil
		}
		r.look(ctx)
		assert.NoFileExists(t, r.Path)
	})
}

func TestUpdates_NotAskedFor(t *testing.T) {
	for name, set := range map[string]func(r *rig){
		"switched off":              func(r *rig) { r.on = false },
		"a build of somebody’s own": func(r *rig) { r.Version = "unknown" },
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newRig(t)
				set(r)
				r.last.Version = "9.0.0"
				r.serve(t, r.Updates)
				assert.Empty(t, r.client.DoCalls())
				assert.Empty(t, r.State().Version)
				require.Error(t, r.Install())
			})
		})
	}
}

func TestUpdates_TakeOnlyAVersionFromTheAnswer(t *testing.T) {
	for name, tt := range map[string]struct {
		status int32
		answer string
	}{
		"no release yet":     {http.StatusNotFound, `{}`},
		"too many questions": {http.StatusForbidden, `{"tag_name": "v1.3.0"}`},
		"no version":         {http.StatusOK, `{"tag_name": "v1.3.0; echo"}`},
		"no JSON":            {http.StatusOK, `<html>`},
		"the same one":       {http.StatusOK, `{"tag_name": "v1.2.0"}`},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newRig(t)
				r.status.Store(tt.status)
				r.answer = tt.answer
				r.serve(t, r.Updates)
				assert.Equal(t, State{Now: "1.2.0"}, r.State())
			})
		})
	}
}

func TestUpdates_CutLongNotes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		r.answer = `{"tag_name": "v1.3.0", "body": "` + strings.Repeat("é", 2*notesMax) + `"}`
		r.serve(t, r.Updates)
		assert.Equal(t, strings.Repeat("é", notesMax), r.State().Notes)
	})
}

func TestUpdates_BrewInstalls(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		goes := make(chan struct{})
		r.runner.RunFunc = func(ctx context.Context, cmd proc.Command) ([]byte, error) {
			if len(cmd.Args) > 5 && cmd.Args[5] == "upgrade" {
				<-goes
				r.release(t, "1.3.0")
			}
			return r.says(ctx, cmd)
		}
		r.serve(t, r.Updates)
		require.NoError(t, r.Install())
		require.NoError(t, r.Install())
		synctest.Wait()
		assert.True(t, r.Installing())
		assert.Equal(t, installing, r.State().Step)
		close(goes)
		synctest.Wait()
		assert.False(t, r.Installing())
		assert.Equal(t, installed, r.State().Step)
		brew := filepath.Join(r.prefix, "bin", "brew")
		require.Len(t, r.runner.RunCalls(), 3)
		assert.Equal(t, []string{brew, "update"}, r.runner.RunCalls()[0].Cmd.Args[4:])
		assert.Equal(t, []string{brew, "upgrade", "--cask", cask}, r.runner.RunCalls()[1].Cmd.Args[4:])
	})
}

func TestUpdates_SayWhyNothingWasInstalled(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		r.serve(t, r.Updates)
		require.NoError(t, r.Install())
		synctest.Wait()
		assert.Equal(t, "Homebrew does not have this version yet, so try it again later", r.State().Failed)
		assert.Empty(t, r.State().Step)

		r.runner.RunFunc = func(context.Context, proc.Command) ([]byte, error) {
			return nil, &proc.ExitError{Code: 1, Errors: "Error: no space\n"}
		}
		require.NoError(t, r.Install())
		synctest.Wait()
		assert.Equal(t, "brew update ended with 1: Error: no space", r.State().Failed)
	})
}

// the page said for good that the new version is there and starts by itself
func TestUpdates_AProgramThatCannotTakeOverIsNotInstalled(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		began, first := time.Now(), r.client.DoFunc
		r.client.DoFunc = func(q *http.Request) (*http.Response, error) {
			if time.Since(began) < lookEvery {
				return first(q)
			}
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(`{"tag_name": "v1.4.0"}`))}, nil
		}
		r.serve(t, r.Updates)
		link := filepath.Join(r.prefix, "bin", "agterm-hub")
		for name, after := range map[string]func(){
			"gone":    func() { require.NoError(t, os.Remove(link)) },
			"broken":  func() { r.release(t, "broken") },
			"the old": func() { r.release(t, "1.2.0") },
		} {
			r.release(t, "1.2.0")
			r.runner.RunFunc = func(ctx context.Context, cmd proc.Command) ([]byte, error) {
				if len(cmd.Args) > 5 && cmd.Args[5] == "upgrade" {
					after()
				}
				return r.says(ctx, cmd)
			}
			require.NoError(t, r.Install(), name)
			synctest.Wait()
			assert.Empty(t, r.State().Step, name)
			assert.NotEmpty(t, r.State().Failed, name)
		}

		time.Sleep(lookEvery + stepEvery)
		synctest.Wait()
		assert.Equal(t, "1.4.0", r.State().Version)
		assert.Empty(t, r.State().Failed, "it was another version that failed")
	})
}

// brew broke with the pipe to a server that ended, after it had taken the old program away
func TestUpdates_BrewDoesNotWriteToThisProgram(t *testing.T) {
	r := newRig(t)
	brew := "#!/bin/sh\n[ -p /dev/stdout ] && echo out >&2\n[ -p /dev/stderr ] && echo errors >&2\necho \"no space for $1\"\nexit 3\n"
	require.NoError(t, os.WriteFile(filepath.Join(r.prefix, "bin", "brew"), []byte(brew), 0o700)) //nolint:gosec // it is run
	r.Run = proc.Exec{}
	require.EqualError(t, r.install(t.Context()), "brew update ended with 3: no space for update")
}

func TestUpdates_GiveTheCommandWithoutHomebrew(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		r.Program = filepath.Join(r.prefix, "it's here", "agterm-hub")
		require.NoError(t, os.Mkdir(filepath.Dir(r.Program), 0o700))
		require.NoError(t, os.WriteFile(r.Program, nil, 0o600))
		r.serve(t, r.Updates)
		assert.Equal(t, "curl -fsSL https://github.com/umputun/agterm-hub/releases/download/v1.3.0/agterm-hub_1.3.0_darwin_"+runtime.GOARCH+
			".tar.gz | tar -xz -C '"+r.prefix+`/it'\''s here' agterm-hub`, r.State().Command)
		require.Error(t, r.Install())
	})
}
