package messages

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/inbox/messages/mocks"
	"github.com/umputun/agterm-hub/app/proc"
)

func TestFeed_TakesWhatIsRightAndNamesTheRestByItsPlace(t *testing.T) {
	const good = `{"id":"p0","author":"carol","at":1798801200,"text":"secret"}`
	tests := []struct {
		name    string
		post    string
		want    post
		refused string
	}{
		{name: "the required fields alone", post: `{"id":"p1","author":"carol","at":1798801200.5,"text":" hi "}`,
			want: post{Chat: "c1", ID: "p1", Author: "carol", At: 1798801200.5, Text: "hi", Files: "[]"}},
		{name: "all fields and an unknown one", post: `{"id":"p1","thread":"p0","author":"carol","mine":true,"at":1,"text":"hi","link":"https://chat.example.com/p/1","files":["a.csv"],"mood":1}`,
			want: post{Chat: "c1", ID: "p1", Thread: "p0", Author: "carol", Mine: true, At: 1, Text: "hi", Link: "https://chat.example.com/p/1", Files: `["a.csv"]`}},
		{name: "a file and no text", post: `{"id":"p1","author":"carol","at":1,"text":"","files":["a.csv"]}`, want: post{Chat: "c1", ID: "p1", Author: "carol", At: 1, Files: `["a.csv"]`}},
		{name: "a deleted one", post: `{"id":"p1","deleted":true}`, want: post{Chat: "c1", ID: "p1", Deleted: true}},
		{name: "an answer to itself", post: `{"id":"p1","thread":"p1","author":"carol","at":1,"text":"hi"}`, want: post{Chat: "c1", ID: "p1", Author: "carol", At: 1, Text: "hi", Files: "[]"}},
		{name: "a link that is no https", post: `{"id":"p1","author":"carol","at":1,"text":"hi","link":"file:///secret"}`, want: post{Chat: "c1", ID: "p1", Author: "carol", At: 1, Text: "hi", Files: "[]"},
			refused: "conversations[0].posts[1]: the link is left out, it has to be a full https address of up to 500 characters"},
		{name: "a link of two lines", post: `{"id":"p1","author":"carol","at":1,"text":"hi","link":"https://example.com/a\nsecret"}`, want: post{Chat: "c1", ID: "p1", Author: "carol", At: 1, Text: "hi", Files: "[]"},
			refused: "conversations[0].posts[1]: the link is left out, it has to be a full https address of up to 500 characters"},
		{name: "no author", post: `{"id":"p1","at":1,"text":"secret"}`, refused: "conversations[0].posts[1]: no author"},
		{name: "no id", post: `{"author":"carol","at":1,"text":"secret"}`, refused: "conversations[0].posts[1]: no id"},
		{name: "no text", post: `{"id":"p1","author":"carol","at":1}`, refused: "conversations[0].posts[1]: no text and no files"},
		{name: "milliseconds", post: `{"id":"p1","author":"carol","at":1798801200000,"text":"secret"}`, refused: "conversations[0].posts[1]: at has to be in seconds since 1970, it looks like milliseconds"},
		{name: "a time as text", post: `{"id":"p1","author":"carol","at":"secret","text":"secret"}`, refused: "conversations[0].posts[1]: at is of another type"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := (&feed{}).parse([]byte(`{"conversations":[{"id":"c1","name":"carol","kind":"direct","posts":[` + good + "," + tt.post + `]}]}`))
			require.NoError(t, err)
			require.Len(t, got.chats, 1)
			if tt.want == (post{}) {
				assert.Len(t, got.chats[0].posts, 1)
			} else {
				require.Len(t, got.chats[0].posts, 2)
				assert.Equal(t, tt.want, got.chats[0].posts[1])
			}
			assert.Equal(t, tt.refused, strings.Join(got.refused, "; "))
		})
	}
}

