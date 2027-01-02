package sessions

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	log "github.com/go-pkgz/lgr"

	"github.com/umputun/agterm-hub/app/agents"
	"github.com/umputun/agterm-hub/app/agterm"
	"github.com/umputun/agterm-hub/app/config"
)

const (
	readyWait = 30 * time.Second
	askWait   = 10 * time.Minute // the answer is the user's
	boxLines  = 40
	askNote   = "The supervisor is not ready yet. Answer what it asks, and trust the folder of the hub. The page opens after that"
)

var (
	// notFound is what the shells say of a command that is not there.
	notFound = regexp.MustCompile(`(?i)not found|unknown command|no such file`)
)

// starting is the supervisor from its start until its input box is on the screen.
type starting struct {
	session string
	command string
	agent   agents.Agent

	awaited  bool // the user opened the hub, so its session may come to the front
	asked    bool // the user was told to answer the agent
	deadline time.Time
}

// ready waits for the input box of an agent that was just started. Its program alone says nothing: a script around it
// runs before anything is drawn.
func (w site) ready(ctx context.Context, s starting) error {
	s.deadline = time.Now().Add(readyWait)
	defer func() {
		if s.asked {
			w.unask(ctx, s.session)
		}
	}()
	for {
		node, ok, err := w.find(ctx, s.session)
		if err != nil {
			return err
		}
		if !ok {
			return errClosed
		}
		done, err := w.look(ctx, &s, node)
		if err != nil || done {
			return err
		}
		if !time.Now().Before(s.deadline) {
			if s.asked || !s.awaited || !s.agent.Runs(node.Program(agterm.Left)) {
				return s.late(node)
			}
			// an agent that never ran asks for more than the folder, such as a login
			if err := w.ask(ctx, &s); err != nil {
				return err
			}
		}
		if err := pause(ctx); err != nil {
			return err
		}
	}
}

func (w site) look(ctx context.Context, s *starting, node agterm.Session) (bool, error) {
	runs := s.agent.Runs(node.Program(agterm.Left))
	if s.asked && !runs {
		return false, errors.New("the supervisor ended before it was ready. Open the hub again, answer what it asks, and trust the folder of the hub")
	}
	box := paneOf{site: w, session: s.session, lines: boxLines}
	if !runs {
		text, err := box.Text(ctx)
		if err != nil {
			return false, err
		}
		return false, s.missing(node, text)
	}
	is, err := s.agent.Readiness(ctx, box)
	if err != nil {
		return false, fmt.Errorf("look whether the supervisor is ready: %w", err)
	}
	if is == agents.AsksTrust {
		return false, w.ask(ctx, s)
	}
	return is == agents.Ready, nil
}

// paneOf is the left pane of a session, as its agent looks at it.
type paneOf struct {
	site
	session string
	lines   int // 0 for the whole screen
}

// Text is what is on its screen.
func (p paneOf) Text(ctx context.Context) (string, error) {
	res, err := p.site.Text(ctx, agterm.TextRequest{
		Window:  p.window,
		Session: p.session,
		Pane:    agterm.Left,
		Lines:   p.lines,
	})
	if err != nil {
		return "", fmt.Errorf("read the screen of the session: %w", err)
	}
	return res, nil
}

// Caret is the column of its caret.
func (p paneOf) Caret(ctx context.Context) (int, error) {
	res, err := p.Cursor(ctx, p.window, p.session, agterm.Left)
	if err != nil {
		return 0, fmt.Errorf("read the caret of the session: %w", err)
	}
	return res, nil
}

// ask brings an agent that asks something in front of the user, once.
func (w site) ask(ctx context.Context, s *starting) error {
	if s.asked {
		return nil
	}
	if err := w.SelectSession(ctx, w.window, s.session); err != nil {
		return fmt.Errorf("the supervisor asks something in the session %s. Answer it there, then open the hub again: %w", hubName, err)
	}
	s.asked, s.deadline = true, time.Now().Add(askWait)
	hud := agterm.HUD{
		Window:  w.window,
		Session: s.session,
		Message: hubName,
		Detail:  askNote,
	}
	if err := w.OpenHUD(ctx, hud); err != nil {
		log.Printf("[WARN] say what to answer: %v", err)
	}
	return nil
}

func (w site) unask(ctx context.Context, session string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cleanupWait)
	defer cancel()
	if err := w.CloseHUD(ctx, w.window, session); err != nil {
		log.Printf("[WARN] take the note about the question away: %v", err)
	}
}

// missing is an error once the shell says that it does not know the command. A shell that is still starting says other
// things.
func (s *starting) missing(node agterm.Session, text string) error {
	if node.Shell(agterm.Left) == "" {
		return nil
	}
	words := config.Command(s.command)
	if len(words) == 0 {
		return nil
	}
	name := filepath.Base(words[0])
	for line := range strings.Lines(text) {
		if strings.Contains(line, name) && notFound.MatchString(line) {
			return fmt.Errorf("there is no command %s in your shell. Install the agent, or name the command that starts it in the settings of the hub", name)
		}
	}
	return nil
}

func (s *starting) late(node agterm.Session) error {
	switch {
	case s.asked:
		return fmt.Errorf("the supervisor was not ready within %.0f minutes. Answer what it asks in the session %s, then open the hub again",
			askWait.Minutes(), hubName)
	case node.Shell(agterm.Left) != "":
		return fmt.Errorf("the supervisor did not start with %s. Try that command in a terminal, then open the hub again", s.command)
	default:
		return fmt.Errorf("the supervisor was not ready within %.0f seconds. Look at what it asks in the session %s, then open the hub again",
			readyWait.Seconds(), hubName)
	}
}
