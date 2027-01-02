package agtermtest

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
)

const other = "5A1C0000-0000-4000-8000-000000000009"

func TestSession_Refusals(t *testing.T) {
	app := Start(t)
	app.ChangeWindow(app.Window(), func(w *Window) { w.Workspaces = []Workspace{{ID: "W1", Name: "dev"}} })
	one := app.AddSession(Session{ID: "AA000000-0000-4000-8000-000000000001", Workspace: "dev"})
	app.AddSession(Session{ID: "AA000000-0000-4000-8000-000000000002"})
	child := app.AddSession(Session{ID: "BB000000-0000-4000-8000-000000000001", Parent: one})
	remote := app.AddSession(Session{ID: "CC000000-0000-4000-8000-000000000001", RemoteHost: "example.com"})
	following := app.AddSession(Session{ID: "DD000000-0000-4000-8000-000000000001", Left: Pane{Lead: "follower"}, Scratch: &Pane{ID: "P9"}})
	window := `{"window":"` + app.Window() + `"`
	tbl := []struct{ cmd, target, args, want string }{
		{"session.select", "", `{}`, "no such session: "},
		{"session.select", "AA", `{}`, "ambiguous session prefix 'AA' \u2192 AA000000, AA000000"},
		{"session.select", "AA", `{"window":"none"}`, "no such window: none"},
		{"session.new", "", `{"window":"none"}`, "no such window: none"},
		{"session.new", "", `{"tint":"gray"}`, "invalid request: session.new takes no tint"},
		{"session.new", "", `{"workspace":"W1","workspaceName":"dev"}`, "use either --workspace or --workspace-name, not both"},
		{"session.new", "", `{"createWorkspace":true}`, "--create-workspace requires --workspace-name"},
		{"session.new", "", `{"workspaceName":" "}`, "workspace name must not be blank"},
		{"session.new", "", `{"workspaceName":"hub"}`, `no workspace named "hub" (pass --create-workspace to add it)`},
		{"session.new", "", `{"workspace":"W2"}`, "no such workspace: W2"},
		{"session.companion.new", one, `{"workspaceName":"dev"}`, "invalid request: session.companion.new takes no workspace"},
		{"session.companion.new", other, `{}`, "no such session: " + other},
		{"session.move", child, `{"to":"top"}`, "a companion moves only among its siblings; use --parent to move it under " +
			"another session, or --top-level to make it a top-level session"},
		{"session.move", one, `{"to":"left"}`, "invalid direction: left"},
		{"session.move", other, `{"to":"top"}`, "no such session: " + other},
		{"session.rename", other, `{"name":"a"}`, "no such session: " + other},
		{"session.close", other, `{}`, "no such session: " + other},
		{"session.close.checked", "AA", `{}`, "session.close.checked requires one full target UUID"},
		{"session.close.checked", one, `{}`, "session.close.checked requires expectCompanions (use [] for none)"},
		{"session.close.checked", one, `{"expectCompanions":[]}`, "session.close.checked requires a full UUID for --window"},
		{"session.close.checked", one, window + `,"expectCompanions":["BB"]}`, "session.close.checked requires full UUIDs in expectCompanions"},
		{"session.close.checked", other, window + `,"expectCompanions":[]}`, "no such session: " + other},
		{"session.focus", one, `{"pane":"left"}`, "session has no split"},
		{"session.focus", other, `{"pane":"left"}`, "no such session: " + other},
		{"session.scratch", one, `{"mode":"yes"}`, "invalid mode: yes"},
		{"session.scratch", other, `{}`, "no such session: " + other},
		{"session.split", one, `{"mode":"yes"}`, "invalid mode: yes"},
		{"session.split", other, `{}`, "no such session: " + other},
		{"session.status", one, `{"status":"busy"}`, "invalid status"},
		{"session.status", one, `{"status":"idle","pane":"right"}`, "session has no split pane"},
		{"session.status", other, `{}`, "no such session: " + other},
		{"session.snooze", one, `{}`, "session.snooze requires --until or --wake"},
		{"session.snooze", one, `{"until":5}`, "--until must be a time in the future"},
		{"session.snooze", one, `{"wake":"always"}`, "invalid wake mode: always (never, while-blocked or on-blocked)"},
		{"session.snooze", other, `{}`, "no such session: " + other},
		{"session.unsnooze", other, `{}`, "no such session: " + other},
		{"session.hud.open", one, `{}`, "session.hud.open requires a message"},
		{"session.hud.open", other, `{}`, "no such session: " + other},
		{"session.hud.close", other, `{}`, "no such session: " + other},
		{"notify", other, `{}`, "no such session: " + other},
		{"session.text", one, `{"all":true,"lines":3}`, "use either --all or --lines, not both"},
		{"session.text", one, `{"lines":0}`, "--lines must be greater than 0"},
		{"session.text", one, `{"pane":"scratch"}`, "session has no scratch terminal"},
		{"session.text", one, `{"pane":"middle"}`, "invalid pane: middle"},
		{"session.text", other, `{}`, "no such session: " + other},
		{"surface.cursor", one, `{}`, "invalid surface: " + one},
		{"surface.cursor", "surface:" + one + ":left", `{"paneID":"P1"}`, "surface.cursor: --pane-id takes a session target"},
		{"surface.cursor", "surface:" + other + ":left", `{}`, "no such session: " + other},
		{"surface.cursor", one, `{"paneID":"P1"}`, "unknown pane id: P1"},
		{"session.type", one, `{"text":"a\u0000"}`, "text must not contain a NUL byte"},
		{"session.type", other, `{"text":"a"}`, "no such session: " + other},
		{"session.restart", one, `{}`, "session.restart requires --pane or --pane-id"},
		{"session.restart", one, `{"pane":"left","command":" "}`, "session.restart: the command must not be blank"},
		{"session.restart", one, `{"pane":"right"}`, "session has no split pane"},
		{"session.restart", one, `{"pane":"left","paneID":"P1"}`, "unknown pane id: P1"},
		{"session.restart", remote, `{"pane":"left"}`, "session.restart needs a local pane; this session runs on example.com"},
		{"session.restart", following, `{"pane":"left"}`, "the pane's attachment to its shell could not be confirmed; nothing was changed"},
		{"session.restart", following, `{"pane":"scratch"}`, "session.restart does not address the scratch pane"},
		{"session.restart", other, `{}`, "no such session: " + other},
	}
	for _, tt := range tbl {
		t.Run(tt.cmd+tt.args, func(t *testing.T) {
			_, refused := send(t, app, tt.cmd, tt.target, tt.args)
			assert.Equal(t, tt.want, refused)
		})
	}
	assert.Len(t, app.Sessions(), 5)
}

