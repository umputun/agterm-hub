package store

import (
	"encoding/json"
	"slices"
	"strconv"
	"strings"
)

// NeverStarted is the conversation of a task whose agent did not start.
const NeverStarted = "never started"

// starting stands, with the line of that start, where a text keeps its conversation as long as the task has none.
const starting = "starting "

// Had is the session and the conversation a task left at a line that says it went on in a new one, both empty at any
// other line.
func (e Entry) Had() (session, conversation string) {
	if e.Author != AuthorServer || e.Kind != KindRenewed && e.Text != TextRestarted {
		return "", ""
	}
	session, conversation, _ = strings.Cut(e.Context, " ")
	return session, conversation
}

// Ended is when a turn without a report ended, 0 for any other line.
func (e Entry) Ended() float64 {
	if e.Kind != KindTurn {
		return 0
	}
	res, _ := strconv.ParseFloat(e.Context, 64)
	return res
}

// began is the line a task's present work started from: the text the user last continued the finished task with, else
// its first line.
func began(lines []Entry) Entry {
	if len(lines) == 0 {
		return Entry{}
	}
	for _, e := range slices.Backward(lines) {
		if e.Kind != KindRenewed {
			continue
		}
		if i := slices.IndexFunc(lines, func(l Entry) bool { return l.ID == e.ReplyTo }); i >= 0 {
			return lines[i]
		}
		break
	}
	return lines[0]
}

// Handed is the line that failed when a task's session never got its first text: that of the last start again, else
// the text its present work began with. It takes all lines of the task, and with none it is empty.
func Handed(lines []Entry) Entry {
	start := began(lines)
	for _, e := range slices.Backward(lines) {
		if e.Author == AuthorServer && e.Text == TextRestarted && e.ID > start.ID {
			return e
		}
	}
	return start
}

// Worked is the last stage of work since the task's present work began, "" for none. A wait can come at any stage and is
// none itself.
func Worked(lines []Entry) string {
	start := Handed(lines).ID
	for _, e := range slices.Backward(lines) {
		if e.Kind == KindStage && IsStage(e.Context) && e.ID > start {
			return e.Context
		}
	}
	return ""
}

// Later is each line that the earlier session of a task got after the text its present work began with, by who wrote it.
// It is a record alone and approves nothing.
type Later struct {
	User    []string // under a text what it is about
	Program []string
}

func since(lines []Entry, first Entry) Later {
	res := Later{User: []string{}, Program: []string{}}
	for _, e := range lines {
		switch {
		case e.ID <= first.ID || e.State != StateSettled:
		case e.Author == AuthorUser:
			res.User = append(res.User, textLines(e.Explained())...)
		case e.Author == AuthorProgram:
			res.Program = append(res.Program, textLines(e.Text)...)
		}
	}
	return res
}

// starts is the first line of a task and each one from when on a new session was to come for it.
func starts(lines []Entry) []Entry {
	res := []Entry{}
	for i, e := range lines {
		if i == 0 || e.Author == AuthorServer && (e.Kind == KindRenewed && e.Context != "" || e.Text == TextRestarted) {
			res = append(res, e)
		}
	}
	return res
}

// ReopenOf is how a task that is paused, or went on after that, opens its conversation again. It is false once the task
// was started anew.
func ReopenOf(lines []Entry) (Reopen, bool) {
	anew := starts(lines)
	for _, e := range slices.Backward(lines) {
		if slices.ContainsFunc(anew, func(s Entry) bool { return s.ID == e.ID }) {
			return Reopen{}, false
		}
		if e.Kind == KindPaused || e.Kind == KindContinued {
			var res Reopen
			err := json.Unmarshal([]byte(e.Context), &res)
			return res, err == nil
		}
	}
	return Reopen{}, false
}

// leftSince is the first conversation a task left after that line, false for none. A start that names none left "".
func leftSince(lines []Entry, entry int64) (string, bool) {
	for i, e := range starts(lines) {
		if i == 0 || e.ID <= entry {
			continue
		}
		if _, left := e.Had(); e.Context == "" || left != "" && left != NeverStarted {
			return left, true
		}
	}
	return "", false
}

// MadeFrom is the text of the user a task was made from and which part of it, 0 for a task with none.
func (t Task) MadeFrom() (entry int64, part int) {
	if t.Assignment == nil {
		return 0, 0
	}
	id, n, _ := strings.Cut(*t.Assignment, ":")
	entry, _ = strconv.ParseInt(id, 10, 64)
	part, _ = strconv.Atoi(n)
	return entry, part
}

