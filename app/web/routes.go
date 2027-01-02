package web

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/go-pkgz/routegroup"

	"github.com/umputun/agterm-hub/app/board"
	"github.com/umputun/agterm-hub/app/board/mail"
	"github.com/umputun/agterm-hub/app/board/questions"
	"github.com/umputun/agterm-hub/app/board/tasks"
	"github.com/umputun/agterm-hub/app/inbox"
	"github.com/umputun/agterm-hub/app/store"
)

type done struct {
	OK bool `json:"ok"`
}

type refusals struct {
	Refused []tasks.Refusal `json:"refused"`
}

type result struct {
	Result string `json:"result"`
}

// get is a route that reads.
func get(s *Server, read func(ctx context.Context, win Window, r *http.Request) (any, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		data, err := read(r.Context(), window(r), r)
		if err != nil {
			s.refuse(w, r, err)
			return
		}
		s.json(w, http.StatusOK, data)
	}
}

// post is a route that does something with the arguments of type T and says what came of it.
func post[T any](s *Server, do func(ctx context.Context, win Window, req T) (any, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		data, err := body(r, bodyMax)
		if err != nil {
			s.refuse(w, r, err)
			return
		}
		if !bytes.HasPrefix(bytes.TrimSpace(data), []byte("{")) {
			s.refuse(w, r, malformedError("the request body must be an object"))
			return
		}
		var req T
		if err = json.Unmarshal(data, &req); err != nil {
			s.refuse(w, r, malformedError("the request cannot be read: "+err.Error()))
			return
		}
		res, err := do(r.Context(), window(r), req)
		if err != nil {
			s.refuse(w, r, err)
			return
		}
		s.json(w, http.StatusOK, res)
	}
}

// act is a post with nothing to say but that it was done.
func act[T any](s *Server, do func(ctx context.Context, win Window, req T) error) http.HandlerFunc {
	return post(s, func(ctx context.Context, win Window, req T) (any, error) {
		return done{OK: true}, do(ctx, win, req)
	})
}

func refused(list []tasks.Refusal) refusals {
	if list == nil {
		list = []tasks.Refusal{}
	}
	return refusals{Refused: list}
}

type (
	noArgs   struct{}
	taskArgs struct {
		Task  int64   `json:"task"`
		Tasks []int64 `json:"tasks"`
	}
	entryArgs struct {
		Entry        int64  `json:"entry"`
		Unasked      bool   `json:"unasked"`
		Conversation string `json:"conversation"`
		Need         int64  `json:"need"`
	}
	lineArgs struct {
		Task   int64 `json:"task"`
		Chat   int64 `json:"chat"`
		Log    int64 `json:"log"`
		Result int64 `json:"result"`
	}
	switchArgs struct {
		taskArgs
		On bool `json:"on"`
	}
	placeArgs struct {
		Path    string `json:"path"`
		URL     string `json:"url"`
		Project string `json:"project"`
	}
	itemArgs struct {
		Item    inbox.ID   `json:"item"`
		Items   []inbox.ID `json:"items"`
		Changed string     `json:"changed"`
		Text    string     `json:"text"`
		Pilot   int        `json:"pilot"`
	}
	projectArgs struct {
		Item    inbox.ID `json:"item"`
		Project string   `json:"project"` // its folder
	}
)

