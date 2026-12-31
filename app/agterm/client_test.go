package agterm

import (
	"bufio"
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/agterm/agtermtest"
)

const (
	windowID = "A1000000-0000-4000-8000-000000000001"
	rowID    = "5A1C0000-0000-4000-8000-000000000001"
	paneID   = "9B000000-0000-4000-8000-000000000001"
)

// replying listens on a socket and gives each request the same bytes, then closes the connection.
func replying(t *testing.T, line string) (client *Client, asked <-chan string) {
	t.Helper()
	dir, err := os.MkdirTemp("", "agt")
	require.NoError(t, err)
	path := filepath.Join(dir, "s")
	listener, err := net.Listen("unix", path)
	require.NoError(t, err)
	got := make(chan string, 10)
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			req, _ := bufio.NewReader(conn).ReadString('\n')
			got <- req
			_, _ = conn.Write([]byte(line))
			_ = conn.Close()
		}
	}()
	t.Cleanup(func() {
		_ = listener.Close()
		_ = os.RemoveAll(dir)
	})
	return New(path), got
}

func TestClient_Requests(t *testing.T) {
	const ok = `{"ok":true,"result":{"id":"X","pageID":"P1","messageID":"M1","text":"a\nb","cursor":{"column":7},` +
		`"tree":{},"windows":[],"messages":[],"review":{"state":"open"},"events":{"run":"R1","next":4,"items":[]}}}` + "\n"
	at := `"window":"` + windowID + `"`
	tbl := []struct {
		name   string
		do     func(ctx context.Context, c *Client) error
		cmd    string
		target string
		args   string
	}{
		{"version", func(ctx context.Context, c *Client) error { _, err := c.Version(ctx); return err }, "version", "", `{}`},
		{"restore mode", func(ctx context.Context, c *Client) error { _, err := c.Restoring(ctx); return err }, "restore.mode", "", `{}`},
		{"windows", func(ctx context.Context, c *Client) error { _, err := c.Windows(ctx); return err }, "window.list", "", `{}`},
		{"select window", func(ctx context.Context, c *Client) error { return c.SelectWindow(ctx, windowID) },
			"window.select", windowID, `{}`},
		{"tree", func(ctx context.Context, c *Client) error { _, err := c.Tree(ctx, windowID); return err }, "tree", "", `{` + at + `}`},
		{"screen", func(ctx context.Context, c *Client) error {
			_, err := c.Text(ctx, TextRequest{Window: windowID, Session: rowID, Pane: paneID})
			return err
		}, "session.text", rowID, `{` + at + `,"paneID":"` + paneID + `"}`},
		{"last lines", func(ctx context.Context, c *Client) error {
			_, err := c.Text(ctx, TextRequest{Window: windowID, Session: rowID, Pane: Left, Lines: 10})
			return err
		}, "session.text", rowID, `{` + at + `,"pane":"left","lines":10}`},
		{"all text", func(ctx context.Context, c *Client) error {
			_, err := c.Text(ctx, TextRequest{Window: windowID, Session: rowID, Pane: Left, All: true})
			return err
		}, "session.text", rowID, `{` + at + `,"pane":"left","all":true}`},
		{"cursor of a place", func(ctx context.Context, c *Client) error {
			_, err := c.Cursor(ctx, windowID, rowID, Left)
			return err
		}, "surface.cursor", "surface:" + rowID + ":left", `{` + at + `}`},
		{"cursor of a pane", func(ctx context.Context, c *Client) error {
			_, err := c.Cursor(ctx, windowID, rowID, paneID)
			return err
		}, "surface.cursor", rowID, `{` + at + `,"paneID":"` + paneID + `"}`},
		{"type", func(ctx context.Context, c *Client) error {
			return c.Type(ctx, Input{Window: windowID, Session: rowID, Pane: paneID, Text: "\x1b"})
		}, "session.type", rowID, `{` + at + `,"paneID":"` + paneID + `","text":"\u001b"}`},
		{"paste", func(ctx context.Context, c *Client) error {
			return c.Paste(ctx, Input{Window: windowID, Session: rowID, Pane: Left, Text: "a\nb"})
		}, "session.paste.text", rowID, `{` + at + `,"pane":"left","text":"a\nb"}`},
		{"new session", func(ctx context.Context, c *Client) error {
			_, err := c.NewSession(ctx, NewSession{Window: windowID, Workspace: "hub", Cwd: "/tmp/app", Name: "app"})
			return err
		}, "session.new", "", `{` + at + `,"workspaceName":"hub","createWorkspace":true,"cwd":"/tmp/app","name":"app","noSelect":true}`},
		{"new selected session outside of all workspaces", func(ctx context.Context, c *Client) error {
			_, err := c.NewSession(ctx, NewSession{Window: windowID, Cwd: "/tmp/app", Name: "app", Select: true})
			return err
		}, "session.new", "", `{` + at + `,"workspace":"root","cwd":"/tmp/app","name":"app"}`},
		{"new companion", func(ctx context.Context, c *Client) error {
			_, err := c.NewCompanion(ctx, NewCompanion{Window: windowID, Parent: rowID, Cwd: "/tmp/app", Name: "fix",
				Tint: "gray", TintOn: []string{"icon", "name"}})
			return err
		}, "session.companion.new", rowID, `{` + at + `,"cwd":"/tmp/app","name":"fix","tint":"gray","tintOn":["icon","name"],"noSelect":true}`},
		{"select", func(ctx context.Context, c *Client) error { return c.SelectSession(ctx, windowID, rowID) },
			"session.select", rowID, `{` + at + `}`},
		{"move", func(ctx context.Context, c *Client) error { return c.MoveSession(ctx, windowID, rowID, "top") },
			"session.move", rowID, `{` + at + `,"to":"top"}`},
		{"focus", func(ctx context.Context, c *Client) error { return c.FocusPane(ctx, windowID, rowID, Right) },
			"session.focus", rowID, `{` + at + `,"pane":"right"}`},
		{"scratch", func(ctx context.Context, c *Client) error { return c.HideScratch(ctx, windowID, rowID) },
			"session.scratch", rowID, `{` + at + `,"mode":"off"}`},
		{"split", func(ctx context.Context, c *Client) error { return c.Split(ctx, windowID, rowID) },
			"session.split", rowID, `{` + at + `,"mode":"on"}`},
		{"rename", func(ctx context.Context, c *Client) error { return c.RenameSession(ctx, windowID, rowID, "fix") },
			"session.rename", rowID, `{` + at + `,"name":"fix"}`},
		{"close", func(ctx context.Context, c *Client) error { return c.CloseSession(ctx, windowID, rowID) },
			"session.close", rowID, `{` + at + `}`},
		{"close undoable", func(ctx context.Context, c *Client) error { return c.CloseUndoable(ctx, windowID, rowID) },
			"session.close", rowID, `{` + at + `,"undoable":true}`},
		{"close without companions", func(ctx context.Context, c *Client) error { return c.CloseChecked(ctx, windowID, rowID) },
			"session.close.checked", rowID, `{` + at + `,"expectCompanions":[]}`},
		{"restart", func(ctx context.Context, c *Client) error {
			_, err := c.Restart(ctx, Restart{Window: windowID, Session: rowID, Pane: Left, Command: "claude --model opus"})
			return err
		}, "session.restart", rowID, `{` + at + `,"pane":"left","command":"claude --model opus"}`},
		{"status", func(ctx context.Context, c *Client) error {
			return c.SetStatus(ctx, Status{Window: windowID, Session: rowID, Status: StatusActive, Blink: true})
		}, "session.status", rowID, `{` + at + `,"status":"active","blink":true}`},
		{"snooze", func(ctx context.Context, c *Client) error {
			return c.Snooze(ctx, windowID, rowID, time.UnixMilli(1798560000500))
		}, "session.snooze", rowID, `{` + at + `,"until":1798560000.5,"wake":"never"}`},
		{"unsnooze", func(ctx context.Context, c *Client) error { return c.Unsnooze(ctx, windowID, rowID) },
			"session.unsnooze", rowID, `{` + at + `}`},
		{"flag", func(ctx context.Context, c *Client) error { return c.FlagSession(ctx, windowID, rowID, true) },
			"session.flag", rowID, `{` + at + `,"mode":"on"}`},
		{"unflag", func(ctx context.Context, c *Client) error { return c.FlagSession(ctx, windowID, rowID, false) },
			"session.flag", rowID, `{` + at + `,"mode":"off"}`},
		{"notify", func(ctx context.Context, c *Client) error {
			return c.Notify(ctx, Notice{Window: windowID, Session: rowID, Title: "hub", Body: "it failed"})
		}, "notify", rowID, `{` + at + `,"title":"hub","body":"it failed"}`},
		{"open hud", func(ctx context.Context, c *Client) error {
			return c.OpenHUD(ctx, HUD{Window: windowID, Session: rowID, Message: "answer here", Detail: "then it starts"})
		}, "session.hud.open", rowID, `{` + at + `,"message":"answer here","detail":"then it starts","spinner":"none"}`},
		{"close hud", func(ctx context.Context, c *Client) error { return c.CloseHUD(ctx, windowID, rowID) },
			"session.hud.close", rowID, `{` + at + `}`},
		{"key", func(ctx context.Context, c *Client) error { return c.RunKey(ctx, windowID, rowID, "agterm-hub") },
			"keymap.run", rowID, `{` + at + `,"name":"agterm-hub"}`},
		{"own page", func(ctx context.Context, c *Client) error {
			_, err := c.OpenOverlay(ctx, Overlay{Window: windowID, Session: rowID, Pane: Left, URL: "http://127.0.0.1:52011/",
				Chromeless: true, JavaScript: true, CtrlTab: true})
			return err
		}, "session.overlay.open", rowID, `{` + at + `,"pane":"left","url":"http://127.0.0.1:52011/","chromeless":true,"javascript":true,"ctrlTab":true}`},
		{"web page", func(ctx context.Context, c *Client) error {
			_, err := c.OpenOverlay(ctx, Overlay{Window: windowID, Session: rowID, URL: "https://example.com", SizePercent: 95,
				JavaScript: true, Navigation: true, Browse: true, Persistent: true})
			return err
		}, "session.overlay.open", rowID, `{` + at + `,"url":"https://example.com","sizePercent":95,"javascript":true,` +
			`"navigation":true,"browse":true,"persistent":true}`},
		{"markdown", func(ctx context.Context, c *Client) error {
			_, err := c.OpenOverlay(ctx, Overlay{Window: windowID, Session: rowID, Markdown: "/tmp/app/a.md", Navigation: true})
			return err
		}, "session.overlay.open", rowID, `{` + at + `,"markdownFile":"/tmp/app/a.md","navigation":true}`},
		{"log", func(ctx context.Context, c *Client) error {
			_, err := c.OpenOverlay(ctx, Overlay{Window: windowID, Session: rowID, Text: "/tmp/app/a.log", Follow: true})
			return err
		}, "session.overlay.open", rowID, `{` + at + `,"textFile":"/tmp/app/a.log","followFile":true}`},
		{"close overlay", func(ctx context.Context, c *Client) error { return c.CloseOverlay(ctx, windowID, rowID, Whole) },
			"session.overlay.close", rowID, `{` + at + `}`},
		{"hide overlay", func(ctx context.Context, c *Client) error { return c.HideOverlay(ctx, windowID, rowID, Right) },
			"session.overlay.hide", rowID, `{` + at + `,"pane":"right"}`},
		{"show overlay", func(ctx context.Context, c *Client) error { return c.ShowOverlay(ctx, windowID, rowID, Left) },
			"session.overlay.show", rowID, `{` + at + `,"pane":"left"}`},
		{"events from now on", func(ctx context.Context, c *Client) error { _, err := c.Events(ctx, Cursor{}); return err },
			"events.read", "", `{"limit":1000}`},
		{"events since", func(ctx context.Context, c *Client) error {
			_, err := c.Events(ctx, Cursor{Run: "R1", Next: 842}, "status", "review.ended")
			return err
		}, "events.read", "", `{"run":"R1","after":"842","kinds":["status","review.ended"],"limit":1000}`},
		{"show review", func(ctx context.Context, c *Client) error { _, err := c.Review(ctx, "V1", true); return err },
			"review.show", "", `{"review":{"id":"V1","content":true}}`},
		{"answer review", func(ctx context.Context, c *Client) error {
			_, err := c.AnswerReview(ctx, "V1", Answers{Revision: 3, Cards: map[string]CardPick{"A1": {Picks: []string{"Yes"}},
				"A2": {Text: "later"}, "A3": {None: true}}})
			return err
		}, "review.answer", "", `{"review":{"id":"V1","answers":{"revision":3,"cards":{"A1":{"picks":["Yes"]},"A2":{"text":"later"},"A3":{"none":true}}}}}`},
		{"submit review as it was seen", func(ctx context.Context, c *Client) error {
			_, err := c.SubmitReview(ctx, "V1", Answers{})
			return err
		}, "review.submit", "", `{"review":{"id":"V1","answers":{"revision":0,"cards":{}}}}`},
		{"cancel review", func(ctx context.Context, c *Client) error { _, err := c.CancelReview(ctx, "V1"); return err },
			"review.cancel", "", `{"review":{"id":"V1"}}`},
		{"move review", func(ctx context.Context, c *Client) error { _, err := c.MoveReview(ctx, "V1", rowID); return err },
			"review.move", rowID, `{"review":{"id":"V1"}}`},
		{"put review aside", func(ctx context.Context, c *Client) error { _, err := c.PutReviewAside(ctx, "V1"); return err },
			"review.later", "", `{"review":{"id":"V1"}}`},
	}
	for _, tt := range tbl {
		t.Run(tt.name, func(t *testing.T) {
			c, asked := replying(t, ok)
			require.NoError(t, tt.do(t.Context(), c))
			var got struct {
				Cmd    string
				Target string
				Args   json.RawMessage
			}
			require.NoError(t, json.Unmarshal([]byte(<-asked), &got))
			assert.Equal(t, tt.cmd, got.Cmd)
			assert.Equal(t, tt.target, got.Target)
			assert.JSONEq(t, tt.args, string(got.Args))
		})
	}
}

