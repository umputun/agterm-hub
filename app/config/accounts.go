package config

import (
	"path/filepath"
	"regexp"
	"strings"
)

// assigned is a variable set before a command, as NAME=value.
var assigned = regexp.MustCompile(`^[A-Za-z_]\w*=`)

// envValues are the options of env that take the next word with them.
var envValues = map[string]int{"-u": 1, "--unset": 1, "-P": 1, "-C": 1, "--chdir": 1}

// Account is a command that starts Claude Code, with its config folder.
type Account struct {
	Line   string // the command with its arguments
	Name   string // base name of its program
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
