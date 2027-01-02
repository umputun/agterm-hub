package sqlite

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const schema = "CREATE TABLE words (word TEXT)"

func TestOpen_TheFileIsForTheUserAloneAndANewerOneIsLeftAlone(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a folder?", "words.db")
	db, err := Open(t.Context(), path, []string{schema})
	require.NoError(t, err)
	info, err := os.Stat(path)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())
	require.NoError(t, db.Close())
	db, err = Open(t.Context(), path, []string{schema, "INSERT INTO words VALUES ('second')"})
	require.NoError(t, err)
	var word string
	ok, err := db.Get(t.Context(), "read a word", &word, "SELECT word FROM words")
	require.NoError(t, err)
	assert.True(t, ok)
	assert.Equal(t, "second", word)
	require.NoError(t, db.Close())
	_, err = Open(t.Context(), path, []string{schema})
	require.ErrorIs(t, err, errNewer)
}

func TestTx_AWriteThatFailsChangesNothing(t *testing.T) {
	db, err := Open(t.Context(), filepath.Join(t.TempDir(), "words.db"), []string{schema})
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, db.Close()) })
	rev := db.Rev()
	_, err = db.Tx(t.Context(), "write", func(tx *Tx) {
		tx.Exec("INSERT INTO words VALUES ('one')")
		tx.Exec("INSERT INTO nowhere VALUES (1)")
		tx.Exec("INSERT INTO words VALUES ('two')")
	})
	require.Error(t, err)
	assert.Equal(t, rev, db.Rev())
	var count int
	_, err = db.Get(t.Context(), "count them", &count, "SELECT count(*) FROM words")
	require.NoError(t, err)
	assert.Zero(t, count)
}