func TestClient_AnswersThatSayNothing(t *testing.T) {
	tbl := []struct {
		name, line, why string
	}{
		{"none", "", "agterm gave no answer"},
		{"an empty line", "\n", "agterm gave no answer"},
		{"half a line", `{"ok":true,"result":{"tr`, "agterm gave a broken answer"},
		{"no result", `{"ok":true}` + "\n", "agterm gave a broken answer"},
		{"no tree", `{"ok":true,"result":{"id":"X"}}` + "\n", "agterm gave a broken answer"},
		{"a list", "[1]\n", "agterm gave a broken answer"},
		{"a refusal without a reason", `{"ok":false}` + "\n", "agterm gave no answer"},
		{"another host that is silent", `{"ok":false,"unanswered":true,"error":"timed out"}` + "\n", "agterm gave no answer: timed out"},
	}
	for _, tt := range tbl {
		t.Run(tt.name, func(t *testing.T) {
			c, _ := replying(t, tt.line)
			_, err := c.Tree(t.Context(), windowID)
			var unknown *UnknownError
			require.ErrorAs(t, err, &unknown)
			require.EqualError(t, err, tt.why)
			assert.Equal(t, "tree", unknown.Cmd)
		})
	}
}

func TestClient_ReplyWithoutItsNewline(t *testing.T) {
	c, _ := replying(t, `{"new":1,"result":{"app":{"version":"0.51.0","more":[]}},"ok":true}`)
	version, err := c.Version(t.Context())
	require.NoError(t, err)
	assert.Equal(t, "0.51.0", version)
}

