package setup

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSetup_PlanWithoutAnAgtermItCanUse(t *testing.T) {
	tests := []struct {
		name string
		set  func(d *desk)
		want string
	}{
		{"it does not run", func(d *desk) { d.agterm = "" }, "does not answer"},
		{"it is too old", func(d *desk) { d.agterm = "0.49.1" }, "Update agterm to 0.50.0"},
		{"no agtermctl", func(d *desk) { d.programs = []string{"robot"} }, "Install Command Line Tool"},
		{"no list of hooks", func(d *desk) { d.failing = "hooks list" }, "where its hooks are"},
		{"no list of keys", func(d *desk) { d.failing = "keymap list" }, "where its keymap is"},
		{"a keymap that is no text", func(d *desk) { d.put(filepath.Join(d.conf, keymapFile), "\xff\xfe") }, "no plain text"},
		{"hooks that are no text", func(d *desk) { d.put(filepath.Join(d.conf, hooksFile), "\xff\xfe") }, "no plain text"},
		{"a command of the user", func(d *desk) {
			d.keys["commands"] = []map[string]any{{"name": name, "shortcut": "cmd+u"}}
		}, "that setup did not write"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := newDesk(t)
			tt.set(d)
			checks, plan, err := d.Inspect(t.Context())
			require.NoError(t, err)
			var why []string
			for _, c := range checks {
				if c.State != OK {
					why = append(append(append(why, c.Found), c.Steps()...), c.Kept()...)
				}
			}
			assert.Contains(t, strings.Join(why, "\n"), tt.want)
			assert.Contains(t, kinds(plan), "write robot.json")
		})
	}
}

func TestSetup_FindsAgtermctlInTheApp(t *testing.T) {
	d := newDesk(t)
	d.programs = nil
	assert.Empty(t, d.agtermctl())
	path := filepath.Join(d.Apps, "agterm.app", "Contents", "MacOS", "agtermctl")
	d.put(path, "")
	require.NoError(t, os.Chmod(path, 0o700)) //nolint:gosec // a program has to be one that runs
	assert.Equal(t, path, d.agtermctl())
}

func TestSetup_KeepsWhatTheUserMadeOfItsLines(t *testing.T) {
	tests := []struct {
		name, key string
		edit      func(line string) string
		renewed   func(line string) string
	}{
		{"another key", "", func(l string) string { return strings.Replace(l, "cmd+shift+h", "Cmd+Shift+U", 1) }, nil},
		{"two keys", "", func(l string) string { return strings.Replace(l, "cmd+shift+h", "f5|ctrl+a>h", 1) }, nil},
		{"no key", "", func(l string) string { return strings.Replace(l, "cmd+shift+h ", "", 1) }, nil},
		{"turned off", "", func(l string) string { return "# " + l }, nil},
		{"a key picked in setup", "F6", func(l string) string { return strings.Replace(l, "cmd+shift+h", "f5", 1) },
			func(l string) string { return strings.Replace(l, "f5", "f6", 1) }},
		{"an old program", "", func(l string) string { return strings.Replace(l, " open", "-old open", 1) },
			func(l string) string { return strings.Replace(l, "-old open", " open", 1) }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := newDesk(t)
			d.install()
			path := filepath.Join(d.conf, keymapFile)
			lines := strings.Split(d.text(path), "\n")
			at := len(lines) - 2
			require.Contains(t, lines[at], marker)
			lines[at] = tt.edit(lines[at])
			d.put(path, strings.Join(lines, "\n"))
			if tt.renewed != nil {
				lines[at] = tt.renewed(lines[at])
			}

			d.Key = tt.key
			d.install()
			assert.Equal(t, strings.Join(lines, "\n"), d.text(path))
			require.NoError(t, d.Remove(t.Context()))
			assert.Equal(t, starterKeymap, d.text(path))
		})
	}
}

func TestSetup_RemovalNamesAFileItCannotRead(t *testing.T) {
	d := newDesk(t)
	d.install()
	d.put(filepath.Join(d.conf, hooksFile), "\xff"+marker)
	assert.Contains(t, kinds(d.Removal(t.Context())), "leave hooks.conf")
	require.NoError(t, d.Remove(t.Context()))
	assert.Equal(t, "\xff"+marker, d.text(filepath.Join(d.conf, hooksFile)))
}

func TestOlder(t *testing.T) {
	for _, v := range []string{"0.49.1", "v0.49.9", "0.9", "0"} {
		assert.True(t, Older(v, "0.50.0"), v)
	}
	for _, v := range []string{"0.50.0", "0.50", "0.50.0-23-gabc", "0.51.0", "1.0.0", "v1", "dev", ""} {
		assert.False(t, Older(v, "0.50.0"), v)
	}
}
