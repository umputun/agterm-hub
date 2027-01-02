package screen

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestCommand_AtAGlance(t *testing.T) {
	assert.True(t, Command{Text: strings.Repeat("a\n", 7) + "a"}.atAGlance())
	assert.False(t, Command{Text: strings.Repeat("a\n", 8) + "a"}.atAGlance())
	assert.True(t, Command{Text: strings.Repeat("é", 8*rowChars)}.atAGlance())
	assert.False(t, Command{Text: strings.Repeat("é", 8*rowChars+1)}.atAGlance())
}

func TestWholeOf(t *testing.T) {
	const end = "E\npython3 look.py"
	script := "cd a\n" + strings.Repeat("echo\n", 12) + end
	wide := "echo " + strings.Repeat("x", 590) + "\n" + end
	words := strings.Repeat("echo "+strings.Repeat("x", 92)+"\n", 10) + end
	nbsp := strings.ReplaceAll(script, "python3 ", "python3\u00a0")
	for _, tt := range []struct {
		name     string
		commands []string
		shown    string
		hidden   int
		want     string
	}{
		{"its end", []string{script}, end, 18, script},
		{"another one", []string{strings.Repeat("ls\n", 20)}, end, 18, ""},
		{"an agent asks beside it", []string{"make test", script}, end, 18, script},
		{"two with one end", []string{script, strings.Replace(script, "cd a", "cd b", 1)}, end, 18, ""},
		{"an earlier and shorter one", []string{script}, end, 42, ""},
		{"an earlier and longer one", []string{script}, end, 9, ""},
		{"only its head is hidden", []string{end}, end, 5, end},
		{"a longer one waits behind that", []string{end, "cd staging\n" + end}, end, 5, ""},
		{"one that waits has another size", []string{script, "cd staging\n" + end}, end, 18, ""},
		{"a space of another kind", []string{nbsp}, end, 18, nbsp},
		{"no room for the head", []string{script}, end, 15, ""},
		{"a row that wraps", []string{wide}, end, 11, wide},
		{"words that wrap", []string{words}, end, 25, words},
		{"an end that wraps", []string{script}, "E\npyth\non3\n look.py", 18, script},
		{"nothing on the screen", []string{script}, "", 18, ""},
		{"a tab", []string{script + "\t# x"}, end + "   # x", 18, script + "\t# x"},
		{"another space", []string{script + " / tmp"}, end + " /tmp", 18, ""},
		{"two lines as one", []string{script + "\necho\nls"}, end + "\necho ls", 18, ""},
		{"none reported", nil, end, 18, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var commands []Command
			for _, text := range tt.commands {
				commands = append(commands, Command{ID: text, Text: text, Folder: "/home/user"})
			}
			var got, want []string
			for _, c := range wholeOf(commands, tt.shown, tt.hidden, 100) {
				got = append(got, c.Text)
			}
			if tt.want != "" {
				want = []string{tt.want}
			}
			assert.Equal(t, want, got)
		})
	}
	assert.Empty(t, wholeOf([]Command{{Text: script}}, end, 18, barColumns), "a pane with no width")
	assert.Empty(t, wholeOf([]Command{{Text: script, Folder: "/a"}, {Text: script, Folder: "/b"}}, end, 18, 100))
	got := wholeOf([]Command{{ID: "new", Text: script, At: 2}, {ID: "old", Text: script, At: 1}}, end, 18, 100)
	assert.Equal(t, "old", got[0].ID)
}
