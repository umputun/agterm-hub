package setup

import (
	"bytes"
	_ "embed" // for the text of the skill
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"text/template"

	"github.com/umputun/agterm-hub/app/words"
)

// name is that of the skill and of the command in agterm's palette.
const name = "agterm-hub"

const skillFile = "SKILL.md"

const editedWhy = "It is not as setup wrote it, so it stays as it is. Delete it and run setup again for the one of this program."

//go:embed files/SKILL.md
var skillText string

var skillTemplate = template.Must(template.New(skillFile).Parse(skillText))

// skillMarker tells the hub's own skill from one of the user with the same name.
const skillMarker = "<!-- written by agterm-hub setup -->"

// reader is an agent that reads skills from a folder.
type reader struct {
	name string
	home string // there once the agent was started
}

func (a reader) skill() string { return filepath.Join(a.home, "skills", name, skillFile) }

func (s *Setup) readers() []reader {
	return []reader{
		{name: "Codex", home: filepath.Join(s.Home, ".codex")},
		{name: "Antigravity", home: filepath.Join(s.Home, ".gemini", "config")},
	}
}

// foreign says why the skill at a path is not the hub's to change, "" when it is or when none is there.
func foreign(path string) string {
	info, err := os.Lstat(path)
	if err != nil {
		if folder, e := os.Lstat(filepath.Dir(path)); e == nil && !folder.IsDir() {
			return "Something else is in the place of its folder."
		}
		return ""
	}
	if !info.Mode().IsRegular() {
		return "What is there is no plain file, so it is not the hub’s."
	}
	data, err := os.ReadFile(path) //nolint:gosec // a path of the hub's own skill
	if err != nil {
		return "The skill there cannot be read."
	}
	if !strings.Contains(string(data), skillMarker) {
		return "Another skill with this name is there."
	}
	return ""
}

// skill is the text of the skill, whose commands name the agent that reads it unless that is the usual one. It is "" for
// one that the hub knows by nothing else, since it would refuse the name.
func (s *Setup) skill(agent string) (string, error) {
	var buf bytes.Buffer
	if err := skillTemplate.Execute(&buf, struct{ Hub string }{words.Command(Quote(s.Program), agent)}); err != nil {
		return "", fmt.Errorf("fill %s: %w", skillFile, err)
	}
	return buf.String(), nil
}
