package board

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/agterm"
	"github.com/umputun/agterm-hub/app/agterm/agtermtest"
	"github.com/umputun/agterm-hub/app/board/mocks"
	"github.com/umputun/agterm-hub/app/store"
)

const cKey = "/K7Q2M5XJ4TWN6RBZC3HVDYPA5E/"

func cSplit(b *bench, t store.Task) {
	b.app.ChangeSession(t.Session, func(s *agtermtest.Session) { s.Right = &agtermtest.Pane{Foreground: []string{"codex"}} })
}

func cSelected(b *bench) string {
	for _, s := range b.app.Sessions() {
		if s.Selected {
			return s.ID
		}
	}
	return ""
}

func TestWindow_JumpShowsTheReviewAtItsSession(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		over  bool
		hides bool
		moves int
	}{{"in view", false, false, 1}, {"hidden", false, true, 1}, {"over the hub", true, false, 2}}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			inWindow(t, func(b *bench) {
				task := b.task("fix the lexer")
				cSplit(b, task)
				id := cReview(b, task, agtermtest.Review{Pane: right, Cards: cAsked})
				if tt.over {
					require.NoError(t, b.OpenReview(b.ctx(), OnReview{Task: task.ID, Review: id}))
				}
				if tt.hides {
					b.app.ChangeSession(task.Session, func(s *agtermtest.Session) { s.Overlays[0].Hidden = true })
				}
				b.app.ForgetRequests()
				require.NoError(t, b.Jump(b.ctx(), task.ID))
				assert.Len(t, b.app.Requests("review.move"), tt.moves)
				r, _ := b.app.Review(id)
				assert.Empty(t, r.ShownOver)
				s, _ := b.app.Session(task.Session)
				require.Len(t, s.Overlays, 1)
				assert.Equal(t, []bool{true, true, false}, []bool{s.Selected, s.SplitFocused, s.Overlays[0].Hidden})
			})
		})
	}
}

func TestWindow_JumpShowsWhatWaitsAndNotTheReviewPutAside(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		cSplit(b, task)
		cReview(b, task, agtermtest.Review{Pane: left, Later: 5})
		two := cReview(b, task, agtermtest.Review{Pane: right})
		b.app.ForgetRequests()
		require.NoError(t, b.Jump(b.ctx(), task.ID))
		moved := b.app.Requests("review.move")
		require.Len(t, moved, 1)
		assert.Equal(t, two, moved[0].Args["review"].(map[string]any)["id"])
	})
}

func TestWindow_JumpShowsTheDialogBesideAReviewPutAside(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		cSplit(b, task)
		cReview(b, task, agtermtest.Review{Later: 5})
		cDialog(b, task, cQuestion("Which?", "a", "b"))
		require.Equal(t, left, b.rowAt(task.ID).Dialog)
		b.app.ForgetRequests()
		require.NoError(t, b.Jump(b.ctx(), task.ID))
		s, _ := b.app.Session(task.Session)
		assert.True(t, s.Overlays[0].Hidden, "or it would lie over the question")
		assert.False(t, s.SplitFocused)
		require.NoError(t, b.Jump(b.ctx(), task.ID))
		assert.Len(t, b.app.Requests("session.overlay.hide"), 1)
		assert.Empty(t, b.app.Requests("review.move"))
	})
}

func TestWindow_JumpNeedsASessionThatIsOpen(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		require.NoError(t, b.Jump(b.ctx(), task.ID))
		assert.Equal(t, task.Session, cSelected(b))
		assert.Empty(t, b.app.Requests("session.focus"), "it has one pane")
		b.app.Close(task.Session)
		require.EqualError(t, b.Jump(b.ctx(), task.ID), "Its session was closed")
		require.ErrorIs(t, b.Jump(b.ctx(), 999), errNotListed)
	})
}

func TestWindow_OpenSessionStaysOnThePage(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		b.app.Select(b.hub)
		require.NoError(t, b.OpenSession(b.ctx(), task.ID))
		calls := b.center.OpenViewCalls()
		require.Len(t, calls, 1)
		assert.Equal(t, agterm.Overlay{Shown: task.Session, TitleBar: true}, calls[0].O)
		assert.Equal(t, b.hub, cSelected(b))
		b.app.Close(task.Session)
		require.EqualError(t, b.OpenSession(b.ctx(), task.ID), "Its session was closed")
		require.ErrorIs(t, b.OpenSession(b.ctx(), 999), errNotListed)
		assert.Len(t, b.center.OpenViewCalls(), 1)
	})
}

