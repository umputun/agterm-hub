// Package main is the program agterm-hub.
//
// It is two things in one. As "agterm-hub server" it is the server behind the page, which the key in agterm starts when
// none runs. With any other command it is a process that a user, a session or a hook of an agent runs. Most commands
// are sent to the server through its socket. Those that look up tasks, export the settings or set the hub up do their
// work by themselves.
//
// It reads the command line and where it was called from, and waits for a server that starts or hands over to another
// one. All else is in app/hub, and in app/setup to install, check and remove.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	log "github.com/go-pkgz/lgr"
	"github.com/jessevdk/go-flags"

	"github.com/umputun/agterm-hub/app/board"
	"github.com/umputun/agterm-hub/app/config"
	"github.com/umputun/agterm-hub/app/ctl"
	"github.com/umputun/agterm-hub/app/hub"
	"github.com/umputun/agterm-hub/app/proc"
	"github.com/umputun/agterm-hub/app/setup"
	"github.com/umputun/agterm-hub/app/store"
	"github.com/umputun/agterm-hub/app/words"
)

var revision = "unknown"

const (
	asksTime = 5 * time.Second
	awayTime = 15 * time.Second // how long a report waits for a server that starts or ends
	restTime = 2 * time.Second  // the same between two servers, when none is there
	awayStep = 200 * time.Millisecond
)

// options are the commands for a person. Those for sessions and scripts are told apart before, since their texts can
// begin with a dash.
type options struct {
	Version bool `short:"V" long:"version" description:"show the version"`

	Open    struct{} `command:"open" description:"open the page in this window of agterm, which the key does"`
	Restore struct{} `command:"restore" description:"bring the pages back, which agterm runs at its start"`
	Setup   struct {
		Key    string   `long:"key" value-name:"KEY" description:"the key that opens the page, such as cmd+shift+h"`
		Yes    bool     `long:"yes" description:"do not ask before the changes"`
		Remove struct{} `command:"remove" description:"take out all that setup installed. The tasks and the settings stay"`
	} `command:"setup" subcommands-optional:"yes" description:"install what the agents need, the skills and the key, after showing what changes"`
	Doctor  struct{} `command:"doctor" description:"check all that the hub needs"`
	Server  struct{} `command:"server" description:"run the server in this terminal. The key starts it by itself"`
	Stop    struct{} `command:"stop" description:"end the server. The key starts it again"`
	Restart struct{} `command:"restart" description:"end the server and start it again"`
	Judge   struct {
		Of struct {
			Link string `positional-arg-name:"LINK" required:"yes"`
		} `positional-args:"yes"`
	} `command:"judge" description:"try your rules on one PR, issue or discussion by its link: whether it needs you and why. It changes nothing"`
	Messages struct {
		With struct {
			Program string `positional-arg-name:"PROGRAM"`
		} `positional-args:"yes"`
	} `command:"messages" description:"try the program that reads your chats, that of the settings or another one: what it brings and what is wrong with it. It saves nothing and shows no message"`
	Export struct {
		To struct {
			Folder string `positional-arg-name:"FOLDER" required:"yes"`
		} `positional-args:"yes"`
	} `command:"export" description:"write the built-in settings and texts into a folder, to read or to copy from"`
}

// about ends the help, since the parser does not know these commands.
const about = `
Commands of the agent sessions:
  tasks [WORDS]     find tasks of this window
  task NUMBER       show one task
  add 'TITLE'       put this session on the page
  approval REVIEW   who approved a draft on the page
  ctl COMMAND       control tasks from a script, in JSON. See ctl --help
  stage, plan, need, answered, finish, moved, reply, history, message, new,
  tell              report on a task. Each says how it is used without arguments
  --caller NAME stands before any of them and names the agent that runs it
`

// what ctl ends with, which scripts count on
const (
	ctlRefused  = 1
	ctlNoAnswer = 2
)

// output is where a command writes to.
type output struct{ stdout, stderr io.Writer }

