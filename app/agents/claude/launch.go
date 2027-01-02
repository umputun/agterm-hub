package claude

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"

	log "github.com/go-pkgz/lgr"

	"github.com/umputun/agterm-hub/app/agents"
	"github.com/umputun/agterm-hub/app/config"
	"github.com/umputun/agterm-hub/app/store"
)

// Name is what the record and the settings call Claude Code.
const Name = "claude"

const errNoCommand = store.RefusedError("no command for Claude Code is set. Name the one that starts it in the settings of the hub, such as claude")

const (
	ownMode = "own" // the permission mode of the user's Claude settings

	// noStatus takes the place of the program with which agterm's hooks for Claude Code set the status of a session. The
	// hub sets that of its own row, so this one does nothing. It has to be the path of a program: agterm gives it arguments.
	noStatus = "/usr/bin/true"

	// fallbackModel is what Claude Code goes on with by itself for an account that cannot use the model of the settings.
	fallbackModel = "sonnet"

	// trusts is the answer Claude Code offers before its first start in a folder. No hook runs before that.
	trusts = "Yes, I trust this folder"

	boxColumn = 2 // of the caret in an empty input box
)

var (
	// plain is a word no shell reads anything into, such as /home/user/app or a=b. Any other one is quoted.
	plain = regexp.MustCompile(`^[\w@%+=:,./-]+$`)
	// marked is the caret that starts a line, with the spaces before it: an input box, or the picked row of a menu.
	marked = regexp.MustCompile(`(?m)^[ \t]*❯`)
	// homeVariable matches the home folder as a variable of a shell, as $HOME in "--config=$HOME/a.json" or as ${HOME}, and
	// not $HOME_DIR.
	homeVariable = regexp.MustCompile(`\$\{HOME\}|\$HOME\b`)
)

// Command is the command of an account, in the permission mode of the settings.
func (a *Agent) Command(l agents.Launch) string {
	res := l.Launcher
	if mode := a.p.Settings().PermissionMode; mode != "" && mode != ownMode {
		res += " --permission-mode " + quoted(mode)
	}
	if l.ConversationID != "" {
		res += " --resume " + quoted(l.ConversationID)
	}
	return res
}

// Name is what the record and the settings call Claude Code.
func (a *Agent) Name() string { return Name }

// Interactive tells whether a command is from a Claude in a terminal. Its subagents have the same entry point.
func (a *Agent) Interactive(entrypoint string) bool { return entrypoint == "cli" }

// Runs tells whether a process is claude, or one of the commands of the settings.
func (a *Agent) Runs(args []string) bool {
	name := config.Program(args)
	if name == "" {
		return false
	}
	_, ok := a.known(args)
	return ok || name == Name || name == config.NameOf(a.p.Settings().SupervisorCommand)
}

// known is the account of a process. Of several with its program it is the one with the most arguments that the process
// begins with, else the first. A plain claude can be behind any account and counts as the first.
func (a *Agent) known(args []string) (own config.Account, ok bool) {
	accounts, program, runs, most := a.accounts(), config.Program(args), config.Started(args), 0
	if program == "" || len(accounts) == 0 {
		return config.Account{}, false
	}
	for _, one := range accounts {
		if config.NameOf(one.Line) != program {
			continue
		}
		if !ok {
			own, ok = one, true
		}
		words := config.Started(config.Command(one.Line))
		if len(words) > most && len(words) <= len(runs) && slices.EqualFunc(words[1:], runs[1:len(words)], a.same) {
			own, most = one, len(words)
		}
	}
	if !ok && program == Name {
		return accounts[0], true
	}
	return own, ok
}

// same compares two arguments. A shell puts the home folder in place of ~ and $HOME before the program gets them.
func (a *Agent) same(one, other string) bool {
	full := func(word string) string {
		if word == "~" || strings.HasPrefix(word, "~/") {
			return a.p.Home + word[1:]
		}
		return homeVariable.ReplaceAllLiteralString(word, a.p.Home)
	}
	return full(one) == full(other)
}

// Launcher is the account of the process beside the new work, else the first one. Once the week of that is full, it is the
// first one with room.
func (a *Agent) Launcher(ctx context.Context, args []string, limits func(ctx context.Context) (agents.Limits, error)) (string, error) {
	set := a.p.Settings()
	accounts := set.Accounts(a.p.Home)
	if len(accounts) == 0 {
		return "", errNoCommand
	}
	own := accounts[0]
	if known, ok := a.known(args); ok {
		own = known
	}
	if limits == nil || len(accounts) == 1 {
		return own.Line, nil
	}
	l, err := limits(ctx)
	if err != nil {
		log.Printf("[WARN] the limits cannot be read, a new session stays on %s: %v", own.Name, err)
		return own.Line, nil
	}
	return a.withRoom(accounts, own, l).Line, nil
}

