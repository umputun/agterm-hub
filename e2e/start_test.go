//go:build e2e

package e2e

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	client "github.com/umputun/agterm-hub/app/agterm"
	"github.com/umputun/agterm-hub/app/agterm/agtermtest"
	hubs "github.com/umputun/agterm-hub/app/hub"
	installer "github.com/umputun/agterm-hub/app/setup"
)

// mac answers for the programs setup starts, on a Mac where the hub was never set up.
type mac struct {
	conf string // folder of agterm's files

	mu      sync.Mutex
	absent  bool   // Claude Code is not installed
	out     bool   // nobody is logged in
	failing string // a command that fails
	taken   string // a key that another command has
	market  string
	version string
	ran     []string
}

func (m *mac) set(change func()) {
	m.mu.Lock()
	defer m.mu.Unlock()
	change()
}

func (m *mac) Run(_ context.Context, _ []string, program string, args []string) ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	line := strings.Join(args, " ")
	if m.failing != "" && strings.Contains(line, m.failing) {
		return nil, errors.New("no network")
	}
	reply := json.Marshal
	file := func(name string) string { return filepath.Join(m.conf, name) }
	switch {
	case line == "--version":
		return []byte("99.0.0 (Claude Code)"), nil
	case strings.HasPrefix(line, "auth status"):
		return reply(map[string]any{"loggedIn": !m.out})
	case line == "plugin list --json":
		res := []map[string]any{}
		if m.version != "" {
			res = append(res, map[string]any{"id": "agterm-hub@agterm-hub", "version": m.version, "scope": "user", "enabled": true})
		}
		return reply(res)
	case line == "plugin marketplace list --json":
		res := []map[string]any{}
		if m.market != "" {
			res = append(res, map[string]any{"name": "agterm-hub", "source": "directory", "path": m.market})
		}
		return reply(res)
	case strings.HasPrefix(line, "keymap list"):
		commands := []map[string]any{{"name": "Lazygit", "shortcut": m.taken}}
		data, _ := os.ReadFile(file("keymap.conf"))
		if _, own, there := strings.Cut(string(data), `command "agterm-hub" `); there {
			commands = append(commands, map[string]any{"name": "agterm-hub", "shortcut": strings.Fields(own)[0]})
		}
		return reply(map[string]any{"result": map[string]any{"keymap": map[string]any{"path": file("keymap.conf"), "commands": commands}}})
	case strings.HasPrefix(line, "hooks list"):
		return reply(map[string]any{"result": map[string]any{"hooks": map[string]any{"path": file("hooks.conf")}}})
	}
	m.ran = append(m.ran, filepath.Base(program)+" "+line)
	if market, ok := strings.CutPrefix(line, "plugin marketplace add "); ok {
		m.market = market
	}
	if strings.HasPrefix(line, "plugin install") {
		m.version = "1.0.1"
		data, _ := os.ReadFile(filepath.Join(m.market, "agterm-hub", ".claude-plugin", "plugin.json"))
		var plugin struct{ Version string }
		if json.Unmarshal(data, &plugin) == nil {
			m.version = plugin.Version
		}
	}
	return nil, nil
}

// fresh starts the server again on a Mac where the hub was never set up, with the terminal of the hub at a shell.
func (h *hub) fresh() *mac {
	h.t.Helper()
	m := &mac{conf: filepath.Join(h.root, "conf")}
	require.NoError(h.t, os.MkdirAll(m.conf, 0o700))
	require.NoError(h.t, os.MkdirAll(filepath.Join(h.params.Home, ".claude"), 0o700))
	h.params.Setup = func(key, socket string) hubs.Setup {
		return installer.New(installer.Params{Folder: h.params.Folder, Home: h.params.Home, Program: h.params.Program, Key: key, Socket: socket,
			Settings: h.config.Settings, Agents: hubs.SetupAgents(), Agterm: client.New(socket), Runner: m, Apps: m.conf, Look: func(program string) (string, error) {
				m.mu.Lock()
				defer m.mu.Unlock()
				if program == "claude" && m.absent {
					return "", os.ErrNotExist
				}
				return "/bin/" + program, nil
			}})
	}
	h.app.ChangeSession("HUB", func(s *agtermtest.Session) { s.Left.Foreground, s.Left.Shell = nil, "-zsh" })
	h.restart()
	return m
}

