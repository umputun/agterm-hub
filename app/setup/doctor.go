package setup

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/umputun/agterm-hub/app/agterm"
)

// State is how a check came out.
type State string

// states of a check
const (
	OK   State = "ok"
	Warn State = "warn" // the hub works, a part of it may not
	Fail State = "fail" // the hub does not work
)

// Check is one thing the hub needs, with all that would bring it in order. What setup does by itself comes in the order it
// has to happen in, over all checks.
type Check struct {
	Name    string   `json:"name"`
	State   State    `json:"state"`
	Found   string   `json:"found"`
	Changes []Change `json:"changes"`
}

// Automatic tells whether setup itself does something about it.
func (c Check) Automatic() bool { return slices.ContainsFunc(c.Changes, Change.runs) }

// Steps are what the user has to do about it by hand.
func (c Check) Steps() []string { return c.abouts(Manual) }

// Kept says why setup leaves something of it alone.
func (c Check) Kept() []string { return c.abouts(Leave) }

func (c Check) abouts(kind Kind) []string {
	var res []string
	for _, one := range c.Changes {
		if one.Kind == kind {
			res = append(res, one.About)
		}
	}
	return res
}

// NewCheck is a check with what the user has to do by hand.
func NewCheck(name string, state State, found string, steps ...string) Check {
	res := Check{Name: name, State: state, Found: found, Changes: []Change{}}
	for _, step := range steps {
		res.Changes = append(res.Changes, Change{Kind: Manual, About: step})
	}
	return res
}

func ok(name, found string) Check                    { return NewCheck(name, OK, found) }
func warn(name, found string, steps ...string) Check { return NewCheck(name, Warn, found, steps...) }
func fail(name, found string, steps ...string) Check { return NewCheck(name, Fail, found, steps...) }

// With is the check with what setup does about it.
func (c Check) With(changes ...Change) Check {
	c.Changes = append(c.Changes, changes...)
	return c
}

// Inspect finds all the hub needs, and the plan that brings it in order: every file, line and command in their order, and what
// is left alone and why. It writes nothing and reads no credential. The checks stand also beside an error. With a
// KeyTakenError or a KeyError the plan has all but the key in agterm, and the user has to pick another one. Any other
// error leaves no plan, since a part of one must not be carried out.
func (s *Setup) Inspect(ctx context.Context) ([]Check, []Change, error) {
	res, plan, taken, err := s.inspect(ctx)
	if err != nil {
		return res, nil, err
	}
	return res, plan, taken
}

// inspect is Inspect with what is wrong with the key told apart, which else is lost beside another error.
func (s *Setup) inspect(ctx context.Context) (res []Check, plan []Change, taken, err error) {
	r := s.receipt()
	app, runs, fits := s.checkAgterm(ctx)
	tool := s.agtermctl()
	res = []Check{app}
	if runs {
		res = append(res, s.checkLive(ctx))
	}
	if tool == "" {
		res = append(res, fail("agtermctl", "not found", "Choose Help ▸ Install Command Line Tool… in agterm."))
	} else {
		res = append(res, ok("agtermctl", tool))
	}
	var errs []error
	for _, name := range s.roles() {
		a, there := s.agent(name, &r)
		if !there {
			res = append(res, fail("Agent "+name, "this version of the hub does not have it", "Pick another one in the settings."))
			continue
		}
		found, failed := a.Check(ctx)
		res = append(res, found...)
		if failed != nil {
			errs = append(errs, fmt.Errorf("look at the setup of %s: %w", name, failed))
		}
	}
	skills, err := s.checkSkills(&r)
	res, errs = append(res, skills...), append(errs, err)
	at := agtermAt{fits: fits}
	if runs {
		at.tool = tool
	}
	key, taken := s.checkKey(ctx, at, &r)
	res = append(res, key, s.checkStart(ctx, at, &r), s.checkFolder(), s.checkServer(ctx))
	if err = errors.Join(errs...); err != nil {
		return res, nil, taken, err
	}
	return res, s.planOf(res, r), taken, nil
}

