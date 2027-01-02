package plugin

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/setup"
)

func (d *desk) check(title string) setup.Check {
	d.t.Helper()
	for _, c := range d.Doctor(d.t.Context()) {
		if strings.HasPrefix(c.Name, title) {
			return c
		}
	}
	return setup.Check{}
}

func TestPlugin_DoctorFindsAllWell(t *testing.T) {
	d := newDesk(t)
	require.NoError(t, os.MkdirAll(filepath.Join(d.Home, ".codex"), 0o750))
	d.put(filepath.Join(d.Home, ".claude", "settings.json"), `{"hooks": {"Stop": [{"hooks": [{"command": "/x/agterm-claude-status.sh completed"}]}]}}`)
	d.install()
	before := d.all()

	checks := d.Doctor(t.Context())
	titles := make([]string, 0, len(checks))
	for _, c := range checks {
		assert.Equal(t, setup.OK, c.State, c)
		assert.Empty(t, c.Changes, c)
		assert.NotEmpty(t, c.Found, c)
		assert.NotContains(t, c.Found, "someone@example.com")
		titles = append(titles, strings.ReplaceAll(c.Name, filepath.Join(d.Home, ".claude"), "DIR"))
	}
	assert.Equal(t, []string{"agterm", "Live sessions in agterm", "agtermctl", "Claude Code", "Files of the plugin for Claude Code", "Claude account", "Plugin for Claude Code", "Agent status in agterm",
		"Skill for Codex", "Key in agterm", "Start hook in agterm", "State folder", "Server"}, titles)
	assert.Equal(t, before, d.all())
}

func TestPlugin_DoctorSaysWhatIsMissing(t *testing.T) {
	tests := []struct {
		name  string
		set   func(d *desk)
		check string
		state setup.State
		found string
		do    string
	}{
		{"no claude", func(d *desk) { d.programs = nil }, "Claude Code", setup.Fail, "not found", "Install Claude Code"},
		{"a silent claude", func(d *desk) { d.failing = "--version" }, "Claude Code", setup.Fail, "does not say", "claude --version"},
		{"no login", func(d *desk) { d.claudes[""].out = "no" }, "Claude account", setup.Fail, "not logged in", "Run `claude` in a terminal"},
		{"a claude that never ran", func(d *desk) { require.NoError(d.t, os.RemoveAll(filepath.Join(d.Home, ".claude"))) }, "Claude account", setup.Fail, "not logged in", "Run `claude` in a terminal"},
		{"a claude that does not tell of a login", func(d *desk) { d.claudes[""].out = "" }, "Claude account", "", "", ""},
		{"no config folder", func(d *desk) { d.settings.Claude = []string{"claude=/nowhere/at/all"} }, "Plugin", setup.Fail, "not there", "setting"},
		{"no answer about plugins", func(d *desk) { d.failing = "plugin list" }, "Plugin", setup.Fail, "does not say", "claude update"},
		{"no plugin", func(d *desk) { d.claudes[""].version = "" }, "Plugin", setup.Fail, "not installed", "agterm-hub setup"},
		{"a plugin turned off", func(d *desk) { d.claudes[""].off = true }, "Plugin", setup.Fail, "turned off", "claude plugin enable " + "agterm-hub@agterm-hub"},
		{"an old plugin", func(d *desk) { d.claudes[""].version = "1.0.1" }, "Plugin", setup.Warn, "older", "agterm-hub setup"},
		{"hooks turned off", func(d *desk) {
			d.put(filepath.Join(d.Home, ".claude", "settings.json"), `{"disableAllHooks": true}`)
		}, "Hooks of Claude Code", setup.Fail, "turned off", "disableAllHooks"},
		{"no status hooks", func(*desk) {}, "Agent status", setup.Warn, "not installed", "Install Agent Status Hooks"},
		{"no status hooks in another folder", func(d *desk) {
			dir := filepath.Join(d.Home, ".claude-2")
			d.put(filepath.Join(dir, "settings.json"), `{"env": {"X": "agterm-claude-status.sh"}}`)
			d.settings.Claude, d.claudes[dir] = []string{"claude=" + dir}, &claudeState{}
		}, "Agent status", setup.Warn, "not installed", "copy the hooks"},
		{"a hook the user changed", func(d *desk) { d.put(d.at().files()[2].path, "{}"); d.Program += "-2" }, "/", setup.Warn, "changed by you", "Delete it"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := newDesk(t)
			require.NoError(t, os.MkdirAll(filepath.Join(d.Home, ".codex"), 0o750))
			d.install()
			folder := d.Folder
			t.Cleanup(func() { _ = os.Chmod(folder, 0o700) }) //nolint:gosec // else the folder of the test cannot be deleted
			tt.set(d)
			c := d.check(tt.check)
			assert.Equal(t, tt.state, c.State, c)
			assert.Contains(t, c.Found, tt.found)
			todo := strings.Join(append(c.Steps(), c.Kept()...), "\n")
			if c.State == setup.OK {
				todo = ""
			}
			if c.Automatic() {
				todo += "agterm-hub setup"
			}
			assert.Contains(t, todo, tt.do)
			assert.Equal(t, tt.do == "", todo == "", c)
		})
	}
}

func TestPlugin_OnlyTheFirstAccountHasToBeLoggedIn(t *testing.T) {
	d := newDesk(t)
	dir := filepath.Join(d.Home, ".claude-2")
	require.NoError(t, os.MkdirAll(dir, 0o750))
	d.claudes[dir] = &claudeState{out: "no"}
	d.settings.Claude = []string{"claude", "claude=" + dir}
	assert.Equal(t, setup.OK, d.check(loginCheck).State)
	second := d.check(loginCheck + " in " + dir)
	assert.Equal(t, []any{setup.Warn, "you are not logged in"}, []any{second.State, second.Found})
	assert.Contains(t, strings.Join(second.Steps(), "\n"), "CLAUDE_CONFIG_DIR="+dir+" claude")
	d.settings.Claude = []string{"claude=" + dir, "claude"}
	assert.Equal(t, setup.Fail, d.check(loginCheck+" in "+dir).State)
}

func TestPlugin_DoctorWarnsOfAnOldClaude(t *testing.T) {
	d := newDesk(t)
	run := d.runner.RunFunc
	d.runner.RunFunc = func(ctx context.Context, env []string, program string, args []string) ([]byte, error) {
		if args[0] == "--version" {
			return []byte("2.1.300 (Claude Code)\n"), nil
		}
		return run(ctx, env, program, args)
	}
	c := d.check("Claude Code")
	assert.Equal(t, setup.Warn, c.State)
	assert.Contains(t, strings.Join(c.Steps(), "\n"), "claude update")
}

func TestPlugin_SharedPluginFilesAreWrittenOnceBeforeAnyAccount(t *testing.T) {
	d := newDesk(t)
	other := filepath.Join(d.Home, ".claude-2")
	require.NoError(t, os.MkdirAll(other, 0o750))
	d.claudes[other], d.settings.Claude = &claudeState{}, []string{"claude", "claude=" + other}
	plan, err := d.Plan(t.Context())
	require.NoError(t, err)
	assert.Equal(t, []string{"write setup.json", "write marketplace.json", "write plugin.json", "write hooks.json", "write SKILL.md",
		"run .claude", "run .claude", "run .claude-2", "run .claude-2"}, kinds(plan)[:9])
}
