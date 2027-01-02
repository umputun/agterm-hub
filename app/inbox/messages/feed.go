package messages

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/umputun/agterm-hub/app/proc"
)

const (
	runLimit   = time.Minute
	runMost    = 16 << 20
	cursorMost = 64 << 10
	idMost     = 200
	nameMost   = 200
	linkMost   = 500
	// a time above it can only be in milliseconds
	timeMost = 1e11
)

// kinds of chats
const (
	kindDirect  = "direct"
	kindGroup   = "group"
	kindChannel = "channel"
)

// feed reads the chats with the adapter, a program of the user. docs/messages.md says what that gets and prints.
type feed struct {
	run     Runner
	command string
}

// batch is what one run of the adapter brought.
type batch struct {
	command string
	user    string
	cursor  string
	chats   []talk
	refused []string // what was left out of it and why, by its place and with no word of it
}

// talk is a chat with the posts that are new or changed.
type talk struct {
	id, name, kind string
	posts          []post
}

// post is a message as it is kept.
type post struct {
	Chat    string  `db:"chat"`
	ID      string  `db:"id"`
	Thread  string  `db:"thread"`
	Author  string  `db:"author"`
	Mine    bool    `db:"mine"`
	At      float64 `db:"at"`
	Text    string  `db:"text"`
	Link    string  `db:"link"`
	Files   string  `db:"files"`
	Deleted bool    `db:"deleted"`
	News    bool    `db:"news"`
}

// same tells whether nothing was written anew. Times and links say nothing about that.
func (p post) same(o post) bool {
	return p.Text == o.Text && p.Files == o.Files && p.Deleted == o.Deleted
}

func (b batch) count() int {
	res := 0
	for _, one := range b.chats {
		res += len(one.posts)
	}
	return res
}

func (b batch) hasMine() bool {
	return slices.ContainsFunc(b.chats, func(one talk) bool { return slices.ContainsFunc(one.posts, func(p post) bool { return p.Mine }) })
}

// sameAs counts the messages that came unchanged in an earlier batch too.
func (b batch) sameAs(earlier batch) int {
	type place struct{ chat, id string }
	known, res := map[place]post{}, 0
	for _, chat := range earlier.chats {
		for _, one := range chat.posts {
			known[place{chat.id, one.ID}] = one
		}
	}
	for _, chat := range b.chats {
		for _, one := range chat.posts {
			if had, ok := known[place{chat.id, one.ID}]; ok && had.same(one) {
				res++
			}
		}
	}
	return res
}

// read runs the adapter.
func (f *feed) read(ctx context.Context, cursor string) (batch, error) {
	input, err := json.Marshal(struct {
		Cursor string `json:"cursor"`
	}{cursor})
	if err != nil {
		return batch{}, fmt.Errorf("write the input of the program: %w", err)
	}
	out, err := f.run.Run(ctx, proc.Command{
		Args:  []string{"/bin/sh", "-c", f.command},
		Input: input,
		Limit: runLimit,
		Most:  runMost,
	})
	if errors.Is(err, context.DeadlineExceeded) {
		return batch{}, shownError(fmt.Sprintf("Your program for the chats took longer than %.0f seconds", runLimit.Seconds()))
	}
	if err != nil {
		return batch{}, shownError("Your program for the chats failed: " + proc.Tail(err))
	}
	res, err := f.parse(out)
	if err != nil {
		return batch{}, shownError("Your program for the chats did not print what docs/messages.md says: " + err.Error())
	}
	return res, nil
}

func (f *feed) parse(data []byte) (batch, error) {
	var got struct {
		User   string            `json:"user"`
		Cursor string            `json:"cursor"`
		Chats  []json.RawMessage `json:"conversations"`
	}
	if err := f.decode(data, &got); err != nil {
		return batch{}, err
	}
	if got.Chats == nil {
		return batch{}, errors.New("no list of conversations")
	}
	if len(got.Cursor) > cursorMost {
		return batch{}, fmt.Errorf("a cursor of more than %d KB", cursorMost>>10)
	}
	res := batch{command: f.command, user: line(got.User, nameMost), cursor: got.Cursor}
	for i, one := range got.Chats {
		place := fmt.Sprintf("conversations[%d]", i)
		chat, notes, err := f.chat(one)
		if err != nil {
			res.refused = append(res.refused, place+": "+err.Error())
			continue
		}
		for _, note := range notes {
			res.refused = append(res.refused, place+"."+note)
		}
		res.chats = append(res.chats, chat)
	}
	return res, nil
}

// chat is one conversation, with a note for each post that is left out or kept in part.
func (f *feed) chat(data []byte) (res talk, notes []string, err error) {
	var got struct {
		ID    string            `json:"id"`
		Name  string            `json:"name"`
		Kind  string            `json:"kind"`
		Posts []json.RawMessage `json:"posts"`
	}
	if err = f.decode(data, &got); err != nil {
		return talk{}, nil, err
	}
	res = talk{id: got.ID, name: line(got.Name, nameMost), kind: got.Kind}
	if err = f.id(got.ID); err != nil {
		return talk{}, nil, err
	}
	if res.name == "" {
		return talk{}, nil, errors.New("no name")
	}
	if !slices.Contains([]string{kindDirect, kindGroup, kindChannel}, got.Kind) {
		return talk{}, nil, errors.New("kind has to be direct, group or channel")
	}
	for i, one := range got.Posts {
		place := fmt.Sprintf("posts[%d]: ", i)
		p, note, err := f.post(one)
		if err != nil {
			notes = append(notes, place+err.Error())
			continue
		}
		if note != "" {
			notes = append(notes, place+note)
		}
		p.Chat = got.ID
		res.posts = append(res.posts, p)
	}
	return res, notes, nil
}

