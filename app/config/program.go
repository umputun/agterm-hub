package config

import (
	"path/filepath"
	"regexp"
	"strings"
)

// runner is a shell or the interpreter of a language, such as zsh, node or python3.12. Such a program is known by the script
// it runs. On macOS the process of python3 is called Python.
var runner = regexp.MustCompile(`^((ba|z|da|k|fi|c|tc)?sh|nu|elvish|pwsh|node|nodejs|bun|(?i:python|pypy|perl|ruby|php|lua|tclsh)[\d.]*|expect)$`)

// Program is the name of what runs with these arguments, which for a shell or a runtime is its script, and "" for
// nothing. No other argument counts, since a prompt or a path can name an agent too.
func Program(args []string) string {
	words := Started(args)
	if len(words) == 0 {
		return ""
	}
	return filepath.Base(words[0])
}

// Started is that program with its own arguments, without the shell or the runtime before it.
func Started(args []string) []string {
	if len(args) == 0 || !runner.MatchString(filepath.Base(args[0])) {
		return args
	}
	for i := 1; i < len(args); i++ {
		switch {
		case args[i] == "-c" && i+1 < len(args):
			return Started(Command(args[i+1]))
		case !strings.HasPrefix(args[i], "-"):
			return args[i:]
		}
	}
	return args
}

// NameOf is the name of what a command line starts, by the same rule.
func NameOf(line string) string { return Program(Command(line)) }

// Beside is the second agent that runs with these arguments, by the name codex or agy, and "" when none does.
func (s Settings) Beside(args []string) string {
	switch Program(args) {
	case "":
		return ""
	case "codex", NameOf(s.Codex):
		return "codex"
	case "agy", NameOf(s.Agy):
		return "agy"
	}
	return ""
}