func TestClient_RestoringSaysWhyLiveSessionsAreOff(t *testing.T) {
	c, _ := replying(t, `{"result":{"restore":{"requestedAtLaunch":"live","configured":"live","active":"none","unavailableReason":"the shell is not supported"}},"ok":true}`)
	mode, err := c.Restoring(t.Context())
	require.NoError(t, err)
	assert.Equal(t, Restoring{Active: "none", Configured: Live, Reason: "the shell is not supported"}, mode)
}

func TestClient_AgtermIsGone(t *testing.T) {
	app := agtermtest.Start(t)
	c := New(app.Socket())
	app.Quit()
	_, err := c.Tree(t.Context(), app.Window())
	var unsent *NotSentError
	require.ErrorAs(t, err, &unsent)
	require.ErrorIs(t, err, os.ErrNotExist)
	assert.ErrorContains(t, err, "cannot reach agterm")
}

func TestClient_WaitsForAnAgtermThatIsBusy(t *testing.T) {
	app := agtermtest.Start(t)
	c := New(app.Socket())
	app.Crash()
	done := make(chan error, 1)
	go func() {
		_, err := c.Version(t.Context())
		done <- err
	}()
	require.NoError(t, app.Listen(app.Socket()))
	require.NoError(t, <-done)
}

func TestClient_AfterACrashItGivesUp(t *testing.T) {
	app := agtermtest.Start(t)
	c := New(app.Socket())
	app.Crash()
	_, err := c.Version(t.Context())
	var unsent *NotSentError
	require.ErrorAs(t, err, &unsent)

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = c.Version(ctx)
	require.ErrorAs(t, err, &unsent)
	require.ErrorIs(t, err, context.Canceled)
}

