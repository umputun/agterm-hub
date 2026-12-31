package summary

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"testing/synctest"
	"time"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/config"
	"github.com/umputun/agterm-hub/app/forge/program"
	"github.com/umputun/agterm-hub/app/summary/mocks"
)

func says(text string) func(context.Context, program.Command) ([]byte, error) {
	return func(context.Context, program.Command) ([]byte, error) {
		return json.Marshal(map[string]any{"is_error": false, "result": text})
	}
}

func prompts() *mocks.TextsMock {
	return &mocks.TextsMock{TextFunc: func(name string) (string, error) { return "prompt of " + name + "\n", nil }}
}

func running(t *testing.T, runner Runner, set *Settings) *Writer {
	t.Helper()
	w := New(runner, prompts(), func() Settings { return *set })
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); w.Run(ctx) }()
	t.Cleanup(func() { cancel(); <-done })
	return w
}

func on() *Settings {
	return &Settings{On: true, Claude: config.Account{Line: "claude", Folder: "/srv/own"}, Model: "sonnet"}
}

func TestWriter_AReviewIsSummedUpOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		runner := &mocks.RunnerMock{RunFunc: func(ctx context.Context, cmd program.Command) ([]byte, error) {
			time.Sleep(time.Second)
			return says(" One `job` now \n does both. "+strings.Repeat("word ", 200))(ctx, cmd)
		}}
		w := running(t, runner, on())
		ask := func() *string {
			return w.Review("R1", "Decision: PR 70", strings.Repeat("lóng ", 9000), []string{"why"}, false)
		}
		assert.Nil(t, ask())
		synctest.Wait()
		assert.Nil(t, ask())
		time.Sleep(time.Second)
		synctest.Wait()

		got := ask()
		require.NotNil(t, got)
		assert.True(t, strings.HasPrefix(*got, "One job now does both. word"), *got)
		assert.LessOrEqual(t, utf8.RuneCountInString(*got), reviewMax+1)
		require.Len(t, runner.RunCalls(), 1)
		var given review
		require.NoError(t, json.Unmarshal(runner.RunCalls()[0].Cmd.Input, &given))
		assert.Equal(t, "Decision: PR 70", given.Title)
		assert.Equal(t, []string{"why"}, given.Pinned)
		assert.Equal(t, readMax, utf8.RuneCountInString(given.Text))
	})
}

func TestWriter_ACommandIsExplainedOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		runner := &mocks.RunnerMock{RunFunc: says("Deletes the `docs` folder and `**/tmp`.")}
		w := running(t, runner, on())
		assert.Nil(t, w.Command("rm -r docs && echo <ok>", "/w"))
		assert.Nil(t, w.Command("rm -r docs && echo <ok>", "/other"))
		synctest.Wait()
		assert.Equal(t, new("Deletes the docs folder and **/tmp."), w.Command("rm -r docs && echo <ok>", "/w"))
		require.Len(t, runner.RunCalls(), 2)
		assert.JSONEq(t, `{"command":"rm -r docs && echo <ok>","folder":"/w"}`, string(runner.RunCalls()[0].Cmd.Input))
	})
}

func TestWriter_ACommandTooLongToBeReadWholeGetsNone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		runner := &mocks.RunnerMock{RunFunc: says("x")}
		w := running(t, runner, on())
		assert.Equal(t, new(""), w.Command(strings.Repeat("é", readMax+1), "/w"))
		assert.Nil(t, w.Command(strings.Repeat("é", readMax), "/w"))
		synctest.Wait()
		assert.Len(t, runner.RunCalls(), 1)
	})
}

func TestWriter_AFailureIsNotTriedAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		runner := &mocks.RunnerMock{RunFunc: func(context.Context, program.Command) ([]byte, error) {
			return nil, errors.New("exit status 1")
		}}
		w := running(t, runner, on())
		assert.Nil(t, w.Review("R1", "a", "b", nil, false))
		synctest.Wait()
		for range 3 {
			assert.Equal(t, new(""), w.Review("R1", "a", "b", nil, false))
			synctest.Wait()
		}
		assert.Len(t, runner.RunCalls(), 1)
	})
}

func TestWriter_TurnedOffAsksNobody(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		set := on()
		runner := &mocks.RunnerMock{}
		runner.RunFunc = says("fine")
		w := New(runner, prompts(), func() Settings { return *set })
		assert.Nil(t, w.Review("R1", "a", "b", nil, false))
		set.On = false
		assert.Equal(t, new(""), w.Review("R2", "a", "b", nil, false))
		assert.Equal(t, new(""), w.Command("make", "/w"))

		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		go w.Run(ctx)
		synctest.Wait()
		assert.Empty(t, runner.RunCalls())

		set.On = true
		assert.Nil(t, w.Review("R1", "a", "b", nil, false))
		synctest.Wait()
		assert.Equal(t, new("fine"), w.Review("R1", "a", "b", nil, false))
	})
}

func TestWriter_OneKindDoesNotWaitForTheOther(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		runner := &mocks.RunnerMock{RunFunc: func(ctx context.Context, cmd program.Command) ([]byte, error) {
			if strings.Contains(string(cmd.Input), `"command"`) {
				return says("done")(ctx, cmd)
			}
			ctx, cancel := context.WithTimeout(ctx, cmd.Limit)
			defer cancel()
			<-ctx.Done()
			return nil, ctx.Err()
		}}
		w := running(t, runner, on())
		assert.Nil(t, w.Review("R1", "a", "b", nil, false))
		assert.Nil(t, w.Command("make", "/w"))
		synctest.Wait()
		assert.Nil(t, w.Review("R1", "a", "b", nil, false))
		assert.Equal(t, new("done"), w.Command("make", "/w"))

		time.Sleep(callTime)
		synctest.Wait()
		assert.Equal(t, new(""), w.Review("R1", "a", "b", nil, false))
	})
}

func TestWriter_ReviewThatHasToBeReadWhole(t *testing.T) {
	c := &Writer{settings: func() Settings { return Settings{On: true} }, reviews: newWorker[string]("review", nil)}
	assert.Nil(t, c.Review("R1", "a", strings.Repeat("é", readMax), nil, true))
	assert.Equal(t, new(""), c.Review("R2", "a", strings.Repeat("é", readMax+1), nil, true))
	assert.Nil(t, c.Review("R3", "a", strings.Repeat("é", readMax+1), nil, false))
}
