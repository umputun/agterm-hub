package screen

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// Before each key the log still has to show the same request and the screen the dialog the user saw. A request is
// claimed once before the first key, so that one that failed half way is never tried again.

// Pick is the answer to one question: options by their place from 0, or a text of the user's own. One with several
// choices takes both.
type Pick struct {
	Choices []int
	Text    string
}

// errOtherLog is a pane that runs another conversation than the task had.
var errOtherLog = &RefusedError{text: "That conversation ended"}

const (
	noHistory     = "this session's history cannot be read here; answer it in the session"
	promptChanged = "the session's prompt changed; check it in the session"
)

// markedNumber is the number of the option the mark is on.
var markedNumber = pattern(`^❯\s*(\d+)\. `)

// asking is an open question dialog of a turn.
type asking struct {
	look Look
	turn Turn
}

// openTurn is the turn a pane's Claude is in, once all its open calls are known. With one cut off, a later call that
// looks the same would pass for the only one.
func (d *Driver) openTurn(ctx context.Context, look Look) (Turn, error) {
	turn, err := d.turns.Turn(ctx, look.Pane)
	switch {
	case err != nil:
		return Turn{}, &RefusedError{text: noHistory, err: err}
	case turn.Conversation != look.Conversation:
		return Turn{}, errOtherLog
	case turn.State == Unknown:
		return Turn{}, refuse("this request started too far back to check safely; answer it in the session")
	case turn.State != Running:
		return Turn{}, refuse(promptChanged)
	}
	return turn, nil
}

// onlyShell is the one open call of the turn when it is a shell command.
func (t Turn) onlyShell() (Call, bool) {
	if len(t.Questions) > 0 || len(t.Calls) != 1 || t.Calls[0].Command == "" {
		return Call{}, false
	}
	return t.Calls[0], true
}

func (t Turn) questionKey(p Pane) string {
	return keyOf("ask", p, t.Conversation, t.AskID, t.Questions)
}

func (t Turn) permissionKey(p Pane, call Call, labels []string) string {
	return keyOf("permission", p, t.Conversation, call, labels)
}

// Answer types the answers to a question dialog, one for each of its questions. key is the one of its Ask.
func (d *Driver) Answer(ctx context.Context, look Look, key string, picks []Pick) (Result, error) {
	defer d.hold(look.Pane)()
	turn, err := d.openTurn(ctx, look)
	if err != nil {
		return "", err
	}
	if len(turn.Questions) == 0 || turn.questionKey(look.Pane) != key {
		return "", refuse("that question was already answered or withdrawn")
	}
	wanted, err := turn.checkPicks(picks)
	if err != nil {
		return "", err
	}
	a := asking{look, turn}
	if _, err := d.checkQuestion(ctx, a, turn.Questions[0]); err != nil {
		return "", err
	}
	if err := d.claim(key); err != nil {
		return "", err
	}
	ctx = context.WithoutCancel(ctx) // a page that is closed meanwhile must not leave a dialog half answered
	if err := d.typeAnswers(ctx, a, wanted); err != nil {
		return "", &RefusedError{text: err.Error(), final: true, err: err}
	}
	return d.outcome(ctx, look.Pane, turn.AskID), nil
}

// Permit answers the Bash permission of a session with one of its options. key is the one of its Permission.
func (d *Driver) Permit(ctx context.Context, look Look, key string, choice int) (Result, error) {
	defer d.hold(look.Pane)()
	turn, err := d.openTurn(ctx, look)
	if err != nil {
		return "", err
	}
	call, ok := turn.onlyShell()
	if !ok {
		return "", refuse(promptChanged)
	}
	region, err := d.dialog(ctx, look.Pane)
	if err != nil {
		return "", err
	}
	after, err := d.openTurn(ctx, look)
	if err != nil {
		return "", err
	}
	if again, ok := after.onlyShell(); !ok || again != call {
		return "", refuse("the session's prompt changed while sending; check it in the session")
	}
	labels := region.permissionLabels(call.Command)
	if len(labels) == 0 || turn.permissionKey(look.Pane, call, labels) != key {
		return "", refuse("the session no longer shows that prompt")
	}
	if choice < 0 || choice >= len(labels) {
		return "", refuse("that option is not on the prompt")
	}
	if err := d.claim(key); err != nil {
		return "", err
	}
	ctx = context.WithoutCancel(ctx)
	if err := d.put(ctx, look.Pane, strconv.Itoa(choice+1)); err != nil {
		return "", &RefusedError{text: err.Error(), final: true, err: err}
	}
	res := d.outcome(ctx, look.Pane, call.ID)
	if res == Resolved {
		return res, nil
	}
	// the notice of the prompt can come after its answer and call the session blocked while the command runs
	if text, err := d.term.Text(ctx, look.Pane); err == nil && !blank(text) && !strings.Contains(text, permissionAsks) {
		d.allow(call.ID)
	}
	return res, nil
}

