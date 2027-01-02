package hub

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/hub/mocks"
	"github.com/umputun/agterm-hub/app/words"
)

func TestNews_NamesTheFilesOfTheUserThatStayAsTheyAre(t *testing.T) {
	r, _ := releaseRig(t)
	edited := []string{"/SKILL.md"}
	r.Installed = &mocks.InstalledMock{RenewFunc: func(context.Context) error { return nil }, EditedFunc: func() []string { return edited },
		KeepFunc: func() error { edited = nil; return nil }}
	s := r.server()
	s.origins = s.Config.Origins(s.path(Origins))
	prefs := preferences{s.origins, words.New(s.Config, s.Program), s.Home, s.lookAtMine}
	mine, name := "mine", "texts/read-all.md"
	require.NoError(t, prefs.SetText(name, &mine))
	got := news{s}.News("p", false).(newsOf)
	assert.Equal(t, []string{"/SKILL.md"}, got.Edited)
	assert.Empty(t, got.Texts)
	s.setting.Lock()
	require.Error(t, news{s}.Keep(), "setup writes the same receipt")
	s.setting.Unlock()
	require.NoError(t, news{s}.Keep())
	assert.Empty(t, news{s}.News("p", false).(newsOf).Edited, "at once")

	require.NoError(t, os.WriteFile(filepath.Join(s.path(Origins), filepath.FromSlash(name)), []byte("an older one"), 0o600))
	s.lookAtMine()
	assert.Equal(t, []string{name}, news{s}.News("p", false).(newsOf).Texts)
	require.NoError(t, prefs.SetText(name, nil))
	assert.Empty(t, news{s}.News("p", false).(newsOf).Texts, "at once, and not with the next look")
}