const (
	setItUp   = "document.querySelector('.setup .begin')"
	canSetUp  = setItUp + "?.disabled === false"
	cannotYet = setItUp + "?.disabled === true"
)

func TestStart_ThePageComesFirstAndSetsTheHubUp(t *testing.T) {
	h := newHub(t)
	m := h.fresh()
	p := h.open()
	p.until(canSetUp)
	assert.Empty(t, h.app.Requests("session.restart"))
	assert.Empty(t, h.app.Requests("notify"))
	assert.Empty(t, m.ran)
	p.press("Enter")
	p.press("Escape", "Escape", "Escape")
	assert.True(t, p.is("document.querySelector('.setup').open"), "no Escape closes it")
	p.rounds()
	assert.Empty(t, h.front.posts("/api/setup"), "a key meant for the terminal sets nothing up")
	assert.Contains(t, p.text(".setup"), "A plugin for Claude Code")
	p.click(".setup summary >> text=A key in agterm that opens the page: cmd+shift+h")
	assert.Contains(t, p.text(".setup details[open]"), filepath.Join(m.conf, "keymap.conf"))

	p.click(".setup .begin")
	p.until("document.querySelector('.setup') === null && document.querySelector('#board h2') !== null")
	h.eventually("the supervisor starts", func() bool { return len(h.app.Requests("session.restart")) == 1 })
	assert.Contains(t, p.text("#board"), "first task")
	m.set(func() { assert.Contains(t, m.ran, "claude plugin install agterm-hub@agterm-hub") })
	data, err := os.ReadFile(filepath.Join(m.conf, "keymap.conf"))
	require.NoError(t, err)
	assert.Contains(t, string(data), "cmd+shift+h")
	sent := h.front.posts("/api/setup")
	require.Len(t, sent, 1)
	assert.Len(t, sent[0], 2, "a key and a hash, and nothing else")
}

func TestStart_WhatIsMissingIsNamedAndLookedAtAgain(t *testing.T) {
	h := newHub(t)
	m := h.fresh()
	m.set(func() { m.absent = true })
	p := h.open()
	p.until("document.querySelector('.setup')?.textContent.includes('Claude Code: not found')")
	assert.True(t, p.is(cannotYet))
	m.set(func() { m.absent, m.out = false, true })
	p.click(".setup >> text=Look again")
	p.until("document.querySelector('.setup').textContent.includes('not logged in')")
	assert.True(t, p.is(cannotYet))
	m.set(func() { m.out = false })
	p.eval("() => { dispatchEvent(new Event('focus')); }")
	p.until(canSetUp)
	assert.NotContains(t, p.text(".setup"), "Do this first")
}

func TestStart_ATakenKeyIsReplaced(t *testing.T) {
	h := newHub(t)
	m := h.fresh()
	m.set(func() { m.taken = "cmd+shift+h" })
	p := h.open()
	p.waitFor("#setup-key")
	assert.Contains(t, p.text(".setup"), "Lazygit")
	assert.True(t, p.is(cannotYet))
	p.fill("#setup-key", "h")
	p.click(".setup >> text=Use it")
	p.until("document.querySelector('.setup .key').textContent.includes('cannot be used')")
	p.fill("#setup-key", "f5")
	p.press("Enter")
	p.until(canSetUp)
	assert.Contains(t, p.text(".setup"), "opens the page: f5")
	p.click(".setup .begin")
	p.until("document.querySelector('.setup') === null")
	data, err := os.ReadFile(filepath.Join(m.conf, "keymap.conf"))
	require.NoError(t, err)
	assert.Contains(t, string(data), `command "agterm-hub" f5 `)
}

