package setup

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/agterm"
	"github.com/umputun/agterm-hub/app/config"
	"github.com/umputun/agterm-hub/app/setup/mocks"
)

const starterKeymap = "# keymap\nmap cmd+l toggle_split # mine\n"

type robot struct {
	*Kit
	has    bool // the command ran
	failed error
}

func (b *robot) path() string { return filepath.Join(b.Folder, "robot", "robot.json") }
func (b *robot) text() string { return "for " + b.Program }
func (b *robot) ready() bool  { return b.has && b.Find("robot") != "" }

func (b *robot) change(kind Kind, args ...string) Change {
	return Change{Kind: kind, Path: b.path(), Command: Command{Program: b.Find("robot"), Args: args}, About: "The robot."}
}

func (b *robot) check(context.Context) ([]Check, error) {
	if b.Find("robot") == "" {
		return []Check{fail("Robot", "not found", "Build a robot.")}, b.failed
	}
	res := ok("Robot", "installed")
	if !b.has {
		file := b.change(Write)
		file.Text = b.text()
		b.Wrote(file.Path, file.Text)
		res = fail("Robot", "not installed", "Trust the robot.").With(file, b.change(Start, "add"))
	}
	return []Check{res}, b.failed
}

func (b *robot) old() bool {
	data, err := os.ReadFile(b.path())
	return err == nil && string(data) != b.text()
}

func (b *robot) renewal(context.Context) ([]Change, error) {
	if !b.old() || b.Changed(b.path(), b.text()) {
		return nil, b.failed
	}
	b.Wrote(b.path(), b.text())
	file := b.change(Write)
	file.Text = b.text()
	return []Change{file}, b.failed
}

func (b *robot) outdated(context.Context) (bool, error) {
	return b.old() && !b.Changed(b.path(), b.text()), nil
}

func (b *robot) edited() []Change {
	if !b.Changed(b.path(), b.text()) {
		return nil
	}
	file := b.change(Leave)
	file.Text = b.text()
	return []Change{file}
}

func (b *robot) removal(context.Context) Removal {
	res := Removal{Cut: b.Find("robot") == ""}
	if b.has && !res.Cut {
		res.Changes = []Change{b.change(Start, "drop")}
	}
	if folder := filepath.Dir(b.path()); isThere(folder) {
		res.Last = []Change{{Kind: Delete, Path: folder, About: "The robot.", Always: true}}
	}
	return res
}

func (b *robot) agent(k *Kit) Agent {
	b.Kit = k
	return &AgentMock{ReadyFunc: b.ready, CheckFunc: b.check, RenewalFunc: b.renewal, OutdatedFunc: b.outdated, EditedFunc: b.edited, RemovalFunc: b.removal}
}

// desk is a Mac with the programs setup calls, all of it in a folder of the test.
type desk struct {
	*Setup
	t        *testing.T
	runner   *mocks.RunnerMock
	robot    *robot
	keys     map[string]any
	programs []string
	settings config.Settings
	conf     string
	agterm   string
	now      time.Time
	failing  string
	ran      []string

	restoring agterm.Restoring
	modeless  error
}

func newDesk(t *testing.T) *desk {
	t.Helper()
	root := t.TempDir()
	d := &desk{t: t, robot: &robot{}, programs: []string{"robot", "agtermctl"},
		settings: config.Settings{WorkerAgent: "robot", SupervisorAgent: "robot"}, conf: filepath.Join(root, "conf"), agterm: "0.50.0",
		restoring: agterm.Restoring{Active: agterm.Live, Configured: agterm.Live}, now: time.Unix(1_000_000, 0), keys: map[string]any{}}
	d.runner = &mocks.RunnerMock{RunFunc: d.fake}
	app := &mocks.AgtermMock{VersionFunc: func(context.Context) (string, error) {
		if d.agterm == "" {
			return "", errors.New("connection refused")
		}
		return d.agterm, nil
	}, RestoringFunc: func(context.Context) (agterm.Restoring, error) { return d.restoring, d.modeless }}
	d.Setup = New(Params{Folder: filepath.Join(root, "state"), Home: filepath.Join(root, "home"),
		Program: filepath.Join(root, "bin", "agterm-hub"), Runner: d.runner, Agterm: app, Socket: "/tmp/agterm.sock",
		Settings: func() config.Settings { return d.settings },
		Agents:   map[string]NewAgent{"robot": d.robot.agent},
		Now:      func() time.Time { return d.now },
		Apps:     filepath.Join(root, "apps"),
		Serving:  func(context.Context, string) bool { return true },
		Look: func(program string) (string, error) {
			if slices.Contains(d.programs, program) {
				return "/bin/" + program, nil
			}
			return "", errors.New("not found")
		}})
	require.NoError(t, os.MkdirAll(d.Home, 0o750))
	require.NoError(t, os.MkdirAll(d.conf, 0o750))
	d.put(filepath.Join(d.conf, keymapFile), starterKeymap)
	return d
}

func (d *desk) put(path, text string) {
	d.t.Helper()
	require.NoError(d.t, os.MkdirAll(filepath.Dir(path), 0o750))
	require.NoError(d.t, os.WriteFile(path, []byte(text), 0o600))
}

