package web

import (
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/umputun/agterm-hub/app/store"
)

//go:embed page
var files embed.FS

// the places in the page that are filled at each load
const (
	shiftPlace    = "/*__SIDEBAR_SHIFT__*/5"
	placePlace    = "/*__PLACE__*/{}"
	settingsPlace = "/*__SETTINGS__*/{}"
	noncePlace    = "/*__NONCE__*/"
)

// Settings are those the page itself goes by.
type Settings struct {
	Gitea []string `json:"gitea"` // hosts
	Clock int      `json:"clock"` // seconds until autopilot answers
	// Limits is whether a command reads the weekly limits
	Limits bool `json:"limits"`
	// Revmux is whether that is installed, or a task without a round of it would say so
	Revmux bool `json:"revmux"`
	// Terminal is whether each task in the list has a button for its session, Files whether a task has one for its files
	Terminal bool `json:"terminal"`
	Files    bool `json:"files"`
	// Switch is whether ⌃⇥ goes through the tasks
	Switch bool `json:"switch"`
	// Opens is whether a task opens by itself once the user's text became one
	Opens bool `json:"opens"`
	// Setup is whether that has to be done before anything else
	Setup bool `json:"setup"`
}

// Page is the page with its libraries in it, but for what changes from load to load.
type Page struct {
	html     string
	agterm   string // agterm's settings file
	settings func() Settings
}

// NewPage reads the built-in page. agtermSettings is the settings file of agterm, whose shade of the sidebar the page takes.
func NewPage(agtermSettings string, settings func() Settings) (*Page, error) {
	data, err := files.ReadFile("page/agterm-hub.html")
	if err != nil {
		return nil, fmt.Errorf("read the page: %w", err)
	}
	// the browser runs only scripts with the nonce of the load. The libraries come later, with no tag of their own
	html := strings.ReplaceAll(string(data), "<script>", `<script nonce="`+noncePlace+`">`)
	for name, parts := range map[string][]string{"SETTINGS_STYLE": {"settings.css", "start.css", "updates.css"},
		"SETTINGS_SCREEN": {"settings.js", "forges.js", "start.js", "updates.js"}} {
		if strings.Count(html, "/*__"+name+"__*/") != 1 {
			return nil, errors.New("the page has no single place for " + name)
		}
		var all strings.Builder
		for _, file := range parts {
			part, err := files.ReadFile("page/" + file)
			if err != nil {
				return nil, fmt.Errorf("read a part of the page: %w", err)
			}
			all.Write(part)
		}
		html = strings.Replace(html, "/*__"+name+"__*/", all.String(), 1)
	}
	for name, file := range map[string]string{"MARKDOWN_IT": "markdown-it-14.1.0.min.js", "HIGHLIGHT": "highlight-11.11.1.min.js"} {
		lib, err := files.ReadFile("page/" + file)
		if err != nil {
			return nil, fmt.Errorf("read a library of the page: %w", err)
		}
		if strings.Contains(strings.ToLower(string(lib)), "</script") {
			return nil, errors.New(file + " contains </script and cannot be put into the page")
		}
		html = strings.Replace(html, "/*__"+name+"__*/", string(lib), 1)
	}
	for _, place := range []string{shiftPlace, placePlace, settingsPlace} {
		if strings.Count(html, place) != 1 {
			return nil, errors.New("the page has no single place for " + place)
		}
	}
	return &Page{html: html, agterm: agtermSettings, settings: settings}, nil
}

// render fills in what is of this load. json.Marshal escapes "<", so nothing in it can end the script.
func (p *Page) render(place store.Place, nonce string) ([]byte, error) {
	at, err := json.Marshal(place)
	if err != nil {
		return nil, fmt.Errorf("write the place: %w", err)
	}
	set := p.settings()
	// the page looks into the list as it comes
	set.Gitea = append([]string{}, set.Gitea...)
	settings, err := json.Marshal(set)
	if err != nil {
		return nil, fmt.Errorf("write the settings: %w", err)
	}
	return []byte(strings.NewReplacer(shiftPlace, strconv.Itoa(p.shift()), placePlace, string(at), settingsPlace, string(settings), noncePlace, nonce).Replace(p.html)), nil
}

// shift is how dark agterm's sidebar is: 5 is the background of the theme, 10 the darkest, 0 the lightest.
func (p *Page) shift() int {
	var set struct {
		Shift *float64 `json:"sidebarBackgroundShift"`
	}
	data, err := os.ReadFile(p.agterm)
	if err != nil || json.Unmarshal(data, &set) != nil || set.Shift == nil {
		return 5
	}
	return int(min(10, max(0, *set.Shift)))
}
