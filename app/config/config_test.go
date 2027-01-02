package config

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLoad_NeedsNoFolderAndWritesNothing(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "agterm-hub")
	c, err := Load(dir)
	require.NoError(t, err)
	s := c.Settings()
	assert.Equal(t, []string{"claude"}, s.Claude)
	assert.Equal(t, 10, s.AutopilotSeconds)
	assert.True(t, s.Summaries)
	assert.True(t, s.TerminalButton)
	assert.False(t, s.FilesButton)
	assert.False(t, s.SwitchTasks)
	assert.True(t, s.OpenNewTask)
	assert.Equal(t, []string{}, s.GithubRepos)
	assert.NoDirExists(t, dir)
}

func TestLoad_RefusesWhatItCannotUse(t *testing.T) {
	tests := []struct{ name, file, err string }{
		{"unknown name", "autopilot = 5", `there is no setting "autopilot"`},
		{"out of range", "autopilot-seconds = 0", "“Autopilot answers after” has to be a number from 3 to 600"},
		{"no number", "file-minutes = soon", "“Completed tasks move after” has to be a number"},
		{"no switch", "summaries = perhaps", "is either true or false"},
		{"a section", "[page]\nfile-minutes = 9", "take [page] out"},
		{"a backtick", "user-name = a`b", "cannot have a backtick"},
		{"no such choice", "judge = me", "“Judge for public repos” is one of claude, codex, agy, local, jev, rules"},
		{"an open quote", "claude = claude, claude-work='~/x", `“Claude Code commands”: no shell can start "claude-work='~/x"`},
		{"no program", "claude = FOO=1", "no shell can start"},
		{"a folder alone", "claude = =/srv/x", "no shell can start"},
		{"a repo by its address", "github-repos = owner/app, https://github.com/owner/site", `“GitHub repos”: "https://github.com/owner/site" is no owner/name`},
		{"a folder with no beginning", "hidden-folder = state/hidden", `“Share what you hide”: "state/hidden" does not begin with / or ~/`},
		{"a project folder with no beginning", "project-folders = ~/dev, work", `“More project folders”: "work" does not begin with / or ~/`},
		{"a repo with its host", "github-repos = github.com/owner/app", "is no owner/name"},
		{"a host by its address", "gitlab-hosts = https://git.example.com", `“GitLab servers”: "https://git.example.com" is no host such as git.example.com`},
		{"a repo above its owner", "github-repos = ../app", "is no owner/name"},
		{"a repo without a name", "github-repos = owner/..", "is no owner/name"},
		{"a host with a port", "gitea-hosts = git.example.com:3000", "is no host"},
		{"a host with a path", "gitea-hosts = git.example.com/owner", "Gitea servers"},
		{"a model at a stranger without https", "local-url = http://203.0.113.5:8000/v1", "no http address of this Mac or your own network"},
		{"a model at a name without https", "local-url = http://models.example.com/v1", "no http address of this Mac or your own network"},
		{"a model with a login in its address", "local-url = https://me:secret@models.example.com/v1", "is no https address"},
		{"a model with an open query", "local-url = http://127.0.0.1:8000/v1?", "is no https address"},
		{"a model at no port", "local-url = http://127.0.0.1:80000/v1", "is no https address"},
		{"a model without a protocol", "local-url = 127.0.0.1:8000/v1", "is no https address"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			require.NoError(t, os.WriteFile(filepath.Join(dir, File), []byte(tt.file), 0o600))
			_, err := Load(dir)
			require.ErrorContains(t, err, tt.err)
		})
	}
}

func TestReload_KeepsTheOldSettingsOnAnError(t *testing.T) {
	c, err := Load(t.TempDir())
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(c.Dir(), File), []byte("nonsense = 1"), 0o600))
	require.Error(t, c.Reload())
	assert.Equal(t, 10, c.Settings().AutopilotSeconds)
}