func (f *feed) post(data []byte) (res post, note string, err error) {
	var got struct {
		ID      string   `json:"id"`
		Thread  string   `json:"thread"`
		Author  string   `json:"author"`
		Mine    bool     `json:"mine"`
		At      float64  `json:"at"`
		Deleted bool     `json:"deleted"`
		Text    string   `json:"text"`
		Link    string   `json:"link"`
		Files   []string `json:"files"`
	}
	if err = f.decode(data, &got); err != nil {
		return post{}, "", err
	}
	if err = f.id(got.ID); err != nil {
		return post{}, "", err
	}
	if got.Deleted {
		return post{ID: got.ID, Deleted: true}, "", nil
	}
	files := []string{}
	for _, name := range got.Files {
		if name = line(name, nameMost); name != "" {
			files = append(files, name)
		}
	}
	res = post{
		ID:     got.ID,
		Thread: got.Thread,
		Author: line(got.Author, nameMost),
		Mine:   got.Mine,
		At:     got.At,
		Text:   strings.TrimSpace(got.Text),
		Link:   got.Link,
	}
	switch {
	case res.Author == "":
		return post{}, "", errors.New("no author")
	case got.At <= 0:
		return post{}, "", errors.New("no time in at")
	case got.At > timeMost:
		return post{}, "", errors.New("at has to be in seconds since 1970, it looks like milliseconds")
	case res.Text == "" && len(files) == 0:
		return post{}, "", errors.New("no text and no files")
	}
	if res.Thread == res.ID {
		res.Thread = ""
	}
	if res.Link != "" && !f.address(res.Link) {
		res.Link, note = "", fmt.Sprintf("the link is left out, it has to be a full https address of up to %d characters", linkMost)
	}
	list, err := json.Marshal(files)
	if err != nil {
		return post{}, "", errors.New("the names of files cannot be read")
	}
	res.Files = string(list)
	return res, note, nil
}

// decode tells what is wrong with JSON by the place, since its own errors can quote it.
func (f *feed) decode(data []byte, to any) error {
	err := json.Unmarshal(data, to)
	if typed, ok := errors.AsType[*json.UnmarshalTypeError](err); ok {
		if typed.Field == "" {
			return errors.New("not an object")
		}
		return errors.New(typed.Field + " is of another type")
	}
	if wrong, ok := errors.AsType[*json.SyntaxError](err); ok {
		return fmt.Errorf("no JSON at byte %d", wrong.Offset)
	}
	if err != nil {
		return errors.New("no JSON")
	}
	return nil
}

func (f *feed) id(id string) error {
	if id == "" {
		return errors.New("no id")
	}
	if utf8.RuneCountInString(id) > idMost {
		return fmt.Errorf("an id of more than %d characters", idMost)
	}
	return nil
}

// address tells whether a link can go into a prompt and to the browser.
func (f *feed) address(link string) bool {
	at, err := url.Parse(link)
	return err == nil && at.Scheme == "https" && at.Host != "" && utf8.RuneCountInString(link) <= linkMost &&
		!strings.ContainsFunc(link, func(r rune) bool { return unicode.IsSpace(r) || !unicode.IsGraphic(r) })
}

// line is a text of others as one line of up to so many characters.
func line(text string, most int) string {
	text = strings.Join(strings.FieldsFunc(text, func(r rune) bool { return unicode.IsSpace(r) || !unicode.IsGraphic(r) }), " ")
	return cut(text, most)
}

func cut(text string, most int) string {
	if utf8.RuneCountInString(text) <= most {
		return text
	}
	return string([]rune(text)[:most-1]) + "…"
}

// Try runs an adapter twice, the second time with the cursor it gave, and says how it went. It keeps nothing, asks no
// judge and quotes no chat.
func Try(ctx context.Context, run Runner, command string) (string, error) {
	f := &feed{run: run, command: command}
	var out strings.Builder
	read := func(title, cursor string) (batch, error) {
		began := time.Now()
		got, err := f.read(ctx, cursor)
		if err != nil {
			return batch{}, err
		}
		fmt.Fprintf(&out, "%s: %d conversations, %d posts, %.1f s\n", title, len(got.chats), got.count(), time.Since(began).Seconds())
		for _, one := range got.refused {
			fmt.Fprintf(&out, "  %s\n", one)
		}
		return got, nil
	}
	first, err := read("First run, with an empty cursor", "")
	if err != nil {
		return "", err
	}
	title := "Second run, with the cursor of the first"
	if first.cursor == "" {
		title = "Second run, with an empty cursor again, since the first gave none"
	}
	second, err := read(title, first.cursor)
	if err != nil {
		return out.String(), err
	}
	again := second.sameAs(first)
	if first.count() == 0 {
		out.WriteString("The first run brought no post. It has to bring the last days, else nothing here could be checked.\n")
	}
	if first.count() > 0 && !first.hasMine() {
		out.WriteString("No post has mine. That is wrong if the user wrote any of them: their own replies would count as those of others.\n")
	}
	if first.count() > 0 && first.user == "" {
		out.WriteString("There is no user, the name others call the user by. The judge needs it to tell who is meant in a channel.\n")
	}
	if first.cursor == "" {
		fmt.Fprintf(&out, "%d posts came again unchanged, which is right without a cursor.\n", again)
	} else if again > 0 {
		fmt.Fprintf(&out, "%d posts came again unchanged in spite of the cursor. They do no harm, but with a cursor only what is new should come.\n", again)
	}
	if n := len(first.refused) + len(second.refused); n > 0 {
		fmt.Fprintf(&out, "To put right: %d, each named above by its place.\n", n)
	} else {
		out.WriteString("The format is right.\n")
	}
	return out.String(), nil
}