// place is where the program runs, all that it takes from its environment.
type place struct {
	home, config, state string
	program             string // as sessions and hooks call it
	caller              store.Caller
	slot, entrypoint    string
	agent               string // the name of the one that runs this
	socket              string // of agterm
	folder              string // the command was run in, "" when that is gone
}

// placeFrom reads the environment of an agent. Its name says only how to read that and gives it no rights.
func placeFrom(agent string, env func(string) string) (place, error) {
	conversation, entrypoint, err := hub.CallerOf(agent, env)
	if err != nil {
		return place{}, err //nolint:wrapcheck // for the caller
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return place{}, fmt.Errorf("find the home folder: %w", err)
	}
	executable, err := os.Executable()
	if err != nil {
		return place{}, fmt.Errorf("find this program: %w", err)
	}
	either := func(names ...string) string {
		for _, name := range names {
			if value := env(name); value != "" {
				return value
			}
		}
		return ""
	}
	p := place{
		home:       home,
		config:     env("AGTERM_HUB_CONFIG"),
		state:      env("AGTERM_HUB_STATE"),
		program:    setup.Program(executable),
		slot:       env("AGTERM_PANE"),
		entrypoint: entrypoint,
		agent:      agent,
		// agterm gives a session one name of each, and what a key or a hook of its own runs the other
		socket: either("AGT_SOCKET", "AGTERM_SOCKET"),
		caller: store.Caller{
			Window:       either("AGT_WINDOW_ID", "AGTERM_WINDOW_ID"),
			Session:      either("AGT_SESSION_ID", "AGTERM_SESSION_ID"),
			Pane:         env("AGTERM_PANE_ID"),
			Conversation: conversation,
		},
	}
	p.folder, _ = os.Getwd() // without one only the full folder of a project is taken
	if p.config == "" {
		p.config = filepath.Join(home, ".config", "agterm-hub")
	}
	if p.state == "" {
		p.state = filepath.Join(home, "Library", "Application Support", "agterm-hub")
	}
	if p.socket == "" {
		p.socket = filepath.Join(home, "Library", "Application Support", "agterm", "agterm.sock")
	}
	return p, nil
}

func export(own, folder string) (string, error) {
	folder, err := filepath.Abs(folder)
	if err == nil {
		own, err = filepath.Abs(own)
	}
	if err != nil {
		return "", fmt.Errorf("find the folder: %w", err)
	}
	to, errTo := os.Stat(folder)
	from, errFrom := os.Stat(own)
	if folder == own || errTo == nil && errFrom == nil && os.SameFile(to, from) {
		// a text there would stay as it is now, also when the hub gets a better one
		return "", errors.New("that is the folder of your settings. Export into another one and copy what you want to change")
	}
	written, err := (&config.Config{}).Export(folder)
	if err != nil {
		return "", err //nolint:wrapcheck // it says what it did
	}
	return fmt.Sprintf("%d files written into %s", len(written), folder), nil
}

func (p place) judge(ctx context.Context, link string) (string, error) {
	log.Setup(log.Out(os.Stderr), log.Err(io.Discard))
	params, err := p.params()
	if err != nil {
		return "", err
	}
	return hub.Judge(ctx, params, link) //nolint:wrapcheck // for the user
}

func (p place) messages(ctx context.Context, program string) (string, error) {
	params, err := p.params()
	if err != nil {
		return "", err
	}
	return hub.TryMessages(ctx, params, program) //nolint:wrapcheck // for the user
}

func (p place) params() (hub.Params, error) {
	cfg, err := config.Load(p.config)
	if err != nil {
		return hub.Params{}, err //nolint:wrapcheck // it says what it did
	}
	machine, _ := os.Hostname()
	return hub.Params{
		Folder:    p.state,
		Home:      p.home,
		Machine:   machine,
		Program:   p.program,
		Version:   revision,
		Config:    cfg,
		Run:       proc.Exec{},
		Client:    &http.Client{Timeout: 30 * time.Second},
		Pick:      hub.PickFolder,
		Installed: p.setupWith(cfg, "", p.socket),
		Setup:     func(key, socket string) hub.Setup { return p.setupWith(cfg, key, socket) },
	}, nil
}

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := run(ctx, os.Args[1:], os.Stdin, os.Stdout, os.Stderr)
	cancel()
	os.Exit(code)
}