func TestLoad_TakesALineAsItStands(t *testing.T) {
	dir := t.TempDir()
	file := `codex = "/opt/my tools/codex"
agy = '/opt/it is/agy'
limits-command = printf a\
jev-key-file = ~/key
github-repos = owner/app.go, Owner/my-site
gitlab-hosts = gitlab.com, git.example.com
delivered-command = ` + "`say \"done\"`\n"
	require.NoError(t, os.WriteFile(filepath.Join(dir, File), []byte(file), 0o600))
	c, err := Load(dir)
	require.NoError(t, err)
	s := c.Settings()
	assert.Equal(t, `"/opt/my tools/codex"`, s.Codex)
	assert.Equal(t, `'/opt/it is/agy'`, s.Agy)
	assert.Equal(t, `printf a\`, s.LimitsCommand)
	assert.Equal(t, "~/key", s.JevKeyFile)
	assert.Equal(t, []string{"owner/app.go", "Owner/my-site"}, s.GithubRepos)
	assert.Equal(t, []string{"gitlab.com", "git.example.com"}, s.GitlabHosts)
	assert.Equal(t, `say "done"`, s.DeliveredCommand)
}

func TestSet_LeavesNoOtherLineOfTheSettingInForce(t *testing.T) {
	const comment = "# file-minutes = 5\n"
	for name, tt := range map[string]struct{ file, changed, reset string }{
		"a colon":        {"file-minutes: 10\njudge = rules\n", "file-minutes = 7\njudge = rules\n", "judge = rules\n"},
		"twice":          {"file-minutes = 9\n# mine\nfile-minutes = 10\njudge = rules\n", "# mine\nfile-minutes = 7\njudge = rules\n", "# mine\njudge = rules\n"},
		"in both ways":   {"file-minutes:9\nfile-minutes=10\n", "file-minutes = 7\n", ""},
		"a colon behind": {comment + "codex = file-minutes: x\nfile-minutes = 10", comment + "codex = file-minutes: x\nfile-minutes = 7", comment + "codex = file-minutes: x"},
	} {
		t.Run(name, func(t *testing.T) {
			for value, want := range map[*string]string{new("7"): tt.changed, nil: tt.reset} {
				dir := t.TempDir()
				require.NoError(t, os.WriteFile(filepath.Join(dir, File), []byte(tt.file), 0o600))
				c, err := Load(dir)
				require.NoError(t, err)
				assert.Equal(t, 10, c.Settings().FileMinutes)
				require.NoError(t, c.Set("file-minutes", value))
				data, err := os.ReadFile(filepath.Join(dir, File))
				require.NoError(t, err)
				assert.Equal(t, want, string(data))
				if value == nil {
					assert.Equal(t, 5, c.Settings().FileMinutes)
				} else {
					assert.Equal(t, 7, c.Settings().FileMinutes)
				}
			}
		})
	}
}

// regression: a reload that had read the file before a change put the old values back for good
func TestReload_NeverUndoesAChange(t *testing.T) {
	c, err := Load(t.TempDir())
	require.NoError(t, err)
	for i := range 300 {
		var reloads sync.WaitGroup
		for range 4 {
			reloads.Go(func() { assert.NoError(t, c.Reload()) })
		}
		want := 1 + i%2
		require.NoError(t, c.Set("file-minutes", new(strconv.Itoa(want))))
		reloads.Wait()
		require.Equal(t, want, c.Settings().FileMinutes, i)
	}
}

func TestTexts_OneWithoutPlaceholdersCannotDoWithoutWords(t *testing.T) {
	c, err := Load(t.TempDir())
	require.NoError(t, err)
	for _, name := range []string{"texts/summary-review.md", "texts/summary-command.md", "texts/judge-messages.md"} {
		builtin, err := c.Builtin(name)
		require.NoError(t, err)
		require.ErrorContains(t, c.SetText(name, new(" \n")), "has to say something")
		assert.NoFileExists(t, filepath.Join(c.Dir(), name))
		require.NoError(t, c.SetText(name, new("Say it.")))
		require.NoError(t, os.WriteFile(filepath.Join(c.Dir(), name), []byte("\n"), 0o600))
		got, err := c.Text(name)
		require.NoError(t, err)
		assert.Equal(t, builtin, got)
	}
}

func TestSet_ChangesOneLine(t *testing.T) {
	c, err := Load(t.TempDir())
	require.NoError(t, err)
	path := filepath.Join(c.Dir(), File)
	set := func(name, value string) {
		t.Helper()
		require.NoError(t, c.Set(name, &value))
	}

	set("claude", " claude,  work-claude=~/.claude-work ,")
	assert.Equal(t, []string{"claude", "work-claude=~/.claude-work"}, c.Settings().Claude)
	set("user-name", `O'Neil "O" \ Co; # one`)
	again, err := Load(c.Dir())
	require.NoError(t, err)
	assert.Equal(t, `O'Neil "O" \ Co; # one`, again.Settings().UserName)

	require.NoError(t, os.WriteFile(path, []byte("# mine\nfile-minutes = 7\n\n# end\n"), 0o600))
	require.NoError(t, c.Reload())
	set("file-minutes", "9")
	set("autopilot-seconds", "20")
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, "# mine\nfile-minutes = 9\n\n# end\nautopilot-seconds = 20\n", string(data))

	require.NoError(t, c.Set("file-minutes", nil))
	assert.Equal(t, 5, c.Settings().FileMinutes)
	bad := "0"
	require.Error(t, c.Set("autopilot-seconds", &bad))
	two := "a\nb"
	require.ErrorContains(t, c.Set("user-name", &two), "one line")
	assert.Equal(t, 20, c.Settings().AutopilotSeconds)
}