func TestWindow_OpenSessionStartsInThePaneThatAsks(t *testing.T) {
	t.Parallel()
	for _, asks := range []string{left, right} {
		t.Run(asks, func(t *testing.T) {
			inWindow(t, func(b *bench) {
				task := b.task("fix the lexer")
				cSplit(b, task)
				if asks == left {
					cDialog(b, task, cQuestion("Which?", "a", "b"))
				}
				b.app.ChangeSession(task.Session, func(s *agtermtest.Session) {
					s.Status, s.StatusPane, s.SplitFocused = statusBlocked, asks, asks == left
				})
				b.round()
				require.Equal(t, asks, b.dialogOf(task.ID))
				b.center.OpenViewFunc = func(context.Context, agterm.Overlay) error {
					s, _ := b.app.Session(task.Session)
					assert.Equal(t, asks == right, s.SplitFocused)
					return nil
				}
				require.NoError(t, b.OpenSession(b.ctx(), task.ID))
				assert.Len(t, b.center.OpenViewCalls(), 1)
			})
		})
	}
}

func TestWindow_OpenSessionOfOneThatShowsAnother(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		cSplit(b, task)
		b.app.ChangeSession(task.Session, func(s *agtermtest.Session) {
			s.Overlays = []agtermtest.Overlay{{Kind: "session", Source: b.home}}
		})
		require.NoError(t, b.OpenSession(b.ctx(), task.ID))
		assert.Len(t, b.center.OpenViewCalls(), 1)
	})
}

func TestWindow_OpenSessionGoesToOneThatAgtermCannotShow(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		b.app.Select(b.hub)
		b.center.OpenViewFunc = func(context.Context, agterm.Overlay) error { return errors.New("no answer") }
		require.EqualError(t, b.OpenSession(b.ctx(), task.ID), "show the session over the page: no answer")
		assert.Equal(t, b.hub, cSelected(b))
		b.center.OpenViewFunc = func(context.Context, agterm.Overlay) error {
			return fmt.Errorf("open it over the page: %w", &agterm.RefusedError{Text: "that session has no running Live panes to show"})
		}
		require.NoError(t, b.OpenSession(b.ctx(), task.ID))
		assert.Equal(t, task.Session, cSelected(b))
	})
}

func TestWindow_OpenSessionGoesToThePanelThatIsOpenThere(t *testing.T) {
	t.Parallel()
	for _, pane := range []string{"", left, right} {
		t.Run(pane, func(t *testing.T) {
			inWindow(t, func(b *bench) {
				task := b.task("fix the lexer")
				cSplit(b, task)
				b.app.ChangeSession(task.Session, func(s *agtermtest.Session) {
					s.SplitFocused, s.Overlays = pane == left, []agtermtest.Overlay{{ID: "O1", Pane: pane}}
				})
				b.app.Select(b.hub)
				require.NoError(t, b.OpenSession(b.ctx(), task.ID))
				assert.Equal(t, task.Session, cSelected(b))
				assert.Empty(t, b.center.OpenViewCalls(), "agterm would show the session without it")
				s, _ := b.app.Session(task.Session)
				assert.Equal(t, pane == right, s.SplitFocused)
				if pane == "" {
					assert.Empty(t, b.app.Requests("session.focus"))
				}

				b.app.Select(b.hub)
				b.app.ChangeSession(b.hub, func(s *agtermtest.Session) { s.Left.Lead, s.Mirrors = "follower", 1 })
				require.ErrorIs(t, b.OpenSession(b.ctx(), task.ID), errPanelThere)
				assert.Equal(t, b.hub, cSelected(b), "the user has the page on another Mac")
			})
		})
	}
}

