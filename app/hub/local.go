package hub

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	log "github.com/go-pkgz/lgr"

	"github.com/umputun/agterm-hub/app/agents"
	"github.com/umputun/agterm-hub/app/agents/agy"
	"github.com/umputun/agterm-hub/app/agents/claude"
	"github.com/umputun/agterm-hub/app/agents/codex"
	"github.com/umputun/agterm-hub/app/agents/local"
	"github.com/umputun/agterm-hub/app/agents/screen"
	"github.com/umputun/agterm-hub/app/agterm"
	"github.com/umputun/agterm-hub/app/board"
	"github.com/umputun/agterm-hub/app/config"
	"github.com/umputun/agterm-hub/app/ctl"
	"github.com/umputun/agterm-hub/app/inbox"
	"github.com/umputun/agterm-hub/app/inbox/forge"
	"github.com/umputun/agterm-hub/app/inbox/messages"
	"github.com/umputun/agterm-hub/app/proc"
	"github.com/umputun/agterm-hub/app/store"
	"github.com/umputun/agterm-hub/app/summary"
	"github.com/umputun/agterm-hub/app/web"
	"github.com/umputun/agterm-hub/app/words"
)

const (
	agtermSettings = "Library/Application Support/agterm/settings.json" // in the home folder
	deliveredTime  = 30 * time.Second
	zoneEvery      = time.Minute
)

// zone is the one of this Mac, which changes on a journey while Go keeps that of the start of the program.
var zone struct {
	sync.Mutex
	name   string
	at     *time.Location
	looked time.Time
}

func now() time.Time {
	zone.Lock()
	defer zone.Unlock()
	if time.Since(zone.looked) >= zoneEvery {
		zone.looked = time.Now()
		link, err := os.Readlink("/etc/localtime")
		if _, name, ok := strings.Cut(link, "/zoneinfo/"); err == nil && ok && name != zone.name {
			if at, err := time.LoadLocation(name); err == nil {
				zone.name, zone.at = name, at
			}
		}
	}
	if zone.at == nil || os.Getenv("TZ") != "" { //nolint:forbidigo // what Go itself goes by
		return time.Now()
	}
	return time.Now().In(zone.at)
}

// reported matches a command by which a session reports. history and message only read, and what goes to another
// session says nothing about its own task.
func reported(program string) *regexp.Regexp {
	names := slices.DeleteFunc(board.Commands(false), func(name string) bool { return slices.Contains([]string{"history", "message", "tell", "new"}, name) })
	return regexp.MustCompile(regexp.QuoteMeta(filepath.Base(program)) + `['"]? (?:` + words.CallerFlag + ` [a-z][a-z0-9-]* )?(` + strings.Join(names, "|") + `)\b`)
}

// agterms are the clients by socket. Each joins the reads of the tree that come at once, so there is one for a socket.
type agterms struct {
	mu      sync.Mutex
	clients map[string]*agterm.Client
}

func (a *agterms) at(socket string) *agterm.Client {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.clients == nil {
		a.clients = map[string]*agterm.Client{}
	}
	if a.clients[socket] == nil {
		a.clients[socket] = agterm.New(socket)
	}
	return a.clients[socket]
}

// panes are the terminals of a window with their keyboard.
type panes struct {
	screen.Terminal
	client *agterm.Client
}

// Type sends a text as key presses, to the pane that was read, also when the two sides changed places since.
func (p panes) Type(ctx context.Context, at screen.Pane, keys string) error {
	input := agterm.Input{
		Window:  at.Window,
		Session: at.Session,
		Pane:    cmp.Or(at.ID, at.Slot),
		Text:    keys,
	}
	return p.client.Type(ctx, input) //nolint:wrapcheck // agterm says it well
}

// reveal shows a file in Finder.
func reveal(ctx context.Context, path string) error {
	if err := exec.CommandContext(ctx, "/usr/bin/open", "-R", path).Run(); err != nil { //nolint:gosec // -R runs nothing of it
		return fmt.Errorf("show it in Finder: %w", err)
	}
	return nil
}

