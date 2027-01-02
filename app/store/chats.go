package store

import (
	"context"
	"slices"
	"strings"
)

// ChatAgent is the subagent that answers a chat, in one conversation of the supervisor.
type ChatAgent struct {
	Window       string
	Chat         int64
	Conversation string
	ID           string
}

// Chats is the window's chats that were not cleared, oldest first.
func (s *Store) Chats(ctx context.Context, window string) ([]Chat, error) {
	res, err := recall(ctx, s, keyOf("chats", window), func(c *conn) []Chat {
		res := []Chat{}
		c.all(&res, "SELECT * FROM chats WHERE window = ? AND NOT cleared ORDER BY id", window)
		return res
	})
	return slices.Clone(res), err
}

// AgentOf is the id of the subagent this conversation of the supervisor has for a chat, "" for none.
func (s *Store) AgentOf(ctx context.Context, window string, chat int64, conversation string) (string, error) {
	kept, err := recall(ctx, s, keyOf("agent of", window, chat), func(c *conn) string {
		var agent string
		c.one(&agent, "SELECT agent FROM chats WHERE window = ? AND id = ?", window, chat)
		return agent
	})
	if of, agent, _ := strings.Cut(kept, " "); of == conversation {
		return agent, err
	}
	return "", err
}

// KeepAgent records the subagent of a chat. Only that many chats keep theirs, those the user wrote in last, and one that
// still works on a text.
func (s *Store) KeepAgent(ctx context.Context, a ChatAgent, most int) error {
	return s.tx(ctx, "keep the subagent of a chat", func(c *conn) error {
		if err := c.listed(a.Window, a.Chat); err != nil {
			return err
		}
		c.exec("UPDATE chats SET agent = ? WHERE id = ?", a.Conversation+" "+a.ID, a.Chat)
		c.exec(`UPDATE chats SET agent = '' WHERE window = ? AND agent != ''
			AND id NOT IN (SELECT chat FROM log WHERE author = ? AND state = ?)
			AND id NOT IN (SELECT c.id FROM chats c JOIN log l ON l.chat = c.id AND l.author = ?
				WHERE c.window = ? AND instr(c.agent, ?) = 1 GROUP BY c.id ORDER BY max(l.id) DESC LIMIT ?)`,
			a.Window, AuthorUser, StateOpen, AuthorUser, a.Window, a.Conversation+" ", most)
		return nil
	})
}

// SeeChat records the newest line of a chat that was on screen.
func (s *Store) SeeChat(ctx context.Context, window string, chat, line int64) error {
	return s.tx(ctx, "record what was read of a chat", func(c *conn) error {
		c.exec("UPDATE chats SET seen = ? WHERE window = ? AND id = ? AND seen < ?", line, window, chat, line)
		return nil
	})
}

// ClearChat takes a chat out of the list for good, unless a text of the user in it went nowhere yet. It stops nothing
// that was asked for there.
func (s *Store) ClearChat(ctx context.Context, window string, chat int64) error {
	return s.tx(ctx, "clear a chat", func(c *conn) error {
		if err := c.listed(window, chat); err != nil {
			return err
		}
		if strings.TrimSpace(c.draft(Box{Window: window, View: ViewChat, Chat: chat}).Text) != "" {
			return RefusedError("Send or clear the text in the box first")
		}
		if c.has("SELECT 1 FROM log WHERE chat = ? AND author = ? AND state = ?", chat, AuthorUser, StateFailed) {
			return RefusedError("A text of yours in it was not sent. Put it in the box first, then send or clear it")
		}
		if c.has(`SELECT 1 FROM log l WHERE chat = ? AND author = ? AND state = ?
				AND NOT EXISTS (SELECT 1 FROM messages WHERE log = l.id AND delivered IS NOT NULL)`, chat, AuthorUser, StateOpen) {
			return RefusedError("A text of yours in it is still on its way")
		}
		c.exec("UPDATE chats SET cleared = 1, agent = '' WHERE id = ?", chat)
		c.exec("DELETE FROM drafts WHERE window = ? AND view = ? AND chat = ?", window, ViewChat, chat)
		return nil
	})
}

// AnswerQuestion answers a question of the user in its chat, and makes one typed in Tasks a chat of its own with the
// answer.
func (s *Store) AnswerQuestion(ctx context.Context, window string, entry int64, text string) error {
	return s.tx(ctx, "answer a question", func(c *conn) error {
		about, ok := c.entry(window, entry)
		if !ok {
			return ErrNotFound
		}
		if about.View == ViewTasks {
			about.View, about.Chat = ViewAsked, c.newChat(window)
			c.exec("UPDATE log SET view = ?, chat = ? WHERE id = ?", about.View, about.Chat, entry)
		}
		c.addEntry(Entry{
			Window:  window,
			View:    about.View,
			Author:  AuthorSupervisor,
			Kind:    KindText,
			Text:    text,
			ReplyTo: entry,
			Context: KindAnswer,
			Chat:    about.Chat,
		})
		return nil
	})
}

func (c *conn) newChat(window string) int64 {
	return c.put("INSERT INTO chats (window) VALUES (:window)", Chat{Window: window})
}

// listed refuses a chat that was cleared, for what a page still sends for it.
func (c *conn) listed(window string, chat int64) error {
	if !c.has("SELECT 1 FROM chats WHERE window = ? AND id = ? AND NOT cleared", window, chat) {
		return RefusedError("That chat was cleared")
	}
	return nil
}
