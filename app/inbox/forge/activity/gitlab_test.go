package activity

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/inbox/forge/activity/mocks"
)

func TestGitLab_CountsWhatEndedInIt(t *testing.T) {
	stamps := []string{at(12, 27, 1), at(12, 26, 23), at(11, 1, 0), "2025-12-01T00:00:00Z"}
	merged, closed := make([]object, 0, len(stamps)), make([]object, 0, len(stamps))
	for _, when := range stamps {
		merged, closed = append(merged, object{"merged_at": when}), append(closed, object{"closed_at": when})
	}
	var asked []string
	var trouble error
	lists := map[string][]object{"state=merged": merged, "state=closed": closed, "created_after": {{}, {}, {}, {}}, "created_by_me&state=opened": {{}, {}, {}}}
	lab := GitLab{Hosts: []Host{&mocks.HostMock{NameFunc: func() string { return "git.example.com" }, RowsFunc: func(_ context.Context, path string) ([]json.RawMessage, error) {
		asked = append(asked, path)
		if trouble != nil && strings.Contains(path, "state=opened") {
			return nil, trouble
		}
		for part, list := range lists {
			if strings.Contains(path, part) {
				res := make([]json.RawMessage, 0, len(list))
				for _, one := range list {
					data, err := json.Marshal(one)
					require.NoError(t, err)
					res = append(res, data)
				}
				return res, nil
			}
		}
		return nil, errors.New("no such list")
	}}}}
	got, err := lab.Month(t.Context(), monthNow, nil)
	require.NoError(t, err)
	assert.Equal(t, [][]int{{1}, {1}}, got.Merged[monthDays-2:])
	assert.Equal(t, []int{2, 4, 3}, []int{got.Closed, got.Opened, got.Open})
	assert.Equal(t, 1, got.Year.Done[len(got.Year.Done)-monthDays-27])
	assert.Equal(t, []string{"git.example.com"}, got.Year.Repos)

	asked = nil
	again, err := lab.Month(t.Context(), monthNow, got.Year)
	require.NoError(t, err)
	assert.Equal(t, got, again)
	assert.True(t, slices.ContainsFunc(asked, func(path string) bool {
		return strings.Contains(path, "state=merged&updated_after="+utc(lastDays(monthNow)[0]))
	}))
	_, err = GitLab{}.Month(t.Context(), monthNow, got.Year)
	require.Error(t, err)
	trouble = errors.New("no answer")
	_, err = lab.Month(t.Context(), monthNow, nil)
	require.ErrorIs(t, err, trouble)
}
