package agtermtest

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestOverlay_Refusals(t *testing.T) {
	app := Start(t)
	id := app.AddSession(Session{Overlays: []Overlay{{Pane: left, Kind: "url", Source: "http://127.0.0.1:1/"}}})
	busy := app.AddSession(Session{Overlays: []Overlay{{Kind: "url", Source: "http://127.0.0.1:1/", Hidden: true}}})
	page := app.AddSession(Session{Content: "page"})
	const open = "session.overlay.open"
	tbl := []struct{ cmd, target, args, want string }{
		{open, id, `{}`, open + " takes one of a command, --html, --url, --markdown, --image, --pdf or --text"},
		{open, id, `{"url":"https://example.com","image":"/tmp/a.png"}`, open + " takes one of a command, --html, --url, --markdown, --image, --pdf or --text"},
		{open, id, `{"url":"https://example.com","pane":"scratch"}`, "--pane must be left or right"},
		{open, id, `{"url":"https://example.com","pane":"right"}`, "pane not visible"},
		{open, id, `{"url":"https://example.com","pane":"left","sizePercent":95}`, "--pane is mutually exclusive with --size-percent"},
		{open, id, `{"url":"https://example.com","pane":"left"}`, "pane overlay already open"},
		{open, busy, `{"url":"https://example.com"}`, "overlay hidden"},
		{open, id, `{"url":"https://example.com","chromeless":true}`, "--chromeless with --url requires a loopback host: 127.0.0.1, ::1 or localhost"},
		{open, id, `{"url":"http://127.0.0.1:1/","chromeless":true,"browse":true}`, "--chromeless does not go with --navigation or --browse"},
		{open, id, `{"markdownFile":"a.md"}`, open + ": the path must be absolute"},
		{open, id, `{"textFile":"/tmp/a.HTML"}`, "--text must be a source, config, text or log file"},
		{open, id, `{"session":"` + busy + `","pane":"left"}`, open + ": --session takes only a size, --title-bar and --follow"},
		{open, id, `{"session":"` + id + `"}`, open + ": a session cannot be shown over itself"},
		{open, id, `{"session":"` + page + `"}`, open + ": that session has no running Live panes to show"},
		{open, id, `{"session":"` + other + `"}`, "no such session: " + other},
		{open, busy, `{"session":"` + id + `"}`, "overlay hidden"},
		{open, other, `{}`, "no such session: " + other},
		{"session.overlay.close", id, `{}`, "no overlay"},
		{"session.overlay.close", other, `{}`, "no such session: " + other},
		{"session.overlay.hide", id, `{"pane":"right"}`, "no overlay"},
		{"session.overlay.show", other, `{}`, "no such session: " + other},
	}
	for _, tt := range tbl {
		t.Run(tt.cmd+tt.args, func(t *testing.T) {
			_, refused := send(t, app, tt.cmd, tt.target, tt.args)
			assert.Equal(t, tt.want, refused)
		})
	}
	done(t, app, open, id, `{"textFile":"/tmp/app/a.log","followFile":true}`)
}

func TestOverlay_ClosingAReview(t *testing.T) {
	app := Start(t)
	one, two := app.AddSession(Session{}), app.AddSession(Session{})
	id := app.AddReview(Review{Session: one, ShownOver: two})
	done(t, app, "session.overlay.close", two, `{}`)
	r, _ := app.Review(id)
	assert.Equal(t, []string{"open", ""}, []string{r.State, r.ShownOver})
	done(t, app, "session.overlay.close", one, `{}`)
	r, _ = app.Review(id)
	assert.Equal(t, reviewCancelled, r.State)
}
