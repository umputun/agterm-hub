package forge

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/forge/mocks"
	"github.com/umputun/agterm-hub/app/proc"
)

func TestHub_OpenReadsAllThatWasSaid(t *testing.T) {
	fake := newFakeHub()
	app := fake.repo("owner/app")
	change := app.add(kindPR, 5)
	change.requested = true
	change.comments = []object{comment("alice", day3, "ping")}
	change.reviews = []object{review("me", day2, "APPROVED")}
	change.inline = []object{{"user": who("bob"), "created_at": day4, "html_url": "u", "body": "here"}}
	app.add(kindIssue, 6).assigned = true
	talk := app.add(kindDiscussion, 7)
	first := comment("alice", day2, "a question")
	first["replies"] = object{"pageInfo": object{"hasPreviousPage": true}, "nodes": []object{comment("bob", day4, "an answer")}}
	talk.comments = []object{first, comment("me", day3, "another")}

	h := hub{run: fake, repo: "owner/app", viewer: "me", issues: true}
	open, err := h.open(t.Context())
	require.NoError(t, err)
	require.Len(t, open, 3)
	kinds := func(one item) (res []string) {
		for _, own := range one.Said {
			res = append(res, own.Kind+" "+own.Author)
		}
		return res
	}
	assert.Equal(t, []string{"review me", "comment alice", "inline bob"}, kinds(open[0]))
	assert.True(t, open[0].ReviewRequested)
	assert.True(t, open[1].Assigned)
	assert.Equal(t, []string{"comment alice", "comment me", "reply bob"}, kinds(open[2]))
	assert.True(t, open[2].Truncated)

	h.issues = false
	open, err = h.open(t.Context())
	require.NoError(t, err)
	assert.Len(t, open, 2)
}

func TestHub_ReadPutsPagesTogether(t *testing.T) {
	for out, want := range map[string][]int{"[1,2][3]": {1, 2, 3}, "[]": {}, "": {}} {
		h := hub{run: &mocks.RunnerMock{RunFunc: func(context.Context, proc.Command) ([]byte, error) { return []byte(out), nil }}}
		var got []int
		require.NoError(t, h.read(t.Context(), &got, "api", "x"))
		assert.Equal(t, want, got)
	}
	h := hub{run: &mocks.RunnerMock{RunFunc: func(context.Context, proc.Command) ([]byte, error) { return []byte("<html>"), nil }}}
	require.Error(t, h.read(t.Context(), &[]int{}, "api", "x"))
}

func TestParallel_StopsAtTheFirstErrorAndSurvivesAPanic(t *testing.T) {
	var ran atomic.Int32
	require.NoError(t, parallel(t.Context(), 20, 3, func(context.Context, int) error { ran.Add(1); return nil }))
	assert.Equal(t, int32(20), ran.Load())
	bad := errors.New("bad")
	require.ErrorIs(t, parallel(t.Context(), 3, 1, func(_ context.Context, n int) error {
		if n == 0 {
			return bad
		}
		return nil
	}), bad)
	require.Error(t, parallel(t.Context(), 1, 1, func(context.Context, int) error { panic("x") }))
	stopped, cancel := context.WithCancel(t.Context())
	cancel()
	require.ErrorIs(t, parallel(stopped, 3, 1, func(context.Context, int) error { return nil }), context.Canceled)
}