// claim marks a request as answered, or refuses the second time.
func (d *Driver) claim(key string) error {
	if err := os.MkdirAll(d.claims, 0o700); err != nil {
		return fmt.Errorf("make the folder of answers: %w", err)
	}
	f, err := os.OpenFile(filepath.Join(d.claims, key), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600) //nolint:gosec // the key is a hash made here, checked by the caller
	if errors.Is(err, os.ErrExist) {
		return &RefusedError{text: "an answer was already attempted here; check the session", final: true}
	}
	if err != nil {
		return fmt.Errorf("mark an answer: %w", err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("mark an answer: %w", err)
	}
	return nil
}

// cleanReply is a text of the user's own as it may be typed: a line end or a key in it would act on the dialog.
func cleanReply(text string) (string, error) {
	text = strings.TrimSpace(text)
	switch {
	case text == "":
		return "", refuse("the reply is empty")
	case size(text) > replyMax:
		return "", refuse(fmt.Sprintf("the reply is longer than %d characters", replyMax))
	case strings.ContainsFunc(text, unicode.IsControl):
		return "", refuse("the reply must be a single line with no control characters")
	}
	return text, nil
}

// checkPicks are the answers of the page once they fit the questions it was shown.
func (t Turn) checkPicks(picks []Pick) ([]Pick, error) {
	qs := t.Questions
	if len(picks) != len(qs) {
		return nil, refuse("one answer per question is required")
	}
	res := make([]Pick, 0, len(qs))
	for i, q := range qs {
		text := ""
		if picks[i].Text != "" {
			var err error
			if text, err = cleanReply(picks[i].Text); err != nil {
				return nil, err
			}
		}
		if text != "" && !q.Multi {
			res = append(res, Pick{Text: text})
			continue
		}
		choices := slices.Compact(slices.Sorted(slices.Values(picks[i].Choices)))
		if slices.ContainsFunc(choices, func(c int) bool { return c < 0 || c >= len(q.Options) }) {
			return nil, refuse("an answer names an option the question does not have")
		}
		if !q.Multi && len(choices) != 1 {
			return nil, refuse("pick one option for: " + q.Text)
		}
		if len(choices) == 0 && text == "" {
			return nil, refuse("pick at least one option for: " + q.Text)
		}
		res = append(res, Pick{Choices: choices, Text: text})
	}
	return res, nil
}

// sameAsk is an error unless the log still has the question open.
func (d *Driver) sameAsk(ctx context.Context, a asking) error {
	turn, err := d.openTurn(ctx, a.look)
	if err != nil {
		return err
	}
	if turn.AskID != a.turn.AskID {
		return refuse("the question was answered or withdrawn meanwhile; open the session")
	}
	return nil
}

// checkQuestion is the marks in the boxes of a question once the log and the screen both show it.
func (d *Driver) checkQuestion(ctx context.Context, a asking, q Question) ([]string, error) {
	region, err := d.dialogOf(ctx, a)
	if err != nil {
		return nil, err
	}
	marks, ok := region.marksOf(q, false)
	if !ok {
		return nil, refuse("the session is not showing \"" + clip(q.Text, 80) + "\" right now; answer it in the session")
	}
	return marks, nil
}

// dialogOf is what is on the screen while the question was open before and after that was read.
func (d *Driver) dialogOf(ctx context.Context, a asking) (dialogRows, error) {
	if err := d.sameAsk(ctx, a); err != nil {
		return nil, err
	}
	region, err := d.dialog(ctx, a.look.Pane)
	if err != nil {
		return nil, err
	}
	if err := d.sameAsk(ctx, a); err != nil {
		return nil, err
	}
	return region, nil
}

// typeAnswers answers each question in order, then submits the last step of exactly these answers.
func (d *Driver) typeAnswers(ctx context.Context, a asking, wanted []Pick) error {
	several := len(wanted) > 1
	for i, q := range a.turn.Questions {
		marks, err := d.checkQuestion(ctx, a, q)
		if err != nil {
			return err
		}
		switch pick := wanted[i]; {
		case q.Multi:
			err = d.typeBoxes(ctx, a, q, pick, marks)
		case pick.Text != "":
			err = d.typeReply(ctx, a, q, pick.Text)
		default:
			err = d.put(ctx, a.look.Pane, strconv.Itoa(pick.Choices[0]+1))
		}
		if err != nil {
			return err
		}
		if several {
			time.Sleep(settle)
		}
	}
	if !several {
		return nil // a single question has no last step
	}
	region, err := d.dialogOf(ctx, a)
	if err != nil {
		return err
	}
	if !region.reviewed(a.turn.Questions, wanted) {
		return refuse("the session did not show its review step; finish it in the session")
	}
	return d.put(ctx, a.look.Pane, "1")
}

// typeBoxes ticks the boxes of a question and leaves it.
//
// Right goes to the next question, for a single one to its last row, where a digit would still tick a box. After a reply
// the cursor is on that row, and Right does not go on from there.
func (d *Driver) typeBoxes(ctx context.Context, a asking, q Question, pick Pick, marks []string) error {
	for range q.Options {
		off := pick.off(marks)
		if len(off) == 0 {
			break
		}
		if err := d.put(ctx, a.look.Pane, strconv.Itoa(off[0]+1)); err != nil {
			return err
		}
		time.Sleep(settle)
		var err error
		if marks, err = d.checkQuestion(ctx, a, q); err != nil {
			return err
		}
	}
	if len(pick.off(marks)) > 0 {
		return refuse("the session's checkboxes do not match your choices; finish it in the session")
	}
	if pick.Text == "" {
		if err := d.put(ctx, a.look.Pane, right); err != nil {
			return err
		}
		if len(a.turn.Questions) > 1 {
			return nil
		}
	} else if err := d.typeReply(ctx, a, q, pick.Text); err != nil {
		return err
	}
	time.Sleep(settle)
	// the boxes and the cursor have to come from one screen: a digit ticks a box with the cursor on that row
	region, err := d.dialogOf(ctx, a)
	if err != nil {
		return err
	}
	marks, ok := region.marksOf(q, pick.Text != "")
	if !ok || len(pick.off(marks)) > 0 || !region.onLastRow() {
		return refuse("the session did not go to the last row of its question; finish it in the session")
	}
	return d.put(ctx, a.look.Pane, enter)
}

// typeReply opens the text field of a question, types the reply and submits it.
//
// Nothing is typed unless the field opened empty, and Enter goes out alone, once the field holds exactly the reply.
func (d *Driver) typeReply(ctx context.Context, a asking, q Question, text string) error {
	keys, err := d.toField(ctx, a, q)
	if err != nil {
		return err
	}
	if keys != "" {
		if err := d.put(ctx, a.look.Pane, keys); err != nil {
			return err
		}
		time.Sleep(settle)
	}
	if rows, err := d.replyRows(ctx, a, q); err != nil {
		return err
	} else if !slices.Equal(rows, []string{ownAnswer}) {
		return refuse("the session's reply box was not empty, so nothing was typed; answer it in the session")
	}
	if err := d.put(ctx, a.look.Pane, text); err != nil {
		return err
	}
	for deadline := time.Now().Add(replyWait); time.Now().Before(deadline); {
		time.Sleep(replyPoll)
		rows, err := d.replyRows(ctx, a, q)
		if err != nil {
			return err
		}
		if fieldHolds(rows, text) {
			return d.put(ctx, a.look.Pane, enter)
		}
	}
	return refuse("your reply was typed but not sent, because the box shows something else; check it in the session")
}

// toField is the keys that open the text field of a question.
func (d *Driver) toField(ctx context.Context, a asking, q Question) (string, error) {
	number := len(q.Options) + 1
	if !q.Multi {
		return strconv.Itoa(number), nil
	}
	// its digit only ticks the box, and a reply that begins with a digit would then tick an option
	region, err := d.dialogOf(ctx, a)
	if err != nil {
		return "", err
	}
	for _, ln := range region.askRows() {
		if m := markedNumber.FindStringSubmatch(ln); m != nil {
			at, err := strconv.Atoi(m[1])
			if err != nil {
				break
			}
			return strings.Repeat(down, max(0, number-at)), nil
		}
	}
	if region.onLastRow() {
		return up, nil
	}
	return "", refuse("the session's question changed; finish it in the session")
}

// replyRows are the rows of the open text field of a question, none when it is not open.
func (d *Driver) replyRows(ctx context.Context, a asking, q Question) ([]string, error) {
	region, err := d.dialogOf(ctx, a)
	if err != nil {
		return nil, err
	}
	if !region.headingIs(q) {
		return nil, nil
	}
	rows, _ := region.replyField(q)
	return rows, nil
}

// outcome is whether the session was seen to take an answer. It says that the request is over, not with which answer.
func (d *Driver) outcome(ctx context.Context, p Pane, call string) Result {
	for deadline := time.Now().Add(resultWait); time.Now().Before(deadline); time.Sleep(pollResult) {
		if turn, err := d.turns.Turn(ctx, p); err == nil && turn.Answered != nil && turn.Answered(call) {
			return Resolved
		}
	}
	return Sent
}
