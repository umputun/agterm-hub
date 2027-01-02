package board

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/agterm"
	"github.com/umputun/agterm-hub/app/agterm/agtermtest"
	"github.com/umputun/agterm-hub/app/board/live"
	"github.com/umputun/agterm-hub/app/board/rows"
	"github.com/umputun/agterm-hub/app/review"
	"github.com/umputun/agterm-hub/app/store"
)

// cAsked are two questions, the second one with an answer ticked before the user came.
var cAsked = []agtermtest.Card{
	{ID: "A1", Kind: "question", Text: "Go on?", Options: []agtermtest.Option{{Label: "Yes"}, {Label: "No"}}},
	{ID: "A2", Kind: "question", Text: "Which?", Multi: true, Options: []agtermtest.Option{{Label: "a", Checked: true}, {Label: "b"}}},
}

func cPicks() map[string]CardAnswer {
	return map[string]CardAnswer{"A1": {Picks: []string{"Yes"}}, "A2": {Picks: []string{"a"}}}
}

// cSummed has each review summed up already.
func cSummed(b *bench) {
	works := "It works."
	b.sums.ReviewFunc = func(string, string, string, []string, bool) *string { return &works }
}

// cDid is what was done to the reviews.
func cDid(b *bench) []string {
	all := b.app.Requests("review.answer", "review.submit", "review.move", "review.later")
	res := make([]string, 0, len(all))
	for _, r := range all {
		res = append(res, r.Cmd)
	}
	return res
}

func cNote(b *bench, id string) {
	b.app.ChangeReview(id, func(r *agtermtest.Review) { r.Notes = append(r.Notes, agtermtest.Note{Text: "why?"}) })
}

func TestWindow_ReviewIsDecidedFromItsCard(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		id := cReview(b, task, agtermtest.Review{Cards: cAsked})
		row := b.rowAt(task.ID)
		assert.Equal(t, []string{rows.Needs, id, "The plan"}, []string{row.State, row.Review, row.Line})
		require.NotNil(t, row.Decisions)

		some := OnReview{Task: task.ID, Review: id, Seen: "0", Answers: map[string]CardAnswer{"A2": {Picks: []string{"a"}}}}
		require.ErrorIs(t, b.Decide(b.ctx(), some), review.ErrUnanswered)
		all := OnReview{Task: task.ID, Review: id, Seen: "0", Answers: cPicks()}
		cNote(b, id)
		require.ErrorIs(t, b.Decide(b.ctx(), all), review.ErrAnswersChanged)
		assert.Empty(t, cDid(b))
		assert.Equal(t, 1, b.rowAt(task.ID).Notes, "the refusal stands beside the review as it is")

		all.Seen = "1"
		require.NoError(t, b.Decide(b.ctx(), all))
		got, _ := b.app.Review(id)
		assert.Equal(t, "submitted", got.State)
		assert.Equal(t, []string{"Yes"}, got.Replies["A1"].Picks)
		assert.Empty(t, b.rowAt(task.ID).Review)
		_, err := b.Store.Approval(b.ctx(), id)
		require.ErrorIs(t, err, store.ErrNotFound, "it was no draft")
	})
}

func TestWindow_DraftIsApprovedAsItsCardShowedIt(t *testing.T) {
	inWindow(t, func(b *bench) {
		cSummed(b)
		task := b.task("fix the lexer")
		id := cReview(b, task, agtermtest.Review{Tag: "draft"})
		b.app.ChangeReview(id, func(*agtermtest.Review) {})
		req := OnReview{Task: task.ID, Review: id, Seen: "0"}
		require.Error(t, b.Approve(b.ctx(), req))
		assert.Empty(t, cDid(b))
		_, err := b.Store.Approval(b.ctx(), id)
		require.ErrorIs(t, err, store.ErrNotFound)
	})
}

func TestWindow_ApprovalIsOnRecordWithTheRevisionOfTheDraft(t *testing.T) {
	inWindow(t, func(b *bench) {
		cSummed(b)
		task := b.task("fix the lexer")
		id := cReview(b, task, agtermtest.Review{Tag: "draft"})
		require.NoError(t, b.Approve(b.ctx(), OnReview{Task: task.ID, Review: id, Seen: "0"}))
		got, _ := b.app.Review(id)
		a, err := b.Store.Approval(b.ctx(), id)
		require.NoError(t, err)
		assert.Equal(t, []string{"submitted", "approved", store.AuthorUser}, []string{got.State, a.State, a.By})
		assert.EqualValues(t, got.Revision, a.Revision)
	})
}

