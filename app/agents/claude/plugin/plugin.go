// Package plugin plans what the hub needs in Claude Code, and says what is wrong with it.
//
// That is a plugin with the hooks and a skill. Its files are there once, and each config folder that the settings name
// gets it from there. Without it a session works as always, but no hook tells the hub of it.
//
// Plugin fulfills setup.Agent. app/hub gives New to the package setup, which asks for the checks, for the changes that
// install, renew or remove the plugin, and carries these out. So this package plans and never writes by itself. It runs
// the program of Claude Code to ask for its version, its plugins and its logins.
//
// It is a package of its own because only setup needs it. How a running session is talked to is in the package above.
package plugin

import (
	"bytes"
	"cmp"
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"text/template"

	"github.com/umputun/agterm-hub/app/agents/claude"
	"github.com/umputun/agterm-hub/app/config"
	"github.com/umputun/agterm-hub/app/setup"
)

//go:generate moq -out mocks/agent.go -pkg mocks -skip-ensure -fmt goimports ../../../setup Agent

// name is that of the plugin, its marketplace and its skill.
const name = "agterm-hub"

const (
	pluginID   = name + "@" + name
	pluginFile = "plugin.json"
	marketFile = "marketplace.json"
	skillFile  = "SKILL.md"

	configVariable = "CLAUDE_CONFIG_DIR"
)

// aboutPlugin stands at all it takes to add the plugin, which the page shows as one step.
const aboutPlugin = "A plugin for Claude Code, whose hooks connect your sessions with the page."

//go:embed files
var files embed.FS

var texts = template.Must(template.New("").Funcs(template.FuncMap{
	"json": asJSON,
	"hook": func(string) (string, error) { return "", nil },
}).ParseFS(files, "files/*"))

func asJSON(v string) (string, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return "", fmt.Errorf("encode a text: %w", err)
	}
	return strings.TrimSpace(buf.String()), nil
}

// Plugin is the setup of Claude Code for one look. All its config folders take the plugin from one place.
type Plugin struct{ *setup.Kit }

var _ setup.Agent = (*Plugin)(nil)

// New makes a Plugin.
func New(k *setup.Kit) *Plugin { return &Plugin{k} }

// Renewal is the files and commands that bring the plugin up to date in the config folders that have it.
func (p *Plugin) Renewal(ctx context.Context) ([]setup.Change, error) {
	noted := p.Configs()
	if len(noted) == 0 {
		return nil, nil
	}
	shared, accounts, err := p.checks(ctx)
	if err != nil {
		return nil, err
	}
	var res []setup.Change
	for _, c := range slices.Concat(shared, accounts) {
		for _, one := range c.Changes {
			update := one.Kind == setup.Start && slices.Contains(one.Command.Args, "update") &&
				slices.ContainsFunc(noted, func(dir string) bool { return slices.Equal(one.Command.Env, envOf(dir)) })
			if one.Kind == setup.Write || update {
				res = append(res, one)
			}
		}
	}
	return res, nil
}

// Outdated asks Claude Code once for each config folder that has the plugin. An account that left the settings is not
// outdated, since no plan has it any more.
func (p *Plugin) Outdated(ctx context.Context) (bool, error) {
	version, noted := p.written(), p.Configs()
	if version == "" || len(noted) == 0 {
		return false, nil
	}
	changed, _, err := p.changes()
	if err != nil || writes(changed) {
		return err == nil, err
	}
	program := p.program()
	if program == "" {
		return false, errors.New("claude code was not found")
	}
	var errs []error
	for _, dir := range p.folders() {
		if !slices.Contains(noted, dir) {
			continue
		}
		has, err := p.ask(ctx, program, dir)
		if err != nil {
			errs = append(errs, fmt.Errorf("look at the plugin in %s: %w", p.path(dir), err))
			continue
		}
		if has.version != "" && has.version != version && !p.foreign(has) {
			return true, nil
		}
	}
	return false, errors.Join(errs...)
}

// Edited are the files of the plugin that stay as the user made them.
func (p *Plugin) Edited() []setup.Change {
	res, _, err := p.changes()
	if err != nil {
		return nil
	}
	return slices.DeleteFunc(res, func(c setup.Change) bool { return c.Kind != setup.Leave })
}