func TestSession_StatusOfTwoPanes(t *testing.T) {
	app := Start(t)
	id := app.AddSession(Session{Right: &Pane{}})
	steps := []struct{ pane, status, shown, at, works string }{
		{"left", "active", "active", "left", "[left]"},
		{"right", "active", "active", "right", "[left right]"},
		{"left", "blocked", "blocked", "left", "[right]"},
		{"right", "completed", "blocked", "left", "[]"},
		{"right", "active", "blocked", "left", "[right]"},
		{"left", "completed", "active", "right", "[right]"},
		{"right", "completed", "completed", "right", "[]"},
		{"left", "idle", "", "", "[]"},
	}
	for i, step := range steps {
		done(t, app, "session.status", id, `{"pane":"`+step.pane+`","status":"`+step.status+`"}`)
		s, _ := app.Session(id)
		assert.Equal(t, []string{step.shown, step.at, step.works}, []string{s.Status, s.StatusPane, fmt.Sprint(s.ActivePanes)}, "step %d", i)
	}
	done(t, app, "session.status", id, `{"status":"active","paneID":"gone"}`)
	done(t, app, "session.status", id, `{"status":"blocked","ifIdle":true,"sound":"default","color":"#fff","shape":"dot","autoReset":true}`)
	s, _ := app.Session(id)
	assert.Equal(t, "active", s.Status)
}

func TestSession_NewOnesFindTheirPlace(t *testing.T) {
	app := Start(t)
	done(t, app, "session.new", "", `{"workspaceName":"dev","createWorkspace":true,"command":"claude --model opus"}`)
	done(t, app, "session.new", "", `{"noSelect":true}`)
	done(t, app, "session.new", "", `{"workspace":"root","noSelect":true}`)
	all := app.Sessions()
	assert.Equal(t, []string{"dev", "dev", ""}, []string{all[0].Workspace, all[1].Workspace, all[2].Workspace})
	assert.Equal(t, []string{"claude", "--model", "opus"}, all[0].Left.Foreground)
	assert.True(t, all[0].Selected)
	assert.Equal(t, all[0].ID, done(t, app, "session.select", "active", `{}`)["id"])

	done(t, app, "session.move", all[0].ID, `{"to":"down"}`)
	assert.Equal(t, all[1].ID, app.Sessions()[0].ID)
	done(t, app, "session.move", all[0].ID, `{"to":"up"}`)
	assert.Equal(t, all[0].ID, app.Sessions()[0].ID)
}

func TestSession_Scratch(t *testing.T) {
	app := Start(t)
	id := app.AddSession(Session{Left: Pane{Screen: "left"}})
	done(t, app, "session.scratch", id, `{"mode":"on"}`)
	assert.Empty(t, done(t, app, "session.text", id, `{}`)["text"])
	assert.Equal(t, "left", done(t, app, "session.text", id, `{"pane":"primary"}`)["text"])
	done(t, app, "session.scratch", id, `{"mode":"off"}`)
	s, _ := app.Session(id)
	assert.True(t, s.Scratch != nil && !s.ScratchShown)
}

func TestSession_ClosingEndsItsReviews(t *testing.T) {
	app := Start(t)
	one, two := app.AddSession(Session{}), app.AddSession(Session{})
	guest := app.AddReview(Review{Session: two, ShownOver: one})
	own := app.AddReview(Review{Session: one, Pane: left})
	res := done(t, app, "session.close", one, `{"undoable":true}`)
	assert.Equal(t, true, res["undoable"])
	assert.NotContains(t, res, "affected")
	r, _ := app.Review(own)
	assert.Equal(t, reviewCancelled, r.State)
	r, _ = app.Review(guest)
	assert.Equal(t, []string{"open", ""}, []string{r.State, r.ShownOver})
	s, _ := app.Session(two)
	assert.Len(t, s.Overlays, 1)
}