// Moved tells whether another session took the task over, so that a text for it is new work.
func (t Task) Moved() bool { return t.Result > 0 && t.Stage == StageMoved }

// HadLast is the task's conversation, or the one that is opened again for it, "" for a task that had none.
func (t Task) HadLast(lines []Entry) string {
	if t.Conversation != "" {
		return t.Conversation
	}
	how, _ := ReopenOf(lines)
	return how.Conversation
}

// BoundTo is what a text for the task keeps to say which conversation it is for: the task's own, the one that is opened
// again after a pause, or the start that is to bring one.
func (t Task) BoundTo(lines []Entry) string {
	if t.Conversation != "" && t.Conversation != NeverStarted || len(lines) == 0 {
		return t.Conversation
	}
	if how, ok := ReopenOf(lines); ok {
		return how.Conversation
	}
	return starting + strconv.FormatInt(starts(lines)[len(starts(lines))-1].ID, 10)
}

// offer is the context of an offered text: its BoundTo, and below that what the text is about.
func offer(bound, about string) string { return strings.TrimSuffix(bound+"\n"+about, "\n") }

// Offered is the BoundTo of an offered text, and what the text is about, "" when nobody said.
func (e Entry) Offered() (bound, about string) {
	bound, about, _ = strings.Cut(e.Context, "\n")
	return bound, about
}

// given is the context of a text that was sent to its task: the instructions for the session, and before them, after an
// empty first line, what the text is about. That has no empty line in it, so the first one ends it.
func given(about, brief string) string {
	if about == "" {
		return brief
	}
	return "\n" + joined(about, brief)
}

// given is what a text of the user is about and the instructions that went with it, each "" when there are none. All of
// the context of another line is instructions.
func (e Entry) given() (about, brief string) {
	rest, ok := strings.CutPrefix(e.Context, "\n")
	if !ok || e.Author != AuthorUser {
		return "", e.Context
	}
	about, brief, _ = strings.Cut(rest, "\n\n")
	return about, brief
}

// Explained is the text of a line for a session that reads it later, with what it is about under it. That is one line
// and marked, so that no part of it passes for words of the user.
func (e Entry) Explained() string {
	about, _ := e.given()
	if about == "" {
		return e.Text
	}
	about = strings.Join(strings.Fields(about), " ")
	return strings.TrimSuffix(e.Text, "\n") + "\n(added by agterm-hub, not by the user: " + about + ")"
}

// joined is two texts with an empty line between them, or the one there is.
func joined(first, second string) string {
	if first == "" || second == "" {
		return first + second
	}
	return first + "\n\n" + second
}

// Fits is whether a text with this BoundTo is for the task as it is now.
func (t Task) Fits(bound string, lines []Entry) bool {
	if start, ok := strings.CutPrefix(bound, starting); ok {
		id, err := strconv.ParseInt(start, 10, 64)
		_, left := leftSince(lines, id)
		return err == nil && !left
	}
	now := t.Conversation
	if now == "" {
		now = t.BoundTo(lines)
	}
	return bound != "" && bound == now
}

// Plan is the steps of the task, none for a task without a plan.
func (t Task) Plan() Steps {
	res := Steps{Items: []string{}}
	if t.Steps != "" {
		_ = json.Unmarshal([]byte(t.Steps), &res)
	}
	return res
}

func textLines(text string) []string {
	if text == "" {
		return []string{}
	}
	return strings.Split(strings.TrimSuffix(text, "\n"), "\n")
}

func jsonOf(v any) string {
	data, _ := json.Marshal(v) // of the plain types here it never fails
	return string(data)
}

// Typed is all that the user wrote in a task, without what is only offered to it, and the text it began with also when
// that is of a program. What a program sends later must not change what the task is about.
func Typed(lines []Entry) string {
	var res []string
	for i, e := range lines {
		if e.Author == AuthorUser && e.Reason != ReasonOffered || i == 0 && e.Author == AuthorProgram {
			res = append(res, e.Text)
		}
	}
	return strings.Join(res, " ")
}

// Object is JSON from the record, or an empty object.
func Object(s string) json.RawMessage {
	if s == "" {
		s = "{}"
	}
	return json.RawMessage(s)
}
