package store

import (
	"context"
	"slices"
)

// Box names one text box of the page: that of a task, that for new work, that of a chat or that of an item.
type Box struct {
	Window string
	View   string
	Chat   int64
	Task   int64  // 0 in the box for new work
	Item   string // the id of an item, "" for the box over the list
}

// Box names the box of a draft.
func (d Draft) Box() Box {
	return Box{Window: d.Window, View: d.View, Chat: d.Chat, Task: d.Task, Item: d.Item}
}

// Draft is the unsent text of a box, empty when none was saved.
func (s *Store) Draft(ctx context.Context, b Box) (Draft, error) {
	return recall(ctx, s, keyOf("draft", b), func(c *conn) Draft { return c.draft(b) })
}

// Drafts is every box of the window that was saved.
func (s *Store) Drafts(ctx context.Context, window string) ([]Draft, error) {
	res, err := recall(ctx, s, keyOf("drafts", window), func(c *conn) []Draft {
		res := []Draft{}
		c.all(&res, "SELECT * FROM drafts WHERE window = ? ORDER BY view, chat, task, item", window)
		return res
	})
	return slices.Clone(res), err
}

// SaveDraft keeps what a box holds. It refuses one of a chat the user cleared.
func (s *Store) SaveDraft(ctx context.Context, d Draft) error {
	return s.tx(ctx, "save a draft", func(c *conn) error { return c.saveDraft(d) })
}

func (c *conn) draft(b Box) Draft {
	res := Draft{Window: b.Window, View: b.View, Chat: b.Chat, Task: b.Task, Item: b.Item}
	c.one(&res, "SELECT * FROM drafts WHERE window = ? AND view = ? AND chat = ? AND task = ? AND item = ?", b.Window, b.View, b.Chat, b.Task, b.Item)
	return res
}

func (c *conn) saveDraft(d Draft) error {
	if d.Chat != 0 && d.View == ViewChat {
		if err := c.listed(d.Window, d.Chat); err != nil {
			return err
		}
	}
	if d.Task != 0 && d.Text == "" {
		c.exec("DELETE FROM drafts WHERE window = ? AND view = ? AND chat = ? AND task = ?", d.Window, d.View, d.Chat, d.Task)
		return nil
	}
	c.put(`INSERT OR REPLACE INTO drafts (window, view, chat, text, task, item, conversation, need)
		VALUES (:window, :view, :chat, :text, :task, :item, :conversation, :need)`, d)
	return nil
}