func (s *Server) readRoutes(r *routegroup.Bundle) {
	r.HandleFunc("GET /state", s.state)
	r.HandleFunc("GET /task", get(s, func(ctx context.Context, win Window, r *http.Request) (any, error) {
		return win.Details(ctx, number(r, "id"))
	}))
	r.HandleFunc("GET /skills", get(s, func(ctx context.Context, win Window, r *http.Request) (any, error) {
		list, err := win.Skills(ctx, number(r, "task"))
		return append([]board.Skill{}, list...), err
	}))
	r.HandleFunc("GET /limits", get(s, func(ctx context.Context, win Window, _ *http.Request) (any, error) {
		return win.Limits(ctx)
	}))
	r.HandleFunc("GET /item", get(s, func(ctx context.Context, win Window, r *http.Request) (any, error) {
		return win.Item(ctx, inbox.ID(r.URL.Query().Get("id")))
	}))
	r.HandleFunc("GET /item-image", func(w http.ResponseWriter, r *http.Request) {
		pic, err := window(r).ItemPicture(r.Context(), inbox.ID(r.URL.Query().Get("id")), r.URL.Query().Get("at"))
		if err != nil {
			s.refuse(w, r, err)
			return
		}
		s.send(w, pic.Type, pic.Data)
	})
	r.HandleFunc("GET /image", func(w http.ResponseWriter, r *http.Request) {
		pic, ok := window(r).Image(r.URL.Query().Get("name"))
		if !ok {
			s.fail(w, http.StatusNotFound, malformedError("not found"))
			return
		}
		s.send(w, pic.Type, pic.Data)
	})
}

func (s *Server) textRoutes(r *routegroup.Bundle) {
	r.HandleFunc("POST /image", func(w http.ResponseWriter, r *http.Request) {
		data, err := body(r, imageMax)
		if err != nil {
			s.refuse(w, r, err)
			return
		}
		path, err := window(r).SaveImage(r.Context(), data)
		if err != nil {
			s.refuse(w, r, err)
			return
		}
		s.json(w, http.StatusOK, map[string]string{"path": path})
	})
	r.HandleFunc("POST /send", post(s, func(ctx context.Context, win Window, req mail.Send) (any, error) {
		if err := checkBox(req.Draft); err != nil {
			return nil, err
		}
		if req.Item != "" {
			return nil, malformedError("what is typed for an item goes to /api/begin")
		}
		takeOver(win, req.Task)
		line, err := win.Send(ctx, req)
		if err != nil {
			return nil, fmt.Errorf("send: %w", err)
		}
		return map[string]int64{"chat": line.Chat, "entry": line.ID}, nil
	}))
	r.HandleFunc("POST /draft", act(s, func(ctx context.Context, win Window, req store.Draft) error {
		if err := checkBox(req); err != nil {
			return err
		}
		return win.SaveDraft(ctx, req)
	}))
	r.HandleFunc("POST /take-back", post(s, func(ctx context.Context, win Window, req entryArgs) (any, error) {
		return win.TakeBack(ctx, req.Entry, req.Unasked)
	}))
	r.HandleFunc("POST /send-offered", act(s, func(ctx context.Context, win Window, req entryArgs) error {
		return win.SendOffered(ctx, req.Entry, req.Conversation, req.Need)
	}))
	r.HandleFunc("POST /separate", post(s, func(ctx context.Context, win Window, req entryArgs) (any, error) {
		id, err := win.Separate(ctx, req.Entry)
		if err != nil {
			return nil, fmt.Errorf("start as new work: %w", err)
		}
		return map[string]int64{"entry": id}, nil
	}))
	r.HandleFunc("POST /drop-offered", act(s, func(ctx context.Context, win Window, req entryArgs) error {
		return win.DropOffered(ctx, req.Entry)
	}))
	r.HandleFunc("POST /hide-said", act(s, func(ctx context.Context, win Window, req entryArgs) error {
		return win.HideSaid(ctx, req.Entry)
	}))
	r.HandleFunc("POST /seen-chat", act(s, func(ctx context.Context, win Window, req lineArgs) error {
		return win.SeeChat(ctx, req.Chat, req.Log)
	}))
	r.HandleFunc("POST /clear-chat", act(s, func(ctx context.Context, win Window, req lineArgs) error {
		return win.ClearChat(ctx, req.Chat)
	}))
}

