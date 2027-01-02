// Package images keeps the pictures that the page of a window shows.
//
// There are two kinds: those the user pasted into a text, and copies of those an agent named in its words. An agent
// often names a screenshot in a temporary folder that is gone or overwritten soon, so it is copied soon after it was
// named.
//
// There is one Images for a window, with a folder of its own. Save writes a pasted picture and gives its path, which
// stands on the last lines of the text. Split takes these lines off again. Keep copies what a line of a session names,
// and Tidy deletes those that texts named before a change and none names after it. The page reads a picture by its name
// alone, so it can never ask for another file.
//
// Which texts there are is known to board/mail, which calls Keep and Tidy.
package images

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/umputun/agterm-hub/app/store"
)

const (
	sizeMax   = 10 << 20
	copiesMax = 8 // of one line
)

// errKind is a file that is no picture the page shows.
const errKind = store.RefusedError("Only PNG and JPEG images can be sent")

var (
	// pastedName is the file of a pasted picture: 32 hex digits and its ending.
	pastedName = regexp.MustCompile(`^[0-9a-f]{32}\.(?:png|jpg)$`)
	// copyName is the file of a copied picture, 120-2.png for the third one of the line 120 of the log.
	copyName = regexp.MustCompile(`^(\d+)-\d\.(?:png|jpg)$`)
)

// tempFolders can be read without a question of macOS, which a look into others such as ~/Desktop raises.
var tempFolders = []string{"/tmp/", "/private/tmp/", "/var/folders/", "/private/var/folders/"}

// Images is the pictures of one window, in a folder of their own.
type Images struct {
	dir   string
	home  string
	temps []string

	mu     sync.Mutex
	copies map[int64][]string // by the line that named them
}

// New finds the copies that are there already. home is the user's, whose folder is no project to look into.
func New(dir, home string) *Images {
	res := &Images{dir: dir, home: home, temps: tempFolders, copies: map[int64][]string{}}
	// the folder is not there before the first picture
	files, _ := os.ReadDir(dir)
	for _, f := range files {
		if m := copyName.FindStringSubmatch(f.Name()); m != nil {
			line, _ := strconv.ParseInt(m[1], 10, 64)
			res.copies[line] = append(res.copies[line], f.Name())
		}
	}
	return res
}

// Dir is the folder, which the page needs to tell the pictures of a text from its words.
func (im *Images) Dir() string { return im.dir }

// Split takes the pictures off a text of the user: the paths on its last lines, one on each. A path inside a line is
// part of the text. The page has the same rule.
func (im *Images) Split(text string) (words string, names []string) {
	lines, names := strings.Split(text, "\n"), []string{}
	for len(lines) > 0 {
		name, ok := strings.CutPrefix(lines[len(lines)-1], im.dir+"/")
		if !ok || !pastedName.MatchString(name) {
			break
		}
		names = append(names, name)
		lines = lines[:len(lines)-1]
	}
	slices.Reverse(names)
	return strings.Join(lines, "\n"), names
}

// Read gives a picture of this window by its name alone, false for any other name.
func (im *Images) Read(name string) (data []byte, kind string, ok bool) {
	path := im.Path(name)
	if path == "" {
		return nil, "", false
	}
	data, err := os.ReadFile(path) //nolint:gosec // only a name Path knows
	if err != nil {
		return nil, "", false
	}
	if strings.HasSuffix(name, "png") {
		return data, "image/png", true
	}
	return data, "image/jpeg", true
}

// Path is the full path of a picture of this window, "" for any other name.
func (im *Images) Path(name string) string {
	if !pastedName.MatchString(name) && !copyName.MatchString(name) {
		return ""
	}
	path := filepath.Join(im.dir, name)
	if info, err := os.Stat(path); err != nil || !info.Mode().IsRegular() {
		return ""
	}
	return path
}

// Save writes a pasted picture and gives its path.
func (im *Images) Save(data []byte) (string, error) {
	stem := make([]byte, 16)
	_, _ = rand.Read(stem) // never fails
	return im.write(hex.EncodeToString(stem), data)
}

