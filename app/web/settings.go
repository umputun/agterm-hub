package web

import (
	"context"
	"net/http"

	"github.com/go-pkgz/routegroup"

	"github.com/umputun/agterm-hub/app/config"
)

//go:generate moq -out mocks/preferences.go -pkg mocks -skip-ensure -fmt goimports . Preferences

// Preferences are the settings and the texts of the user, which are the same for every window.
type Preferences interface {
	// Reload reads the settings file again, which can have been changed in an editor.
	Reload() error
	Dir() string
	Options() []config.Option
	Set(name string, value *string) error
	Texts() []config.Text
	Text(name string) (string, error)
	Builtin(name string) (string, error)
	SetText(name string, text *string) error
	// Problems are the errors in the user's own texts, by name.
	Problems() map[string]string
	// Drifts are the user's own texts whose built-in one has changed since, by name.
	Drifts() map[string]config.Drift
}

type preferences struct {
	Folder   string                  `json:"folder"`
	Options  []config.Option         `json:"options"`
	Texts    []config.Text           `json:"texts"`
	Problems map[string]string       `json:"problems"`
	Drifts   map[string]config.Drift `json:"drifts"`
}

type textOf struct {
	Text    string `json:"text"`
	Builtin string `json:"builtin"`
}

// settingArgs name a setting or a text. Without a value it goes back to what is built in.
type settingArgs struct {
	Name  string  `json:"name"`
	Value *string `json:"value"`
}

func (s *Server) settingRoutes(r *routegroup.Bundle) {
	all := func() preferences {
		return preferences{
			Folder:   s.prefs.Dir(),
			Options:  s.prefs.Options(),
			Texts:    s.prefs.Texts(),
			Problems: s.prefs.Problems(),
			Drifts:   s.prefs.Drifts(),
		}
	}
	r.HandleFunc("GET /settings", get(s, func(context.Context, Window, *http.Request) (any, error) {
		if err := s.prefs.Reload(); err != nil {
			return nil, malformedError(err.Error())
		}
		return all(), nil
	}))
	r.HandleFunc("GET /settings-text", get(s, func(_ context.Context, _ Window, r *http.Request) (any, error) {
		name := r.URL.Query().Get("name")
		builtin, err := s.prefs.Builtin(name)
		if err != nil {
			return nil, malformedError(err.Error())
		}
		text, err := s.prefs.Text(name)
		if err != nil {
			return nil, malformedError(err.Error())
		}
		return textOf{Text: text, Builtin: builtin}, nil
	}))
	change := func(set func(name string, value *string) error) http.HandlerFunc {
		return post(s, func(_ context.Context, _ Window, req settingArgs) (any, error) {
			if err := set(req.Name, req.Value); err != nil {
				return nil, malformedError(err.Error())
			}
			return all(), nil
		})
	}
	r.HandleFunc("POST /setting", change(s.prefs.Set))
	r.HandleFunc("POST /settings-text", change(s.prefs.SetText))
}