func TestWindow_OpenSessionGoesToThePageThatWaitsThere(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		b.app.ChangeSession(task.Session, func(s *agtermtest.Session) {
			s.Overlays = []agtermtest.Overlay{{ID: "O1", Kind: "url", Source: "file:///tmp/plan/page.html"}}
		})
		b.app.Select(b.hub)
		b.round()
		require.NoError(t, b.OpenSession(b.ctx(), task.ID))
		assert.Len(t, b.center.OpenViewCalls(), 1, "a page to read keeps nobody from looking at the terminal")
		assert.Equal(t, b.hub, cSelected(b))

		b.app.ChangeSession(task.Session, func(s *agtermtest.Session) { s.Status, s.StatusPane = statusBlocked, left })
		b.round()
		require.NoError(t, b.OpenSession(b.ctx(), task.ID))
		assert.Len(t, b.center.OpenViewCalls(), 1, "agterm would show the session without it")
		assert.Equal(t, task.Session, cSelected(b))

		b.app.Select(b.hub)
		b.app.ChangeSession(b.hub, func(s *agtermtest.Session) { s.Left.Lead, s.Mirrors = "follower", 1 })
		require.ErrorIs(t, b.OpenSession(b.ctx(), task.ID), errPageThere)
		assert.Equal(t, b.hub, cSelected(b), "the user has the page on another Mac")
	})
}

func TestWindow_OpenSessionGoesToThePageInItsPane(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		cSplit(b, task)
		page := agtermtest.Overlay{ID: "O2", Pane: right, Kind: "url", Source: "file:///tmp/plan/page.html"}
		b.app.ChangeSession(task.Session, func(s *agtermtest.Session) {
			s.Overlays, s.Status, s.StatusPane = []agtermtest.Overlay{page}, statusBlocked, left
		})
		b.app.Select(b.hub)
		b.round()
		require.NoError(t, b.OpenSession(b.ctx(), task.ID))
		s, _ := b.app.Session(task.Session)
		assert.Equal(t, []bool{true, true}, []bool{s.Selected, s.SplitFocused}, "the script is in the other pane")

		b.app.ChangeSession(task.Session, func(s *agtermtest.Session) {
			s.Overlays, s.StatusPane, s.SplitFocused = []agtermtest.Overlay{{ID: "O1", Pane: left}, page}, right, false
		})
		b.app.Select(b.hub)
		b.round()
		require.NoError(t, b.OpenSession(b.ctx(), task.ID))
		s, _ = b.app.Session(task.Session)
		assert.Equal(t, []bool{true, true}, []bool{s.Selected, s.SplitFocused}, "a program is open beside the page")

		b.app.Select(b.hub)
		b.app.ChangeSession(b.hub, func(s *agtermtest.Session) { s.Left.Lead, s.Mirrors = "follower", 1 })
		require.ErrorIs(t, b.OpenSession(b.ctx(), task.ID), errPageThere)
	})
}

func TestWindow_OpenSessionKeepsAReviewPutAsideOffThePanel(t *testing.T) {
	t.Parallel()
	for _, places := range [][2]string{{left, ""}, {"", left}} {
		t.Run(places[0]+" under "+places[1], func(t *testing.T) {
			inWindow(t, func(b *bench) {
				task := b.task("fix the lexer")
				cReview(b, task, agtermtest.Review{Pane: places[0], Later: 5})
				b.app.ChangeSession(task.Session, func(s *agtermtest.Session) {
					s.Overlays = append(s.Overlays, agtermtest.Overlay{ID: "O1", Pane: places[1]})
				})
				b.app.ForgetRequests()
				require.NoError(t, b.OpenSession(b.ctx(), task.ID))
				assert.Empty(t, b.app.Requests("review.move"))
				s, _ := b.app.Session(task.Session)
				require.Len(t, s.Overlays, 2)
				assert.Equal(t, []bool{true, false}, []bool{s.Overlays[0].Hidden, s.Overlays[1].Hidden})
			})
		})
	}
}

func TestWindow_OpenSessionStaysOnAPageOfAnotherMac(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		b.app.Select(b.hub)
		b.app.ChangeSession(b.hub, func(s *agtermtest.Session) { s.Left.Lead, s.Mirrors = "follower", 1 })
		b.center.OpenViewFunc = func(context.Context, agterm.Overlay) error {
			return &agterm.RefusedError{Text: "its agterm is too old"}
		}
		require.EqualError(t, b.OpenSession(b.ctx(), task.ID), "agterm cannot show it on this Mac: its agterm is too old")
		assert.Equal(t, b.hub, cSelected(b))
	})
}

