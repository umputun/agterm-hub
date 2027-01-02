package config

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestProgram(t *testing.T) {
	for want, all := range map[string][][]string{
		"":       {nil, {"sh", "-c", ""}, {"sh", "-c", "env A=1"}},
		"claude": {{"claude"}, {"/usr/bin/claude", "--resume", "x"}, {"claude", "codex"}, {"claude", "/src/codex"}, {"claude", "-c", "codex stops"}, {"node", "/opt/claude"}},
		"claude2": {{"/bin/sh", "/usr/local/bin/claude2", "x"}, {"zsh", "-c", "exec env A=1 claude2 --x"}, {"bash", "-c", "node /opt/claude2"}, {"nu", "-c", "claude2"},
			{"nu", "/opt/claude2"}, {"bun", "bin/claude2"}, {"tcsh", "/opt/claude2"}, {"expect", "/opt/claude2"}, {"/usr/bin/perl5.34", "/opt/claude2"}, {"ruby3.3", "/opt/claude2"}, {"php", "/opt/claude2"}, {"node", "--inspect", "/opt/claude2", "--x"}, {"bash", "-e", "-c", "claude2 --x"}},
		"session.py": {{"/opt/Python.app/Contents/MacOS/Python", "/opt/tools/session.py", "resume", "x"}, {"/usr/bin/python3.13", "/opt/tools/session.py"}},
		"zsh":        {{"/bin/zsh"}, {"zsh", "-l"}},
		"node":       {{"node"}, {"node", "--inspect"}},
		"cat":        {{"sh", "-c", "cat claude"}},
		"vim":        {{"vim", "claude"}, {"vim", "/src/codex"}},
		"ssh":        {{"ssh", "work"}},
		"deno":       {{"deno", "run", "/opt/claude2"}},
	} {
		for _, args := range all {
			assert.Equal(t, want, Program(args), "%v", args)
		}
	}
}

func TestNameOf(t *testing.T) {
	for line, want := range map[string]string{
		"": "", "claude 'x": "", "env A=1": "", "claude2": "claude2", "work claude": "work", "~/bin/work codex": "work",
		"env A=1 '/opt/a folder/claude2' --x": "claude2", "exec codex --no-daemon": "codex", "python3 /opt/boss --fast": "boss", "bash ~/bin/a.sh": "a.sh",
	} {
		assert.Equal(t, want, NameOf(line), line)
	}
}

func TestSettings_Beside(t *testing.T) {
	set := Settings{Claude: []string{"claude"}, SupervisorCommand: "work claude", Codex: "work codex", Agy: "bash /opt/agy.sh --fast"}
	for _, tt := range []struct {
		args []string
		want string
	}{
		{nil, ""},
		{[]string{"vim", "codex"}, ""},
		{[]string{"claude", "codex"}, ""},
		{[]string{"codex"}, "codex"},
		{[]string{"sh", "/opt/work", "other"}, "codex"},
		{[]string{"agy"}, "agy"},
		{[]string{"/bin/bash", "/opt/agy.sh"}, "agy"},
		{[]string{"/bin/bash", "/opt/other.sh"}, ""},
	} {
		assert.Equal(t, tt.want, set.Beside(tt.args), "%v", tt.args)
	}
	assert.Empty(t, Settings{}.Beside([]string{"vim"}))
}