// Tidy deletes the pictures that the texts before a change named and those after it do not.
func (im *Images) Tidy(before, after []string) error {
	left := im.named(after)
	var errs []error
	for name := range im.named(before) {
		if left[name] {
			continue
		}
		if err := os.Remove(filepath.Join(im.dir, name)); err != nil && !errors.Is(err, os.ErrNotExist) {
			errs = append(errs, fmt.Errorf("delete a picture nothing names any more: %w", err))
		}
	}
	return errors.Join(errs...)
}

// Drops tells whether a changed text names fewer pictures than before. Only then the other texts have to be read for
// Tidy.
func (im *Images) Drops(before, after string) bool {
	left := im.named([]string{after})
	_, names := im.Split(before)
	return slices.ContainsFunc(names, func(name string) bool { return !left[name] })
}

// Copies are the names of the pictures a line shows, never nil.
func (im *Images) Copies(line int64) []string {
	im.mu.Lock()
	defer im.mu.Unlock()
	return append([]string{}, im.copies[line]...)
}

// Keep copies the pictures a line names, since a session soon overwrites or deletes its own. project is "" for what was
// said in no task. A picture that cannot be copied is left out.
func (im *Images) Keep(line store.Entry, project string) {
	im.mu.Lock()
	defer im.mu.Unlock()
	if len(im.copies[line.ID]) > 0 {
		return
	}
	folders := im.temps
	if filepath.IsAbs(project) && filepath.IsAbs(im.home) && !under(im.home, filepath.Clean(project)) {
		folders = append(slices.Clone(folders), strings.TrimSuffix(project, "/")+"/")
	}
	tried := []string{}
	for _, path := range pathsIn(line.Text) {
		path = filepath.Clean(path)
		allowed := slices.ContainsFunc(folders, func(folder string) bool { return strings.HasPrefix(path, folder) })
		if !allowed || slices.Contains(tried, path) {
			continue
		}
		if tried = append(tried, path); len(tried) > copiesMax {
			return
		}
		names := im.copies[line.ID]
		data, err := readPicture(path, line.Created)
		if err != nil {
			continue
		}
		to, err := im.write(fmt.Sprintf("%d-%d", line.ID, len(names)), data)
		if err != nil {
			continue
		}
		im.copies[line.ID] = append(names, filepath.Base(to))
	}
}

// readPicture reads a file as it was when a line named it. One changed later is not what the line showed.
func readPicture(path string, named float64) ([]byte, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, fmt.Errorf("look at a picture: %w", err)
	}
	if !info.Mode().IsRegular() || info.Size() > sizeMax || float64(info.ModTime().UnixNano())/1e9 > named {
		return nil, errors.New("not the picture that was named")
	}
	data, err := os.ReadFile(path) //nolint:gosec // only in the folders Keep allows
	if err != nil {
		return nil, fmt.Errorf("read a picture: %w", err)
	}
	return data, nil
}

func (im *Images) write(stem string, data []byte) (string, error) {
	var kind string
	switch {
	case bytes.HasPrefix(data, []byte("\x89PNG\r\n\x1a\n")):
		kind = "png"
	case bytes.HasPrefix(data, []byte("\xff\xd8\xff")):
		kind = "jpg"
	default:
		return "", errKind
	}
	if err := os.MkdirAll(im.dir, 0o700); err != nil {
		return "", fmt.Errorf("make the folder for pictures: %w", err)
	}
	path, part := filepath.Join(im.dir, stem+"."+kind), filepath.Join(im.dir, stem+".part")
	// a file cut off by a full disk or the end of the server would count as a whole copy after a restart
	err := os.WriteFile(part, data, 0o600)
	if err == nil {
		err = os.Rename(part, path)
	}
	if err != nil {
		return "", errors.Join(fmt.Errorf("save a picture: %w", err), os.Remove(part))
	}
	return path, nil
}

func (im *Images) named(texts []string) map[string]bool {
	res := map[string]bool{}
	for _, text := range texts {
		_, names := im.Split(text)
		for _, name := range names {
			res[name] = true
		}
	}
	return res
}

func under(path, folder string) bool {
	folder = strings.TrimSuffix(folder, "/")
	return path == folder || strings.HasPrefix(path, folder+"/")
}
