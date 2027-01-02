package hooks

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// known is what outlives the server.
type known struct {
	Panes []*pane `json:"panes"`
}

func (b *Broker) load() {
	data, err := os.ReadFile(b.Path)
	if errors.Is(err, fs.ErrNotExist) {
		return
	}
	var k known
	if err == nil {
		err = json.Unmarshal(data, &k)
	}
	if err != nil {
		warn("read what was known of the sessions", err)
		return
	}
	b.written = data
	k.Panes = slices.DeleteFunc(k.Panes, func(p *pane) bool { return p == nil || p.ID == "" })
	slices.SortFunc(k.Panes, func(x, y *pane) int { return cmp.Compare(y.known(), x.known()) })
	for _, p := range k.Panes {
		if len(b.panes) < panesMax && b.of(p.Conversation) == nil {
			p.hands, p.seen = make(chan struct{}, 1), p.known()
			b.panes[p.ID] = p
		}
	}
}

// save writes the file when anything in it changed. A failure costs only what the next events tell again.
func (b *Broker) save() {
	b.saving.Lock()
	defer b.saving.Unlock()
	b.mu.Lock()
	k := known{Panes: make([]*pane, 0, len(b.panes))}
	for _, p := range b.panes {
		k.Panes = append(k.Panes, p)
	}
	slices.SortFunc(k.Panes, func(x, y *pane) int { return strings.Compare(x.ID, y.ID) })
	data, err := json.Marshal(k)
	b.mu.Unlock()
	if err == nil && !bytes.Equal(data, b.written) {
		err = write(b.Path, data)
	}
	if err != nil {
		warn("keep what is known of the sessions", err)
		return
	}
	b.written = data
}

// write replaces a file in one step. Only the owner may read it, since a command can hold a secret.
func write(path string, data []byte) (err error) {
	if err = os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("make the folder: %w", err)
	}
	f, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".") // with mode 0600
	if err != nil {
		return fmt.Errorf("create the file: %w", err)
	}
	_, err = f.Write(data)
	if err = errors.Join(err, f.Close()); err == nil {
		err = os.Rename(f.Name(), path)
	}
	if err != nil {
		return errors.Join(fmt.Errorf("write the file: %w", err), os.Remove(f.Name()))
	}
	return nil
}
