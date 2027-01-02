package hooks

import (
	"cmp"
	"crypto/rand"
	"crypto/sha256"
	"slices"

	"github.com/umputun/agterm-hub/app/agents"
	"github.com/umputun/agterm-hub/app/agents/claude/internal/transcript"
)

const (
	commandsMax = 8         // of one pane
	ranMax      = 32        // of one pane
	textMax     = 128 << 10 // of a command or a question that is kept, in bytes
	keepSeconds = 24 * 60 * 60
)

// recorded is a shell command as its session asked for a permission to run it. The dialog on the screen cuts a long one.
type recorded struct {
	agents.Permission
	Agent string // the subagent that asked, "" for the Claude of the session
}

// ran is a command that is over and had no permission that is known. Its hook can still be on the way.
type ran struct {
	sum [sha256.Size]byte
	at  float64
}

func sumOf(who, text string) [sha256.Size]byte { return sha256.Sum256([]byte(who + "\x00" + text)) }

// asks keeps what an event says that a dialog is about to ask, and whom that blocks.
func (p *pane) asks(e Event, in payload, now float64) {
	if e.Hook == Tool && in.Tool == toolAsk && in.Agent == "" && in.Call != "" && len(in.Input) <= textMax &&
		!before(e.At, p.Over, now) && (p.Asked == nil || !before(e.At, p.Asked.At, now)) {
		p.Asked = &transcript.Asked{ID: in.Call, At: e.At, Input: in.Input}
		p.named()
	}
	if e.Hook != Permission {
		return
	}
	p.blocked(in.Agent, e.At, now)
	text := in.command()
	if text == "" || len(text) > textMax || in.Agent == "" && p.late(e.At, now) {
		return
	}
	sum := sumOf(in.Agent, text)
	over := -1
	for i, r := range p.ran {
		// of several alike the next one, since the others have permissions of their own
		if r.sum == sum && before(e.At, r.at, now) && (over < 0 || r.at < p.ran[over].at) {
			over = i
		}
	}
	if over >= 0 {
		p.ran = slices.Delete(p.ran, over, over+1)
		return
	}
	p.Commands = slices.DeleteFunc(p.Commands, func(c recorded) bool { return c.At < now-keepSeconds })
	p.Commands = slices.Insert(p.Commands, 0, recorded{
		ID:     rand.Text(),
		Agent:  in.Agent,
		Text:   text,
		Folder: in.Folder,
		At:     e.At,
	})
	slices.SortStableFunc(p.Commands, func(x, y recorded) int { return cmp.Compare(y.At, x.At) })
	p.Commands = p.Commands[:min(len(p.Commands), commandsMax)]
}

// done forgets the command that ran, of several alike the one asked for first.
func (p *pane) done(e Event, in payload, now float64) {
	if e.Hook != ToolDone && e.Hook != ToolFailed || in.Tool != toolBash {
		return
	}
	text := in.command()
	if text == "" || len(text) > textMax {
		return
	}
	for i, c := range slices.Backward(p.Commands) {
		if c.Agent == in.Agent && c.Text == text && !before(e.At, c.At, now) {
			p.Commands = slices.Delete(p.Commands, i, i+1)
			return
		}
	}
	p.ran = append(p.ran, ran{sum: sumOf(in.Agent, text), at: e.At})
	p.ran = p.ran[max(0, len(p.ran)-ranMax):]
}

// Prompted is when the Claude of a conversation itself last asked for a permission, 0 when that is not known or a prompt
// of a subagent can be open. Which of its calls asked is not known, so one that asked in this turn counts to its end.
func (b *Broker) Prompted(conversation string) float64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	p := b.of(conversation)
	if p == nil || p.agentPrompted > p.Turned {
		return 0
	}
	for subagent := range p.Blocks {
		if subagent != "" {
			return 0
		}
	}
	return p.prompted
}

// Permissions are the shell commands that the Claude of a conversation and its subagents asked a permission for and that
// are not known to be over, newest first. No hook tells of one that was refused, so a dialog that is not on the screen
// says that those before it are over too.
func (b *Broker) Permissions(conversation string) []agents.Permission {
	b.mu.Lock()
	defer b.mu.Unlock()
	res := []agents.Permission{}
	if p := b.of(conversation); p != nil {
		for _, c := range p.Commands {
			res = append(res, c.Permission)
		}
	}
	return res
}
