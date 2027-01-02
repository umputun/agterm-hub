package claude

import (
	"path/filepath"
	"slices"
	"strings"
)

const (
	accountPrefix  = "ANTHROPIC_" // variables of another login than that of an account
	configVariable = "CLAUDE_CONFIG_DIR"
)

// Caller is what the environment of a command says of the Claude that runs it: its conversation, and how it was started.
func Caller(env func(string) string) (conversation, entrypoint string) {
	return env("CLAUDE_CODE_SESSION_ID"), env("CLAUDE_CODE_ENTRYPOINT")
}

// SessionEnv are the variables that say in which session of Claude Code a process runs, and on which account.
func SessionEnv() []string {
	return []string{"CLAUDECODE", "CLAUDE_CODE_ENTRYPOINT", "CLAUDE_CODE_SESSION_ID", configVariable}
}

// LoginEnv is the environment for a program that has to run on the account of this config folder alone. It is env
// without the variables of another login. An agent other than Claude Code has no folder.
func LoginEnv(env []string, folder, home string) []string {
	res := slices.DeleteFunc(slices.Clone(env), func(one string) bool {
		return strings.HasPrefix(one, accountPrefix) || strings.HasPrefix(one, configVariable+"=")
	})
	// setting the variable, even to the folder it takes by itself, changes where Claude Code keeps its login
	if folder == "" || folder == filepath.Join(home, ".claude") {
		return res
	}
	return append(res, configVariable+"="+folder)
}
