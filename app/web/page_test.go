package web

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/store"
)

func TestPage_IsFilledAtEachLoad(t *testing.T) {
	settings := filepath.Join(t.TempDir(), "settings.json")
	set := Settings{Gitea: []string{"</script>"}, Clock: 20, Files: true}
	page, err := NewPage(settings, func() Settings { return set })
	require.NoError(t, err)

	place := store.NewPlace("W1")
	place.Task = 7
	html, err := page.render(place, "N")
	require.NoError(t, err)
	assert.Contains(t, string(html), `const left = {"window":"W1","view":"tasks","task":7,`)
	assert.Contains(t, string(html), `const settings = {"gitea":["\u003c/script\u003e"],"clock":20,"limits":false,"revmux":false,"terminal":false,"files":true,"switch":false,"opens":false,"setup":false};`)
	assert.Contains(t, string(html), "--shift:5;")
	for _, place := range []string{"__MARKDOWN_IT__", "__HIGHLIGHT__", "__PLACE__", "__SETTINGS__", "__SIDEBAR_SHIFT__"} {
		assert.NotContains(t, string(html), place)
	}
}

func TestPage_TakesTheShadeOfTheSidebar(t *testing.T) {
	tests := []struct {
		name, file string
		want       int
	}{
		{"set", `{"sidebarBackgroundShift": 8.6}`, 8},
		{"too high", `{"sidebarBackgroundShift": 40}`, 10},
		{"too low", `{"sidebarBackgroundShift": -3}`, 0},
		{"lightest", `{"sidebarBackgroundShift": 0}`, 0},
		{"not set", `{}`, 5},
		{"no number", `{"sidebarBackgroundShift": "dark"}`, 5},
		{"no JSON", `{`, 5},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			settings := filepath.Join(t.TempDir(), "settings.json")
			require.NoError(t, os.WriteFile(settings, []byte(tt.file), 0o600))
			page, err := NewPage(settings, func() Settings { return Settings{} })
			require.NoError(t, err)
			assert.Equal(t, tt.want, page.shift())
		})
	}
}
