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

	"github.com/umputun/agterm-hub/app/agterm"
	"github.com/umputun/agterm-hub/app/board"
	"github.com/umputun/agterm-hub/app/config"
	"github.com/umputun/agterm-hub/app/forge"
	"github.com/umputun/agterm-hub/app/forge/program"

	"github.com/umputun/agterm-hub/app/screen"
	"github.com/umputun/agterm-hub/app/store"
	"github.com/umputun/agterm-hub/app/summary"
	"github.com/umputun/agterm-hub/app/transcript"
	"github.com/umputun/agterm-hub/app/web"
	"github.com/umputun/agterm-hub/app/words"
)

const (
	agtermSettings = "Library/Application Support/agterm/settings.json" // in the home folder
	deliveredTime  = 30 * time.Second
	zoneEvery      = time.Minute
)

// labels tell the mail of the hub from what the user typed in a session.
var labels = transcript.Labels{User: words.LabelTyped, Forward: words.LabelForwarded, Brief: words.LabelAdded, Notice: words.LabelNotice,
	Other: []string{words.LabelHub, words.LabelAsk}}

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
	if zone.at == nil || os.Getenv("TZ") != "" {
		return time.Now()
	}
	return time.Now().In(zone.at)
}

// reported matches a command by which a session reports. history only reads, and what goes to another session says
// nothing about its own task.
func reported(path string) *regexp.Regexp {
	names := slices.DeleteFunc(board.Commands(false), func(name string) bool { return slices.Contains([]string{"history", "tell", "new"}, name) })
	return regexp.MustCompile(regexp.QuoteMeta(filepath.Base(path)) + `['"]? (` + strings.Join(names, "|") + `)\b`)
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
	return p.client.Type(ctx, agterm.Input{Window: at.Window, Session: at.Session, Pane: cmp.Or(at.ID, at.Slot), Text: keys}) //nolint:wrapcheck // agterm says it well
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

// drafted are the items with an unsent text in any window.
func (s *Server) drafted() ([]int64, error) {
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
			if d.View == store.ViewAttention && d.Chat != 0 {
				res = append(res, d.Chat)
			}
		}
	}
	return res, nil
}

// folders are the config folders with conversation logs.
func folders(set config.Settings, home, codex string) []string {
	res := []string{filepath.Join(home, ".codex")}
	if dir := config.CodexHome(codex, home); dir != "" {
		res[0] = dir
	} else if dir := config.CodexHome(set.Codex, home); dir != "" && dir != res[0] {
		res = append(res, dir)
	}
	for _, a := range set.Accounts(home) {
		if !slices.Contains(res, a.Folder) {
			res = append(res, a.Folder)
		}
	}
	return res
}

func (s *Server) pageSettings() web.Settings {
	set := s.Config.Settings()
	_, err := exec.LookPath("revmux")
	return web.Settings{Gitea: set.GiteaHosts, Clock: set.AutopilotSeconds, Limits: set.LimitsCommand != "", Revmux: err == nil,
		Terminal: set.TerminalButton, Files: set.FilesButton, Switch: set.SwitchTasks, Setup: !s.ready(s.life)}
}

func (p Params) forgeSettings() forge.Settings {
	set := p.Config.Settings()
	return forge.Settings{Repos: set.GithubRepos, Hosts: forge.Hosts{GitLab: set.GitlabHosts, Gitea: set.GiteaHosts}, Minutes: set.ForgeMinutes, CheckoutFolders: set.CheckoutFolders,
		Judge: set.Judge, JudgePrivate: set.JudgePrivate, JudgeGitLab: set.JudgeGitlab, Models: set.JudgeModels, JevKeyFile: set.JevKeyFile, HiddenFolder: set.HiddenFolder,
		Claude: p.first(), Codex: set.Codex, Agy: set.Agy}
}

func (s *Server) summarySettings() summary.Settings {
	set := s.Config.Settings()
	return summary.Settings{On: set.Summaries, Model: set.SummaryModel, Claude: s.first()}
}

// first is the account whose Claude does small work for the hub itself.
func (p Params) first() config.Account {
	if accounts := p.Config.Settings().Accounts(p.Home); len(accounts) > 0 {
		return accounts[0]
	}
	return config.Account{}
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

const queueLimit = 10 * time.Second

// signalCodex queues a fixed prompt for the existing thread. Only its hook takes the mail.
func (s *Server) signalCodex(by store.Caller) error {
	ctx, cancel := context.WithTimeout(context.Background(), queueLimit)
	defer cancel()
	t, err := s.store.Reports(ctx, by)
	if err != nil {
		return fmt.Errorf("look up the Codex task: %w", err)
	}
	line := config.Launcher(t.Codex)
	if line == "" {
		return errors.New("cannot identify the Codex program for queue. Check the codex command")
	}
	_, err = s.Run.Run(ctx, program.Command{Model: config.Account{Line: line}, Dir: t.Project,
		Args: []string{"queue", "--thread", by.Conversation, "--message", transcript.CodexSignal}, Limit: queueLimit})
	if err != nil {
		return fmt.Errorf("queue a task notification: %s", program.Tail(err))
	}
	return nil
}