func (s *Server) taskRoutes(r *routegroup.Bundle) {
	r.HandleFunc("POST /again", post(s, func(ctx context.Context, win Window, req taskArgs) (any, error) {
		if req.Tasks != nil {
			return refused(win.GoOn(ctx, req.Tasks)), nil
		}
		return done{OK: true}, win.StartAgain(ctx, req.Task)
	}))
	type off struct {
		Done []tasks.Done `json:"done"`
		Gone []int64      `json:"gone"`
	}
	r.HandleFunc("POST /take-off", post(s, func(ctx context.Context, win Window, req off) (any, error) {
		return refused(win.TakeOff(ctx, req.Done, req.Gone)), nil
	}))
	r.HandleFunc("POST /drop", act(s, func(ctx context.Context, win Window, req taskArgs) error {
		return win.Drop(ctx, req.Task)
	}))
	type stop struct {
		tasks.Stop
		Tasks []tasks.Stop `json:"tasks"`
		Pick  string       `json:"pick"`
	}
	r.HandleFunc("POST /stop", post(s, func(ctx context.Context, win Window, req stop) (any, error) {
		if !slices.Contains([]string{"pause", "stop", "stop-remove", "remove"}, req.Pick) {
			return nil, malformedError("no such pick " + req.Pick)
		}
		if req.Tasks != nil {
			return refused(win.Stop(ctx, req.Tasks, req.Pick)), nil
		}
		return done{OK: true}, win.StopOne(ctx, req.Stop, req.Pick)
	}))
	r.HandleFunc("POST /seen", act(s, func(ctx context.Context, win Window, req lineArgs) error {
		return win.See(ctx, req.Task, req.Log)
	}))
	r.HandleFunc("POST /leave", act(s, func(ctx context.Context, win Window, req lineArgs) error {
		return win.Leave(ctx, req.Task, req.Result)
	}))
	type snooze struct {
		Tasks  []int64 `json:"tasks"`
		Length string  `json:"length"`
	}
	r.HandleFunc("POST /snooze", post(s, func(ctx context.Context, win Window, req snooze) (any, error) {
		if !slices.Contains([]string{"", "1h", "4h", "8h", "1d", "2d", "1w"}, req.Length) {
			return nil, malformedError("no such time")
		}
		return refused(win.Snooze(ctx, req.Tasks, req.Length)), nil
	}))
	r.HandleFunc("POST /flag", act(s, func(ctx context.Context, win Window, req switchArgs) error {
		return win.Flag(ctx, req.Task, req.On)
	}))
	r.HandleFunc("POST /show-task", act(s, func(ctx context.Context, win Window, req taskArgs) error {
		return win.ShowTask(ctx, req.Task)
	}))
	r.HandleFunc("POST /open-session", act(s, func(ctx context.Context, win Window, req taskArgs) error {
		takeOver(win, req.Task)
		return win.OpenSession(ctx, req.Task)
	}))
	r.HandleFunc("POST /open-files", act(s, func(ctx context.Context, win Window, req taskArgs) error {
		takeOver(win, req.Task)
		return win.OpenFiles(ctx, req.Task)
	}))
	r.HandleFunc("POST /jump", act(s, func(ctx context.Context, win Window, req taskArgs) error {
		takeOver(win, req.Task)
		return win.Jump(ctx, req.Task)
	}))
	r.HandleFunc("POST /open-project", act(s, func(ctx context.Context, win Window, req placeArgs) error {
		return win.OpenProject(ctx, req.Project)
	}))
}