func TestSet_PutsAValueUnderItsExplanation(t *testing.T) {
	c, err := Load(t.TempDir())
	require.NoError(t, err)
	value := "codex"
	require.NoError(t, c.Set("judge", &value))
	data, err := os.ReadFile(filepath.Join(c.Dir(), File))
	require.NoError(t, err)
	assert.Contains(t, string(data), "# judge = claude\njudge = codex\n")
	for _, o := range c.Options() {
		assert.Equal(t, o.Name == "judge", o.Own, o.Name)
	}
}

func TestSet_KeepsALinkedFileALink(t *testing.T) {
	c, err := Load(t.TempDir())
	require.NoError(t, err)
	target := filepath.Join(t.TempDir(), "kept")
	require.NoError(t, os.WriteFile(target, nil, 0o600))
	link := filepath.Join(c.Dir(), File)
	require.NoError(t, os.Symlink(target, link))
	value := "9"
	require.NoError(t, c.Set("file-minutes", &value))
	info, err := os.Lstat(link)
	require.NoError(t, err)
	assert.NotZero(t, info.Mode()&os.ModeSymlink)
	data, err := os.ReadFile(target)
	require.NoError(t, err)
	assert.Equal(t, "file-minutes = 9\n", strings.TrimLeft(string(data), "\n"))
}

func TestTexts_TheUsersOwnComesFirst(t *testing.T) {
	c, err := Load(t.TempDir())
	require.NoError(t, err)
	texts := c.Texts()
	require.NotEmpty(t, texts)
	name := texts[0].Name
	builtin, err := c.Text(name)
	require.NoError(t, err)

	mine := "my own words"
	require.NoError(t, c.SetText(name, &mine))
	got, err := c.Text(name)
	require.NoError(t, err)
	assert.Equal(t, mine, got)
	assert.True(t, c.Texts()[0].Own)

	require.NoError(t, c.SetText(name, nil))
	require.NoError(t, c.SetText(name, nil))
	got, err = c.Text(name)
	require.NoError(t, err)
	assert.Equal(t, builtin, got)

	_, err = c.Text("../secret")
	require.Error(t, err)
	require.Error(t, c.SetText("../secret", &mine))
}

func TestExport_LeavesFilesThatAreThere(t *testing.T) {
	c, err := Load(t.TempDir())
	require.NoError(t, err)
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, File), []byte("file-minutes = 9"), 0o600))
	written, err := c.Export(dir)
	require.NoError(t, err)
	assert.Len(t, written, len(c.Texts()))
	exported, err := Load(dir)
	require.NoError(t, err)
	assert.Equal(t, 9, exported.Settings().FileMinutes)
}

