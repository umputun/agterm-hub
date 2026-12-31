//go:build e2e

package e2e

import (
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/store"
)

// account is what the command of the settings prints of one. Hours are those to the reset and since it was read.
type account struct {
	name       string
	used       float64 // below 0 for one nobody knows
	left, read float64 // 0 hours left is one without a reset
}

// accounts is a hub whose command for the limits prints these.
func accounts(t *testing.T, settings map[string]string, all ...account) *hub {
	t.Helper()
	file := filepath.Join(t.TempDir(), "limits.json")
	set := map[string]string{"limits-command": "cat '" + file + "'"}
	maps.Copy(set, settings)
	h := newHub(t, setup{settings: set})
	// the hub can have waited for its turn, and the times are from now on
	rows := []map[string]any{}
	for _, one := range all {
		row := map[string]any{"name": one.name}
		if one.used >= 0 {
			row["used"], row["read"] = one.used, store.Now()-one.read*3600
		}
		if one.left != 0 {
			row["resets"] = store.Now() + one.left*3600
		}
		rows = append(rows, row)
	}
	require.NoError(t, os.WriteFile(file, []byte(asJSON(map[string]any{"accounts": rows})), 0o600))
	return h
}

func TestLimits_OpenAndCloseAndLeaveTheRestOfThePageAsItWas(t *testing.T) {
	const path = "/api/limits"
	h := accounts(t, nil, account{"claude", 18, 128, 0})
	h.work("S1", "one", "app")
	var reads atomic.Int32
	h.front.stand(path, func(w http.ResponseWriter, r *http.Request) { reads.Add(1); h.front.pass.ServeHTTP(w, r) })
	p := h.open(look{width: 1300})
	p.openTask("one")
	p.quiet()
	assert.Zero(t, reads.Load())
	button, key := func() { p.click("#to-limits") }, func() { p.press("Control+g") }
	for n, way := range []struct {
		name         string
		opens, leave func()
	}{{"button", button, button}, {"key", key, key}, {"Escape", button, func() { p.press("Escape") }}, {"outside", button, func() { p.click("#name") }}} {
		way.opens()
		p.until(limitsOpen + " && document.querySelector('.limit') !== null")
		p.untilHere("the limits are read", func() bool { return int(reads.Load()) > n })
		way.leave()
		p.until("!" + limitsOpen)
		assert.Equal(t, "box", p.str(focused), way.name)
		assert.Equal(t, "one", p.title(), way.name)
	}
	assert.EqualValues(t, 4, reads.Load())
	h.front.stand(path, answer(http.StatusConflict, map[string]string{"error": "The limits cannot be read: gone"}))
	button()
	p.until("document.getElementById('limits').textContent.includes('cannot be read: gone')")
}
