package hooks

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"github.com/umputun/agterm-hub/app/store"
)

var (
	// noCall is a part of a command that runs nothing: an escaped sign, a comment, or text in quotes. Double quotes with a
	// $(...) or a backtick in them are not one, since that runs.
	noCall = regexp.MustCompile("\\\\.|'[^']*'|\"(?:[^\"\\\\$`]|\\\\.|\\$[^(])*\"|(?:^|\\s)#[^\\n]*")
	// reviewCall is "agtermctl review open" where a command starts, with what follows it up to the next command as the group.
	// It can have variables set before it, a path, and options of agtermctl in it.
	reviewCall = regexp.MustCompile("(?:^|[;&|({!`\\n])\\s*(?:\\w+=\\S*\\s+)*(?:\\S*/)?agtermctl(?:\\s+-\\S+(?:\\s+[^-\\s]\\S*)??)*\\s+review\\s+open\\b([^;&|\\n]*)")
	// asksHelp is -h or --help.
	asksHelp = regexp.MustCompile(`\s(?:-h|--help)\b`)
)

// beside denies a command that opens a review while the task of its session has a question open, so that the user finds a
// choice in one place. Only the session knows whether the review asks the same, so the next try goes through.
func (b *Broker) beside(ctx context.Context, e Event, in payload) Reply {
	t, err := b.Store.Waiting(ctx, store.Caller{
		Window:       e.Window,
		Session:      e.Session,
		Pane:         e.PaneID,
		Conversation: in.Conversation,
	})
	if err != nil || !b.stops(e.PaneID, t.Need) {
		return Reply{}
	}
	text, err := output("PreToolUse", map[string]any{"permissionDecision": "deny", "permissionDecisionReason": fmt.Sprintf(
		"%s\nA review beside it would ask the user in two places, so this command did not run. "+
			"If the question covers it, open no review, end the turn and wait for the answer. "+
			"If the user has settled the question elsewhere, run %s answered %d and then this command again. "+
			"If the review is about something else, run this command again as it is.", t.StillWaits(), b.Words.Program(), t.Need)})
	if err != nil {
		warn("stop a review beside a question", err)
		return Reply{}
	}
	return Reply{Stdout: text}
}

// stops is true once for each question of a pane.
func (b *Broker) stops(paneID string, question int64) bool {
	b.mu.Lock()
	p := b.panes[paneID]
	first := p != nil && p.Stopped != question
	if first {
		p.Stopped = question
	}
	b.mu.Unlock()
	if first {
		b.save()
	}
	return first
}

// opensReview is whether a shell command calls agtermctl review open. It is no reading of the shell: a line of a here document
// that begins with these words counts too, which costs the session a second try. What a script of the user opens cannot be told.
func opensReview(command string) bool {
	command = strings.ReplaceAll(command, "\\\n", " ")
	call := reviewCall.FindStringSubmatch(noCall.ReplaceAllString(command, "_"))
	return len(call) > 1 && !asksHelp.MatchString(call[1])
}