// delivered runs the command the user has for a text that a session took from the page.
func (s *Server) delivered(m store.Message) {
	command := s.Config.Settings().DeliveredCommand
	if command == "" || m.Kind != store.MailUser && m.Kind != store.MailForward {
		return
	}
	s.telling.Add(1)
	go func() {
		defer s.telling.Add(-1)
		ctx, cancel := context.WithTimeout(s.life, deliveredTime)
		defer cancel()
		run := exec.CommandContext(ctx, "/bin/sh", "-c", command) //nolint:gosec // it is a setting of the user
		run.Env = append(os.Environ(), "AGTERM_HUB_SESSION="+m.Session, "AGTERM_HUB_PANE="+m.Pane, "AGTERM_HUB_CONVERSATION="+m.Conversation)
		if m.Task != nil {
			run.Env = append(run.Env, "AGTERM_HUB_TASK="+strconv.FormatInt(*m.Task, 10))
		}
		// what it starts ends with it
		run.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		run.Cancel = func() error { return syscall.Kill(-run.Process.Pid, syscall.SIGKILL) }
		run.WaitDelay = time.Second
		if err := run.Run(); err != nil {
			log.Printf("[WARN] delivered-command: %v", err)
		}
	}()
}

// drafted are the items of a list with an unsent text in any window, by their numbers there.
func (s *Server) drafted(list string) ([]int64, error) {
	hubs, err := s.store.Hubs(context.Background())
	if err != nil {
		return nil, err //nolint:wrapcheck // the record says what it did
	}
	var res []int64
	for _, h := range hubs {
		drafts, err := s.store.Drafts(context.Background(), h.Window)
		if err != nil {
			return nil, err //nolint:wrapcheck // the record says what it did
		}
		for _, d := range drafts {
			// a box that was emptied keeps its row
			if name, number := inbox.ID(d.Item).Split(); name == list && strings.TrimSpace(d.Text) != "" {
				res = append(res, number)
			}
		}
	}
	return res, nil
}

// coder is Claude Code, so far the one agent that works and supervises. live is nil without a server. Another agent has to
// be named here, in Server.open and Look, which put the agents together, in CallerOf and SessionEnv, and in SetupAgents.
func (p Params) coder(live *claude.Live) *claude.Agent {
	return claude.New(claude.Params{
		Settings: p.Config.Settings,
		Home:     p.Home,
		Reported: reported(p.Program),
		Live:     live,
	})
}

// CallerOf is what the environment of a command says of the agent of this name that runs it.
func CallerOf(name string, env func(string) string) (conversation, entrypoint string, err error) {
	if name != claude.Name {
		return "", "", store.RefusedError(fmt.Sprintf("%v: %q", agents.ErrUnknown, name))
	}
	conversation, entrypoint = claude.Caller(env)
	return conversation, entrypoint, nil
}

// SessionEnv are the variables by which the agents tell their session, which no program of the server may get.
func SessionEnv() []string { return claude.SessionEnv() }

// Hook is the process of a hook of a session. The hooks that are installed name no agent, and are those of Claude Code.
type Hook = claude.Call

// Streams are what the process of a hook reads and writes.
type Streams = claude.Streams

// RunHook runs a hook from start to end and returns its exit code.
func RunHook(ctx context.Context, state string, h Hook, std Streams) int {
	h.Commands = slices.Concat(board.Commands(false), board.Commands(true), Lookups, []string{ctl.Add})
	return claude.RunHook(ctx, Socket(state), h, std)
}

func (s *Server) pageSettings() web.Settings {
	set := s.Config.Settings()
	_, err := exec.LookPath("revmux")
	return web.Settings{
		Gitea:    set.GiteaHosts,
		Clock:    set.AutopilotSeconds,
		Limits:   set.LimitsCommand != "",
		Revmux:   err == nil,
		Terminal: set.TerminalButton,
		Files:    set.FilesButton,
		Switch:   set.SwitchTasks,
		Opens:    set.OpenNewTask,
		Setup:    !s.ready(s.life),
	}
}