func TestClient_LostReplyIsUnknownAndNeverSentAgain(t *testing.T) {
	for name, fault := range map[string]agtermtest.Fault{
		"lost":       {Drop: true},
		"cut":        {Half: true},
		"unanswered": {Unanswered: true},
		"slow":       {After: time.Hour},
	} {
		t.Run(name, func(t *testing.T) {
			app := agtermtest.Start(t)
			session := app.AddSession(agtermtest.Session{})
			fault.Cmd = "session.close"
			app.Fail(fault)
			ctx := t.Context()
			if fault.After > 0 {
				short, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
				defer cancel()
				ctx = short
			}
			err := New(app.Socket()).CloseSession(ctx, app.Window(), session)
			var unknown *UnknownError
			require.ErrorAs(t, err, &unknown)
			assert.Len(t, app.Requests("session.close"), 1)
			_, there := app.Session(session)
			assert.False(t, there)
			if fault.After > 0 {
				require.ErrorIs(t, err, context.DeadlineExceeded)
			}
		})
	}
}

func TestClient_RefusalSaysWhy(t *testing.T) {
	app := agtermtest.Start(t)
	c := New(app.Socket())
	err := c.SelectSession(t.Context(), app.Window(), rowID)
	var refusal *RefusedError
	require.ErrorAs(t, err, &refusal)
	require.EqualError(t, err, "no such session: "+rowID)
	assert.True(t, refusal.Gone())
	assert.False(t, refusal.TooOld())

	app.Fail(agtermtest.Fault{Refuse: "invalid request: unknown command session.select"})
	require.ErrorAs(t, c.SelectSession(t.Context(), app.Window(), rowID), &refusal)
	assert.True(t, refusal.TooOld())
	assert.False(t, refusal.Gone())
}