// withRoom goes by what is known. An account without a number counts as one with room, and is never switched to.
func (a *Agent) withRoom(accounts []config.Account, own config.Account, l agents.Limits) config.Account {
	if l.Used[own.Name] < l.Full {
		return own
	}
	for _, other := range accounts {
		if percent, ok := l.Used[other.Name]; ok && percent < l.Full {
			return other
		}
	}
	return own
}

// Instead is the account that new tasks of a full one start on.
func (a *Agent) Instead(l agents.Limits) map[string]string {
	res, accounts := map[string]string{}, a.accounts()
	for _, own := range accounts {
		if other := a.withRoom(accounts, own, l); other.Name != own.Name {
			res[own.Name] = other.Name
		}
	}
	return res
}

// Again starts the same account anew. A plain claude can be behind any of them, and then its conversation tells which.
func (a *Agent) Again(pane string, args []string) string {
	own, ok := a.known(args)
	if !ok {
		return ""
	}
	line := own.Line
	if config.Program(args) == Name {
		if lines := a.Launchers(a.Conversation(pane)); len(lines) > 0 && !slices.Contains(lines, line) {
			line = lines[0]
		}
	}
	return a.Command(agents.Launch{Launcher: line})
}

// supervises is what starts the supervisor: its own command, else on the account it had, else with the first one.
func (a *Agent) supervises(had string) (string, error) {
	accounts := a.accounts()
	if len(accounts) == 0 {
		return "", errNoCommand
	}
	line := accounts[0].Line
	if slices.ContainsFunc(accounts, func(own config.Account) bool { return own.Line == had }) {
		line = had
	}
	return cmp.Or(a.p.Settings().SupervisorCommand, line), nil
}

// Supervisor has the model and the effort of the settings. As project instructions its rules stay over a compaction, and
// the settings in its folder hold however that Claude is started again.
func (a *Agent) Supervisor(had string, b agents.Brief) (agents.Supervisor, error) {
	line, err := a.supervises(had)
	if err != nil {
		return agents.Supervisor{}, err
	}
	settings, err := json.MarshalIndent(map[string]any{
		"env": map[string]string{"AGTERM_STATUS_WRAPPER": noStatus},
		// it looks into projects outside its own folder. What goes out, such as WebFetch, still asks: it reads strangers' words
		"permissions": map[string][]string{"allow": {"Read", "Grep", "Glob"}},
	}, "", "  ")
	if err != nil {
		return agents.Supervisor{}, fmt.Errorf("make the settings of the supervisor: %w", err)
	}
	return agents.Supervisor{
		Command: a.supervise(line),
		Files: map[string]string{"CLAUDE.md": b.Rules, ".claude/agents/chat.md": a.definition(b.Chats),
			".claude/settings.json": string(settings) + "\n"},
	}, nil
}

func (a *Agent) supervise(line string) string {
	set := a.p.Settings()
	if set.SupervisorModel != "" {
		line += " --model " + quoted(set.SupervisorModel)
		if set.SupervisorModel != fallbackModel {
			line += " --fallback-model " + fallbackModel
		}
	}
	if set.SupervisorEffort != "" {
		line += " --effort " + quoted(set.SupervisorEffort)
	}
	return line
}

// Readiness looks for the question about the folder and for an empty input box.
func (a *Agent) Readiness(ctx context.Context, t agents.Terminal) (agents.Readiness, error) {
	text, err := t.Text(ctx)
	if err != nil {
		return agents.Starting, err //nolint:wrapcheck // the terminal says what it read
	}
	// its answers have the mark of an input box, so it comes first
	if a.AsksTrust(text) {
		return agents.AsksTrust, nil
	}
	// the picked row of a menu holds the caret in the column of an empty input box, but it is indented
	rows := marked.FindAllString(text, -1)
	if len(rows) == 0 || rows[len(rows)-1] != "❯" {
		return agents.Starting, nil
	}
	column, err := t.Caret(ctx)
	if err != nil || column != boxColumn {
		return agents.Starting, err //nolint:wrapcheck // the terminal says what it read
	}
	return agents.Ready, nil
}

// AsksTrust looks for the answer that only this question has.
func (a *Agent) AsksTrust(text string) bool { return strings.Contains(text, trusts) }

// quoted makes one word of a text for a shell.
func quoted(text string) string {
	if plain.MatchString(text) {
		return text
	}
	return "'" + strings.ReplaceAll(text, "'", `'\''`) + "'"
}
