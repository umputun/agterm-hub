package transcript

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/agents"
)

func listing(initial bool, content string, names ...string) fields {
	return rowAt(1, "attachment", fields{"attachment": fields{"type": "skill_listing", "content": content, "names": names, "isInitial": initial}})
}

func TestSkills_AreThoseOfTheListings(t *testing.T) {
	path := filepath.Join(t.TempDir(), "projects", "p", "C.jsonl")
	writeTo(t, path, jsonl(t, listing(true, "- gone: before", "gone"), userAt(2, `about "skill_listing"`),
		listing(true, "- review: Reviews a branch: all of it\n- tools:run (user): Runs\n- typed: Never call it yourself: only a line that the user types starts it.",
			"review", "tools:run", "typed"),
		listing(false, "- app: Shows the app", "app"))+`{"attachment":{"type":"skill_listing","na`)
	got, err := Skills(path)
	require.NoError(t, err)
	assert.Equal(t, []agents.Skill{{Name: "app", About: "Shows the app"}, {Name: "review", About: "Reviews a branch: all of it"}, {Name: "tools:run", About: "Runs"}}, got)
}

func TestSkills_ListedByNameAloneIsDescribedByItsFile(t *testing.T) {
	config := t.TempDir()
	path := filepath.Join(config, "projects", "p", "C.jsonl")
	for name, text := range map[string]string{"skills/plain/SKILL.md": "description: Plain: one", "skills/quoted/SKILL.md": "description: 'Quoted'",
		"skills/folded/SKILL.md": "description: >-\n  Folded\n  more", "commands/tools/run.md": "description: Runs", "skills/none/SKILL.md": "name: none",
		"SKILL.md": "description: Outside"} {
		writeTo(t, filepath.Join(config, name), "---\n"+text+"\n---\n")
	}
	writeTo(t, path, jsonl(t, listing(true, "- plain\n- quoted", "plain", "quoted", "folded", "tools:run", "none", "gone", "..")))
	got, err := Skills(path)
	require.NoError(t, err)
	about := map[string]string{}
	for _, s := range got {
		about[s.Name] = s.About
	}
	assert.Equal(t, map[string]string{"plain": "Plain: one", "quoted": "Quoted", "folded": "Folded", "tools:run": "Runs", "none": "", "gone": "", "..": ""}, about)
}

func TestSkills_NoLogHasNone(t *testing.T) {
	got, err := Skills(filepath.Join(t.TempDir(), "none.jsonl"))
	require.NoError(t, err)
	assert.Equal(t, []agents.Skill{}, got)
	_, err = Skills(t.TempDir())
	assert.Error(t, err)
}

func TestSkillsBefore(t *testing.T) {
	dir := t.TempDir()
	for i, name := range []string{"oldest", "older", "silent"} {
		row := listing(true, "- "+name+": x", name)
		if name == "silent" {
			row = userAt(0, "go")
		}
		path := filepath.Join(dir, name+".jsonl")
		writeTo(t, path, jsonl(t, row))
		require.NoError(t, os.Chtimes(path, time.Time{}, time.Unix(int64(i+1), 0)))
	}
	require.NoError(t, os.Symlink(filepath.Join(dir, "deleted"), filepath.Join(dir, "gone.jsonl")))
	got, err := SkillsBefore(filepath.Join(dir, "own.jsonl"))
	require.NoError(t, err)
	assert.Equal(t, []agents.Skill{{Name: "older", About: "x"}}, got)

	got, err = SkillsBefore(filepath.Join(dir, "none", "own.jsonl"))
	require.NoError(t, err)
	assert.Equal(t, []agents.Skill{}, got)
}