// planOf is what the checks have for setup to do, with the receipt first, so that a removal finds what a setup wrote
// before it was cut off. On a hub that is not ready it also notes that setup has begun, which the last change takes back.
func (s *Setup) planOf(checks []Check, r receipt) []Change {
	res := []Change{}
	for _, c := range checks {
		res = append(res, slices.DeleteFunc(slices.Clone(c.Changes), func(c Change) bool { return c.Kind == Manual })...)
	}
	noted := len(r.Configs) > 0 || len(r.Files) > 0
	works := slices.ContainsFunc(res, Change.runs)
	if noted && works && !s.Ready() {
		r.Begun = true
	}
	old, _ := os.ReadFile(s.receiptPath())
	if text := r.text(); string(old) != text && noted {
		res = slices.Insert(res, 0, Change{
			Kind:  Write,
			Path:  s.receiptPath(),
			Text:  text,
			About: "A list of what setup did, so that all of it can be removed again.",
		})
	}
	if r.Begun && (works || s.startable()) {
		r.Begun = false
		res = append(res, Change{
			Kind:  Finish,
			Path:  s.receiptPath(),
			Text:  r.text(),
			About: "Notes that setup got through. Without it the hub does not count as set up.",
		})
	}
	return res
}

// Doctor looks at all the hub needs, and says so also when setup could not make a plan.
func (s *Setup) Doctor(ctx context.Context) []Check {
	res, _, taken, err := s.inspect(ctx)
	for i, c := range res {
		// only here, since the page asks for another key by itself. A line that is in use, or says what to do, stays as it is
		if taken != nil && c.Name == keyCheck && c.State == Warn && len(c.Steps()) == 0 {
			res[i] = warn(keyCheck, c.Found+", and "+taken.Error(), "Run `agterm-hub setup --key KEY` with another key.")
		}
	}
	if s.receipt().Begun {
		res = append(res, fail("Setup", "it did not get through", "Run `agterm-hub setup` again."))
	}
	if err != nil {
		res = append(res, fail("Setup", "it cannot plan its changes: "+err.Error()))
	}
	return res
}

const keyCheck = "Key in agterm"

// agtermAt is the agterm that runs.
type agtermAt struct {
	tool string // agtermctl, "" when agterm does not answer or there is none
	fits bool   // it is new enough for the lines of the hub
}

func (a agtermAt) takesLines() bool { return a.tool != "" && a.fits }

func (s *Setup) checkAgterm(ctx context.Context) (c Check, runs, fits bool) {
	version, err := s.Agterm.Version(ctx)
	switch {
	case err != nil:
		return fail("agterm", "does not answer", "Start agterm, or run this in one of its terminals. The key and the start hook need it too."), false, false
	case Older(version, OldestAgterm):
		return fail("agterm", version, "Update agterm to "+OldestAgterm+" or later."), true, false
	default:
		return ok("agterm", version), true, true
	}
}

// checkLive looks for the mode without which agterm starts no program again in a pane, so neither a supervisor nor a task.
func (s *Setup) checkLive(ctx context.Context) Check {
	const title = "Live sessions in agterm"
	const again = "restart agterm. That ends what runs in its terminals now. After it, run `agterm-hub open` again."
	mode, err := s.Agterm.Restoring(ctx)
	switch {
	case err != nil:
		return warn(title, "agterm does not say whether they are on", "In the settings of agterm, under General, “Restore sessions” has to be “Live sessions”.")
	case mode.Active == agterm.Live:
		return ok(title, "on")
	case mode.Configured == agterm.Live && mode.Reason != "":
		return fail(title, "agterm cannot use them: "+mode.Reason, "The hub does not work without them.")
	case mode.Configured == agterm.Live:
		return fail(title, "they begin with the next start of agterm", "To turn them on, "+again)
	default:
		return fail(title, "turned off", "Without them the hub cannot start an agent. In the settings of agterm, under General, set “Restore sessions” to “Live sessions”, then "+again)
	}
}

// checkSkills is the skill for each agent that reads it from its own folder.
func (s *Setup) checkSkills(r *receipt) ([]Check, error) {
	text, err := s.skill("")
	if err != nil {
		return nil, err
	}
	var res []Check
	for _, a := range s.readers() {
		if !isFolder(a.home) {
			continue
		}
		title, path := "Skill for "+a.name, a.skill()
		if why := foreign(path); why != "" {
			res = append(res, warn(title, "another skill has its name").With(Change{
				Kind:  Leave,
				Path:  path,
				About: why + " Rename the one in " + filepath.Dir(path) + " and run setup again to get that of the hub.",
			}))
			continue
		}
		r.file(path)
		if r.edited(path, text) {
			res = append(res, s.kept(ok(title, "installed, with changes of your own"), path, text)...)
			continue
		}
		r.wrote(path, text)
		old, there := os.ReadFile(path) //nolint:gosec // a path of the hub's own skill
		if there == nil && string(old) == text {
			res = append(res, ok(title, "installed"))
			continue
		}
		found := "older than this program"
		if there != nil {
			found = "not installed"
		}
		res = append(res, warn(title, found).With(Change{
			Kind:  Write,
			Path:  path,
			Text:  text,
			About: "The skill with which " + a.name + " looks up tasks of the page.",
		}))
	}
	return res, nil
}

