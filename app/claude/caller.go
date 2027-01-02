package claude

// Caller is what the environment of a command says of the Claude that runs it: its conversation, and how it was started.
func Caller(env func(string) string) (conversation, entrypoint string) {
	return env("CLAUDE_CODE_SESSION_ID"), env("CLAUDE_CODE_ENTRYPOINT")
}

// SessionEnv are the variables that say in which session of Claude Code a process runs, and on which account.
func SessionEnv() []string {
	return []string{"CLAUDECODE", "CLAUDE_CODE_ENTRYPOINT", "CLAUDE_CODE_SESSION_ID", "CLAUDE_CONFIG_DIR"}
}
