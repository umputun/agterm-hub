package mail

import (
	"cmp"
	"context"
	"fmt"
	"slices"

	"github.com/umputun/agterm-hub/app/store"
)

// Recent is how many texts and finished tasks a look goes back.
const Recent = 20

// TalkStore is the part of the record that Talk needs.
type TalkStore interface {
	Chats(ctx context.Context, window string) ([]store.Chat, error)
	Entries(ctx context.Context, window string, anyOf ...store.Filter) ([]store.Entry, error)
	Newest(ctx context.Context, window string, limit int, f store.Filter) ([]store.Entry, error)
	Entry(ctx context.Context, window string, id int64) (store.Entry, error)
	Lists(ctx context.Context, window string) (current, filed []store.Task, err error)
}

// Talk reads what the user and the supervisor of one window said to each other.
type Talk struct {
	window string
	store  TalkStore
}

// NewTalk makes a Talk.
func NewTalk(window string, record TalkStore) *Talk { return &Talk{window: window, store: record} }

// Chat is one chat that was not cleared, with all of its lines.
type Chat struct {
	store.Chat
	Lines []store.Entry
}

// Chats are those that were not cleared, the one with the user's newest question first.
func (t *Talk) Chats(ctx context.Context) ([]Chat, error) {
	all, err := t.store.Chats(ctx, t.window)
	if err != nil {
		return nil, fmt.Errorf("read the chats: %w", err)
	}
	if len(all) == 0 {
		return nil, nil
	}
	lines, err := t.store.Entries(ctx, t.window, store.Filter{OpenChats: true})
	if err != nil {
		return nil, fmt.Errorf("read the lines of the chats: %w", err)
	}
	of, newest := map[int64][]store.Entry{}, map[int64]int64{}
	for _, e := range lines {
		of[e.Chat] = append(of[e.Chat], e)
		if e.Author == store.AuthorUser {
			newest[e.Chat] = e.ID
		}
	}
	var res []Chat
	for _, c := range all {
		if len(of[c.ID]) > 0 {
			res = append(res, Chat{Chat: c, Lines: of[c.ID]})
		}
	}
	slices.SortStableFunc(res, func(a, b Chat) int { return cmp.Compare(newest[b.ID], newest[a.ID]) })
	return res, nil
}

// Said is what Tasks shows of it: what the user typed there, and what was said to that since the last text and is not
// hidden.
func (t *Talk) Said(ctx context.Context, chats []Chat) (given, said []store.Entry, err error) {
	views := []string{store.ViewTasks, store.ViewAsked}
	texts := store.Filter{
		Views:   views,
		Authors: []string{store.AuthorUser},
		NoTask:  true,
	}
	given, err = t.store.Newest(ctx, t.window, Recent, texts)
	if err != nil {
		return nil, nil, fmt.Errorf("read the texts: %w", err)
	}
	answers := store.Filter{
		Views:   views,
		Authors: []string{store.AuthorSupervisor},
		Kinds:   []string{store.KindText},
	}
	said, err = t.store.Newest(ctx, t.window, Recent, answers)
	if err != nil {
		return nil, nil, fmt.Errorf("read what was said: %w", err)
	}
	// a question that was taken back has no line any more, only what was said to it. One in a chat that was cleared counts
	// here too, or an older answer would come up again
	newest := int64(0)
	for _, e := range given {
		newest = max(newest, e.ID)
	}
	for _, e := range said {
		newest = max(newest, e.ReplyTo)
	}
	gone := func(e store.Entry) bool {
		return e.Chat > 0 && !slices.ContainsFunc(chats, func(c Chat) bool { return c.ID == e.Chat })
	}
	given = slices.DeleteFunc(given, gone)
	said = slices.DeleteFunc(said, func(e store.Entry) bool { return e.ID <= newest || e.State == store.StateHidden || gone(e) })
	return given, said, nil
}

// Entry is a line of the record, an empty one when it is not there.
func (t *Talk) Entry(ctx context.Context, id int64) (store.Entry, error) {
	if id == 0 {
		return store.Entry{}, nil
	}
	e, err := t.store.Entry(ctx, t.window, id)
	if err != nil {
		return store.Entry{}, store.IgnoreMissing(err)
	}
	return e, nil
}

// Started is a task that was made from one part of a text.
type Started struct {
	Part int
	Task store.Task
}

// Started are the tasks each text started, in the order of its parts.
func (t *Talk) Started(ctx context.Context) (map[int64][]Started, error) {
	current, filed, err := t.store.Lists(ctx, t.window)
	if err != nil {
		return nil, fmt.Errorf("read the tasks: %w", err)
	}
	res := map[int64][]Started{}
	for _, made := range slices.Concat(current, filed) {
		if entry, part := made.MadeFrom(); entry != 0 {
			res[entry] = append(res[entry], Started{Part: part, Task: made})
		}
	}
	for _, own := range res {
		slices.SortStableFunc(own, func(a, b Started) int { return a.Part - b.Part })
	}
	return res, nil
}
