package hooks

import (
	"bytes"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestOpen(t *testing.T) {
	assert.True(t, open(&bytes.Buffer{}))
	r, w, err := os.Pipe()
	require.NoError(t, err)
	assert.True(t, open(w))
	require.NoError(t, r.Close())
	assert.False(t, open(w))
	require.NoError(t, w.Close())
	assert.False(t, open(w))
}