func TestWindow_OnlyADraftWithoutQuestionsNotesAndDoubtsIsApprovedFromItsCard(t *testing.T) {
	t.Parallel()
	works, none := "It works.", ""
	tests := []struct {
		name    string
		review  agtermtest.Review
		seen    string
		summary *string
	}{
		{"a question on it", agtermtest.Review{Tag: "draft", Cards: []agtermtest.Card{cYes}}, "0", &works},
		{"a note of the user", agtermtest.Review{Tag: "draft", Revision: 1, Notes: []agtermtest.Note{{Text: "no"}}}, "1", &works},
		{"no draft", agtermtest.Review{}, "0", &works},
		{"no summary yet", agtermtest.Review{Tag: "draft"}, "0", nil},
		{"no summary to come", agtermtest.Review{Tag: "draft"}, "0", &none},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			inWindow(t, func(b *bench) {
				b.sums.ReviewFunc = func(_, _, _ string, _ []string, whole bool) *string {
					assert.Equal(t, tt.review.Tag == "draft", whole)
					return tt.summary
				}
				task := b.task("fix the lexer")
				id := cReview(b, task, tt.review)
				require.ErrorIs(t, b.Approve(b.ctx(), OnReview{Task: task.ID, Review: id, Seen: tt.seen}), review.ErrOnItsPage)
				assert.Empty(t, cDid(b))
				_, err := b.Store.Approval(b.ctx(), id)
				require.ErrorIs(t, err, store.ErrNotFound)
			})
		})
	}
}

func TestWindow_SubmitThatWasRefusedOrNotConfirmedIsSentOnceAndApprovesNothing(t *testing.T) {
	t.Parallel()
	const stillOpen = "agterm did not confirm this. The review is still open, look at it before you press again"
	const wasSent = "agterm did not confirm this, and the review was submitted when asked again"
	tests := []struct {
		name     string
		fault    agtermtest.Fault
		why      string
		approval string
	}{
		{"refused", agtermtest.Fault{Refuse: "the review changed meanwhile"}, "Not submitted: the review changed meanwhile", ""},
		{"no reply and done", agtermtest.Fault{Drop: true}, wasSent, "unknown"},
		{"no reply and not done", agtermtest.Fault{Drop: true, Undone: true}, stillOpen, "unknown"},
		{"half a reply", agtermtest.Fault{Half: true}, wasSent, "unknown"},
		{"a host that did not answer", agtermtest.Fault{Unanswered: true, Undone: true}, stillOpen, "unknown"},
	}
	for _, tt := range tests {
		tt.fault.Cmd = "review.submit"
		t.Run(tt.name, func(t *testing.T) {
			inWindow(t, func(b *bench) {
				cSummed(b)
				task := b.task("fix the lexer")
				id := cReview(b, task, agtermtest.Review{Cards: cAsked})
				b.app.Fail(tt.fault)
				require.EqualError(t, b.Decide(b.ctx(), OnReview{Task: task.ID, Review: id, Seen: "0", Answers: cPicks()}), tt.why)
				assert.Equal(t, []string{"review.submit"}, cDid(b))
				got, _ := b.app.Review(id)
				assert.Equal(t, got.State == "open", b.rowAt(task.ID).Review == id)
			})
		})
		t.Run(tt.name+", a draft", func(t *testing.T) {
			inWindow(t, func(b *bench) {
				cSummed(b)
				task := b.task("fix the lexer")
				id := cReview(b, task, agtermtest.Review{Tag: "draft"})
				b.app.Fail(tt.fault)
				why := tt.why
				if why == wasSent {
					why += ". Whether the approval arrived is not certain"
				}
				require.EqualError(t, b.Approve(b.ctx(), OnReview{Task: task.ID, Review: id, Seen: "0"}), why)
				assert.Equal(t, []string{"review.submit"}, cDid(b))
				a, err := b.Store.Approval(b.ctx(), id)
				if tt.approval == "" {
					require.ErrorIs(t, err, store.ErrNotFound)
					return
				}
				require.NoError(t, err)
				assert.Equal(t, tt.approval, a.State)
			})
		})
	}
}

func TestWindow_PressIsForTheReviewThatWasShown(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		change func(b *bench, t store.Task, req *OnReview)
		want   error
	}{
		{"another review", func(_ *bench, _ store.Task, req *OnReview) { req.Review = "R9" }, review.ErrGone},
		{"another conversation", func(b *bench, t store.Task, _ *OnReview) { b.runs(t.Session, "else") }, review.ErrGone},
		{"a closed session", func(b *bench, t store.Task, _ *OnReview) { b.app.Close(t.Session) }, review.ErrGone},
		{"a review that ended", func(b *bench, _ store.Task, req *OnReview) { b.app.EndReview(req.Review, false) }, review.ErrGone},
		{"a task that is not there", func(_ *bench, _ store.Task, req *OnReview) { req.Task = 999 }, store.ErrNotListed},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			inWindow(t, func(b *bench) {
				task := b.task("fix the lexer")
				req := OnReview{Task: task.ID, Review: cReview(b, task, agtermtest.Review{Cards: cAsked}), Seen: "0", Answers: cPicks()}
				tt.change(b, task, &req)
				for _, press := range []func(context.Context, OnReview) error{b.OpenReview, b.PutAside, b.Decide, b.Approve} {
					require.ErrorIs(t, press(b.ctx(), req), tt.want)
				}
				assert.Empty(t, cDid(b))
			})
		})
	}
}

