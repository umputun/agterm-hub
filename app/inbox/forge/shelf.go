package forge

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	log "github.com/go-pkgz/lgr"

	"github.com/umputun/agterm-hub/app/store"
)

const (
	hiddenKey  = "hidden"
	shelfTries = 3
)

const errShelf = store.RefusedError("Not kept, the file with the hidden items of its repo could not be changed. The log says why")

var errMoved = errors.New("somebody else writes to it")

// shelf keeps what is hidden at GitHub in files other tools use too, one for each repo. There the object "hidden" has
// each item with the version that was seen, beside keys that are not the hub's.
type shelf struct {
	mu     *sync.Mutex // held from a look at a file until the list has it too
	folder string      // "" for none
}

type hiddenAt struct {
	At string `json:"hiddenAt"`
}

// homed is a path of the settings with the home folder for its ~.
func homed(path string) string {
	if rest, ok := strings.CutPrefix(path, "~"); ok && (rest == "" || rest[0] == '/') {
		home, _ := os.UserHomeDir()
		return filepath.Join(home, rest)
	}
	return path
}

// shelved names an item in its file.
func shelved(one entry) string { return one.Kind + ":" + strconv.Itoa(one.Number) }

func (s shelf) path(repo string) (string, error) {
	folder := homed(s.folder)
	if !filepath.IsAbs(folder) {
		return "", fmt.Errorf("hidden-folder is no full path: %q", s.folder)
	}
	if !isRepo(repo) {
		return "", fmt.Errorf("%q is no repo at GitHub", repo)
	}
	path := filepath.Join(folder, githubHost, filepath.FromSlash(repo)+".json")
	// a link stays one when what it leads to is replaced
	if to, err := filepath.EvalSymlinks(path); err == nil {
		return to, nil
	}
	return path, nil
}

// of is what is hidden in a repo: the version each item was hidden at, by its kind and number.
func (s shelf) of(repo string) (map[string]string, error) {
	path, err := s.path(repo)
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(path) //nolint:gosec // it is in a folder of the user's settings
	if errors.Is(err, fs.ErrNotExist) {
		return map[string]string{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read the hidden items: %w", err)
	}
	var found struct {
		Hidden map[string]hiddenAt `json:"hidden"`
	}
	if err = json.Unmarshal(data, &found); err != nil {
		return nil, fmt.Errorf("read the hidden items in %s: %w", path, err)
	}
	res := make(map[string]string, len(found.Hidden))
	for key, one := range found.Hidden {
		res[key] = one.At
	}
	return res, nil
}

// hide keeps an item hidden at a version, or takes it out when that is "".
func (s shelf) hide(one entry, at string) error {
	if err := s.put(one, at); err != nil {
		log.Printf("[WARN] %v", err)
		return errShelf
	}
	return nil
}

func (s shelf) put(one entry, at string) error {
	path, err := s.path(one.Repo)
	if err != nil {
		return err
	}
	key := shelved(one)
	for range shelfTries {
		if err = rewrite(path, func(data []byte) ([]byte, error) { return withHidden(data, key, at) }); !errors.Is(err, errMoved) {
			break
		}
	}
	if err != nil {
		return fmt.Errorf("change the hidden items in %s: %w", path, err)
	}
	return nil
}

// rewrite puts a new text in the place of a file in one step, but not over one that is no longer what fn was given.
func rewrite(path string, fn func([]byte) ([]byte, error)) error {
	old, err := os.ReadFile(path) //nolint:gosec // it is in a folder of the user's settings
	missing := errors.Is(err, fs.ErrNotExist)
	if err != nil && !missing {
		return err //nolint:wrapcheck // put says what it did
	}
	text, err := fn(old)
	if err != nil || bytes.Equal(text, old) {
		return err
	}
	if err = os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return err //nolint:wrapcheck // as above
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".hidden-*")
	if err != nil {
		return err //nolint:wrapcheck // as above
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	_, err = tmp.Write(text)
	if err = errors.Join(err, tmp.Close()); err != nil {
		return err
	}
	if missing {
		// unlike a rename it fails when somebody made the file meanwhile
		if err = os.Link(tmp.Name(), path); errors.Is(err, fs.ErrExist) {
			return errMoved
		}
		return err //nolint:wrapcheck // as above
	}
	info, err := os.Stat(path)
	if err == nil {
		err = os.Chmod(tmp.Name(), info.Mode().Perm())
	}
	if err != nil {
		return err //nolint:wrapcheck // as above
	}
	if now, err := os.ReadFile(path); err != nil || !bytes.Equal(now, old) { //nolint:gosec // as above
		return errMoved
	}
	return os.Rename(tmp.Name(), path) //nolint:wrapcheck // as above
}

// withHidden is the text of a file with one item hidden at a version, or with it taken out when that is "". The names are
// sorted with an indent of two, as the tools that share these files write them, so a diff has that item alone.
func withHidden(data []byte, key, at string) ([]byte, error) {
	all, hidden := map[string]json.RawMessage{}, map[string]json.RawMessage{}
	if len(bytes.TrimSpace(data)) > 0 {
		if err := json.Unmarshal(data, &all); err != nil {
			return nil, fmt.Errorf("read it: %w", err)
		}
	}
	if own := all[hiddenKey]; own != nil {
		if err := json.Unmarshal(own, &hidden); err != nil {
			return nil, fmt.Errorf("read its hidden items: %w", err)
		}
	}
	if _, there := hidden[key]; !there && at == "" {
		return data, nil
	}
	delete(hidden, key)
	if at != "" {
		own, err := json.Marshal(hiddenAt{At: at})
		if err != nil {
			return nil, fmt.Errorf("write a hidden item: %w", err)
		}
		hidden[key] = own
	}
	delete(all, hiddenKey)
	if len(hidden) > 0 {
		own, err := json.Marshal(hidden)
		if err != nil {
			return nil, fmt.Errorf("write its hidden items: %w", err)
		}
		all[hiddenKey] = own
	}
	var res bytes.Buffer
	enc := json.NewEncoder(&res)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(all); err != nil {
		return nil, fmt.Errorf("write it: %w", err)
	}
	return res.Bytes(), nil
}
