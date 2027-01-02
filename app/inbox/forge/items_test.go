package forge

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/inbox"
	"github.com/umputun/agterm-hub/app/sqlite"
)

func issueAt(number int, changed string) entry {
	return entry{Forge: GitHub, Host: githubHost, Repo: "owner/app", Kind: kindIssue, Number: number, Section: sectionNeeds, Changed: changed, At: float64(number)}
}

func boardOf(t *testing.T, s *items, window string, drafted ...int64) inbox.List {
	t.Helper()
	res, err := s.board(t.Context(), GitHub, window, drafted)
	require.NoError(t, err)
	return res
}

func TestItems_AListThatWasCheckedBeforeCountsAsOpened(t *testing.T) {
	path := filepath.Join(t.TempDir(), "items.db")
	old, err := sqlite.Connect(path, "_txlock=immediate")
	require.NoError(t, err)
	_, err = old.ExecContext(t.Context(), schema+"\nPRAGMA user_version=1; INSERT INTO checks (forge, checked) VALUES ('github', 5);")
	require.NoError(t, err)
	require.NoError(t, old.Close())
	s, err := openItems(t.Context(), path)
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, s.Close()) })
	opened, err := s.opened(t.Context())
	require.NoError(t, err)
	assert.Equal(t, []string{GitHub}, opened)
}

func TestItems_AnItemIsNewInEachWindowUntilItWasSeenThere(t *testing.T) {
	s := testItems(t)
	read := report{Forge: GitHub, Repo: "owner/app"}
	require.NoError(t, s.keep(t.Context(), read, []entry{issueAt(5, day1)}))
	row := boardOf(t, s, "w1").Rows[0]
	assert.True(t, row.New)
	require.NoError(t, s.look(t.Context(), "w1", row.Row, day1))
	assert.False(t, boardOf(t, s, "w1").Rows[0].New)
	assert.True(t, boardOf(t, s, "w2").Rows[0].New)
	require.NoError(t, s.keep(t.Context(), read, []entry{issueAt(5, day2)}))
	assert.True(t, boardOf(t, s, "w1").Rows[0].New)
}

func TestItems_AHiddenItemComesBackOnceItChanges(t *testing.T) {
	s := testItems(t)
	read := report{Forge: GitHub, Repo: "owner/app"}
	require.NoError(t, s.keep(t.Context(), read, []entry{issueAt(5, day1), issueAt(6, day1)}))
	rows := boardOf(t, s, "w1").Rows
	assert.Equal(t, 6, rows[0].Number)
	id := rows[1].Row
	ok, err := s.hide(t.Context(), id, day2)
	require.NoError(t, err)
	assert.False(t, ok)
	ok, err = s.hide(t.Context(), id, day1)
	require.NoError(t, err)
	assert.True(t, ok)
	assert.Equal(t, sectionHidden, boardOf(t, s, "w1").Rows[1].Section)
	require.NoError(t, s.show(t.Context(), id))
	assert.Equal(t, sectionNeeds, boardOf(t, s, "w1").Rows[1].Section)
	_, err = s.hide(t.Context(), id, day1)
	require.NoError(t, err)
	require.NoError(t, s.keep(t.Context(), read, []entry{issueAt(5, day2), issueAt(6, day1)}))
	assert.Equal(t, sectionNeeds, boardOf(t, s, "w1").Rows[1].Section)
}

func TestItems_AnItemThatIsGoneIsDeletedOnceNoTextWaitsInItsBox(t *testing.T) {
	s := testItems(t)
	read := report{Forge: GitHub, Repo: "owner/app"}
	require.NoError(t, s.keep(t.Context(), read, []entry{issueAt(5, day1), issueAt(6, day1)}))
	rows := boardOf(t, s, "w1").Rows
	six, five := rows[0].Row, rows[1].Row
	require.NoError(t, s.keep(t.Context(), read, nil))
	assert.Empty(t, boardOf(t, s, "w1").Rows)
	assert.Len(t, boardOf(t, s, "w1", five, 99).Rows, 1)
	require.NoError(t, s.prune(t.Context(), GitHub, []int64{five}))
	assert.Len(t, boardOf(t, s, "w1", five, six).Rows, 2)
	_, err := s.Exec(t.Context(), "age them", "UPDATE items SET left_at = left_at - ?", keptGone.Seconds()+1)
	require.NoError(t, err)
	require.NoError(t, s.prune(t.Context(), GitHub, []int64{five}))
	assert.Len(t, boardOf(t, s, "w1", five, six).Rows, 1)
	require.NoError(t, s.prune(t.Context(), GitHub, nil))
	assert.Empty(t, boardOf(t, s, "w1", five, six).Rows)
}

func TestItems_ACheckThatFailedKeepsWhenTheLastGoodOneBegan(t *testing.T) {
	s := testItems(t)
	assert.Equal(t, inbox.List{Labels: labels[GitHub], Unread: []inbox.Unread{}, Rows: []inbox.Item{}}, boardOf(t, s, "w1"))
	require.NoError(t, s.end(t.Context(), GitHub, "", 100))
	require.NoError(t, s.end(t.Context(), GitHub, "The check failed", 200))
	got := boardOf(t, s, "w1")
	assert.InEpsilon(t, 100.0, got.Checked, 0)
	assert.Equal(t, "The check failed", got.Error)
}