func (d *desk) text(path string) string {
	d.t.Helper()
	data, err := os.ReadFile(path)
	require.NoError(d.t, err)
	return string(data)
}

func (d *desk) reply(v any) ([]byte, error) {
	data, err := json.Marshal(v)
	require.NoError(d.t, err)
	return data, nil
}

func (d *desk) fake(_ context.Context, _ []string, program string, args []string) ([]byte, error) {
	line := strings.Join(args, " ")
	if d.failing != "" && strings.Contains(line, d.failing) {
		return nil, errors.New("it broke")
	}
	if filepath.Base(program) == "agtermctl" {
		return d.control(strings.TrimSuffix(line, " --socket /tmp/agterm.sock"))
	}
	d.ran = append(d.ran, filepath.Base(program)+" "+line)
	d.robot.has = line == "add"
	return nil, nil
}

func (d *desk) control(line string) ([]byte, error) {
	switch line {
	case "keymap list --json":
		file, _ := readLines(filepath.Join(d.conf, keymapFile))
		commands := []map[string]any{{"name": "Lazygit", "shortcut": "ctrl+a>g|cmd+shift+y"}}
		if own, there := file.own(); there && !strings.HasPrefix(own, "#") {
			commands = append(commands, map[string]any{"name": name, "shortcut": keyOf(own)})
		}
		if extra, ok := d.keys["commands"]; ok {
			commands = extra.([]map[string]any)
		}
		return d.reply(map[string]any{"ok": true, "result": map[string]any{"keymap": map[string]any{
			"path": filepath.Join(d.conf, keymapFile), "commands": commands,
			"actions": []map[string]any{{"action": "new_session", "chord": "cmd+n"},
				{"action": "toggle_split", "chord": "cmd+l", "alternates": []string{"ctrl+space>s"}}, {"action": "swap"}},
			"menu": []map[string]any{{"title": "Hide agterm", "chord": "cmd+h"}},
		}}})
	case "hooks list --json":
		return d.reply(map[string]any{"ok": true, "result": map[string]any{"hooks": map[string]any{"path": filepath.Join(d.conf, hooksFile)}}})
	case "keymap reload", "hooks reload":
		d.ran = append(d.ran, line)
		return nil, nil
	}
	d.t.Fatalf("unexpected command of agtermctl: %s", line)
	return nil, nil
}

func (d *desk) Plan(ctx context.Context) ([]Change, error) {
	_, plan, err := d.Inspect(ctx)
	return plan, err
}

func (d *desk) install() {
	d.t.Helper()
	plan, err := d.Plan(d.t.Context())
	require.NoError(d.t, err)
	require.NoError(d.t, d.Apply(d.t.Context(), plan))
}

// ages gives a file of the hub a text that an older program wrote.
func (d *desk) ages(path string) {
	d.t.Helper()
	d.put(path, "old "+skillMarker)
	r := d.receipt()
	r.Sums[path] = []string{sum(d.text(path))}
	d.put(d.receiptPath(), r.text())
}

func (d *desk) all() map[string]string {
	d.t.Helper()
	res := map[string]string{}
	root := filepath.Dir(d.Home)
	require.NoError(d.t, filepath.WalkDir(root, func(path string, e fs.DirEntry, err error) error {
		require.NoError(d.t, err)
		rel := strings.TrimPrefix(path, root)
		switch {
		case e.IsDir():
			res[rel] = "folder"
		case e.Type()&fs.ModeSymlink != 0:
			res[rel], err = os.Readlink(path)
			require.NoError(d.t, err)
		default:
			res[rel] = d.text(path)
		}
		return nil
	}))
	return res
}

func kinds(plan []Change) []string {
	res := make([]string, 0, len(plan))
	for _, c := range plan {
		res = append(res, string(c.Kind)+" "+filepath.Base(c.Path))
	}
	return res
}

func TestSetup_RemoveKeepsWhatTheUserWroteAroundIt(t *testing.T) {
	d := newDesk(t)
	require.NoError(t, os.MkdirAll(filepath.Join(d.Home, ".codex"), 0o750))
	d.install()
	keys, hooks := filepath.Join(d.conf, keymapFile), filepath.Join(d.conf, hooksFile)
	d.put(keys, "map cmd+u new_window\n"+strings.Replace(d.text(keys), "cmd+shift+h", "f5", 1)+"# the end")
	d.put(hooks, d.text(hooks)+"on status true\n")
	mine := filepath.Join(d.Home, ".codex", "skills", "mine", skillFile)
	d.put(mine, "mine")

	require.NoError(t, d.Remove(t.Context()))
	assert.Equal(t, "map cmd+u new_window\n"+starterKeymap+"# the end", d.text(keys))
	assert.Equal(t, "on status true\n", d.text(hooks))
	assert.Equal(t, "mine", d.text(mine))
	assert.NoDirExists(t, filepath.Join(d.Home, ".codex", "skills", name))
}

