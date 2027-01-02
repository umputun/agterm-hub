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
	if len(args) == 0 {
		return ""
	}
	name := filepath.Base(args[0])
	if !runner.MatchString(name) {
		return name
	}
	for i, arg := range args[1:] {
		switch {
		case arg == "-c" && i+2 < len(args):
			return NameOf(args[i+2])
		case !strings.HasPrefix(arg, "-"):
			return filepath.Base(arg)
		}
	}
	return name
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
