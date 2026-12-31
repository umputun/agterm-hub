package config

import (
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

var assigned = regexp.MustCompile(`^[A-Za-z_]\w*=`)

// envValues are the options of env that take the next word with them.
var envValues = map[string]int{"-u": 1, "--unset": 1, "-P": 1, "-C": 1, "--chdir": 1}

// Account is a command that starts Claude Code, with its config folder.
type Account struct {
	Line   string // the command with its arguments
	Name   string // first program of the command, also used by the limits command
	Folder string // absolute path of its config folder
}

// Accounts are the commands of the setting claude. home stands for ~ in their folders. A line that a shell could not
// read, or that starts nothing, is left out. A folder with a space in its path needs quotes.
func (s Settings) Accounts(home string) []Account {
	res := make([]Account, 0, len(s.Claude))
	for _, entry := range s.Claude {
		line, folder := takeFolder(strings.TrimSpace(entry))
		words := Command(line)
		if len(words) == 0 {
			continue
		}
		if folder == "~" || strings.HasPrefix(folder, "~/") {
			folder = filepath.Join(home, folder[1:])
		}
		res = append(res, Account{Line: line, Name: filepath.Base(words[0]), Folder: filepath.Clean(folder)})
	}
	return res
}

// Command is the program that a line for a shell starts and its arguments, without quotes and without what only
// prepares it: env, exec and VAR=value. It is nil for a line that starts nothing or has an open quote.
func Command(line string) []string {
	words := shellWords(line)
	for len(words) > 0 && preparing(words[0].text) {
		env := filepath.Base(words[0].text) == "env"
		words = words[1:]
		for env && len(words) > 0 && words[0].option() {
			words = words[min(len(words), 1+envValues[words[0].text]):]
		}
	}
	if len(words) == 0 {
		return nil
	}
	res := make([]string, 0, len(words))
	for _, w := range words {
		res = append(res, w.text)
	}
	return res
}

func preparing(word string) bool {
	base := filepath.Base(word)
	return word == "" || base == "env" || base == "exec" || assigned.MatchString(word)
}

// takeFolder takes COMMAND=FOLDER apart, with or without spaces around the sign. An option has an equals sign and a
// path too, so that of --settings=/x belongs to the command.
func takeFolder(entry string) (line, folder string) {
	const usual = "~/.claude"
	words := shellWords(entry)
	if len(words) == 0 {
		return entry, usual
	}
	last := words[len(words)-1]
	for i := len(last.equals) - 1; i >= 0 && !last.option(); i-- {
		if at := last.equals[i]; isFolder(last.text[at.text+1:]) {
			return strings.TrimSpace(entry[:at.line]), last.text[at.text+1:]
		}
	}
	if len(words) == 1 || !isFolder(last.text) {
		return entry, usual
	}
	before := words[len(words)-2]
	if n := len(before.equals); n > 0 && !before.option() && before.equals[n-1].text == len(before.text)-1 {
		return strings.TrimSpace(entry[:before.equals[n-1].line]), last.text
	}
	return entry, usual
}

func isFolder(text string) bool {
	return text == "~" || strings.HasPrefix(text, "~/") || strings.HasPrefix(text, "/")
}

// shellWord is one word of a line as a shell reads it.
type shellWord struct {
	start  int
	text   string // without its quotes
	equals []sign // its equals signs outside of quotes
}

// sign is where a character stands in the line and in the text of its word.
type sign struct{ line, text int }

func (w shellWord) option() bool { return strings.HasPrefix(w.text, "-") }

// shellWords are the words of a line, nil when a quote stays open or nothing follows its last backslash.
func shellWords(line string) []shellWord {
	var res []shellWord
	var word shellWord
	var text strings.Builder
	var quote byte
	inWord := false
	end := func() {
		if inWord {
			word.text = text.String()
			res = append(res, word)
		}
		word, inWord = shellWord{}, false
		text.Reset()
	}
	for i := 0; i < len(line); i++ {
		c := line[i]
		if quote == 0 && strings.IndexByte(" \t\r\n", c) >= 0 {
			end()
			continue
		}
		if !inWord {
			word.start = i
			inWord = true
		}
		switch {
		case c == quote:
			quote = 0
		case quote == 0 && (c == '\'' || c == '"'):
			quote = c
		case c == '\\' && quote != '\'':
			i++
			if i == len(line) {
				return nil
			}
			if quote == '"' && strings.IndexByte("\"\\$`", line[i]) < 0 {
				text.WriteByte(c)
			}
			text.WriteByte(line[i])
		default:
			if c == '=' && quote == 0 {
				word.equals = append(word.equals, sign{line: i, text: text.Len()})
			}
			text.WriteByte(c)
		}
	}
	if quote != 0 {
		return nil
	}
	end()
	return res
}

var interpreter = regexp.MustCompile(`(?i)^(python|node|lua|ruby|perl|php|luajit|pypy|tclsh)(?:\d+(?:\.\d+)*)?$`)

var shells = []string{"sh", "bash", "zsh", "dash", "ksh", "fish", "tcsh", "csh"}
var runners = []string{"bun", "npx", "bunx", "npm", "pnpm", "yarn", "deno"}

func runsScript(name string) bool {
	return interpreter.MatchString(name) || slices.Contains(shells, name) || slices.Contains([]string{"nodejs", "tsx", "ts-node"}, name)
}

// programIndex follows package launchers only to recognize a pane.
// A queue command may not use them.
func programIndex(args []string) int {
	if len(args) == 0 {
		return -1
	}
	i := 1
	head := filepath.Base(args[0])
	switch head {
	case "nice":
		if len(args) > 1 && args[1] == "-n" {
			i = 3
		}
		return nestedIndex(args, i)
	case "mise":
		if len(args) < 3 || args[1] != "exec" || args[2] != "--" {
			return -1
		}
		return nestedIndex(args, 3)
	}
	if slices.Contains(runners, head) {
		return runnerIndex(args, head)
	}
	if !runsScript(head) {
		return 0
	}
	i = scriptIndex(args, i)
	if i > 0 {
		script := strings.TrimSuffix(filepath.Base(args[i]), ".js")
		if slices.Contains(runners, script) {
			n := runnerIndex(args[i:], script)
			return i + max(n, 0)
		}
		if runsScript(script) {
			return i + max(programIndex(args[i:]), 0)
		}
	}
	return i
}

func runnerIndex(args []string, head string) int {
	i := 1
	switch head {
	case "bun":
		if len(args) > 1 && (args[1] == "x" || args[1] == "run") {
			i++
		}
	case "npx", "bunx":
		for i < len(args) && slices.Contains([]string{"-y", "--yes", "--no-install"}, args[i]) {
			i++
		}
	default:
		if len(args) < 2 || !slices.Contains([]string{"exec", "dlx", "run"}, args[1]) {
			return -1
		}
		i++
	}
	return scriptIndex(args, i)
}

func scriptIndex(args []string, i int) int {
	if i < len(args) && args[i] == "--" {
		i++
	}
	if i >= len(args) || args[i] == "" || strings.HasPrefix(args[i], "-") {
		return -1
	}
	return i
}

func nestedIndex(args []string, i int) int {
	if i >= len(args) || strings.HasPrefix(args[i], "-") {
		return -1
	}
	n := programIndex(args[i:])
	if n < 0 {
		return -1
	}
	return i + n
}

// Unwrap follows shell command lines that a pane reports before the program itself.
func Unwrap(args []string) []string {
	for len(args) > 2 && slices.Contains(shells, filepath.Base(args[0])) && strings.HasPrefix(args[1], "-") && strings.HasSuffix(args[1], "c") {
		args = Command(args[2])
	}
	return args
}

// scriptLauncher is the innermost launcher. A node process running tsx belongs to
// the tsx account, even when a node account starts a script of the same name.
func scriptLauncher(prefix []string) string {
	for _, word := range slices.Backward(prefix) {
		name := strings.TrimSuffix(filepath.Base(word), ".js")
		if runsScript(name) || slices.Contains(runners, name) {
			return name
		}
	}
	return filepath.Base(prefix[0])
}

// Runs matches the launcher and its script before a lookup by basename.
// A script and an unrelated executable can both be named claude.
func (a Account) Runs(args []string, home string) bool {
	args = Unwrap(args)
	words := Unwrap(Command(a.Line))
	i, j := programIndex(args), programIndex(words)
	if i <= 0 || j <= 0 {
		return false
	}
	if scriptLauncher(args[:i]) != scriptLauncher(words[:j]) {
		return false
	}
	script := words[j]
	for _, prefix := range []string{"~/", "$HOME/"} {
		if path, ok := strings.CutPrefix(script, prefix); ok {
			script = filepath.Join(home, path)
			break
		}
	}
	return args[i] == script
}

// Foreground identifies a program by its executable or the script its interpreter runs.
func Foreground(args []string) string {
	args = Unwrap(args)
	if len(args) == 0 {
		return ""
	}
	head := filepath.Base(args[0])
	i := programIndex(args)
	if i <= 0 {
		return head
	}
	name := filepath.Base(args[i])
	if name == "codex.js" || strings.HasPrefix(name, "codex@") {
		return "codex"
	}
	return name
}

// queueProgram never lets a package launcher resolve a different executable in a project.
func queueProgram(args []string, i int) bool {
	if i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") {
		return false
	}
	for _, word := range args[:i+1] {
		base := filepath.Base(word)
		if slices.Contains(runners, strings.TrimSuffix(base, ".js")) || strings.Contains(word, "/") && !isFolder(word) {
			return false
		}
		if runsScript(base) && !isFolder(args[i]) {
			return false
		}
	}
	name := filepath.Base(args[i])
	return name == "codex" || name == "codex.js" || i == 0 && len(args) == 1
}

// Launcher keeps the environment and the program of a shell line. Flags for the
// interactive terminal would make a separate queue command fail.
func Launcher(line string) string {
	args := Command(line)
	i := programIndex(args)
	if i < 0 || !queueProgram(args, i) {
		// an unrecognized wrapper could otherwise run "queue" as a program.
		return ""
	}
	if i+1 == len(args) {
		return line
	}
	all := shellWords(line)
	return strings.TrimSpace(line[:all[len(all)-len(args)+i+1].start])
}

// CodexHome is the folder set explicitly before the Codex program, if any.
func CodexHome(line, home string) string {
	all := shellWords(line)
	for i := len(all) - len(Command(line)) - 1; i >= 0; i-- {
		if dir, ok := strings.CutPrefix(all[i].text, "CODEX_HOME="); ok {
			if strings.HasPrefix(dir, "~/") {
				return filepath.Join(home, dir[2:])
			}
			if filepath.IsAbs(dir) {
				return dir
			}
		}
	}
	return ""
}