func TestSetup_PlanHasAllButATakenKey(t *testing.T) {
	d := newDesk(t)
	d.Key = "Cmd+N"
	plan, err := d.Plan(t.Context())
	var taken *KeyTakenError
	require.ErrorAs(t, err, &taken)
	assert.Equal(t, KeyTakenError{Key: "cmd+n", By: "“new session”"}, *taken)
	assert.Contains(t, kinds(plan), "set-line hooks.conf")
	assert.NotContains(t, kinds(plan), "set-line keymap.conf")

	d.Key = "f7"
	d.install()
	assert.Contains(t, d.text(filepath.Join(d.conf, keymapFile)), `command "agterm-hub" f7 `)
}

func TestSetup_PlanWritesNothingAndApplyDoesAllOfIt(t *testing.T) {
	d := newDesk(t)
	require.NoError(t, os.MkdirAll(filepath.Join(d.Home, ".codex"), 0o750))
	before := d.all()

	checks, plan, err := d.Inspect(t.Context())
	require.NoError(t, err)
	assert.Equal(t, before, d.all())
	assert.Empty(t, d.ran)
	assert.False(t, d.Ready())
	assert.Equal(t, 1, strings.Count(names(checks), "Robot"), "one agent in both roles is looked at once")
	assert.Equal(t, []string{"write setup.json", "write robot.json", "run robot.json", "write SKILL.md", "set-line keymap.conf",
		"run keymap.conf", "set-line hooks.conf", "run hooks.conf", "finish setup.json"}, kinds(plan), "what the user has to do is no part of it")

	require.NoError(t, d.Apply(t.Context(), plan))
	assert.Equal(t, []string{"robot add", "keymap reload", "hooks reload"}, d.ran)
	assert.Equal(t, starterKeymap+`command "agterm-hub" cmd+shift+h --error-hud `+d.Program+" open "+marker+"\n",
		d.text(filepath.Join(d.conf, keymapFile)))
	assert.Equal(t, "on app.launched "+d.Program+" restore "+marker+"\n", d.text(filepath.Join(d.conf, hooksFile)))
	skill := d.text(filepath.Join(d.Home, ".codex", "skills", name, skillFile))
	assert.Contains(t, skill, d.Program+" tasks")
	assert.NotContains(t, skill, "--caller", "the hub would refuse the name")

	again, err := d.Plan(t.Context())
	require.NoError(t, err)
	assert.Equal(t, []Change{}, again)
	assert.True(t, d.Ready())
	d.programs = nil
	assert.False(t, d.Ready(), "its program is gone")
}

func TestSetup_RemoveLeavesNoTrace(t *testing.T) {
	d := newDesk(t)
	require.NoError(t, os.MkdirAll(filepath.Join(d.Home, ".codex"), 0o750))
	d.put(filepath.Join(d.Folder, "hub.db"), "the record")
	before := d.all()
	d.install()
	d.settings = config.Settings{}

	d.programs = []string{"agtermctl"}
	require.NoError(t, d.Remove(t.Context()))
	assert.FileExists(t, d.receiptPath(), "a later removal needs it")
	assert.FileExists(t, d.robot.path())
	d.programs = []string{"robot"}
	require.NoError(t, d.Remove(t.Context()))
	assert.Equal(t, before, d.all())
	assert.Equal(t, []Change{}, d.Removal(t.Context()))
}

func TestSetup_NoPartOfAPlanThatFailed(t *testing.T) {
	d := newDesk(t)
	d.robot.failed = errors.New("no list of robots")
	checks, plan, err := d.Inspect(t.Context())
	require.ErrorContains(t, err, "no list of robots")
	assert.Nil(t, plan)
	assert.Contains(t, names(checks), "Robot")
	assert.Contains(t, names(checks), "State folder")
	assert.Contains(t, d.check("Setup").Found, "no list of robots")
}

func TestSetup_AnAgentThisVersionDoesNotHave(t *testing.T) {
	d := newDesk(t)
	d.settings.WorkerAgent = "other"
	c := d.check("Agent other")
	assert.Equal(t, Fail, c.State)
	assert.NotEmpty(t, c.Steps())
	assert.False(t, d.Ready())
}

func names(checks []Check) string {
	res := make([]string, 0, len(checks))
	for _, c := range checks {
		res = append(res, c.Name)
	}
	return strings.Join(res, ", ")
}

func TestSetup_WhatTheUserFinishedByHandIsReadyAfterTheNextSetup(t *testing.T) {
	d := newDesk(t)
	d.failing = "add"
	plan, err := d.Plan(t.Context())
	require.NoError(t, err)
	require.ErrorContains(t, d.Apply(t.Context(), plan), "it broke")
	d.robot.has = true
	assert.False(t, d.Ready())
	assert.Equal(t, []string{"Run `agterm-hub setup` again."}, d.check("Setup").Steps())
	plan, err = d.Plan(t.Context())
	require.NoError(t, err)
	assert.Equal(t, []string{"finish setup.json"}, kinds(plan))
	require.NoError(t, d.Apply(t.Context(), plan))
	assert.True(t, d.Ready())
	assert.Empty(t, d.check("Setup"))
}