func (p Params) forgeSettings() forge.Settings {
	set := p.Config.Settings()
	res := forge.Settings{
		Repos:           set.GithubRepos,
		Hosts:           forge.Hosts{GitLab: set.GitlabHosts, Gitea: set.GiteaHosts},
		Minutes:         set.ForgeMinutes,
		CheckoutFolders: set.CheckoutFolders,
		Judge:           set.Judge,
		JudgePrivate:    set.JudgePrivate,
		JudgeGitLab:     set.JudgeGitlab,
		Models:          set.JudgeModels,
		JevKeyFile:      set.JevKeyFile,
		Home:            p.Home,
		HiddenFolder:    set.HiddenFolder,
		Agents: map[string]forge.Asker{
			"claude": claude.Headless{Run: p.Run, Command: p.first()},
			"codex":  codex.Headless{Run: p.Run, Command: p.model(set.Codex, "")},
			"agy":    agy.Headless{Run: p.Run, Command: p.model(set.Agy, "")},
		},
	}
	own := local.Headless{URL: set.LocalURL, KeyFile: set.LocalKeyFile, Home: p.Home}
	res.Agents[localJudge] = own
	if set.LocalFallback != "none" {
		res.Agents[localJudge] = spared{Headless: own, spare: res.Agent(set.LocalFallback)}
	}
	return res
}

// spared is the local model with an agent that answers while its server is down.
type spared struct {
	local.Headless
	spare forge.Agent
}

// Ask gives the answer of the local model, or of the agent, which has a model of its own.
func (s spared) Ask(ctx context.Context, p agents.Prompt) ([]byte, error) {
	first := p
	// a caller that stops by itself, as for a repo, would leave the agent no time
	if at, ends := ctx.Deadline(); ends {
		first.Limit = min(p.Limit, time.Until(at)) / 2
	}
	said, err := s.Headless.Ask(ctx, first)
	if !errors.Is(err, local.ErrDown) {
		return said, err //nolint:wrapcheck // it says who failed
	}
	log.Printf("[WARN] %s, so %s is asked", proc.Tail(err), s.spare.Name)
	p.Model = s.spare.Model
	return s.spare.Asker.Ask(ctx, p) //nolint:wrapcheck // the same
}

// messageSettings are those of the list of messages. Its judge is set up like those of the forges.
func (p Params) messageSettings() messages.Settings {
	set := p.Config.Settings()
	judge := p.forgeSettings().Agent(set.JudgeMessages)
	return messages.Settings{
		Command:   set.MessagesCommand,
		Minutes:   set.ForgeMinutes,
		Wait:      set.MessagesWaitMinutes,
		Judge:     judge.Asker,
		JudgeName: judge.Name,
		Model:     judge.Model,
	}
}

func (s *Server) summarySettings() summary.Settings {
	set := s.Config.Settings()
	return summary.Settings{
		On:    set.Summaries,
		Model: set.SummaryModel,
		Asker: claude.Headless{Run: s.Run, Command: s.first()},
	}
}

// first is the account of Claude Code that does small work for the hub itself.
func (p Params) first() proc.Model {
	if accounts := p.Config.Settings().Accounts(p.Home); len(accounts) > 0 {
		return p.model(accounts[0].Line, accounts[0].Folder)
	}
	return proc.Model{}
}

// model is a command that gets no login of Claude Code from the variables of this program. Folder is that of its account,
// "" for another agent.
func (p Params) model(line, folder string) proc.Model {
	return proc.Model{Line: line, Env: claude.LoginEnv(os.Environ(), folder, p.Home)}
}

// watched reads the settings again once their file changed.
type watched struct {
	config  *config.Config
	changed func()
	seen    time.Time
}

func newWatched(c *config.Config, changed func()) *watched {
	w := &watched{config: c, changed: changed}
	w.seen = w.at()
	return w
}

// at is when the file was written, zero while there is none.
func (w *watched) at() time.Time {
	info, err := os.Stat(filepath.Join(w.config.Dir(), config.File))
	if err != nil {
		return time.Time{}
	}
	return info.ModTime()
}

func (w *watched) look() {
	at := w.at()
	if at.Equal(w.seen) {
		return
	}
	w.seen = at
	if err := w.config.Reload(); err != nil {
		log.Printf("[WARN] the settings stay as they were: %v", err)
		return
	}
	w.changed()
}