func TestFeed_RefusesAChatOrAnOutputThatIsNotOfTheFormat(t *testing.T) {
	tests := []struct {
		name, output, refused, err string
	}{
		{name: "nothing new", output: `{"conversations":[]}`},
		{name: "a wrong kind", output: `{"conversations":[{"id":"c1","name":"secret","kind":"room","posts":[]}]}`, refused: "conversations[0]: kind has to be direct, group or channel"},
		{name: "a chat with no id", output: `{"conversations":[{"name":"secret","kind":"group","posts":[]}]}`, refused: "conversations[0]: no id"},
		{name: "a chat with no name", output: `{"conversations":[{"id":"c1","kind":"group","posts":[]}]}`, refused: "conversations[0]: no name"},
		{name: "no list", output: `{"user":"ann"}`, err: "no list of conversations"},
		{name: "words before it", output: `reading secret`, err: "no JSON at byte 1"},
		{name: "a long cursor", output: `{"cursor":"` + strings.Repeat("x", cursorMost+1) + `","conversations":[]}`, err: "a cursor of more than 64 KB"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := (&feed{}).parse([]byte(tt.output))
			if tt.err != "" {
				require.EqualError(t, err, tt.err)
				return
			}
			require.NoError(t, err)
			assert.Empty(t, got.chats)
			assert.Equal(t, tt.refused, strings.Join(got.refused, "; "))
		})
	}
}

func TestFeed_AFailureHasWhatTheProgramSaidLast(t *testing.T) {
	f := &feed{command: "chats", run: &mocks.RunnerMock{RunFunc: func(_ context.Context, cmd proc.Command) ([]byte, error) {
		assert.Equal(t, []string{"/bin/sh", "-c", "chats"}, cmd.Args)
		return nil, &proc.ExitError{Code: 2, Errors: "starting\nthe token is over"}
	}}}
	_, err := f.read(t.Context(), "")
	require.EqualError(t, err, "Your program for the chats failed: ended with 2: starting\nthe token is over")
	f.run = &mocks.RunnerMock{RunFunc: func(context.Context, proc.Command) ([]byte, error) { return nil, context.DeadlineExceeded }}
	_, err = f.read(t.Context(), "")
	require.EqualError(t, err, "Your program for the chats took longer than 60 seconds")
}

func TestTry_SaysWhatAnAdapterDoesWrongAndQuotesNothing(t *testing.T) {
	docs, err := os.ReadFile("../../../docs/messages.md")
	require.NoError(t, err)
	_, example, ok := strings.Cut(string(docs), "```json\n{\n  \"user\"")
	require.True(t, ok)
	example, _, _ = strings.Cut("{\n  \"user\""+example, "```")
	tests := []struct {
		name    string
		outputs []string
		want    []string
		absent  string
	}{
		{name: "the example of the docs", outputs: []string{example, `{"conversations":[]}`}, want: []string{"The format is right.", "1 conversations, 2 posts", "0 conversations, 0 posts"}, absent: "No post has mine"},
		{name: "a wrong post", outputs: []string{`{"user":"ann","cursor":"c","conversations":[{"id":"c1","name":"carol","kind":"direct","posts":[{"id":"p1","at":1,"text":"secret"}]}]}`, `{"conversations":[]}`},
			want: []string{"conversations[0].posts[0]: no author", "To put right: 1", "The first run brought no post"}, absent: "The format is right"},
		{name: "no cursor and no mine", outputs: []string{`{"conversations":[{"id":"c1","name":"carol","kind":"direct","posts":[{"id":"p1","author":"carol","at":1,"text":"secret"}]}]}`},
			want: []string{"1 posts came again unchanged, which is right without a cursor", "No post has mine", "There is no user"}, absent: "in spite of the cursor"},
		{name: "a cursor that does nothing", outputs: []string{`{"user":"ann","cursor":"c","conversations":[{"id":"c1","name":"carol","kind":"direct","posts":[{"id":"p1","author":"ann","mine":true,"at":1,"text":"secret"}]}]}`},
			want: []string{"1 posts came again unchanged in spite of the cursor"}, absent: "No post has mine"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			run := &mocks.RunnerMock{}
			run.RunFunc = func(context.Context, proc.Command) ([]byte, error) {
				return []byte(tt.outputs[min(len(run.RunCalls()), len(tt.outputs))-1]), nil
			}
			got, err := Try(t.Context(), run, "chats")
			require.NoError(t, err)
			for _, want := range tt.want {
				assert.Contains(t, got, want)
			}
			for _, absent := range []string{tt.absent, "secret", "carol", "export"} {
				assert.NotContains(t, got, absent)
			}
		})
	}
}