// kept is a check with a file that stays as the user made it. One that this program has a newer text for than the user
// said to keep it over is a check of its own.
func (s *Setup) kept(c Check, path, text string) []Check {
	stays := Change{Kind: Leave, Path: path, Text: text, About: editedWhy}
	known := s.receipt()
	if slices.Contains(known.Sums[path], sum(text)) {
		return []Check{c.With(stays)}
	}
	return []Check{c, warn(path, "changed by you, so the newer one of this program was not written").With(stays)}
}

func (s *Setup) checkKey(ctx context.Context, at agtermAt, r *receipt) (Check, error) {
	c := s.keyNow(ctx, at.tool, *r)
	if !at.takesLines() {
		return c, nil
	}
	changes, err := s.planKey(ctx, at.tool, r)
	return c.With(changes...), err
}

func (s *Setup) keyNow(ctx context.Context, tool string, r receipt) Check {
	const title = keyCheck
	path := s.noted(r, keymapFile)
	var keys keymap
	listed := false
	if tool != "" {
		if k, err := s.keymap(ctx, tool); err == nil {
			keys, path, listed = k, k.Path, true
		}
	}
	file, err := readLines(path)
	own, there := file.own()
	key := keyOf(own)
	switch {
	case err != nil || !there:
		return warn(title, "not installed")
	case strings.HasPrefix(own, "#"):
		return warn(title, "turned off in "+path, "Take the # off its line there, or run `agterm-hub open` to open the page.")
	case own != s.keyLine(key):
		return warn(title, "its line is not the one of this program")
	case key == "":
		return ok(title, "none, the page opens from the command palette")
	}
	if used, known := keys.command(name); listed && (!known || used == "") {
		return warn(title, key+" is not in use", "Run `agterm-hub setup --key KEY` with another key, since something else has this one.")
	}
	return ok(title, key)
}

func (s *Setup) checkStart(ctx context.Context, at agtermAt, r *receipt) Check {
	c := s.startNow(ctx, at.tool, *r)
	if !at.takesLines() {
		return c
	}
	return c.With(s.planStart(ctx, at.tool, r)...)
}

func (s *Setup) startNow(ctx context.Context, tool string, r receipt) Check {
	const title = "Start hook in agterm"
	path := s.noted(r, hooksFile)
	if tool != "" {
		if p, err := s.hooksPath(ctx, tool); err == nil {
			path = p
		}
	}
	file, err := readLines(path)
	own, there := file.own()
	const without = "without it the page does not come back after a start of agterm"
	switch {
	case err != nil || !there:
		return warn(title, "not installed, and "+without)
	case strings.HasPrefix(own, "#"):
		return warn(title, "turned off in "+path, "Take the # off its line there, since "+without+".")
	case own != s.startLine():
		return warn(title, "its line is not the one of this program")
	default:
		return ok(title, "installed")
	}
}

// noted is where setup found a file of agterm the last time.
func (s *Setup) noted(r receipt, file string) string {
	for _, path := range r.Files {
		if filepath.Base(path) == file {
			return path
		}
	}
	return s.confPath(file)
}

func (s *Setup) checkFolder() Check {
	const title = "State folder"
	info, err := os.Stat(s.Folder)
	switch {
	case os.IsNotExist(err):
		return ok(title, "not there yet, the first start makes it")
	case err != nil || !info.IsDir():
		return fail(title, s.Folder+" is no folder that can be read", "Move what is there out of the way.")
	case syscall.Access(s.Folder, 2|1) != nil:
		return fail(title, s.Folder+" cannot be written", "Run `chmod u+rwx "+Quote(s.Folder)+"`.")
	case info.Mode().Perm()&0o077 != 0:
		return warn(title, s.Folder+" is open to other users of this Mac", "Run `chmod 700 "+Quote(s.Folder)+"`.")
	default:
		return ok(title, s.Folder)
	}
}

func (s *Setup) checkServer(ctx context.Context) Check {
	const title = "Server"
	if s.Serving(ctx, filepath.Join(s.Folder, "hub.sock")) {
		return ok(title, "runs")
	}
	return warn(title, "does not run", "Press the key in agterm or run `agterm-hub open`, which starts it.")
}

func answers(ctx context.Context, socket string) bool {
	conn, err := (&net.Dialer{Timeout: time.Second}).DialContext(ctx, "unix", socket)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}