func TestWindow_OpenSessionEndsItsSnooze(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		b.app.ChangeSession(task.Session, func(s *agtermtest.Session) { s.SnoozedUntil = b.now() + 3600 })
		require.NoError(t, b.OpenSession(b.ctx(), task.ID))
		s, _ := b.app.Session(task.Session)
		assert.Zero(t, s.SnoozedUntil)
	})
}

func TestWindow_OpenFilesShowsTheFolderOfTheTask(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		var logs []string
		b.sessions.WorkFolderFunc = func(node agterm.Session, log string, of store.Task) string {
			assert.Equal(t, []any{task.Session, task.ID}, []any{node.ID, of.ID})
			logs = append(logs, log)
			return "/home/user/app/.claude/worktrees/fix"
		}
		require.NoError(t, b.OpenFiles(b.ctx(), task.ID))
		calls := b.center.OpenViewCalls()
		require.Len(t, calls, 1)
		assert.Equal(t, agterm.Overlay{Folder: "/home/user/app/.claude/worktrees/fix"}, calls[0].O)
		own := b.log(task.Pane)
		b.runs(task.Session, "another")
		require.NoError(t, b.OpenFiles(b.ctx(), task.ID))
		assert.Equal(t, []string{own, "/logs/" + task.Conversation + ".jsonl"}, logs)

		b.center.OpenViewFunc = func(context.Context, agterm.Overlay) error {
			return fmt.Errorf("open it over the page: %w", &agterm.RefusedError{Text: "no such folder"})
		}
		require.EqualError(t, b.OpenFiles(b.ctx(), task.ID), "The files cannot open here: no such folder")
		b.app.Close(task.Session)
		require.ErrorIs(t, b.OpenFiles(b.ctx(), task.ID), errSessionClosed)
		require.ErrorIs(t, b.OpenFiles(b.ctx(), 999), errNotListed)
		assert.Len(t, b.center.OpenViewCalls(), 3)
	})
}

// cBrings asks for a task from outside, has the page answer after that time, and gives how it went.
func cBrings(b *bench, id int64, front bool, answer func(asked int64)) error {
	b.t.Helper()
	res := make(chan error, 1)
	go func() { res <- b.BringUp(b.ctx(), id, front) }()
	synctest.Wait()
	for range 100 {
		if asked := b.wish.Load(); asked != nil {
			answer(asked.id)
			break
		}
		time.Sleep(time.Millisecond)
	}
	return <-res
}

func TestWindow_TaskIsBroughtUpFromOutside(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := cFlown(b)
		cSplit(b, store.Task{Session: b.hub})
		b.app.ChangeSession(b.hub, func(s *agtermtest.Session) {
			s.SplitFocused, s.Overlays = true, []agtermtest.Overlay{{ID: "PAGE", Pane: left, Kind: "url", Hidden: true}}
		})
		cAsks(b, task, "Now?", "Yes (Recommended)")
		cPass(b, 6)
		require.NoError(t, cBrings(b, task.ID, true, func(asked int64) {
			require.NoError(t, b.BroughtUp(b.ctx(), asked-1))
			require.NoError(t, b.BroughtUp(b.ctx(), asked))
			require.NoError(t, b.BroughtUp(b.ctx(), asked))
		}))
		assert.Nil(t, b.wish.Load())
		require.NoError(t, b.BroughtUp(b.ctx(), 1), "nobody waits any more")
		hub, _ := b.app.Session(b.hub)
		assert.Equal(t, []bool{true, false, false}, []bool{hub.Selected, hub.SplitFocused, hub.Overlays[0].Hidden})
		cPass(b, 6)
		assert.Equal(t, "running", cClock(b, task.ID), "the user gets the full time to read it")
	})
}

