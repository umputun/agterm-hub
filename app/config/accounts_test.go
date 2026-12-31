package config

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestSettings_Accounts(t *testing.T) {
	const usual = "/home/user/.claude"
	tests := []struct {
		entry string
		want  Account
	}{
		{"node /opt/work-claude=/some/folder", Account{"node /opt/work-claude", "node", "/some/folder"}},
		{"claude", Account{"claude", "claude", usual}},
		{"claude2=~/.claude2", Account{"claude2", "claude2", "/home/user/.claude2"}},
		{"claude2=~", Account{"claude2", "claude2", "/home/user"}},
		{"claude2 = /srv/claude2/", Account{"claude2", "claude2", "/srv/claude2"}},
		{"claude2= ~/.claude2", Account{"claude2", "claude2", "/home/user/.claude2"}},
		{"claude2 =~/.claude2", Account{"claude2", "claude2", "/home/user/.claude2"}},
		{"claude2=/srv/a=b", Account{"claude2", "claude2", "/srv/a=b"}},
		{`claude2="/srv/a folder/x"`, Account{"claude2", "claude2", "/srv/a folder/x"}},
		{`claude2=/srv/a\ folder/x`, Account{"claude2", "claude2", "/srv/a folder/x"}},
		{"/opt/bin/claude3 --effort=high = /srv/claude3", Account{"/opt/bin/claude3 --effort=high", "claude3", "/srv/claude3"}},
		{"claude --model=x", Account{"claude --model=x", "claude", usual}},
		{"claude --settings=/etc/s.json", Account{"claude --settings=/etc/s.json", "claude", usual}},
		{"claude --settings=~/s.json =~/.own", Account{"claude --settings=~/s.json", "claude", "/home/user/.own"}},
		{"claude --settings= /etc/s.json", Account{"claude --settings= /etc/s.json", "claude", usual}},
		{"claude --add-dir /srv/app", Account{"claude --add-dir /srv/app", "claude", usual}},
		{`claude --note 'x=/srv/app'`, Account{`claude --note 'x=/srv/app'`, "claude", usual}},
		{"FOO=1 claude2", Account{"FOO=1 claude2", "claude2", usual}},
		{"FOO=/srv/x claude2", Account{"FOO=/srv/x claude2", "claude2", usual}},
		{`FOO="a b" env BAR= exec claude2=~/.claude2`, Account{`FOO="a b" env BAR= exec claude2`, "claude2", "/home/user/.claude2"}},
		{"env -u FOO claude2=~/.claude2", Account{"env -u FOO claude2", "claude2", "/home/user/.claude2"}},
		{"'/home/a user/bin/claude'=~/.own", Account{"'/home/a user/bin/claude'", "claude", "/home/user/.own"}},
	}
	for _, tt := range tests {
		t.Run(tt.entry, func(t *testing.T) {
			assert.Equal(t, []Account{tt.want}, Settings{Claude: []string{tt.entry}}.Accounts("/home/user"))
		})
	}

	unreadable := Settings{Claude: []string{"claude 'x", `claude \`, "=/srv/x", "FOO=1", "claude2=claude2", " ", "claude"}}
	assert.Equal(t, []Account{{"claude", "claude", usual}}, unreadable.Accounts("/home/user"))
	assert.Equal(t, []Account{}, Settings{}.Accounts("/home/user"))
}

func TestCommand(t *testing.T) {
	for line, want := range map[string][]string{
		"env -u FOO -i A=1 claude -u x":         {"claude", "-u", "x"},
		"env --unset=FOO -uBAR -- claude":       {"claude"},
		"/usr/bin/env -P /opt/bin -C /x claude": {"claude"},
		"env -u FOO":                            nil,
		`exec /usr/bin/env 'A=1 2' '/opt/a b/claude' --x "it's \"\$y\" \z" ''`: {"/opt/a b/claude", "--x", `it's "$y" \z`, ""},
		`a\ b c"d"'e'`: {"a b", "cde"},
		"env A=1":      nil,
		`claude "x`:    nil,
		"":             nil,
	} {
		assert.Equal(t, want, Command(line), line)
	}
}

func TestLauncher_LeavesInteractiveFlagsOutOfQueue(t *testing.T) {
	for line, want := range map[string]string{
		"node /opt/npm/bin/npx-cli.js -y @openai/codex":               "",
		"uvx --from tools codex":                                      "",
		"./tools/codex":                                               "",
		"node tools/codex.js":                                         "",
		"custom-runner --from tools codex":                            "",
		"bun x @openai/codex -m model":                                "",
		"bun x":                                                       "",
		"bun run codex --no-daemon":                                   "",
		"mise exec -- codex -c a=b":                                   "mise exec -- codex",
		"nice codex --no-daemon":                                      "nice codex",
		"nice -n 5 npx @openai/codex --no-daemon":                     "",
		"custom-runner some-package --no-daemon":                      "",
		"npx @openai/codex --no-daemon":                               "",
		"bunx @openai/codex -m fast":                                  "",
		"env CODEX_HOME=/tmp/demo npx -y @openai/codex@latest -c a=b": "",
		"node '/opt/my tools/codex.js' -m model":                      "node '/opt/my tools/codex.js'",
		"npx":                                                         "",
		"npx --package x codex":                                       "",
		"node -e foo":                                                 "",
		"codex --no-daemon":                                           "codex",
		"codex -m model --sandbox workspace-write":                    "codex",
		"nice node codex.js":                                          "",
		"mise exec -- node codex.js":                                  "",
		"node codex.js":                                               "",
		"node ~/bin/codex.js":                                         "node ~/bin/codex.js",
		"npm exec codex":                                              "",
		"pnpm exec codex":                                             "",
		"yarn run codex":                                              "",
		"deno run codex":                                              "",
		"/opt/bin/codex":                                              "/opt/bin/codex",
		" ":                                                           "",
	} {
		assert.Equal(t, want, Launcher(line), line)
	}
}

func TestCodexHome(t *testing.T) {
	for line, want := range map[string]string{
		"codex -c x=y": "",
		"env CODEX_HOME='/work/other account' codex --no-daemon": "/work/other account",
		"CODEX_HOME=~/other node /opt/codex.js":                  "/home/user/other",
		"codex 'CODEX_HOME=/wrong'":                              "",
	} {
		assert.Equal(t, want, CodexHome(line, "/home/user"), line)
	}
}