func (s *Server) questionRoutes(r *routegroup.Bundle) {
	r.HandleFunc("POST /answer", post(s, func(ctx context.Context, win Window, req questions.Answer) (any, error) {
		if req.Picks == nil && req.Choice == nil {
			return nil, malformedError("the answer names no option")
		}
		takeOver(win, req.Task)
		res, err := win.Answer(ctx, req)
		return result{Result: res}, answered(ctx, win, req.Task, err)
	}))
	r.HandleFunc("POST /press", post(s, func(ctx context.Context, win Window, req questions.Answer) (any, error) {
		if req.Choice == nil {
			return nil, malformedError("the answer names no option")
		}
		takeOver(win, req.Task)
		res, err := win.Press(ctx, req.Task, req.Key, *req.Choice)
		return result{Result: res}, answered(ctx, win, req.Task, err)
	}))
	r.HandleFunc("POST /close", act(s, func(ctx context.Context, win Window, req questions.Close) error {
		return answered(ctx, win, req.Task, win.CloseCard(ctx, req))
	}))
	r.HandleFunc("POST /review", act(s, func(ctx context.Context, win Window, req questions.OnReview) error {
		takeOver(win, req.Task)
		return win.OpenReview(ctx, req)
	}))
	r.HandleFunc("POST /decide", act(s, func(ctx context.Context, win Window, req questions.OnReview) error {
		takeOver(win, req.Task)
		return answered(ctx, win, req.Task, win.Decide(ctx, req))
	}))
	r.HandleFunc("POST /approve", act(s, func(ctx context.Context, win Window, req questions.OnReview) error {
		takeOver(win, req.Task)
		return answered(ctx, win, req.Task, win.Approve(ctx, req))
	}))
	r.HandleFunc("POST /aside", act(s, func(ctx context.Context, win Window, req questions.OnReview) error {
		takeOver(win, req.Task)
		return win.PutAside(ctx, req)
	}))
	r.HandleFunc("POST /autopilot", act(s, func(ctx context.Context, win Window, req switchArgs) error {
		return win.SwitchPilot(ctx, req.On)
	}))
	r.HandleFunc("POST /autopilot-known", act(s, func(ctx context.Context, win Window, _ noArgs) error {
		return win.ConfirmPilot(ctx)
	}))
	r.HandleFunc("POST /pilot", post(s, func(ctx context.Context, win Window, req switchArgs) (any, error) {
		if req.Tasks != nil {
			return refused(win.ChoosePilots(ctx, req.Tasks, req.On)), nil
		}
		late, err := win.ChoosePilot(ctx, req.Task, req.On)
		if err != nil {
			return nil, fmt.Errorf("choose autopilot: %w", err)
		}
		return map[string]bool{"late": late}, nil
	}))
	r.HandleFunc("POST /clock", act(s, func(_ context.Context, win Window, req taskArgs) error {
		win.RestartClock(req.Task)
		return nil
	}))
}

// webAddress takes an address into http or https and the rest. A host has to follow, so "http://" and "http:///x" are none.
var webAddress = regexp.MustCompile(`^((?i:https?))(://[^/?#:].*)$`)

// revmuxPage is the address of a page as revmux prints it, http://127.0.0.1:PORT/ID/ with an ID of 26 letters and digits.
// It comes from the words of a session, so nothing else is opened.
var revmuxPage = regexp.MustCompile(`^http://127\.0\.0\.1:\d{1,5}/[A-Z2-7]{26}/$`)

// viewName is a view of the page, or a list by its id, such as completed or github.
var viewName = regexp.MustCompile(`^[a-z]+$`)

func (s *Server) placeRoutes(r *routegroup.Bundle) {
	r.HandleFunc("POST /place", act(s, func(ctx context.Context, win Window, req store.Place) error {
		// the view is one of the page, or a list by its name
		for _, name := range append(req.SortedLists, req.View) {
			if !viewName.MatchString(name) {
				return malformedError("no such view")
			}
		}
		if req.TasksSorted < store.ByNumber || req.TasksSorted > store.ByStatus {
			return malformedError("no such order")
		}
		return win.SavePlace(ctx, req)
	}))
	r.HandleFunc("POST /touched", act(s, func(ctx context.Context, win Window, _ noArgs) error { return win.Touched(ctx) }))
	r.HandleFunc("POST /reveal", act(s, func(ctx context.Context, win Window, req placeArgs) error { return win.Reveal(ctx, req.Path) }))
	r.HandleFunc("POST /file", act(s, func(ctx context.Context, win Window, req placeArgs) error {
		if !filepath.IsAbs(req.Path) {
			return malformedError("the path has to be a full one")
		}
		return win.OpenFile(ctx, req.Path)
	}))
	r.HandleFunc("POST /web", act(s, func(ctx context.Context, win Window, req placeArgs) error {
		// url.Parse refuses a wrong % too, which a browser takes
		at := webAddress.FindStringSubmatch(req.URL)
		if at == nil || strings.ContainsFunc(req.URL, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) {
			return malformedError("only web addresses open here")
		}
		return win.OpenWeb(ctx, strings.ToLower(at[1])+at[2])
	}))
	r.HandleFunc("POST /revmux", act(s, func(ctx context.Context, win Window, req placeArgs) error {
		if !revmuxPage.MatchString(req.URL) {
			return malformedError("not the address of a revmux page")
		}
		return win.OpenRevmux(ctx, req.URL)
	}))
	type wish struct {
		Task  int64 `json:"task"`
		Front *bool `json:"front"`
		Wish  int64 `json:"wish"`
	}
	r.HandleFunc("POST /open-task", act(s, func(ctx context.Context, win Window, req wish) error {
		return win.BringUp(ctx, req.Task, req.Front == nil || *req.Front)
	}))
	r.HandleFunc("POST /opened", act(s, func(_ context.Context, win Window, req wish) error {
		win.BroughtUp(req.Wish)
		return nil
	}))
}