func TestWindow_ReviewIsPutAsideWithWhatWasPicked(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		given map[string]CardAnswer
		seen  string
		want  []string
	}{
		{"with picks", cPicks(), "0", []string{"review.answer", "review.later"}},
		{"with nothing new", map[string]CardAnswer{"A2": {Picks: []string{"a"}}}, "0", []string{"review.later"}},
		{"with older ones", cPicks(), "9", []string{"review.later"}},
		{"from the menu", nil, "", []string{"review.later"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			inWindow(t, func(b *bench) {
				task := b.task("fix the lexer")
				id := cReview(b, task, agtermtest.Review{Cards: cAsked})
				assert.Equal(t, agterm.StatusBlocked, b.shows(StateQuery{}).Light)
				require.NoError(t, b.PutAside(b.ctx(), OnReview{Task: task.ID, Review: id, Seen: tt.seen, Answers: tt.given}))
				assert.Equal(t, tt.want, cDid(b))
				row := b.rowAt(task.ID)
				assert.Equal(t, []string{rows.Needs, id}, []string{row.State, row.Review})
				assert.True(t, row.Aside)
				assert.NotEqual(t, agterm.StatusBlocked, b.shows(StateQuery{}).Light)
			})
		})
	}
}

func TestWindow_PicksThatCannotBeSavedHoldUpOpenAndLater(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		id := cReview(b, task, agtermtest.Review{Cards: cAsked})
		req := OnReview{Task: task.ID, Review: id, Seen: "0", Answers: cPicks()}
		for _, press := range []func(context.Context, OnReview) error{b.OpenReview, b.PutAside} {
			b.app.Fail(agtermtest.Fault{Cmd: "review.answer", Refuse: "no"})
			require.EqualError(t, press(b.ctx(), req), "Your answers were not saved: no")
			b.maker.KeepTexts(nil)
			b.app.Fail(agtermtest.Fault{Cmd: "review.show", Times: -1, Refuse: "the reviewed text cannot be read"})
			require.ErrorIs(t, press(b.ctx(), req), review.ErrUnreadable)
			row := b.rowAt(task.ID)
			assert.Equal(t, id, row.Review, "it can still be opened")
			assert.Nil(t, row.Decisions)
			b.app.Recover()
		}
		assert.Equal(t, []string{"review.answer", "review.answer"}, cDid(b))
	})
}

func TestWindow_ReviewOpensOverTheHubWithWhatWasPicked(t *testing.T) {
	inWindow(t, func(b *bench) {
		one, two := b.task("fix the lexer"), b.task("write the docs")
		id := cReview(b, one, agtermtest.Review{Cards: cAsked, Later: 5})
		other := cReview(b, two, agtermtest.Review{Cards: cAsked})
		require.NoError(t, b.OpenReview(b.ctx(), OnReview{Task: one.ID, Review: id, Seen: "0", Answers: cPicks()}))
		assert.Equal(t, []string{"review.answer", "review.move"}, cDid(b))
		got, _ := b.app.Review(id)
		assert.Equal(t, b.hub, got.ShownOver)
		assert.Equal(t, []string{"Yes"}, got.Replies["A1"].Picks)
		assert.Len(t, b.center.CloseViewCalls(), 1)
		assert.Equal(t, -1, cTask(b, one.ID).Pilot, "autopilot leaves what the user takes up again")

		require.ErrorIs(t, b.OpenReview(b.ctx(), OnReview{Task: two.ID, Review: other}), review.ErrAnotherHere)
		here := OnReview{Task: one.ID, Review: id, Seen: "1", Answers: cPicks()}
		for _, press := range []func(context.Context, OnReview) error{b.Decide, b.PutAside, b.Approve} {
			require.ErrorIs(t, press(b.ctx(), here), review.ErrHere)
		}
		assert.Len(t, cDid(b), 2)
		require.NoError(t, b.OpenReview(b.ctx(), here), "a hidden one comes back")
	})
}

