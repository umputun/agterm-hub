package plugin

import (
	"cmp"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/umputun/agterm-hub/app/setup"
)

// tried is the version of Claude Code the hooks were tried with.
const tried = "2.1.358"

const (
	loginCheck = "Claude account"
	filesCheck = "Files of the plugin for Claude Code"

	settingsFile = "settings.json"
)

var hasNumber = regexp.MustCompile(`\d`)

// Ready tells whether a Claude with the plugin can start.
func (p *Plugin) Ready() bool { return len(p.Configs()) > 0 && p.program() != "" }

// Check looks at the program, the files of the plugin and each config folder. Whether somebody is logged in is what
// Claude Code says, and is left out when it does not.
func (p *Plugin) Check(ctx context.Context) ([]setup.Check, error) {
	const title = "Claude Code"
	program := p.program()
	if program == "" {
		return []setup.Check{fail(title, "not found", "Install Claude Code as https://code.claude.com/docs/en/setup says, and run setup again. "+
			"If `claude` is an alias of your shell, the hub does not see it: write `claude = ` and the path of the program into ~/.config/agterm-hub/config.")}, nil
	}
	var res []setup.Check
	out, err := p.Run(ctx, command(program, "", "--version"))
	version, _, _ := strings.Cut(strings.TrimSpace(string(out)), " ")
	switch {
	case err != nil || !hasNumber.MatchString(version):
		res = append(res, fail(title, "does not say its version", "Run `claude --version` in a terminal to see why."))
	case setup.Older(version, tried):
		res = append(res, warn(title, version, "Run `claude update`, since the hub was tried with "+tried+"."))
	default:
		res = append(res, ok(title, version))
	}
	files, accounts, err := p.checks(ctx)
	res = append(res, files...)
	for i, dir := range p.folders() {
		if login, known := p.checkLogin(ctx, program, dir); known {
			if i > 0 && login.State == setup.Fail {
				// the hub itself runs on the first account, so without another one all but the tasks there work
				login.State = setup.Warn
			}
			res = append(res, login)
		}
		if i < len(accounts) {
			res = append(res, accounts[i])
		}
		if dir == "" || isFolder(dir) {
			res = append(res, p.checkStatus(dir))
		}
	}
	return res, err
}

// in names a config folder beside the usual one.
func (p *Plugin) in(title, dir string) string {
	if dir == "" {
		return title
	}
	return title + " in " + dir
}

// checks are the files that all accounts share, which are written once, and then what each account needs to have them.
func (p *Plugin) checks(ctx context.Context) (files, accounts []setup.Check, err error) {
	program := p.program()
	if program == "" {
		return nil, nil, nil
	}
	changes, version, err := p.changes()
	if err != nil {
		return []setup.Check{fail(filesCheck, "they cannot be made: "+err.Error())}, nil, err
	}
	all := ok(filesCheck, version)
	if renewed := writes(changes); renewed {
		all = warn(filesCheck, "older than this program")
		if p.written() == "" {
			all = fail(filesCheck, "not there yet")
		}
	}
	for _, one := range changes {
		if one.Kind != setup.Leave {
			all = all.With(one)
			continue
		}
		own := p.Kept(all, one.Path, one.Text)
		all, files = own[0], append(files, own[1:]...)
	}
	for _, dir := range p.folders() {
		accounts = append(accounts, p.checkPlugin(ctx, look{
			program: program,
			dir:     dir,
			version: version,
			renewed: writes(changes),
		}))
	}
	return append([]setup.Check{all}, files...), accounts, nil
}

// look is what checkPlugin goes by. run needs the program and the folder alone.
type look struct {
	program, dir string // Claude Code and one of its config folders
	version      string // the one the plugin has to have
	renewed      bool   // its files are written anew
}