func TestWindow_TaskThatCannotTakeATextIsNotBroughtUp(t *testing.T) {
	inWindow(t, func(b *bench) {
		task := b.task("fix the lexer")
		var missing MissingError
		require.ErrorAs(t, b.BringUp(b.ctx(), 999, true), &missing)
		require.ErrorIs(t, b.BringUp(b.ctx(), task.ID, false), errNotInFront)
		assert.Empty(t, b.app.Requests("session.select"), "without front nothing is selected")

		require.EqualError(t, cBrings(b, task.ID, true, func(int64) {}), "The box of task 1 cannot take a text now")
		assert.Nil(t, b.wish.Load())
		require.ErrorIs(t, cBrings(b, task.ID, false, func(asked int64) {
			b.app.Select(task.Session)
			require.NoError(t, b.BroughtUp(b.ctx(), asked))
		}), errNotInFront, "the user left the page meanwhile")

		b.app.ChangeSession(b.hub, func(s *agtermtest.Session) { s.Overlays = []agtermtest.Overlay{{ID: "HIS", Kind: "text"}} })
		require.ErrorIs(t, b.BringUp(b.ctx(), task.ID, true), errCovered)
		b.app.Close(b.hub)
		require.ErrorIs(t, b.BringUp(b.ctx(), task.ID, true), errNoHub)
		b.last.Store(&snapshot{})
		require.ErrorIs(t, b.BringUp(b.ctx(), task.ID, true), errNotReady)
	})
}

func TestWindow_ProjectOpensAtASessionOfItsOwn(t *testing.T) {
	inWindow(t, func(b *bench) {
		b.set.SkipWorkspaces = []string{"flows"}
		site := filepath.Join(b.dir, "site")
		require.NoError(t, os.MkdirAll(filepath.Join(site, ".git"), 0o700))
		b.app.AddSession(agtermtest.Session{Name: "review", Workspace: "flows", Cwd: site})
		b.app.AddSession(agtermtest.Session{Name: "helper", Parent: b.home, Cwd: site})
		require.EqualError(t, b.OpenProject(b.ctx(), site), "No session of this project is open")
		own := b.app.AddSession(agtermtest.Session{Name: "site", Workspace: "work", Cwd: filepath.Join(site, "docs")})
		require.NoError(t, os.MkdirAll(filepath.Join(site, "docs"), 0o700))
		require.NoError(t, b.OpenProject(b.ctx(), site))
		assert.Equal(t, own, cSelected(b))
		require.NoError(t, b.OpenProject(b.ctx(), b.project))
		assert.Equal(t, b.home, cSelected(b))
	})
}

func TestWindow_FileOpensInTheViewForItsKind(t *testing.T) {
	inWindow(t, func(b *bench) {
		at := func(name string) string {
			path := filepath.Join(b.dir, name)
			require.NoError(t, os.WriteFile(path, []byte("text"), 0o600))
			return path
		}
		for _, tt := range []struct {
			path string
			want func(path string) agterm.Overlay
		}{
			{at("a-1.diff"), func(p string) agterm.Overlay { return agterm.Overlay{Text: p} }},
			{at("page.html"), func(p string) agterm.Overlay { return agterm.Overlay{Text: p} }},
			{at("my notes.MD"), func(p string) agterm.Overlay { return agterm.Overlay{Markdown: p, Navigation: true} }},
			{at("a.png"), func(p string) agterm.Overlay { return agterm.Overlay{Image: p} }},
			{at("a.pdf"), func(p string) agterm.Overlay { return agterm.Overlay{PDF: p} }},
			{at("a.log"), func(p string) agterm.Overlay { return agterm.Overlay{Text: p, Follow: true} }},
		} {
			require.NoError(t, b.OpenFile(b.ctx(), tt.path))
			calls := b.center.OpenViewCalls()
			assert.Equal(t, tt.want(tt.path), calls[len(calls)-1].O)
		}
		opened := len(b.center.OpenViewCalls())
		for _, path := range []string{"", "a.diff", "--js", "~/a.md", "http://example.com/a.md"} {
			require.ErrorIs(t, b.OpenFile(b.ctx(), path), ErrValue)
		}
		for _, path := range []string{filepath.Join(b.dir, "gone.diff"), b.dir} {
			require.EqualError(t, b.OpenFile(b.ctx(), path), "There is no file "+path)
		}
		assert.Len(t, b.center.OpenViewCalls(), opened, "the last view stays open")

		b.center.OpenViewFunc = func(context.Context, agterm.Overlay) error {
			return &agterm.RefusedError{Cmd: "session.overlay.open", Text: "--text must be a source file"}
		}
		require.EqualError(t, b.OpenFile(b.ctx(), at("a.zip")), "The file cannot open here: --text must be a source file")
	})
}