// Removal takes the plugin out of each config folder, also of one that left the settings. It is cut when one could not be
// asked.
func (p *Plugin) Removal(ctx context.Context) setup.Removal {
	var res setup.Removal
	program, noted := p.program(), p.Configs()
	dirs := slices.Clone(noted)
	for _, dir := range p.folders() {
		if !slices.Contains(dirs, dir) {
			dirs = append(dirs, dir)
		}
	}
	for _, dir := range dirs {
		skip := func(why string) {
			res.Changes = append(res.Changes, setup.Change{Kind: setup.Leave, Path: p.path(dir), About: why})
			res.Cut = true
		}
		if !isFolder(p.path(dir)) || program == "" && !slices.Contains(noted, dir) {
			continue
		}
		if program == "" {
			skip("Claude Code was not found, so its settings still name the plugin. Install it and remove the hub again.")
			continue
		}
		has, err := p.ask(ctx, program, dir)
		if err != nil {
			skip("Claude Code did not say which plugins it has here: " + err.Error())
			continue
		}
		if p.foreign(has) {
			continue
		}
		l := look{program: program, dir: dir}
		if has.version != "" {
			res.Changes = append(res.Changes, p.run(l, "Takes the plugin out of Claude Code.", "uninstall", pluginID))
		}
		if has.market {
			res.Changes = append(res.Changes, p.run(l, "Has Claude Code forget where it was.", "marketplace", "remove", name))
		}
	}
	if isFolder(p.folder()) {
		res.Last = []setup.Change{{Kind: setup.Delete, Path: p.folder(), About: "The plugin Claude Code took its copy from.", Always: true}}
	}
	return res
}

// run is a command about plugins in one config folder.
func (p *Plugin) run(l look, about string, args ...string) setup.Change {
	return setup.Change{
		Kind:    setup.Start,
		Path:    p.path(l.dir),
		About:   about,
		Command: command(l.program, l.dir, append([]string{"plugin"}, args...)...),
	}
}

// command runs Claude Code with a config folder, "" for the one it takes by itself. That goes without the variable, also
// when this process has it: Claude Code keeps its login elsewhere once it is set, even to that same folder.
func command(program, dir string, args ...string) setup.Command {
	return setup.Command{Program: program, Args: args, Env: envOf(dir)}
}

func envOf(dir string) []string { return []string{configVariable + "=" + dir} }

// fill is the text of a file of the plugin.
func (p *Plugin) fill(file, version string) (string, error) {
	if file == skillFile {
		return p.Skill(claude.Name) //nolint:wrapcheck // it says what it did
	}
	t, err := texts.Clone()
	if err != nil {
		return "", fmt.Errorf("copy the built-in files: %w", err)
	}
	t.Funcs(template.FuncMap{"hook": func(hook string) (string, error) { return asJSON(p.hook(hook)) }})
	var buf bytes.Buffer
	if err := t.ExecuteTemplate(&buf, file, struct{ Version string }{version}); err != nil {
		return "", fmt.Errorf("fill %s: %w", file, err)
	}
	return buf.String(), nil
}

// hook is the shell line of a hook. It stays silent in every Claude session once the program was deleted without its
// setup being removed, and leaves no shell beside a hook that waits for days.
func (p *Plugin) hook(hook string) string {
	hub := setup.Quote(p.Program)
	return "[ -x " + hub + " ] || exit 0; exec " + hub + " hook " + hook
}

func (p *Plugin) folder() string { return filepath.Join(p.Folder, "plugin") }

type file struct {
	path string
	from string // the built-in file it is made from
}

// versioned tells whether it has the version of the plugin.
func (f file) versioned() bool { return f.from == pluginFile || f.from == marketFile }

func (p *Plugin) files() []file {
	at := filepath.Join(p.folder(), name)
	return []file{
		{filepath.Join(p.folder(), ".claude-plugin", marketFile), marketFile},
		{filepath.Join(at, ".claude-plugin", pluginFile), pluginFile},
		{filepath.Join(at, "hooks", "hooks.json"), "hooks.json"},
		{filepath.Join(at, "skills", name, skillFile), skillFile},
	}
}

// written is the version of the plugin on disk, "" when it has none that can be read.
func (p *Plugin) written() string {
	data, err := os.ReadFile(filepath.Join(p.folder(), name, ".claude-plugin", pluginFile))
	if err != nil {
		return ""
	}
	var plugin struct {
		Version string `json:"version"`
	}
	if json.Unmarshal(data, &plugin) != nil {
		return ""
	}
	return plugin.Version
}

