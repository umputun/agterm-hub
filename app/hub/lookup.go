package hub

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/umputun/agterm-hub/app/agents"
	"github.com/umputun/agterm-hub/app/board/history"
	"github.com/umputun/agterm-hub/app/board/live"
	"github.com/umputun/agterm-hub/app/board/rows"
	"github.com/umputun/agterm-hub/app/inbox/forge"
	"github.com/umputun/agterm-hub/app/review"
	"github.com/umputun/agterm-hub/app/store"
	"github.com/umputun/agterm-hub/app/words"
)

// Lookups are the commands that only read the record. They need no server, and work in the sandbox of codex, which
// refuses every socket.
var Lookups = []string{"tasks", "task", "approval"}

var usages = map[string]string{"tasks": "tasks [WORDS]", "task": "task NUMBER", "approval": "approval REVIEW"}

const pendingPause = 200 * time.Millisecond

// taskNumber is a number of a task. 18 digits always fit into an int64.
var taskNumber = regexp.MustCompile(`^\d{1,18}$`)

// Look runs one of the Lookups and gives what it prints.
func Look(ctx context.Context, p Params, by store.Caller, name string, args []string) (string, error) {
	if !slices.Contains(Lookups, name) {
		return "", fmt.Errorf("%s is no lookup", name)
	}
	if len(args) > 0 && strings.HasPrefix(args[0], "-") {
		return "", store.RefusedError("Usage: " + usages[name])
	}
	if _, err := os.Stat(p.path(Record)); errors.Is(err, os.ErrNotExist) {
		if name == "approval" {
			_, _, err = review.Approved(nil, store.Now())
			return "", err //nolint:wrapcheck // for the caller
		}
		return "", errNoHub
	}
	if name == "approval" {
		return approval(ctx, p.path(Record), args)
	}
	st, err := store.OpenReadOnly(ctx, p.path(Record))
	if err != nil {
		return "", err //nolint:wrapcheck // it says what it did
	}
	defer st.Close()
	h, err := st.Hub(ctx, by.Window)
	if errors.Is(err, store.ErrNotFound) {
		return "", errNoHub
	}
	if err != nil {
		return "", err //nolint:wrapcheck // it says what it did
	}
	texts, set := words.New(p.Config, p.Program), p.Config.Settings
	sessions := live.New(live.Params{Hub: h, Agents: agents.NewRegistry(p.coder(nil)), Settings: set, Now: now})
	records := history.Records{
		Window:  h.Window,
		Session: by.Session,
		Store:   st,
		Live:    sessions,
		Words:   texts,
		Now:     now,
		Rows: rows.New(rows.Params{
			Window:   h.Window,
			Store:    st,
			Live:     sessions,
			Forges:   origins{run: p.Run},
			Settings: set,
			Home:     p.Home,
		}),
	}
	if name == "tasks" {
		return records.Tasks(ctx, strings.Join(args, " "))
	}
	if len(args) != 1 || !taskNumber.MatchString(args[0]) {
		return "", store.RefusedError("Usage: " + usages[name])
	}
	id, _ := strconv.ParseInt(args[0], 10, 64)
	return records.Task(ctx, id)
}

// approval is who approved a draft with the submit of the hub, and which revision of it.
func approval(ctx context.Context, path string, args []string) (string, error) {
	if len(args) != 1 {
		return "", store.RefusedError("Usage: " + usages["approval"])
	}
	for {
		var found *store.Approval
		given, err := approvalNow(ctx, path, args[0])
		switch {
		case err == nil:
			found = &given
		case !errors.Is(err, store.ErrNotFound):
			return "", err
		}
		res, pending, err := review.Approved(found, store.Now())
		if err != nil {
			return "", err //nolint:wrapcheck // for the caller
		}
		if !pending {
			data, err := json.Marshal(res)
			return string(data), err
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(pendingPause):
		}
	}
}

// approvalNow opens the record for this look alone, since that of an older server is a copy that gets no later writes.
func approvalNow(ctx context.Context, path, id string) (store.Approval, error) {
	st, err := store.OpenReadOnly(ctx, path)
	if err != nil {
		return store.Approval{}, err //nolint:wrapcheck // it says what it did
	}
	defer st.Close()
	return st.Approval(ctx, id) //nolint:wrapcheck // it says what it did
}

// origins are the addresses of the projects, which is all of the forges that a lookup needs.
type origins struct {
	rows.Forges
	run Runner
}

// Address is host/owner/repo of a project.
func (o origins) Address(ctx context.Context, project string) string {
	return forge.Origin(ctx, o.run, project)
}
