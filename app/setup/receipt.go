package setup

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
)

// receipt is what setup may have written where, so that a removal finds all of it when the settings are others by then
// or agterm does not run.
type receipt struct {
	Configs []string `json:"configs"` // config folders of Claude Code, empty for the one it takes by itself
	Files   []string `json:"files"`   // of the user, with a line of the hub, and skills
	Made    []string `json:"made"`    // files and folders that were not there before, the outermost first
	// Sums are of the last texts setup wrote into a file of its own. One with another text was changed by the user
	Sums    map[string][]string `json:"sums,omitempty"`
	Version string              `json:"version,omitempty"` // the release that brought all of it up to date by itself
	Begun   bool                `json:"begun,omitempty"`   // a setup of a hub that was not ready did not get through yet
}

func (s *Setup) receiptPath() string { return filepath.Join(s.Folder, "setup.json") }

// receipt is empty when setup never ran or the file is broken, which costs no more than what it remembers.
func (s *Setup) receipt() receipt {
	var res receipt
	data, err := os.ReadFile(s.receiptPath())
	if err != nil || json.Unmarshal(data, &res) != nil {
		return receipt{}
	}
	return res
}

func (r *receipt) config(dir string) {
	if !slices.Contains(r.Configs, dir) {
		r.Configs = append(r.Configs, dir)
	}
}

// file notes a file that is about to be written.
func (r *receipt) file(path string) {
	if !slices.Contains(r.Files, path) {
		r.Files = append(r.Files, path)
	}
	made := missing(path)
	if !isThere(path) {
		made = append(made, path)
	}
	for _, m := range made {
		if !slices.Contains(r.Made, m) {
			r.Made = append(r.Made, m)
		}
	}
}

// wrote notes the text a file is about to get. The one it has stays noted, since the write can fail.
func (r *receipt) wrote(path, text string) {
	if slices.Contains(r.Sums[path], sum(text)) {
		return
	}
	sums := []string{sum(text)}
	if old, err := os.ReadFile(path); err == nil && slices.Contains(r.Sums[path], sum(string(old))) { //nolint:gosec // setup wrote it
		sums = append(sums, sum(string(old)))
	}
	if r.Sums == nil {
		r.Sums = map[string][]string{}
	}
	r.Sums[path] = sums
}

// edited tells whether a file has a text that setup did not write. Text is the one it would get.
func (r *receipt) edited(path, text string) bool {
	old, err := os.ReadFile(path) //nolint:gosec // a file of the hub's own
	return err == nil && string(old) != text && !slices.Contains(r.Sums[path], sum(string(old)))
}

func sum(text string) string {
	data := sha256.Sum256([]byte(text))
	return hex.EncodeToString(data[:])
}

func (r *receipt) made(path string) bool { return slices.Contains(r.Made, path) }

func (r *receipt) text() string {
	data, _ := json.MarshalIndent(r, "", "  ") //nolint:errchkjson // lists of strings always encode
	return string(data) + "\n"
}
