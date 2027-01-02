package agterm

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/agterm/agtermtest"
)

func asked(session string) agtermtest.Review {
	return agtermtest.Review{ID: "V1", Session: session, Title: "the plan", Path: "/home/user/app/plan.md", Content: "# plan\n",
		Cards: []agtermtest.Card{
			{Text: "Merge it?", Options: []agtermtest.Option{{Label: "Yes", Recommended: true, Checked: true}, {Label: "No"}},
				Anchor: agtermtest.Anchor{Lines: &agtermtest.Lines{First: 4, Last: 6}}},
			{Text: "What else?", Multi: true, Options: []agtermtest.Option{{Label: "Docs"}, {Label: "Tests"}}},
			{Kind: "remark", Text: "a detail"}}}
}

func TestClient_ReviewFromItsOpeningToItsEnd(t *testing.T) {
	app := agtermtest.Start(t)
	session := app.AddSession(agtermtest.Session{})
	app.AddReview(asked(session))
	c, ctx := New(app.Socket()), t.Context()
	r, err := c.Review(ctx, "V1", true)
	require.NoError(t, err)
	assert.Equal(t, "open", r.State)
	assert.Equal(t, "# plan\n", r.Content)
	require.Len(t, r.Cards, 3)
	assert.Equal(t, Card{ID: "A1", Kind: "question", Text: "Merge it?", Anchor: Anchor{Lines: &Lines{First: 4, Last: 6}},
		Options: []Option{{Label: "Yes", Recommended: true, Checked: true}, {Label: "No"}}}, r.Cards[0])
	assert.Equal(t, map[string]Reply{"A1": {Picks: []string{"Yes"}, Seeded: true}}, r.Draft.Replies)
	assert.Zero(t, r.Revision)
	r, err = c.Review(ctx, "V1", false)
	require.NoError(t, err)
	assert.Empty(t, r.Content)

	_, err = c.SubmitReview(ctx, "V1", Answers{})
	require.EqualError(t, err, "A2 not answered: answer it, or leave a file note saying why not")
	r, err = c.AnswerReview(ctx, "V1", Answers{Cards: map[string]CardPick{"A1": {Picks: []string{"No"}}}})
	require.NoError(t, err)
	assert.Equal(t, int64(1), r.Revision)
	_, err = c.SubmitReview(ctx, "V1", Answers{Cards: map[string]CardPick{"A2": {None: true}}})
	var refusal *RefusedError
	require.ErrorAs(t, err, &refusal)
	assert.Equal(t, "the review changed meanwhile", refusal.Text)

	r, err = c.SubmitReview(ctx, "V1", Answers{Revision: 1, Cards: map[string]CardPick{"A2": {None: true}}})
	require.NoError(t, err)
	assert.Equal(t, "submitted", r.State)
	assert.Equal(t, int64(2), r.Revision)
	assert.Equal(t, "control", r.Answer.By)
	assert.InDelta(t, float64(time.Now().Unix()), r.Answer.EndedAt, 60)
	assert.Equal(t, []AnswerReply{{ID: "A1", Picks: []string{"No"}}, {ID: "A2", Picks: []string{}, None: true}}, r.Answer.Replies)
	_, err = c.SubmitReview(ctx, "V1", Answers{})
	require.EqualError(t, err, "the review was already submitted")
	_, err = c.Review(ctx, "V2", false)
	require.EqualError(t, err, "no such review: V2")
}

func TestClient_ReviewMovesOverAnotherSession(t *testing.T) {
	app := agtermtest.Start(t)
	session, hub := app.AddSession(agtermtest.Session{}), app.AddSession(agtermtest.Session{})
	app.AddReview(asked(session))
	c, ctx := New(app.Socket()), t.Context()
	r, err := c.PutReviewAside(ctx, "V1")
	require.NoError(t, err)
	assert.Positive(t, r.Later)
	r, err = c.MoveReview(ctx, "V1", hub)
	require.NoError(t, err)
	assert.Equal(t, hub, r.ShownOver)
	assert.Zero(t, r.Later)
	r, err = c.MoveReview(ctx, "V1", session)
	require.NoError(t, err)
	assert.Empty(t, r.ShownOver)
	app.EndReview("V1", false)
	r, err = c.Review(ctx, "V1", false)
	require.NoError(t, err)
	assert.Equal(t, "cancelled", r.State)          //nolint:misspell // agterm's word
	assert.Equal(t, "cancelled", r.Answer.Outcome) //nolint:misspell // agterm's word
}

func TestClient_ReviewThatAgtermDoesNotConfirm(t *testing.T) {
	app := agtermtest.Start(t)
	app.AddReview(agtermtest.Review{ID: "V1", Session: app.AddSession(agtermtest.Session{})})
	app.Fail(agtermtest.Fault{Cmd: "review.submit", Drop: true})
	c := New(app.Socket())
	_, err := c.SubmitReview(t.Context(), "V1", Answers{})
	var unknown *UnknownError
	require.ErrorAs(t, err, &unknown)
	r, err := c.Review(t.Context(), "V1", false)
	require.NoError(t, err)
	assert.Equal(t, "submitted", r.State)

	c, _ = replying(t, `{"ok":true,"result":{}}`)
	_, err = c.Review(t.Context(), "V1", false)
	require.ErrorAs(t, err, &unknown)
	c, _ = replying(t, `{"ok":true,"result":{"review":{"answer":{"endedAt":"now"}}}}`)
	_, err = c.Review(t.Context(), "V1", false)
	require.EqualError(t, err, "agterm gave a broken answer")
}
