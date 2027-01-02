package setup

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestChange_String(t *testing.T) {
	cmd := Command{Program: "/bin/claude", Env: []string{"CONFIG=/home/user/my claude", "OTHER="}, Args: []string{"plugin", "marketplace", "add", "/a b"}}
	tests := []struct {
		change Change
		want   string
	}{
		{Change{Kind: Write, Path: "/a"}, "write /a"},
		{Change{Kind: SetLine, Path: "/a"}, "put a line into /a"},
		{Change{Kind: DropLine, Path: "/a"}, "take the line out of /a"},
		{Change{Kind: Delete, Path: "/a"}, "delete /a"},
		{Change{Kind: Leave, Path: "/a"}, "leave alone /a"},
		{Change{Kind: Start, Path: "/a", Command: cmd},
			"run CONFIG='/home/user/my claude' /bin/claude plugin marketplace add '/a b'"},
	}
	for _, tt := range tests {
		t.Run(string(tt.change.Kind), func(t *testing.T) { assert.Equal(t, tt.want, tt.change.String()) })
	}
}

func TestSetup_ApplyLooksAgainAtTheUsersFiles(t *testing.T) {
	d := newDesk(t)
	skill, conf := filepath.Join(d.Home, "skills", skillFile), filepath.Join(d.conf, hooksFile)
	d.put(skill, "mine")
	d.put(conf, "on status true\n")

	err := d.Apply(t.Context(), []Change{{Kind: Write, Path: skill, Text: "x"}, {Kind: Delete, Path: skill}, {Kind: Delete, Path: conf},
		{Kind: Leave, Path: skill}, {Kind: DropLine, Path: filepath.Join(d.conf, "gone.conf")}, {Kind: Delete, Path: d.conf}})
	require.ErrorContains(t, err, "Another skill with this name")
	require.ErrorContains(t, err, "something else was written")
	assert.Equal(t, "mine", d.text(skill))
	assert.Equal(t, "on status true\n", d.text(conf))
	assert.NoFileExists(t, filepath.Join(d.conf, "gone.conf"))
}

func TestSetup_ApplyGoesOnAfterAnError(t *testing.T) {
	d := newDesk(t)
	d.failing = "add"
	plan, err := d.Plan(t.Context())
	require.NoError(t, err)
	require.ErrorContains(t, d.Apply(t.Context(), plan), "the command failed: it broke")
	assert.Contains(t, d.text(filepath.Join(d.conf, keymapFile)), marker)
	info, err := os.Stat(d.receiptPath())
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())
}

func TestSetup_ApplySaysWhenAgtermDropsTheKey(t *testing.T) {
	d := newDesk(t)
	plan, err := d.Plan(t.Context())
	require.NoError(t, err)
	d.keys["commands"] = []map[string]any{{"name": name, "shortcut": ""}}
	require.ErrorContains(t, d.Apply(t.Context(), plan), "agterm did not take the key")
}

func TestSetup_ApplyLeavesAFileThatWasChangedSinceThePlan(t *testing.T) {
	d := newDesk(t)
	require.NoError(t, os.MkdirAll(filepath.Join(d.Home, ".codex"), 0o750))
	d.install()
	d.Program += "-2"
	plan, err := d.Plan(t.Context())
	require.NoError(t, err)
	skill := filepath.Join(d.Home, ".codex", "skills", name, skillFile)
	require.Contains(t, kinds(plan), "write "+skillFile)
	d.put(skill, "mine "+skillMarker)
	require.ErrorContains(t, d.Apply(t.Context(), plan), "changed meanwhile")
	assert.Equal(t, "mine "+skillMarker, d.text(skill))
}