func TestWindow_ReviewThatCannotOpenOverTheHubSaysWhy(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		id := cReview(b, task, agtermtest.Review{Cards: cAsked})
		b.app.Fail(agtermtest.Fault{Cmd: "review.move", Refuse: "overlay already open"})
		require.EqualError(t, b.OpenReview(b.ctx(), OnReview{Task: task.ID, Review: id}), "The review cannot open here: overlay already open")
		b.center.CloseViewFunc = func(context.Context, agterm.Session) error { return live.ErrNoHub }
		require.ErrorIs(t, b.OpenReview(b.ctx(), OnReview{Task: task.ID, Review: id}), live.ErrNoHub)
		assert.Zero(t, cTask(b, task.ID).Pilot)
		assert.Len(t, b.app.Requests("review.move"), 1)
	})
}

func TestWindow_NextReviewComesWhenOneEndsOrIsPutAside(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		b.app.ChangeSession(task.Session, func(s *agtermtest.Session) { s.Right = &agtermtest.Pane{Foreground: []string{"codex"}} })
		one, two := cReview(b, task, agtermtest.Review{Pane: agterm.Left}), cReview(b, task, agtermtest.Review{Pane: agterm.Right})
		shown := make([]string, 0, 3)
		for range 3 {
			shown = append(shown, b.rowAt(task.ID).Review)
			require.NoError(t, b.PutAside(b.ctx(), OnReview{Task: task.ID, Review: shown[len(shown)-1]}))
		}
		assert.Equal(t, []string{one, two, one}, shown)

		l, err := b.live.Read(b.ctx())
		require.NoError(t, err)
		b.app.EndReview(two, false)
		s := l.Sessions[task.Session]
		first := b.maker.FirstReview(b.ctx(), s)
		require.NotNil(t, first)
		assert.Equal(t, one, first.ID, "the other one ended after the tree was read")
		b.app.EndReview(one, false)
		assert.Nil(t, b.maker.FirstReview(b.ctx(), s))
		assert.Empty(t, s.Reviews)
	})
}

func TestWindow_TextOfAReviewIsReadOnce(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		id := cReview(b, task, agtermtest.Review{Content: "# Doc\n\nThe fix works.\n"})
		reads := func() (res int) {
			for _, r := range b.app.Requests("review.show") {
				if args, ok := r.Args["review"].(map[string]any); ok && args["content"] == true {
					res++
				}
			}
			return res
		}
		for range 3 {
			b.round()
		}
		assert.Equal(t, 1, reads())
		in := func(state string) {
			b.app.ChangeReview(id, func(r *agtermtest.Review) { r.State, r.Revision = state, r.Revision-1 })
			b.round()
		}
		in("gone")
		assert.Empty(t, b.rowAt(task.ID).Review)
		in("open")
		assert.Equal(t, id, b.rowAt(task.ID).Review)
		assert.Equal(t, 2, reads(), "nothing is kept of a review that is not open")
	})
}

// cGone is an agterm whose commands go out as the page that asked for them goes away.
type cGone struct {
	Agterm
	leave func()
}

func (g cGone) SubmitReview(ctx context.Context, id string, a agterm.Answers) (agterm.Review, error) {
	g.leave()
	return g.Agterm.SubmitReview(ctx, id, a) //nolint:wrapcheck // it is passed on as it is
}

func (g cGone) CloseChecked(ctx context.Context, window, session string, expect ...string) error {
	g.leave()
	return g.Agterm.CloseChecked(ctx, window, session, expect...) //nolint:wrapcheck // it is passed on as it is
}

// the submit went with the context of the request, so the draft lost its approval.
func TestWindow_DraftIsApprovedWhenThePageGoesAway(t *testing.T) {
	inWindow(t, func(b *bench) {
		cSummed(b)
		task := b.task("fix the lexer")
		id := cReview(b, task, agtermtest.Review{Tag: "draft"})
		ctx, cancel := context.WithCancel(b.ctx())
		b.Agterm = cGone{b.Agterm, cancel}
		require.NoError(t, b.Approve(ctx, OnReview{Task: task.ID, Review: id, Seen: "0"}))
		a, err := b.Store.Approval(b.ctx(), id)
		require.NoError(t, err)
		assert.Equal(t, "approved", a.State)
	})
}

func TestWindow_CardWithQuestionsTellsTheSizeToo(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		cReview(b, task, agtermtest.Review{Cards: cAsked})
		row := b.rowAt(task.ID)
		require.NotNil(t, row.Decisions)
		require.NotNil(t, row.Preview)
		assert.Equal(t, len(cAsked), row.Preview.Questions)
		assert.NotEmpty(t, row.Preview.Size)
		assert.Nil(t, row.Preview.Glance)
		assert.Empty(t, b.sums.ReviewCalls())
	})
}