// changes are the files that have to be written and the version they have then. Claude Code copies a plugin by its
// version, so any changed file needs a new one. The time makes it higher than all before, also after the state folder
// was deleted.
//
// One that the user has changed is left alone, but for those that have the version, or Claude Code
// would not take the others.
func (p *Plugin) changes() ([]setup.Change, string, error) {
	version := p.written()
	same := version != ""
	var res []setup.Change
	var own []file
	for _, f := range p.files() {
		text, err := p.fill(f.from, version)
		if err != nil {
			return nil, "", err
		}
		if !f.versioned() && p.Changed(f.path, text) {
			res = append(res, setup.Change{Kind: setup.Leave, Path: f.path, Text: text})
			continue
		}
		own = append(own, f)
		old, err := os.ReadFile(f.path)
		same = same && err == nil && string(old) == text
	}
	if same {
		// a receipt can be from before the sums, or lost
		for _, f := range own {
			if text, err := p.fill(f.from, version); err == nil {
				p.note(f, text)
			}
		}
		return res, version, nil
	}
	patch := p.Now().Unix()
	var old int64
	if n, err := fmt.Sscanf(version, "1.0.%d", &old); err == nil && n == 1 {
		// two changes can come in one second, and a clock can go back
		patch = max(patch, old+1)
	}
	version = fmt.Sprintf("1.0.%d", patch)
	for _, f := range own {
		text, err := p.fill(f.from, version)
		if err != nil {
			return nil, "", err
		}
		p.note(f, text)
		res = append(res, setup.Change{
			Kind:   setup.Write,
			Path:   f.path,
			Text:   text,
			About:  aboutPlugin,
			Always: f.versioned(),
		})
	}
	return res, version, nil
}

// note notes the text of a file. One with the version is another text in each plan and always written, so nothing is
// noted of it.
func (p *Plugin) note(f file, text string) {
	if !f.versioned() {
		p.Wrote(f.path, text)
	}
}

func writes(changes []setup.Change) bool {
	return slices.ContainsFunc(changes, func(c setup.Change) bool { return c.Kind == setup.Write })
}

// installed is what one config folder of Claude Code has of the hub.
type installed struct {
	market  bool
	folder  string // of the marketplace, "" when Claude does not say
	source  string // its kind, "directory" for one like that of the hub, "" when Claude does not say
	version string // of the plugin, "" without one
	off     bool   // the user turned it off
}

// folders are the config folders of the settings, each once, "" for the one Claude Code takes by itself.
func (p *Plugin) folders() []string {
	var res []string
	for _, a := range p.Settings().Accounts(p.Home) {
		dir := a.Folder
		if dir == p.path("") {
			dir = ""
		}
		if !slices.Contains(res, dir) {
			res = append(res, dir)
		}
	}
	return res
}

// path is where a config folder is.
func (p *Plugin) path(dir string) string { return cmp.Or(dir, filepath.Join(p.Home, ".claude")) }

// program is that of Claude Code, "" when there is none. A command of the settings can be a script or an alias
// with a folder of its own, so the plain program goes first. The runtime of a script, such as node, cannot answer for it.
func (p *Plugin) program() string {
	names := []string{"claude"}
	for _, a := range p.Settings().Accounts(p.Home) {
		if config.NameOf(a.Line) != a.Name {
			continue
		}
		if line := config.Command(a.Line); len(line) == 1 || len(line) > 1 && strings.HasPrefix(line[1], "-") {
			names = append(names, line[0])
		}
	}
	for _, n := range names {
		if path := p.Find(n); path != "" {
			return path
		}
	}
	return ""
}

// ask reads what a config folder has. One that is not there has nothing, and Claude Code would make it to say so.
func (p *Plugin) ask(ctx context.Context, program, dir string) (installed, error) {
	var res installed
	if !isFolder(p.path(dir)) {
		return res, nil
	}
	var plugins []struct {
		ID      string `json:"id"`
		Version string `json:"version"`
		Scope   string `json:"scope"`
		Enabled *bool  `json:"enabled"`
	}
	if err := p.Read(ctx, command(program, dir, "plugin", "list", "--json"), &plugins); err != nil {
		return res, err //nolint:wrapcheck // it says what was asked
	}
	for _, one := range plugins {
		// one of a project is not the one for all sessions
		if one.ID == pluginID && (one.Scope == "" || one.Scope == "user") {
			res.version, res.off = cmp.Or(one.Version, "unknown"), one.Enabled != nil && !*one.Enabled
		}
	}
	var markets []struct {
		Name   string `json:"name"`
		Path   string `json:"path"`
		Source string `json:"source"`
	}
	if err := p.Read(ctx, command(program, dir, "plugin", "marketplace", "list", "--json"), &markets); err != nil {
		return res, err //nolint:wrapcheck // it says what was asked
	}
	for _, m := range markets {
		if m.Name == name {
			res.market, res.folder, res.source = true, m.Path, m.Source
		}
	}
	return res, nil
}

// foreign tells whether the marketplace of that name is somebody else's. Claude Code names no folder for one that it
// takes from a repo or an address.
func (p *Plugin) foreign(has installed) bool {
	if !has.market {
		return false
	}
	return has.source != "" && has.source != "directory" || has.folder != "" && realPath(has.folder) != realPath(p.folder())
}

// realPath is the path without links, which Claude Code can have followed.
func realPath(path string) string {
	if target, err := filepath.EvalSymlinks(path); err == nil {
		return target
	}
	return filepath.Clean(path)
}

func isFolder(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}
