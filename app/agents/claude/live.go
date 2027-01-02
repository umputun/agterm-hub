package claude

import (
	"context"
	"encoding/json"
	"net"

	log "github.com/go-pkgz/lgr"

	"github.com/umputun/agterm-hub/app/agents"
	"github.com/umputun/agterm-hub/app/agents/claude/internal/hooks"
	"github.com/umputun/agterm-hub/app/store"
)

// Live is what an Agent needs to follow the running Claudes and to bring them their mail. There is one for a server,
// since a session can move between its windows.
type Live struct {
	Store  hooks.Store
	Words  func(a agents.Agent) Words // the texts as this agent reads them
	Path   string                     // the file that keeps what is known over a restart of the server
	Serves func(window string) bool   // whether a window has a hub
	Now    func() float64
	After  func(m store.Message) // told of each message that a session got, may be nil
}

// Words fill what a session is mailed.
type Words = hooks.Words

// Call is what the process of a hook knows of its session and of the hub.
type Call = hooks.Env

// Streams are what the process of a hook reads and writes.
type Streams = hooks.Streams

// RunHook is the process of a hook from start to end and returns its exit code.
func RunHook(ctx context.Context, socket string, call Call, std Streams) int {
	call.Caller = Name
	return hooks.Run(ctx, socket, call, std)
}

// Serve answers the process of a hook at the other end of a connection, and closes that.
func (a *Agent) Serve(ctx context.Context, conn net.Conn, event json.RawMessage) {
	var e hooks.Event
	if err := json.Unmarshal(event, &e); err != nil || a.broker == nil {
		log.Printf("[WARN] a hook cannot be read: %v", err)
		_ = conn.Close()
		return
	}
	a.broker.Serve(ctx, conn, e)
}

// Conversation is the one in a pane, "" while no hook has named its log.
func (a *Agent) Conversation(pane string) string {
	if a.broker == nil {
		return ""
	}
	return a.broker.Conversation(pane)
}

// Listens tells whether a waiter is there to wake the Claude in a pane.
func (a *Agent) Listens(pane string) bool { return a.broker != nil && a.broker.Listens(pane) }

// Takes tells whether a waiter or a turn will read the mail of a pane.
func (a *Agent) Takes(pane string, turn agents.Turn) bool {
	return a.broker != nil && a.broker.Takes(pane, turn)
}

// CutOff tells whether only the mark of a turn that ended without a hook holds back a text typed after that.
func (a *Agent) CutOff(pane string, turn agents.Turn, typed float64) bool {
	return a.broker != nil && a.broker.CutOff(pane, turn, typed)
}

// Notify has the waiter of a pane look for mail.
func (a *Agent) Notify(pane string, wake bool) {
	if a.broker != nil {
		a.broker.Notify(pane, wake)
	}
}

// Pending is the question that a hook holds.
func (a *Agent) Pending(conversation string) (agents.Pending, bool) {
	if a.broker == nil {
		return agents.Pending{}, false
	}
	return a.broker.Pending(conversation)
}

// Answer answers a question through the hook that holds it.
func (a *Agent) Answer(id string, answers []agents.Answer) error {
	if a.broker == nil {
		return agents.ErrNotHeld
	}
	return a.broker.Answer(id, answers) //nolint:wrapcheck // it says what it did
}

// Drop lets the hook of a question go.
func (a *Agent) Drop(id string) {
	if a.broker != nil {
		a.broker.Drop(id)
	}
}

// Permissions are the commands that a conversation and its subagents wait with.
func (a *Agent) Permissions(conversation string) []agents.Permission {
	if a.broker == nil {
		return nil
	}
	return a.broker.Permissions(conversation)
}

// Prompted is when the Claude of a conversation last asked for a permission itself.
func (a *Agent) Prompted(conversation string) float64 {
	if a.broker == nil {
		return 0
	}
	return a.broker.Prompted(conversation)
}

// Status is what the hooks of the Claude in the left pane of a session reported last.
func (a *Agent) Status(session string) string {
	if a.broker == nil {
		return ""
	}
	return a.broker.Status(session)
}
