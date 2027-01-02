package hooks

import "strings"

// Allowed is whether a shell command is exactly one call of the hub's own program, given as the words for the sessions
// name it. bash and zsh both have to read it so, whatever their options: anything a shell could expand, split or take for
// more than one command makes it another one.
func Allowed(command, program string) bool {
	words, ok := split(command)
	return ok && program != "" && words[0] == program
}

// split reads a command of plain words. Outside quotes only signs count that mean nothing to a shell, and \' for an
// apostrophe between two quoted parts. In double quotes nothing may expand. It is false for any other command, and else
// has at least one word.
func split(command string) (words []string, ok bool) {
	command = strings.Trim(command, " \t\n")
	if command == "" || strings.ContainsRune(command, 0) {
		return nil, false
	}
	var word strings.Builder
	in := false     // a word has begun, which can be empty in quotes
	quoted := false // a part of it is in quotes
	for i := 0; i < len(command); i++ {
		c := command[i]
		switch {
		case c == ' ' || c == '\t':
			if in {
				words = append(words, word.String())
			}
			word.Reset()
			in, quoted = false, false
			continue
		case c == '\'':
			n := strings.IndexByte(command[i+1:], '\'')
			if n < 0 {
				return nil, false
			}
			word.WriteString(command[i+1 : i+1+n])
			i += n + 1
			// zsh can read '' inside single quotes as an apostrophe
			if strings.HasPrefix(command[i+1:], "'") {
				return nil, false
			}
			quoted = true
		case c == '"':
			text, n, closed := double(command[i+1:])
			if !closed {
				return nil, false
			}
			word.WriteString(text)
			i += n
			quoted = true
		case c == '\\' && strings.HasPrefix(command[i+1:], "'"):
			word.WriteByte('\'')
			i++
			quoted = true
		case plain(c) || c == '=' && !quoted && takesValue(word.String()):
			word.WriteByte(c)
		default:
			return nil, false
		}
		in = true
	}
	if in {
		words = append(words, word.String())
	}
	return words, true
}

// takesValue is whether a = after the start of a word can only be that of a flag. In any other place it can set a variable,
// or have zsh put the path of a command there.
func takesValue(word string) bool {
	return strings.HasPrefix(word, "-") && !strings.Contains(word, "=")
}

func plain(c byte) bool {
	return 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9' || strings.IndexByte("_-./:,@%+", c) >= 0
}

// double reads the text in double quotes up to its end, and how many bytes that took. It is not closed when something in
// it can expand, also the ! of a shell with a history.
func double(text string) (res string, n int, closed bool) {
	var out strings.Builder
	for i := 0; i < len(text); i++ {
		switch c := text[i]; c {
		case '"':
			return out.String(), i + 1, true
		case '$', '`', '!':
			return "", 0, false
		case '\\':
			if i+1 == len(text) || strings.IndexByte("$`!", text[i+1]) >= 0 {
				return "", 0, false
			}
			i++
			switch text[i] {
			case '\n':
			case '"', '\\':
				out.WriteByte(text[i])
			default:
				out.WriteString(text[i-1 : i+1])
			}
		default:
			out.WriteByte(c)
		}
	}
	return "", 0, false
}