func TestOptions_EachIsComplete(t *testing.T) {
	seen := map[string]bool{}
	for _, o := range options() {
		assert.NotEmpty(t, o.Name)
		assert.False(t, seen[o.Name], o.Name)
		seen[o.Name] = true
		assert.NotEmpty(t, o.Group, o.Name)
		assert.NotEmpty(t, o.Title, o.Name)
		assert.NotEmpty(t, o.About, o.Name)
		assert.True(t, o.Kind != "list" || o.Example != "", o.Name)
		_, err := o.clean(o.Example)
		assert.True(t, err == nil || o.Example == "", o.Name)
		cleaned, err := o.clean(o.Default)
		require.NoError(t, err, o.Name)
		assert.Equal(t, o.Default, cleaned, o.Name)
	}
}

func TestLoad_TakesAModelOfTheUser(t *testing.T) {
	for _, address := range []string{
		"http://127.0.0.1:8000/v1", "http://localhost:8000/v1", "http://[::1]:8000/v1", "http://10.0.0.5:8000/v1", "https://models.example.com/v1",
	} {
		dir := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(dir, File), []byte("local-url = "+address), 0o600))
		c, err := Load(dir)
		require.NoError(t, err)
		assert.Equal(t, address, c.Settings().LocalURL)
	}
}

func TestTexts_AreAllThereAreInTheOrderOfTheirPage(t *testing.T) {
	c, err := Load(t.TempDir())
	require.NoError(t, err)
	listed, rows := make([]string, 0, len(c.Texts())), make([]string, 0, len(c.Texts()))
	for _, text := range c.Texts() {
		listed, rows = append(listed, text.Name), append(rows, text.Group+" | "+text.Name+" | "+text.About)
	}
	built := []string{}
	require.NoError(t, fs.WalkDir(defaults, "defaults", func(path string, d fs.DirEntry, err error) error {
		if !d.IsDir() {
			built = append(built, strings.TrimPrefix(path, "defaults/"))
		}
		return err
	}))
	assert.ElementsMatch(t, built, listed)

	page, err := os.ReadFile("../../docs/texts.md")
	require.NoError(t, err)
	group, documented := "", []string{}
	for line := range strings.Lines(string(page)) {
		line = strings.TrimSpace(line)
		if title, ok := strings.CutPrefix(line, "## "); ok {
			group = title
		}
		if cells := strings.Split(line, "|"); len(cells) == 4 && strings.HasPrefix(cells[1], " `") && !strings.Contains(cells[1], "{{") {
			documented = append(documented, group+" | texts/"+strings.Trim(cells[1], " `")+" | "+strings.TrimSpace(cells[2]))
		}
	}
	assert.Equal(t, documented, rows)
}

func TestOptions_StandOnTheirPage(t *testing.T) {
	page, err := os.ReadFile("../../docs/settings.md")
	require.NoError(t, err)
	group, documented := "", []string{}
	for line := range strings.Lines(string(page)) {
		line = strings.TrimSpace(line)
		if title, ok := strings.CutPrefix(line, "### "); ok {
			group = title
		}
		if group != "" && strings.HasPrefix(line, "| `") {
			documented = append(documented, group+" "+line)
		}
	}
	rows := make([]string, 0, len(options()))
	for _, o := range options() {
		rows = append(rows, o.Group+" "+documentedRow(o))
		if o.Intro != "" {
			assert.Contains(t, string(page), "### "+o.Group+"\n\n"+o.Intro+"\n")
		}
	}
	assert.Equal(t, strings.Join(rows, "\n"), strings.Join(documented, "\n"))
}

func documentedRow(o Option) string {
	takes := map[string]string{"text": "text", "list": "list", "switch": "`true`, `false`"}[o.Kind]
	switch o.Kind {
	case "number":
		takes = strings.TrimSpace(fmt.Sprintf("%d to %d %s", o.Min, o.Max, o.Unit))
	case "choice":
		takes = "`" + strings.Join(o.Choices, "`, `") + "`"
	}
	builtin := ""
	if o.Default != "" {
		builtin = "`" + o.Default + "`"
	}
	return "| `" + o.Name + "` | " + takes + " | " + builtin + " | " + o.About + " |"
}