func TestWindow_FileIsRevealed(t *testing.T) {
	inWindow(t, func(b *bench) {
		shown := []string{}
		b.Finder = func(_ context.Context, path string) error { shown = append(shown, path); return nil }
		path := filepath.Join(b.dir, "a.txt")
		require.NoError(t, os.WriteFile(path, []byte("text"), 0o600))
		require.NoError(t, b.Reveal(b.ctx(), path))
		require.Error(t, b.Reveal(b.ctx(), b.dir))
		require.Error(t, b.Reveal(b.ctx(), "../hub.db"))
		assert.Equal(t, []string{path}, shown)
		b.Finder = func(context.Context, string) error { return errors.New("exit 1") }
		require.EqualError(t, b.Reveal(b.ctx(), path), "Finder cannot show it")
	})
}

func TestWindow_WebAddressOpensOverThePage(t *testing.T) {
	inWindow(t, func(b *bench) {
		for _, url := range []string{"https://example.com/pull/7?a=1#b", "http://127.0.0.1:8080/", "HTTPS://example.com"} {
			require.NoError(t, b.OpenWeb(b.ctx(), url))
			calls := b.center.OpenViewCalls()
			assert.Equal(t, agterm.Overlay{URL: url, Browse: true, JavaScript: true, Navigation: true, Persistent: true}, calls[len(calls)-1].O)
		}
		for _, url := range []string{"", "--js", "file:///etc/hosts", "javascript:alert(1)", "//example.com/a", "https://", "https://example.com/a b", "https://example.com/\n"} {
			require.ErrorIs(t, b.OpenWeb(b.ctx(), url), ErrValue, url)
		}
		assert.Len(t, b.center.OpenViewCalls(), 3)
		b.center.OpenViewFunc = func(context.Context, agterm.Overlay) error { return errors.New("taken") }
		require.ErrorContains(t, b.OpenWeb(b.ctx(), "https://example.com"), "something else may be open")
	})
}

func TestWindow_OnlyARunningPageOfRevmuxOpens(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case cKey:
		case "/" + strings.Repeat("B", 26) + "/":
			http.Redirect(w, r, cKey, http.StatusFound)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	center := &mocks.CenterMock{OpenViewFunc: func(context.Context, agterm.Overlay) error { return nil }}
	w := &Window{Center: center}
	for _, url := range []string{srv.URL + "/", srv.URL + cKey + "x", srv.URL + cKey + "?a=1", srv.URL + cKey + "\n", "http://example.com" + cKey,
		strings.Replace(srv.URL, "http:", "https:", 1) + cKey, strings.Replace(srv.URL, "127.0.0.1", "127.0.0.1:1@example.com", 1) + cKey, "file:///etc/hosts", "--help"} {
		require.ErrorIs(t, w.OpenRevmux(t.Context(), url), ErrValue, url)
	}
	for _, url := range []string{srv.URL + "/" + strings.Repeat("A", 26) + "/", srv.URL + "/" + strings.Repeat("B", 26) + "/", "http://127.0.0.1:99999" + cKey} {
		require.ErrorIs(t, w.OpenRevmux(t.Context(), url), errNoRevmux, url)
	}
	assert.Empty(t, center.OpenViewCalls())
	require.NoError(t, w.OpenRevmux(t.Context(), srv.URL+cKey))
	require.Len(t, center.OpenViewCalls(), 1)
	assert.Equal(t, agterm.Overlay{URL: srv.URL + cKey, JavaScript: true, Navigation: true}, center.OpenViewCalls()[0].O)
	center.OpenViewFunc = func(context.Context, agterm.Overlay) error { return errors.New("taken") }
	require.ErrorContains(t, w.OpenRevmux(t.Context(), srv.URL+cKey), "something else may be open")
}
