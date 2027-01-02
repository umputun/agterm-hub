// Package claude is Claude Code as an agents.Agent: the commands and accounts that start it, what its screen says before
// a hook runs, the logs of its conversations, and the mail to its sessions. What has to be installed for it is in the
// package plugin.
package claude

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/umputun/agterm-hub/app/agents"
	"github.com/umputun/agterm-hub/app/agents/claude/internal/hooks"
	"github.com/umputun/agterm-hub/app/agents/claude/internal/transcript"
	"github.com/umputun/agterm-hub/app/config"
	"github.com/umputun/agterm-hub/app/words"
)

const logExt = ".jsonl"

// labels tell the mail of the hub from what the user typed in a session.
var labels = transcript.Labels{User: words.LabelTyped, Forward: []string{words.LabelForwarded, words.LabelForwardedOnce},
	Brief: words.LabelAdded, Notice: words.LabelNotice, Other: []string{words.LabelHub, words.LabelAsk, words.LabelAskOnce, words.LabelProgram}}

// Params are what an Agent works with.
type Params struct {
	Settings func() config.Settings
	Home     string         // the home folder of the user
	Reported *regexp.Regexp // matches the command of a report to the hub, nil for none
	Live     *Live          // nil outside of the server, where every log is looked for and nothing runs
}

// Agent is Claude Code on all accounts of the settings. It is safe for concurrent use.
type Agent struct {
	p      Params
	logs   *transcript.Reader
	broker *hooks.Broker // what the hooks told, nil without a server
}

// New makes an Agent. With Live it takes up what the last server knew of the running ones.
func New(p Params) *Agent {
	a := &Agent{p: p, logs: transcript.New(labels, p.Reported)}
	if l := p.Live; l != nil {
		a.broker = hooks.New(hooks.Params{Store: l.Store, Words: l.Words(a), Path: l.Path, Serves: l.Serves, Now: l.Now, After: l.After})
	}
	return a
}

// Turn is the last turn of a conversation.
func (a *Agent) Turn(conversation string, typed bool) (agents.Turn, error) {
	look := transcript.Look{Typed: typed}
	if a.broker != nil {
		look.Asked = a.broker.Asked(conversation)
	}
	return a.logs.Turn(a.log(conversation), look) //nolint:wrapcheck // it says what it did
}

// SubagentSeen is when the log of a subagent was last written, which goes on after the turn of its Claude was cut off.
func (a *Agent) SubagentSeen(conversation, subagent string) float64 {
	path := a.log(conversation)
	if path == "" || subagent == "" || subagent != filepath.Base(subagent) {
		return 0
	}
	info, err := os.Stat(filepath.Join(strings.TrimSuffix(path, logExt), "subagents", "agent-"+subagent+logExt))
	if err != nil {
		return 0
	}
	return float64(info.ModTime().UnixNano()) / 1e9
}

// Skills are those of the first conversation with a list. Claude Code writes none before the first turn, and until then
// that of the newest other log beside the last one counts.
func (a *Agent) Skills(conversations ...string) ([]agents.Skill, error) {
	last := ""
	for _, conversation := range conversations {
		if last = a.log(conversation); last == "" {
			continue
		}
		if res, err := transcript.Skills(last); err != nil || len(res) > 0 {
			return res, err //nolint:wrapcheck // it says what it did
		}
	}
	if last == "" {
		return []agents.Skill{}, nil
	}
	return transcript.SkillsBefore(last) //nolint:wrapcheck // it says what it did
}

// Facts reads the logs of these conversations on all accounts.
func (a *Agent) Facts(ctx context.Context, conversations []string, spans []agents.Span) (agents.Facts, bool, error) {
	found, ok, err := transcript.ReadFacts(ctx, transcript.Work{Folders: a.folders(), Conversations: conversations, Spans: spans})
	if err != nil {
		return agents.Facts{}, false, err //nolint:wrapcheck // it says what it did
	}
	res := agents.Facts{Answered: found.Answered, Rounds: found.Rounds, PRs: found.PRs, Models: found.Models, Efforts: found.Efforts, Tokens: found.Tokens}
	for _, folder := range found.Folders {
		if name := a.account(folder); name != "" {
			res.Accounts = append(res.Accounts, name)
		}
	}
	return res, ok, nil
}

// Record is the log of a conversation on any account.
func (a *Agent) Record(conversation string) string {
	path, _ := transcript.Find(a.folders(), conversation)
	return path
}

// Launchers are those of the accounts a log lies with, which alone can resume it.
func (a *Agent) Launchers(conversation string) []string {
	path := a.log(conversation)
	if info, err := os.Stat(path); err != nil || !info.Mode().IsRegular() {
		return nil
	}
	var res []string
	for _, own := range a.accounts() {
		if inside(filepath.Join(own.Folder, "projects"), path) {
			res = append(res, own.Line)
		}
	}
	return res
}

// Folder is the last one in a log, which can be a worktree while its pane is still in the checkout.
func (a *Agent) Folder(conversation string) (string, error) {
	path := a.log(conversation)
	if path == "" {
		return "", nil
	}
	return transcript.Cwd(path) //nolint:wrapcheck // it says what it did
}

// log is the file of a conversation, "" for none. A hook knows it before it is written, and of two the one in use.
func (a *Agent) log(conversation string) string {
	if conversation == "" {
		return ""
	}
	if a.broker != nil {
		if path := a.broker.Log(conversation); path != "" {
			return path
		}
	}
	return a.Record(conversation)
}

func (a *Agent) accounts() []config.Account { return a.p.Settings().Accounts(a.p.Home) }

// account is the name of the first command that uses a config folder, "" for none.
func (a *Agent) account(folder string) string {
	for _, own := range a.accounts() {
		if own.Folder == folder {
			return own.Name
		}
	}
	return ""
}

// folders are the config folders of all accounts, each once.
func (a *Agent) folders() []string {
	var res []string
	for _, own := range a.accounts() {
		if !slices.Contains(res, own.Folder) {
			res = append(res, own.Folder)
		}
	}
	return res
}

// inside tells whether a file is in a folder, also when a link leads to one of them.
func inside(folder, file string) bool {
	return under(folder, file) || under(resolved(folder), resolved(file))
}

func under(folder, file string) bool {
	rel, err := filepath.Rel(folder, file)
	return err == nil && filepath.IsLocal(rel)
}

func resolved(path string) string {
	if at, err := filepath.EvalSymlinks(path); err == nil {
		return at
	}
	return path
}
