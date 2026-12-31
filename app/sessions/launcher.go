package sessions

import (
	"regexp"
	"slices"
	"strings"

	"github.com/umputun/agterm-hub/app/agterm"
	"github.com/umputun/agterm-hub/app/config"
	"github.com/umputun/agterm-hub/app/hooks"
	"github.com/umputun/agterm-hub/app/transcript"
)

const (
	claudeName = "claude"
	codexName  = "codex"
	agyName    = "agy"
	ownMode    = "own" // the permission mode of the user's Claude settings
)

var (
	errNoClaude = refused("no command for Claude Code is set. Name the one that starts it in the settings of the hub, such as claude")

	plain = regexp.MustCompile(`^[\w@%+=:,./-]+$`)
)

// launchers are the commands of the settings that start agents.
type launchers struct {
	home       string
	claude     []config.Account // never empty
	supervisor string           // name of the program of its own command, "" without one
	codex, agy string
	mode       string
}

func (s *Sessions) launchers() (launchers, error) {
	set := s.p.Settings()
	res := launchers{home: s.p.Home, claude: set.Accounts(s.p.Home), codex: set.Codex, agy: set.Agy, mode: set.PermissionMode,
		supervisor: nameOf(set.SupervisorCommand)}
	if len(res.claude) == 0 {
		return launchers{}, errNoClaude
	}
	return res, nil
}

// known finds the command of a program. A plain claude can be the program behind any of them and counts as the first.
func (l launchers) known(program string) (config.Account, bool) {
	if i := slices.IndexFunc(l.claude, func(own config.Account) bool { return own.Name == program }); i >= 0 {
		return l.claude[i], true
	}
	if i := slices.IndexFunc(l.claude, func(own config.Account) bool { return nameOf(own.Line) == program }); i >= 0 {
		return l.claude[i], true
	}
	return l.claude[0], program == claudeName
}

// isClaude tells whether a program is one of the commands that start Claude Code.
func (l launchers) isClaude(program string) bool {
	_, ok := l.known(program)
	return ok || program != "" && program == l.supervisor
}

// inPane prefers the exact script over a plain executable with the same name.
func (l launchers) inPane(args []string) (config.Account, bool) {
	for _, own := range l.claude {
		if own.Runs(args, l.home) {
			return own, true
		}
	}
	return l.known(program(args))
}

// fresh is the Claude command of a session's left pane, the first one when it runs none.
func (l launchers) fresh(node agterm.Session) config.Account {
	own, _ := l.inPane(node.Program(agterm.Left))
	return own
}

// peer is the command that starts the agent of the right pane again, "" when none runs there.
func (l launchers) peer(node agterm.Session) string {
	switch name := program(node.Program(agterm.Right)); {
	case name == "":
		return ""
	case name == codexName || name == nameOf(l.codex):
		return l.codex
	case name == agyName || name == nameOf(l.agy):
		return l.agy
	default:
		if own, ok := l.inPane(node.Program(agterm.Right)); ok {
			return l.moded(own.Line)
		}
		return ""
	}
}

// moded is a command that starts a Claude in the permission mode of the settings.
func (l launchers) moded(line string) string {
	if l.mode == "" || l.mode == ownMode {
		return line
	}
	return line + " --permission-mode " + quoted(l.mode)
}

func program(args []string) string { return config.Foreground(args) }

// nameOf is the program that a command line starts, "" for none.
func nameOf(line string) string {
	if words := config.Command(line); len(words) > 0 {
		return config.Foreground(words)
	}
	return ""
}

// quoted makes one word of a text for a shell.
func quoted(text string) string {
	if plain.MatchString(text) {
		return text
	}
	return "'" + strings.ReplaceAll(text, "'", `'\''`) + "'"
}

// codex installs the hook for just this invocation. The signal carries no task text.
// The embedded server keeps the pane's environment, including on resume.
func (s *Sessions) codex(line string, o Opening) (agents, error) {
	cwd, id := o.Project, ""
	if o.How != nil {
		line, id = o.How.Launcher, o.How.Conversation
		if isDir(o.How.Cwd) {
			cwd = o.How.Cwd
		}
	}
	original := line
	args := config.Command(line)
	if len(args) == 0 {
		return agents{}, refused("no command for Codex is set")
	}
	if config.Launcher(line) == "" {
		return agents{}, refused("cannot identify the Codex program for queue. Use codex, an absolute path or node /path/codex.js. Package launchers such as npx are not supported")
	}
	if !slices.Contains(args, "--no-daemon") {
		line += " --no-daemon"
	}
	hook := hooks.CodexHook(quoted(s.p.Program))
	line += " -c " + quoted(hook)
	if id != "" {
		line += " resume " + quoted(id)
	}
	return agents{executor: original, left: line + " " + quoted(transcript.CodexSignal), cwd: cwd}, nil
}
