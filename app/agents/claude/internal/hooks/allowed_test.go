package hooks

import (
	"os/exec"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAllowed(t *testing.T) {
	const hub = program
	tests := []struct {
		name, command string
		want          bool
	}{
		{"a report", hub + ` stage reviewing 'all of it works' --left 10`, true},
		{"with an equals sign", hub + ` stage reviewing 'x' --left=10`, true},
		{"alone", hub, true},
		{"spaces around", "  " + hub + "\ttasks  \n", true},
		{"the program in quotes", `'` + hub + `' tasks`, true},
		{"the program partly in quotes", `/opt/"hub"/bin/agterm-hub tasks`, true},
		{"operators in single quotes", hub + ` finish 'a; b && c | d > e $(f) $g ` + "`h`" + ` # i * ? {j,k} ~ ! \ "l"'`, true},
		{"lines in single quotes", hub + " finish 'a\nrm -rf x\nb'", true},
		{"operators in double quotes", hub + ` finish "a; b && c | d 'e' # * ~"`, true},
		{"an escaped quote in double quotes", hub + ` finish "say \"yes\" \\"`, true},
		{"an apostrophe between quotes", hub + ` finish 'don'\''t'`, true},
		{"a comma, a path and a link", hub + ` task 5 a,b /x/y.md https://example.com:80/a_b%20c+d@e`, true},
		{"an empty argument", hub + ` finish ''`, true},
		{"letters of any script in quotes", hub + ` finish 'it’s ü'`, true},

		{"nothing", "", false},
		{"only spaces", " \n ", false},
		{"empty quotes", "''", false},
		{"another program", "date", false},
		{"another one of its name", "/tmp/agterm-hub tasks", false},
		{"its name alone", "agterm-hub tasks", false},
		{"a longer name", hub + "x tasks", false},
		{"the same by another path", "/opt/hub/../hub/bin/agterm-hub tasks", false},
		{"as an argument", "sh " + hub + " tasks", false},
		{"in one word", `'` + hub + ` tasks'`, false},
		{"a variable set in front", "PATH=/tmp " + hub + " tasks", false},
		{"a variable set with quotes", "A='b' " + hub, false},
		{"a second command", hub + " tasks; date", false},
		{"and", hub + " tasks && date", false},
		{"in the background", hub + " tasks &", false},
		{"a pipe", hub + " tasks | sh", false},
		{"a file to write", hub + " tasks > x", false},
		{"a file to write after a word", hub + " tasks>x", false},
		{"a descriptor", hub + " tasks 2>&1", false},
		{"a file to read", hub + " tasks < x", false},
		{"a here document", hub + " tasks <<'E'\nx\nE", false},
		{"a second line", hub + " tasks\ndate", false},
		{"a second line after a quote", hub + " finish 'a'\ndate", false},
		{"a carriage return", hub + " tasks\rdate", false},
		{"a line that goes on", hub + " tasks \\\n date", false},
		{"a comment", hub + " tasks # it's", false},
		{"a comment that hides a quote", hub + " tasks #'\ndate #'", false},
		{"a variable", hub + " finish $HOME", false},
		{"a variable in double quotes", hub + ` finish "$HOME"`, false},
		{"an escaped dollar in double quotes", hub + ` finish "\$(date)"`, false},
		{"two backslashes before a dollar", hub + ` finish "\\$(date)"`, false},
		{"a command in double quotes", hub + ` finish "$(date)"`, false},
		{"backticks", hub + " finish `date`", false},
		{"backticks in double quotes", hub + " finish \"`date`\"", false},
		{"the history in double quotes", hub + ` finish "!x"`, false},
		{"the history", hub + ` finish !x`, false},
		{"quotes of bash", hub + ` finish $'a\'; date #'`, false},
		{"translated quotes", hub + ` finish $"a"`, false},
		{"an open single quote", hub + ` finish 'a`, false},
		{"an open double quote", hub + ` finish "a`, false},
		{"a double quote closed by an escaped one", hub + ` finish "a\"`, false},
		{"a double quote that ends in a backslash", hub + ` finish "a\`, false},
		{"an escaped quote that opens nothing", hub + ` finish \'; date \'`, false},
		{"an escaped quote that closes nothing", hub + ` finish 'a\'; date; 'b'`, false},
		{"a backslash", hub + ` finish \a`, false},
		{"a backslash at the end", hub + ` finish \`, false},
		{"braces", hub + " finish {a,b}", false},
		{"a star", hub + " finish *", false},
		{"a question mark", hub + " finish a?", false},
		{"a set of letters", hub + " finish [ab]", false},
		{"a code of a glob", hub + " finish x(e:date:)", false},
		{"a home folder", hub + " finish ~/x", false},
		{"a home folder after an equals sign", hub + " finish --a=~/x", false},
		{"the path of a program in zsh", hub + " finish =date", false},
		{"the path of a program after an empty quote", hub + " finish ''=ls", false},
		{"the path of a program after an empty double quote", hub + ` finish ""=ls`, false},
		{"the path of a program as a value", hub + " finish --a==ls", false},
		{"the path of a program after a colon in a value", hub + " finish --a=:=ls", false},
		{"the path of a program after quotes in a value", hub + " finish --a=''=ls", false},
		{"the path of a program after a quoted sign", hub + " finish '--a'=ls", false},
		{"a variable set behind the command", hub + " stage PATH=/tmp", false},
		{"the value of a flag", hub + " stage --left=5 --a='b=c'", true},
		{"two quotes that one option reads as an apostrophe", hub + " finish 'a''b'", false},
		{"the program with such quotes", `'/opt/hub/bin/agterm''-hub' stage`, false},
		{"only quotes", hub + " finish '" + "''" + "'", false},
		{"a process", hub + " finish <(date)", false},
		{"a negation", "! " + hub + " tasks", false},
		{"a group", "(" + hub + " tasks)", false},
		{"a substitution of a pattern", hub + " a^b", false},
		{"a zero byte", hub + " finish 'a\x00'", false},
		{"a space of another kind", hub + " finish a\u00a0b", false},
		{"a control character", hub + " finish a\x1bb", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) { assert.Equal(t, tt.want, Allowed(tt.command, hub)) })
	}
	assert.False(t, Allowed("''", ""), "a program that is not known is none")
	assert.True(t, Allowed(`'/a b/it'\''s hub' tasks`, "/a b/it's hub"))
	assert.False(t, Allowed(`~/hub tasks`, "~/hub"))
}

func TestAllowed_TheShellsReadTheSameWords(t *testing.T) {
	commands := []string{
		`printf a 'b c' "d e" --f=g`,
		`printf 'don'\''t' '' "" "a\"b" "a\\b" "a\nb" "a\'b"`,
		"printf 'a\nb; c' \"x\ny\"",
		"printf \"a\\\nb\" 'c'\"d\"e",
		`printf '$(x) !y' "a ' b" 'a " b' '\' "~ * {a,b} #"`,
		`printf a,b /x/y.md http://e.com:80/a_b%20c+d@e --x=y --z='a=b' '=ls' ""a''b`,
	}
	for _, shell := range []string{"bash", "zsh", "sh"} {
		path, err := exec.LookPath(shell)
		if err != nil {
			t.Logf("no %s here", shell)
			continue
		}
		for _, command := range commands {
			want, ok := split(command)
			require.True(t, ok, command)
			arguments := strings.TrimPrefix(command, "printf ")
			out, err := exec.CommandContext(t.Context(), path, "-c", `printf '%s\0' `+arguments).Output() //nolint:gosec // the commands of this test
			require.NoError(t, err)
			assert.Equal(t, strings.Join(want[1:], "\x00")+"\x00", string(out), "%s: %s", shell, command)
		}
	}
}

func FuzzAllowed(f *testing.F) {
	f.Add(`stage 'a' "b" c`)
	f.Add("x\n'")
	f.Fuzz(func(t *testing.T, rest string) {
		words, ok := split(program + " " + rest)
		if !ok {
			return
		}
		require.Equal(t, program, words[0])
		// all that is left of an allowed command without its quoted parts has no meaning to a shell
		assert.NotContains(t, rest, "\x00")
		var again strings.Builder
		for _, w := range words {
			again.WriteString("'" + strings.ReplaceAll(w, "'", `'\''`) + "' ")
		}
		same, ok := split(again.String())
		require.True(t, ok)
		assert.Equal(t, words, same)
	})
}