func TestStart_ASetupThatFailedSaysWhyAndGoesOn(t *testing.T) {
	h := newHub(t)
	m := h.fresh()
	m.set(func() { m.failing = "plugin install" })
	p := h.open()
	p.until(canSetUp)
	p.click(".setup .begin")
	p.until("document.querySelector('.setup > .inner > .err')?.textContent.includes('no network')")
	p.wrong()
	p.reload()
	p.until(canSetUp)
	assert.Empty(t, h.app.Requests("session.restart"))
	m.set(func() { m.failing = "" })
	p.click(".setup >> text=Look again")
	p.until(canSetUp)
	p.click(".setup .begin")
	p.until("document.querySelector('.setup') === null")
	h.eventually("the supervisor starts", func() bool { return len(h.app.Requests("session.restart")) == 1 })
}

func TestStart_APlanThatChangedIsShownBeforeItIsDone(t *testing.T) {
	h := newHub(t)
	m := h.fresh()
	p := h.open()
	p.until(canSetUp)
	require.NoError(t, os.MkdirAll(filepath.Join(h.params.Home, ".codex"), 0o700))
	p.click(".setup .begin")
	p.until("document.querySelector('.setup .inner > .err') !== null")
	assert.Contains(t, p.text(".setup .inner > .err"), "Something changed")
	assert.Contains(t, p.text(".setup"), "Codex")
	m.set(func() { assert.Empty(t, m.ran) })
	p.wrong()
}

func TestStart_AutopilotSaysWhatItDoesBeforeTheFirstTime(t *testing.T) {
	h := newHub(t)
	h.itemOf(5, "one")
	h.atForge()
	h.trio()
	h.sql("DELETE FROM marks")
	atItems := func(p *page) { p.click("#to-github"); p.waitFor("#item-list .item") }
	for name, turn := range map[string]func(p *page){
		"the switch":         func(p *page) { p.click("#pilot") },
		"new work":           func(p *page) { p.click("#by-itself") },
		"a task":             func(p *page) { p.openTask("two"); p.click("#inspect .tool.pilot") },
		"the key":            func(p *page) { p.openTask("two"); p.press("Control+o") },
		"the menu":           func(p *page) { p.menu(".task h3"); p.choose("Turn autopilot on") },
		"picked tasks":       func(p *page) { p.click(".task h3", "Meta"); p.press("Control+o") },
		"beside a review":    func(p *page) { atItems(p); p.openItem("one"); p.click("#item-about .tool.pilot") },
		"a review by a menu": func(p *page) { atItems(p); p.menu("#item-list .item"); p.choose("Start a review on autopilot") },
	} {
		t.Run(name, func(t *testing.T) {
			p := h.at(t).open()
			turn(p)
			p.until("document.getElementById('stopping').open")
			assert.Equal(t, "Turn on autopilot?", p.text("#stopping h2"))
			p.press("Escape")
			p.quiet()
			assert.Equal(t, 0, p.count(".tool.pilot[aria-pressed=true], #pilot[aria-pressed=true], #by-itself[aria-pressed=true]"))
		})
	}
	assert.Empty(t, slices.Concat(h.front.posts("/api/autopilot"), h.front.posts("/api/pilot"), h.front.posts("/api/begin"), h.front.posts("/api/autopilot-known")))
}