// callerIn takes the name of the agent that runs a command from before that, where the instructions of the agent have
// it. Those from before there was one are for Claude Code.
func callerIn(args []string) (name string, rest []string, err error) {
	if len(args) == 0 || args[0] != words.CallerFlag {
		return hub.Usual, args, nil
	}
	if len(args) < 2 || args[1] == "" || strings.HasPrefix(args[1], "-") {
		return "", nil, errors.New(words.CallerFlag + " takes the name of the agent, before the command")
	}
	return args[1], args[2:], nil
}

func run(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	name, args, err := callerIn(args)
	at := place{}
	if err == nil {
		at, err = placeFrom(name, os.Getenv)
	}
	if err == nil && len(args) == 2 && args[0] == "hook" {
		return hub.RunHook(ctx, at.state, hub.Hook{
			Hook:       args[1],
			Entrypoint: at.entrypoint,
			Window:     at.caller.Window,
			Session:    at.caller.Session,
			PaneID:     at.caller.Pane,
			Slot:       at.slot,
			Program:    at.program,
			Parent:     os.Getppid,
		},
			hub.Streams{In: stdin, Out: stdout, Err: stderr})
	}
	if err == nil && len(args) > 0 && args[0] == ctl.Control {
		return at.control(ctx, args[1:], output{stdout, stderr})
	}
	said := ""
	if err == nil {
		said, err = at.command(ctx, args, stdin, stdout)
	}
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "agterm-hub:", err)
		return 1
	}
	if said != "" {
		_, _ = fmt.Fprintln(stdout, said)
	}
	return 0
}

// command runs any command but a hook, and gives what is left to print.
func (p place) command(ctx context.Context, args []string, stdin io.Reader, stdout io.Writer) (string, error) {
	if len(args) > 0 {
		switch name := args[0]; {
		case slices.Contains(hub.Lookups, name):
			params, err := p.params()
			if err != nil {
				return "", err
			}
			return hub.Look(ctx, params, p.caller, name, args[1:]) //nolint:wrapcheck // for the caller
		case name == ctl.Add:
			// a script that calls it wrongly hears so also where no hub runs
			if _, err := ctl.ParseAdding(args[1:]); err != nil {
				if help, ok := errors.AsType[*flags.Error](err); ok && help.Type == flags.ErrHelp {
					return strings.TrimSpace(help.Message), nil
				}
				return "", err //nolint:wrapcheck // for the caller
			}
			return p.ask(ctx, name, args[1:]...)
		case name == ctl.Asks:
			// the hook that asks holds up a session until it knows
			soon, cancel := context.WithTimeout(ctx, asksTime)
			defer cancel()
			return p.ask(soon, name, args[1:]...)
		case slices.Contains(board.Commands(false), name), slices.Contains(board.Commands(true), name):
			return p.ask(ctx, name, args[1:]...)
		}
	}
	return p.person(ctx, args, stdin, stdout)
}

// control runs a command of a program: JSON on stdout, each reason on stderr, and the code that says how it went.
func (p place) control(ctx context.Context, args []string, out output) int {
	fail := func(code int, err error) int {
		_, _ = fmt.Fprintln(out.stderr, "agterm-hub:", err)
		return code
	}
	c, err := ctl.ParseControl(args)
	if err != nil {
		if help, ok := errors.AsType[*flags.Error](err); ok && help.Type == flags.ErrHelp {
			_, _ = fmt.Fprintln(out.stdout, strings.TrimSpace(help.Message))
			return 0
		}
		return fail(ctlRefused, err)
	}
	said, err := p.send(ctx, ctl.Control, c.From(p.folder, args)...)
	switch {
	case errors.Is(err, ctl.ErrNoServer):
		return fail(ctlNoAnswer, errors.New("the hub does not run. Its key in agterm starts it"))
	case errors.Is(err, ctl.ErrNoAnswer), errors.Is(err, ctl.ErrStarting):
		return fail(ctlNoAnswer, err)
	case err != nil:
		return fail(ctlRefused, err)
	}
	_, _ = fmt.Fprintln(out.stdout, said)
	code := 0
	for _, why := range ctl.Refusals(said) {
		code = fail(ctlRefused, errors.New(why))
	}
	return code
}

