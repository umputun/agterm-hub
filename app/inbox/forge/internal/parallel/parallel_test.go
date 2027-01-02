package parallel

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDo_StopsAtTheFirstErrorAndSurvivesAPanic(t *testing.T) {
	var ran atomic.Int32
	require.NoError(t, Do(t.Context(), 20, 3, func(context.Context, int) error { ran.Add(1); return nil }))
	assert.Equal(t, int32(20), ran.Load())
	bad := errors.New("bad")
	require.ErrorIs(t, Do(t.Context(), 3, 1, func(_ context.Context, n int) error {
		if n == 0 {
			return bad
		}
		return nil
	}), bad)
	require.Error(t, Do(t.Context(), 1, 1, func(context.Context, int) error { panic("x") }))
	stopped, cancel := context.WithCancel(t.Context())
	cancel()
	require.ErrorIs(t, Do(stopped, 3, 1, func(context.Context, int) error { return nil }), context.Canceled)
}