func TestClient_NothingGoesOutWithoutATarget(t *testing.T) {
	app := agtermtest.Start(t)
	session := app.AddSession(agtermtest.Session{Selected: true})
	c, ctx, window := New(app.Socket()), t.Context(), app.Window()
	_, noWindow := c.Tree(ctx, "")
	_, noSession := c.NewSession(ctx, NewSession{Cwd: "/tmp/app"})
	_, noCursor := c.Cursor(ctx, window, "", Left)
	_, noReviewHost := c.MoveReview(ctx, "V1", "")
	_, noCommand := c.Restart(ctx, Restart{Window: window, Session: session, Pane: Left, Command: " "})
	for name, err := range map[string]error{
		"tree":               noWindow,
		"new session":        noSession,
		"cursor":             noCursor,
		"move review":        noReviewHost,
		"restart":            noCommand,
		"select window":      c.SelectWindow(ctx, ""),
		"close":              c.CloseSession(ctx, window, ""),
		"close in no window": c.CloseSession(ctx, "", session),
		"broken text":        c.Type(ctx, Input{Window: window, Session: session, Pane: Left, Text: "\xff"}),
		"a NUL byte":         c.Type(ctx, Input{Window: window, Session: session, Pane: Left, Text: "a\x00"}),
		"a text too long":    c.Paste(ctx, Input{Window: window, Session: session, Pane: Left, Text: strings.Repeat("a", 1<<20)}),
	} {
		var refusal *RefusedError
		require.ErrorAs(t, err, &refusal, name)
	}
	assert.Empty(t, app.Requests())
}

func TestClient_TimeLimits(t *testing.T) {
	for cmd, limit := range map[string]time.Duration{"tree": 10 * time.Second, "session.close": 10 * time.Second,
		"session.restart": 30 * time.Second, "review.submit": 30 * time.Second, "review.move": 30 * time.Second} {
		assert.Equal(t, limit, limitOf(cmd), cmd)
	}
}

func TestClient_TreeReadsNeverOverlap(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		reads := newTreeReads()
		var windows []string
		release := make(chan struct{})
		read := func(window string) func(context.Context) (json.RawMessage, error) {
			return func(context.Context) (json.RawMessage, error) {
				windows = append(windows, window)
				<-release
				return json.RawMessage(window), nil
			}
		}
		got := make(chan string, 10)
		ask := func(ctx context.Context, window string) {
			raw, err := reads.wait(ctx, window, read(window))
			if err != nil {
				got <- err.Error()
				return
			}
			got <- string(raw)
		}
		go ask(t.Context(), "W1")
		synctest.Wait()
		assert.Equal(t, []string{"W1"}, windows)

		leaves, leave := context.WithCancel(t.Context())
		go ask(leaves, "W1")
		synctest.Wait()
		go ask(t.Context(), "W1")
		go ask(t.Context(), "W1")
		synctest.Wait()
		leave()
		assert.Equal(t, "context canceled", <-got)
		assert.Equal(t, []string{"W1"}, windows, "one at a time")

		release <- struct{}{}
		assert.Equal(t, "W1", <-got)
		synctest.Wait()
		assert.Equal(t, []string{"W1", "W1"}, windows, "those that waited share one")
		go ask(t.Context(), "W2")
		synctest.Wait()
		release <- struct{}{}
		assert.Equal(t, "W1", <-got)
		assert.Equal(t, "W1", <-got)
		release <- struct{}{}
		assert.Equal(t, "W2", <-got)
		assert.Equal(t, []string{"W1", "W1", "W2"}, windows)
	})
}