// ask has the server run a command of a session or a hook, and says what it means for them when there is none.
func (p place) ask(ctx context.Context, name string, args ...string) (string, error) {
	said, err := p.send(ctx, name, args...)
	absent := errors.Is(err, ctl.ErrNoServer)
	// scripts run both of them also where nobody uses the hub
	if name == ctl.Asks || name == ctl.Add && absent {
		return said, nil
	}
	if absent {
		return said, errors.New("the hub does not run, so this is not recorded. Its key in agterm starts it")
	}
	return said, err
}

// send has the server run a command, and waits for one that takes over from another right now.
func (p place) send(ctx context.Context, name string, args ...string) (string, error) {
	request := ctl.Request{
		Name:       name,
		Args:       args,
		Caller:     p.caller,
		Agent:      p.agent,
		Entrypoint: p.entrypoint,
		Socket:     p.socket,
	}
	said, err := ctl.Run(ctx, hub.Socket(p.state), request)
	absent := errors.Is(err, ctl.ErrNoServer)
	waits := !slices.Contains([]string{ctl.Asks, ctl.Add, ctl.Control}, name) || hub.Held(p.state)
	if _, bad := os.Stat(filepath.Join(p.state, hub.Record)); bad == nil && waits {
		// a report must not get lost while another version takes over, while a script shall not wait for a hub nobody uses
		since := time.Now()
		for seen := since; absent && time.Since(seen) < restTime && time.Since(since) < awayTime && ctx.Err() == nil; absent = errors.Is(err, ctl.ErrNoServer) {
			time.Sleep(awayStep)
			if hub.Held(p.state) {
				seen = time.Now()
			}
			said, err = ctl.Run(ctx, hub.Socket(p.state), request)
		}
	}
	return said, err //nolint:wrapcheck // for the caller
}

func (p place) person(ctx context.Context, args []string, stdin io.Reader, stdout io.Writer) (string, error) {
	var opts options
	parser := flags.NewNamedParser("agterm-hub", flags.HelpFlag|flags.PassDoubleDash)
	parser.SubcommandsOptional = true
	if _, err := parser.AddGroup("Options", "", &opts); err != nil {
		return "", fmt.Errorf("read the commands: %w", err)
	}
	rest, err := parser.ParseArgs(args)
	if help, ok := errors.AsType[*flags.Error](err); ok && help.Type == flags.ErrHelp {
		return help.Message + about, nil
	}
	switch {
	case err != nil:
		return "", err //nolint:wrapcheck // for the user
	case len(rest) > 0:
		return "", fmt.Errorf("there is no command %s, see --help", rest[0])
	case opts.Version:
		return "agterm-hub " + revision, nil
	case parser.Active == nil:
		return "", errors.New("a command is missing, see --help")
	}
	switch parser.Active.Name {
	case "open":
		return "", p.open(ctx)
	case "restore":
		return "", p.restore(ctx)
	case "export":
		return export(p.config, opts.Export.To.Folder)
	case "judge":
		return p.judge(ctx, opts.Judge.Of.Link)
	case "messages":
		return p.messages(ctx, opts.Messages.With.Program)
	case "stop":
		return "", hub.Stop(ctx, p.state) //nolint:wrapcheck // for the user
	case "restart":
		return "", p.restart(ctx)
	case "server":
		return "", p.serve(ctx)
	case "doctor":
		return p.doctor(ctx)
	}
	return p.setup(ctx, opts.Setup.Key, opts.Setup.Yes, parser.Active.Active != nil, stdin, stdout)
}