// checkPlugin is the plugin in one config folder.
func (p *Plugin) checkPlugin(ctx context.Context, l look) setup.Check {
	title := p.in("Plugin for Claude Code", l.dir)
	if l.dir != "" && !isFolder(l.dir) {
		return fail(title, "the folder is not there", "Correct the setting “claude”, or start Claude Code once with this folder.")
	}
	has, err := p.ask(ctx, l.program, l.dir)
	if err != nil {
		return fail(title, "Claude Code does not say which plugins it has: "+err.Error(), "Update Claude Code with `claude update`.")
	}
	if p.foreign(has) {
		return fail(title, "not installed").With(setup.Change{
			Kind: setup.Leave,
			Path: p.path(l.dir),
			About: "Another plugin marketplace named " + name +
				" is there, from " + cmp.Or(has.folder, has.source) + ". Take it out of Claude Code, then run setup again.",
		})
	}
	p.Config(l.dir)
	res := ok(title, has.version)
	switch {
	case has.version == "":
		res = fail(title, "not installed")
	case has.off:
		on := command("claude", l.dir, "plugin", "enable", pluginID)
		res = fail(title, "turned off", "Run `"+on.String()+"`.")
	case l.renewed || has.version != l.version:
		res = warn(title, "older than this program")
	}
	run := func(about string, args ...string) { res = res.With(p.run(l, about, args...)) }
	switch {
	case !has.market:
		run(aboutPlugin, "marketplace", "add", p.folder())
	case l.renewed || has.version != l.version:
		run("Has Claude Code read the new version.", "marketplace", "update", name)
	}
	switch {
	case has.version == "":
		run(aboutPlugin, "install", pluginID)
	case l.renewed || has.version != l.version:
		run("Renews the plugin. Open sessions keep the old one until they are started again.", "update", pluginID)
	}
	return res
}

// checkLogin is not known when this Claude Code does not say it.
func (p *Plugin) checkLogin(ctx context.Context, program, dir string) (res setup.Check, known bool) {
	if dir != "" && !isFolder(dir) {
		return setup.Check{}, false
	}
	title, login := p.in(loginCheck, dir), "Run `"+command("claude", dir).String()+"` in a terminal and log in there."
	in, known := p.loggedIn(ctx, program, dir)
	switch {
	case !isFolder(p.path(dir)), known && !in:
		return fail(title, "you are not logged in", login), true
	case known:
		return ok(title, "you are logged in"), true
	}
	return setup.Check{}, false
}

// checkStatus is the hooks by which agterm shows what a Claude does.
func (p *Plugin) checkStatus(dir string) setup.Check {
	path := p.path(dir)
	title := "Agent status in agterm"
	if dir != "" {
		title += " for " + path
	}
	status, off := p.hooks(path)
	switch {
	case off:
		// it silences agterm's hooks too
		return fail("Hooks of Claude Code", "turned off", "The hub works through them. Take “disableAllHooks” out of "+filepath.Join(path, settingsFile)+".")
	case status:
		return ok(title, "installed")
	case dir != "":
		return warn(title, "its hooks for Claude Code are not installed",
			"agterm installs them for ~/.claude alone, so copy the hooks with agterm-claude-status.sh from its settings.json into the one here.")
	}
	return warn(title, "its hooks for Claude Code are not installed", "With them the hub knows at once when Claude works and when it waits for you. "+
		"In the menu of agterm, choose Help ▸ Install Agent Status Hooks…")
}

// loggedIn is not known when this Claude Code has no such command, nor without the folder, which the question would make.
func (p *Plugin) loggedIn(ctx context.Context, program, config string) (in, known bool) {
	if !isFolder(p.path(config)) {
		return false, false
	}
	// it ends with an error when nobody is, and says so all the same
	out, _ := p.Run(ctx, command(program, config, "auth", "status", "--json"))
	var status struct {
		LoggedIn *bool `json:"loggedIn"`
	}
	if json.Unmarshal(out, &status) != nil || status.LoggedIn == nil {
		return false, false
	}
	return *status.LoggedIn, true
}

// hooks tells whether the settings of a config folder have agterm's own script in their hooks, and whether they turn all
// hooks off. It takes nothing else out of that file.
func (*Plugin) hooks(dir string) (status, off bool) {
	data, err := os.ReadFile(filepath.Join(dir, settingsFile)) //nolint:gosec // a config folder of the user's setting
	if err != nil {
		return false, false
	}
	var settings struct {
		Hooks json.RawMessage `json:"hooks"`
		Off   bool            `json:"disableAllHooks"`
	}
	if json.Unmarshal(data, &settings) != nil {
		return false, false
	}
	return strings.Contains(string(settings.Hooks), "agterm-claude-status.sh"), settings.Off
}

func ok(name, found string) setup.Check { return setup.NewCheck(name, setup.OK, found) }

func warn(name, found string, steps ...string) setup.Check {
	return setup.NewCheck(name, setup.Warn, found, steps...)
}

func fail(name, found string, steps ...string) setup.Check {
	return setup.NewCheck(name, setup.Fail, found, steps...)
}