func TestStart_AutopilotIsConfirmedOnce(t *testing.T) {
	h := newHub(t)
	_, two, _ := h.trio()
	h.sql("DELETE FROM marks")
	p := h.open()
	h.front.stand("/api/autopilot-known", answer(500, map[string]string{"error": "the record is locked"}))
	p.click("#pilot")
	p.press("1")
	p.until("document.querySelector('#stopping .err')?.textContent === 'the record is locked'")
	assert.Empty(t, h.front.posts("/api/autopilot"))
	h.front.stand("/api/autopilot-known", nil)
	p.press("1")
	p.until("document.getElementById('pilot').getAttribute('aria-pressed') === 'true'")
	assert.False(t, p.is("document.getElementById('stopping').open"))
	p.quiet()
	p.click("#pilot")
	p.until("document.getElementById('pilot').getAttribute('aria-pressed') === 'false'")

	p.quiet()
	h.restart()
	p = h.open()
	p.openTask("two")
	p.press("Control+o")
	p.untilHere("the task is on autopilot", func() bool { return h.task(two).Pilot == 1 })
	assert.Len(t, h.front.posts("/api/autopilot-known"), 2)
}

// repo is a project as git makes one, which is found without a session in it.
func (h *hub) repo(name string) string {
	h.t.Helper()
	folder := h.project(name)
	require.NoError(h.t, os.WriteFile(filepath.Join(folder, ".git", "HEAD"), []byte("ref: refs/heads/master\n"), 0o600))
	return folder
}

func TestStart_AWindowWithoutAProjectGetsOneFromTheDialogOfTheMac(t *testing.T) {
	h := newHub(t)
	folder := h.repo("app")
	picks := make(chan string, 1)
	h.params.Pick = func(context.Context) (string, error) { return <-picks, nil }
	h.restart()
	p := h.open()
	button := "#board >> text=Add a folder…"
	p.waitFor(".no-project")
	p.click(button)
	picks <- h.root
	p.until("document.getElementById('said').matches('.err')")
	assert.Contains(t, p.said(), "home folder")
	p.click(button)
	picks <- ""
	p.until("document.getElementById('said').textContent === ''")
	p.quiet()
	assert.Empty(t, h.config.Settings().ProjectFolders)

	p.click(button)
	picks <- folder + "/"
	p.until("document.querySelector('.no-project') === null")
	assert.Equal(t, []string{folder}, h.config.Settings().ProjectFolders)
	assert.Contains(t, p.text("#board"), "It can work in one project")
	for _, sent := range h.front.posts("/api/pick-folder") {
		assert.Empty(t, sent)
	}
}

// regression: a redraw under a press took the button out of the notice, and what stands below it moved away from the mouse
func TestStart_TheNoticeOfNoProjectStaysWholeUnderAPress(t *testing.T) {
	h := newHub(t)
	h.commits(nil)
	ids := h.calm(building("Fix the hook", "app", 3, 2))
	p := h.open()
	p.waitFor(".no-project")
	p.holdsDown(".hours .runs i")
	h.sql("UPDATE tasks SET title = ? WHERE id = ?", "Mend the hook", ids[0])
	p.rounds()
	assert.True(t, p.is("document.querySelector('.no-project button') !== null"))
	p.letsGo()
	p.until(taskOpened + " === 'Mend the hook'")
}

func TestStart_AFolderIsAddedAtItsSetting(t *testing.T) {
	h := newHub(t)
	app, web := h.repo("app"), h.repo("web")
	require.NoError(t, h.config.Set("project-folders", &app))
	var failed error
	h.params.Pick = func(context.Context) (string, error) { return web, failed }
	h.restart()
	p := h.open()
	p.settings("Projects")
	field, button := "document.getElementById('set-project-folders').value", ".setting >> text=Add a folder…"
	p.fill("#set-project-folders", app+", ~/dev")
	p.click(button)
	p.until(field + " === " + quoted(app+", ~/dev, "+web))
	assert.Equal(t, []string{app, "~/dev", web}, h.config.Settings().ProjectFolders)
	failed = errors.New("no dialog here")
	p.click(button)
	p.until("document.querySelector('.setting .err')?.textContent === 'no dialog here'")
	assert.Equal(t, []string{app, "~/dev", web}, h.config.Settings().ProjectFolders)
}
