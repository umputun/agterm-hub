package forge

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode"

	log "github.com/go-pkgz/lgr"
)

// upload is a file put into a text at GitLab, /uploads/0123...cdef/shot.png: its id of 32 hex digits and its name.
var upload = regexp.MustCompile(`/uploads/([0-9a-f]{32})/([^)\s"'<>]+)`)

// escapes is an escape of an address such as %2F, or a % that starts none.
var escapes = regexp.MustCompile(`%[0-9a-fA-F]{2}|%`)

// pictureTypes are the kinds of pictures that are kept, by the ending of the name.
var pictureTypes = map[string]string{".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".gif": "image/gif", ".webp": "image/webp"}

// uploads are copies of the pictures in the issues at GitLab, which needs the user's login to show them.
type uploads struct {
	dir string
}

// uploadName is the file name of a picture as the text of an issue has it, "" for one that is unsafe or no picture. It
// becomes a path, so it is decoded before it is checked, or an encoded ..%2F would pass.
func uploadName(raw string) string {
	// a % that starts no escape stands for itself, as in 100%.png
	name, err := url.PathUnescape(escapes.ReplaceAllStringFunc(raw, func(one string) string {
		if one == "%" {
			return "%25"
		}
		return one
	}))
	if err != nil || strings.HasPrefix(name, ".") || strings.ContainsAny(name, "/\\\x00") || strings.Contains(name, "..") {
		return ""
	}
	if pictureTypes[strings.ToLower(filepath.Ext(name))] == "" || strings.ContainsFunc(name, unicode.IsControl) {
		return ""
	}
	return name
}

// fetch downloads the pictures in the texts and maps the address of each to its path under the folder. One that failed
// is left out, and the next check tries it again. read takes a path of the API.
func (u uploads) fetch(ctx context.Context, texts []string, host string, project int, read func(ctx context.Context, path string) ([]byte, error)) map[string]string {
	res := map[string]string{}
	links := make([][]string, 0, len(texts))
	for _, text := range texts {
		links = append(links, upload.FindAllStringSubmatch(text, -1)...)
	}
	if len(links) == 0 {
		return res
	}
	root, err := u.open()
	if err != nil {
		log.Printf("[WARN] no pictures of the issues: %v", err)
		return res
	}
	defer root.Close()
	for _, link := range links {
		secret, name := link[1], uploadName(link[2])
		address := "/uploads/" + secret + "/" + name
		if name == "" || res[address] != "" {
			continue
		}
		at := path.Join(host, strconv.Itoa(project), secret, name)
		if _, err = root.Stat(at); errors.Is(err, fs.ErrNotExist) {
			var data []byte
			if data, err = read(ctx, fmt.Sprintf("projects/%d/uploads/%s/%s", project, secret, url.PathEscape(name))); err == nil {
				err = publish(root, at, data)
			}
		}
		if err == nil {
			res[address] = at
		}
	}
	return res
}

func (u uploads) open() (*os.Root, error) {
	if err := os.MkdirAll(u.dir, 0o700); err != nil {
		return nil, fmt.Errorf("make the folder of the pictures: %w", err)
	}
	// nothing in it can lead out of it, a link neither
	root, err := os.OpenRoot(u.dir)
	if err != nil {
		return nil, fmt.Errorf("open the folder of the pictures: %w", err)
	}
	return root, nil
}

// publish writes a file through a temporary one, so that nobody reads a part of it.
func publish(root *os.Root, at string, data []byte) error {
	if err := root.MkdirAll(path.Dir(at), 0o700); err != nil {
		return fmt.Errorf("make the folder of a picture: %w", err)
	}
	// not named by the picture, whose name can be as long as a file name gets
	part := path.Join(path.Dir(at), ".part-"+rand.Text())
	if err := root.WriteFile(part, data, 0o600); err != nil {
		return fmt.Errorf("write a picture: %w", errors.Join(err, root.Remove(part)))
	}
	if err := root.Rename(part, at); err != nil {
		return fmt.Errorf("write a picture: %w", errors.Join(err, root.Remove(part)))
	}
	return nil
}

// read is a kept picture and its type.
func (u uploads) read(at string) (data []byte, kind string, err error) {
	kind = pictureTypes[strings.ToLower(path.Ext(at))]
	if at == "" || kind == "" {
		return nil, "", errors.New("it is no picture")
	}
	root, err := u.open()
	if err != nil {
		return nil, "", err
	}
	defer root.Close()
	if data, err = root.ReadFile(at); err != nil {
		return nil, "", fmt.Errorf("read a picture: %w", err)
	}
	return data, kind, nil
}
