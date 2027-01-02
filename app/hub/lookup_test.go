package hub

import (
	"path/filepath"
	"testing"
	"testing/synctest"

	"github.com/jmoiron/sqlx"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/store"
)

func TestLook_ApprovalIsSeenWhileAnOlderServerWritesIt(t *testing.T) {
	folder := t.TempDir()
	path := filepath.Join(folder, Record)
	st, err := store.Open(t.Context(), path, "mac")
	require.NoError(t, err)
	require.NoError(t, st.Close())
	synctest.Test(t, func(t *testing.T) {
		old, err := sqlx.Open("sqlite", path)
		require.NoError(t, err)
		defer old.Close()
		_, err = old.Exec(`DROP INDEX task_session;
			ALTER TABLE tasks DROP COLUMN item;
			ALTER TABLE tasks DROP COLUMN item_version;
			ALTER TABLE messages DROP COLUMN version;
			ALTER TABLE places DROP COLUMN sorted_lists;
			ALTER TABLE places ADD COLUMN github_sorted INTEGER NOT NULL DEFAULT 0;
			ALTER TABLE places ADD COLUMN gitlab_sorted INTEGER NOT NULL DEFAULT 0;
			PRAGMA user_version=4`)
		require.NoError(t, err)
		_, err = old.Exec(`INSERT INTO approvals (review, state, "by", at) VALUES ('R1', 'asked', 'user', ?)`, store.Now())
		require.NoError(t, err)

		type answer struct {
			text string
			err  error
		}
		answers := make(chan answer, 1)
		go func() {
			var got answer
			got.text, got.err = Look(t.Context(), Params{Folder: folder}, store.Caller{}, "approval", []string{"R1"})
			answers <- got
		}()
		synctest.Wait()
		_, err = old.Exec("UPDATE approvals SET state = 'approved', revision = 3 WHERE review = 'R1'")
		require.NoError(t, err)
		got := <-answers
		require.NoError(t, got.err)
		assert.JSONEq(t, `{"review": "R1", "revision": 3, "by": "user"}`, got.text)
	})
}
