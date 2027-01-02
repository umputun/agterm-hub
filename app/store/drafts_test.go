package store

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestStore_EachTaskAndTheBoxForNewWorkKeepTheirOwnText(t *testing.T) {
	e := newEnv(t)
	fresh := Draft{Window: "W1", View: ViewTasks, Text: "a new one"}
	yes, docs := textFor(3, 9, "yes"), textFor(4, 0, "and the docs")
	for _, d := range []Draft{fresh, yes, docs} {
		e.save(d)
	}
	assert.ElementsMatch(t, []Draft{fresh, yes, docs}, e.drafts())

	yes.Text = ""
	e.save(yes)
	assert.ElementsMatch(t, []Draft{fresh, docs}, e.drafts())
	e.typed("a new one")
	assert.ElementsMatch(t, []Draft{{Window: "W1", View: ViewTasks}, docs}, e.drafts())
}

func TestStore_EachViewKeepsItsOwnDraft(t *testing.T) {
	e := newEnv(t)
	e.save(Draft{Window: "W1", View: ViewTasks, Text: "a new one"})
	entry, err := e.Entry(e.ctx(), "W1", e.typedIn(ViewChat, "what runs?"))
	require.NoError(t, err)
	e.save(Draft{Window: "W1", View: ViewChat, Text: "and since when?"})
	e.save(Draft{Window: "W1", View: ViewChat, Text: "and why?", Chat: entry.Chat})

	assert.Equal(t, "a new one", e.draft(Box{View: ViewTasks}).Text)
	assert.Equal(t, "and since when?", e.draft(Box{View: ViewChat}).Text)
	assert.Equal(t, "and why?", e.draft(Box{View: ViewChat, Chat: entry.Chat}).Text)
	other, err := e.Draft(e.ctx(), Box{Window: "W2", View: ViewTasks})
	require.NoError(t, err)
	assert.Equal(t, Draft{Window: "W2", View: ViewTasks}, other)
	e.typed("a new one")
	assert.Empty(t, e.draft(Box{View: ViewTasks}).Text)
}

func TestStore_TheBoxOfAnItemHasNothingToDoWithTheChatOfItsNumber(t *testing.T) {
	e := newEnv(t)
	e.save(Draft{Window: "W1", View: ViewAttention, Text: "look at it", Item: "forge/1"})
	e.save(Draft{Window: "W1", View: ViewAttention, Text: "a new one"})
	_, err := e.SettleEntry(e.ctx(), "W1", e.typedIn(ViewChat, "what runs?"))
	require.NoError(t, err)
	e.do(e.ClearChat(e.ctx(), "W1", 1))
	assert.Equal(t, "look at it", e.draft(Box{View: ViewAttention, Item: "forge/1"}).Text)

	_, err = e.Add(e.ctx(), Entry{Window: "W1", View: ViewTasks, Author: AuthorUser, Kind: KindText, Text: "a new one", State: StateOpen},
		&Box{Window: "W1", View: ViewAttention})
	require.NoError(t, err)
	assert.Empty(t, e.draft(Box{View: ViewAttention}).Text)
	assert.Equal(t, "look at it", e.draft(Box{View: ViewAttention, Item: "forge/1"}).Text)
}