// repoName is owner/app, two words with one slash.
var repoName = regexp.MustCompile(`^[\w.-]+/[\w.-]+$`)

func (s *Server) itemRoutes(r *routegroup.Bundle) {
	type check struct {
		List    string `json:"list"`
		Pressed bool   `json:"pressed"`
	}
	r.HandleFunc("POST /check", act(s, func(_ context.Context, win Window, req check) error {
		win.CheckList(req.List, req.Pressed)
		return nil
	}))
	r.HandleFunc("POST /begin", post(s, func(ctx context.Context, win Window, req itemArgs) (any, error) {
		if err := checkPilot(req.Pilot); err != nil {
			return nil, err
		}
		if req.Items != nil {
			return refused(win.BeginAll(ctx, req.Items, req.Text, req.Pilot)), nil
		}
		return done{OK: true}, win.Begin(ctx, req.Item, req.Text, req.Pilot)
	}))
	r.HandleFunc("POST /review-link", act(s, func(ctx context.Context, win Window, req board.Linked) error {
		owner, name, _ := strings.Cut(req.Repo, "/")
		isRepo := repoName.MatchString(req.Repo) && strings.Trim(owner, ".") != "" && strings.Trim(name, ".") != ""
		if !isRepo || !slices.Contains([]string{"pull", "issues", "discussions"}, req.Kind) || req.Number < 1 {
			return malformedError("no such item")
		}
		return win.ReviewLink(ctx, req)
	}))
	r.HandleFunc("POST /hide", act(s, func(ctx context.Context, win Window, req itemArgs) error {
		return win.Hide(ctx, req.Item, req.Changed, true)
	}))
	r.HandleFunc("POST /unhide", act(s, func(ctx context.Context, win Window, req itemArgs) error {
		return win.Hide(ctx, req.Item, req.Changed, false)
	}))
	r.HandleFunc("POST /pick-project", act(s, func(ctx context.Context, win Window, req projectArgs) error {
		return win.PickProject(ctx, req.Item, req.Project)
	}))
	r.HandleFunc("POST /seen-item", act(s, func(ctx context.Context, win Window, req itemArgs) error {
		return win.SeeItem(ctx, req.Item, req.Changed)
	}))
}

// takeOver comes before anything that waits for a round, which could answer the question meanwhile.
func takeOver(win Window, task int64) {
	if task != 0 {
		win.TakeOver(task)
	}
}

// answered brings a snoozed task back once the user did something in its card.
func answered(ctx context.Context, win Window, task int64, err error) error {
	if err == nil {
		win.Answered(ctx, task)
	}
	return err
}

func checkBox(d store.Draft) error {
	views := []string{store.ViewTasks, store.ViewAttention, store.ViewChat}
	if !slices.Contains(views, d.View) || d.View == store.ViewAttention && d.Task != 0 {
		return malformedError("no such view")
	}
	if d.View == store.ViewAttention && d.Chat != 0 {
		return malformedError("a text there belongs to no chat")
	}
	if list, _ := inbox.ID(d.Item).Split(); d.Item != "" && (list == "" || d.View != store.ViewAttention) {
		return malformedError("no such item")
	}
	return checkPilot(d.Pilot)
}

func checkPilot(pilot int) error {
	if pilot < -1 || pilot > 1 {
		return malformedError("no such choice")
	}
	return nil
}
