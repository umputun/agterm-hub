package forge

import (
	"errors"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/inbox/forge/mocks"
)

func TestSettings_AnItemThatIsNotPublicGoesToJevOnlyWhenItsSettingSaysSo(t *testing.T) {
	for _, tc := range []struct{ public, own, want string }{
		{"", "", judgeClaude}, {judgeCodex, judgeSame, judgeCodex}, {judgeJev, judgeSame, judgeClaude}, {judgeJev, "", judgeClaude},
		{judgeClaude, judgeJev, judgeJev}, {judgeJev, judgeRules, judgeRules}, {judgeAgy, judgeSame, judgeAgy}, {judgeLocal, judgeSame, judgeLocal},
	} {
		assert.Equal(t, tc.want, Settings{Judge: tc.public}.closed(tc.own), "%+v", tc)
	}
	set := Settings{Models: []string{"claude=haiku", "odd", "jev = jev-2"}}
	assert.Equal(t, "haiku", set.model(judgeClaude))
	assert.Equal(t, "jev-2", set.model(judgeJev))
	assert.Empty(t, set.model(judgeCodex))
}

func TestSettings_ChatsGoToAnAgentAndNeverFurtherThanPrivateRepos(t *testing.T) {
	for _, tc := range []struct{ own, private, public, want string }{
		{"", "", "", judgeClaude}, {judgeSame, judgeSame, judgeCodex, judgeCodex}, {judgeSame, judgeAgy, judgeCodex, judgeAgy},
		{judgeSame, judgeJev, judgeCodex, judgeClaude}, {judgeSame, judgeRules, judgeCodex, judgeClaude}, {judgeSame, judgeSame, judgeJev, judgeClaude},
		{judgeCodex, judgeAgy, judgeClaude, judgeCodex}, {judgeSame, judgeLocal, judgeCodex, judgeLocal},
	} {
		asker := &mocks.AskerMock{}
		set := Settings{JudgePrivate: tc.private, Judge: tc.public, Models: []string{tc.want + "=small"}, Agents: map[string]Asker{tc.want: asker}}
		got := set.Agent(tc.own)
		assert.Same(t, asker, got.Asker, "%+v", tc)
		assert.Equal(t, "small", got.Model, "%+v", tc)
		assert.Equal(t, set.called(tc.want), got.Name, "%+v", tc)
	}
}

func TestBench_EachJudgeGetsItsTexts(t *testing.T) {
	b := testBench(nil, nil, Settings{Models: []string{"codex=small"}})
	for _, forge := range []string{GitHub, GitLab} {
		for _, who := range []string{judgeClaude, judgeCodex, judgeAgy} {
			j, err := b.judge(who, forge, "somebody")
			require.NoError(t, err)
			own, ok := j.model.(agent)
			require.True(t, ok)
			assert.Contains(t, own.prompt, "(username somebody)")
			assert.NotContains(t, own.prompt, "{{")
			assert.Equal(t, forge == GitLab, own.schema == ticketSchema)
			assert.Equal(t, who == judgeCodex, own.model == "small")
		}
		j, err := b.judge(judgeJev, forge, "somebody")
		require.NoError(t, err)
		own, ok := j.model.(jev)
		require.True(t, ok)
		assert.Equal(t, jevModel, own.model)
		assert.Equal(t, forge == GitLab, own.gitlab)
	}
	j, err := b.judge(judgeRules, GitHub, "somebody")
	require.NoError(t, err)
	assert.Nil(t, j.model)

	b.text = func(string) (string, error) { return "", os.ErrPermission }
	for _, who := range []string{judgeClaude, judgeJev} {
		_, err = b.judge(who, GitHub, "somebody")
		require.ErrorIs(t, err, os.ErrPermission)
		assert.Equal(t, "The text for the judge cannot be read", shown(err, errBroke))
	}
	b.text = func(string) (string, error) { return "{{.Name}} limits: x", nil }
	for _, who := range []string{judgeClaude, judgeJev} {
		_, err = b.judge(who, GitHub, "somebody")
		require.ErrorIs(t, err, errText)
	}
	assert.Equal(t, "other", shown(errors.New("x"), "other"))
}
