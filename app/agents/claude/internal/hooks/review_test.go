package hooks

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/agterm-hub/app/store"
)

const review = "agtermctl review open plan.md --title 'The plan'"

// works gives the conversation C1 a task on the page.
func (e *env) works() {
	e.t.Helper()
	_, _, err := e.record.Join(e.t.Context(), store.Joining{About: "fix the lexer", Task: store.Task{Window: "W1", Session: "S1", Pane: "P1",
		Conversation: "C1", Project: "/p/app", Title: "fix the lexer"}})
	require.NoError(e.t, err)
}

var caller = store.Caller{Window: "W1", Session: "S1", Pane: "P1", Conversation: "C1"}

func (e *env) need(question string) int64 {
	e.t.Helper()
	t, err := e.record.Report(e.t.Context(), caller, store.Report{Kind: store.KindNeed, Text: question, Context: "[]"})
	require.NoError(e.t, err)
	return t.Need
}

// denied is why a hook process denied a command, "" when it let that pass.
func (e *env) denied(command string, more fields) string {
	e.t.Helper()
	p := e.process(bash(Tool, 0, command, more)).begin(e.t.Context())
	assert.Zero(e.t, p.ends(e.t))
	assert.Empty(e.t, p.err.String())
	if p.out.Len() == 0 {
		return ""
	}
	var out struct {
		Specific struct{ HookEventName, PermissionDecision, PermissionDecisionReason string } `json:"hookSpecificOutput"`
	}
	require.NoError(e.t, json.Unmarshal(p.out.Bytes(), &out))
	assert.Equal(e.t, []string{"PreToolUse", "deny"}, []string{out.Specific.HookEventName, out.Specific.PermissionDecision})
	return out.Specific.PermissionDecisionReason
}

func TestClient_AReviewBesideAnOpenQuestionIsStoppedOnce(t *testing.T) {
	e := newEnv(t)
	e.works()
	assert.Empty(t, e.denied(review, nil), "nothing is asked")
	first := e.need("Merge it?")
	assert.Empty(t, e.denied("agtermctl review show R1", nil))
	assert.Empty(t, e.denied(review, fields{"agent_id": "a1"}))
	why := e.denied(review, nil)
	assert.Contains(t, why, "Question 2 still waits for the user:\n> Merge it?")
	assert.Contains(t, why, program+" answered 2")
	assert.Empty(t, e.denied(review, nil), "the session has decided")
	e.restart()
	assert.Empty(t, e.denied(review, nil))

	require.NoError(t, e.record.AnsweredHere(t.Context(), caller, first))
	assert.Empty(t, e.denied(review, nil))
	e.need("Release it?")
	assert.Contains(t, e.denied(review, nil), "> Release it?")
}

func TestClient_AReviewOpensWhereNobodyCanTellOfAQuestion(t *testing.T) {
	e := newEnv(t)
	e.works()
	e.need("Merge it?")
	tests := []struct {
		name   string
		change func(p *process)
	}{
		{"another conversation", func(p *process) { p.in = strings.ReplaceAll(p.in, `"C1"`, `"C2"`) }},
		{"a window without a hub", func(p *process) { p.Window = "W2" }},
		{"the pane beside it", func(p *process) { p.PaneID, p.Slot = "P2", "right" }},
		{"no server", func(p *process) { p.socket += "-gone" }},
		{"no record", func(*process) { require.NoError(t, e.record.Close()) }},
	}
	for _, tt := range tests {
		p := e.process(bash(Tool, 0, review, nil))
		tt.change(p)
		assert.Zero(t, p.begin(t.Context()).ends(t), tt.name)
		assert.Empty(t, p.out.String()+p.err.String(), tt.name)
	}
}

func TestOpensReview(t *testing.T) {
	tests := []struct {
		name, command string
		want          bool
	}{
		{"a file", review, true},
		{"by its path", "/opt/bin/agtermctl review open a.md", true},
		{"a diff, waited for", "agtermctl review open --diff HEAD~1 --wait", true},
		{"with an option first", `agtermctl --socket "$AGTERM_SOCKET" --json review open a.md`, true},
		{"over two lines", "agtermctl review \\\n  open a.md", true},
		{"after another command", "cd /p/app && agtermctl review open a.md", true},
		{"on a later line", "date # it's late\nagtermctl review open a.md", true},
		{"with a variable set", "A='b c' B=$(date) agtermctl review open a.md", true},
		{"kept in a variable", `id="$(agtermctl review open a.md --json | jq -r .id)"`, true},
		{"in backticks", "id=`agtermctl review open a.md`", true},
		{"in a subshell", "(cd docs; agtermctl review open a.md) > out 2>&1", true},
		{"in a condition", "if ! agtermctl review open a.md; then date; fi", true},
		{"after a here document", "cat > a.md <<'EOF'\nit's\nEOF\nagtermctl review open a.md", true},
		{"after an indented one", "cat <<-EOF > a.md\n\tx\n\tEOF\nagtermctl review open a.md", true},
		{"after a here string", "cat <<< 'x' > a.md\nagtermctl review open a.md", true},

		{"nothing", "", false},
		{"another command of it", "agtermctl review result R1", false},
		{"its words in another place", "agtermctl notify 'x' review open", false},
		{"help", "agtermctl review open --help", false},
		{"short help", "agtermctl review open -h", false},
		{"no command", "agtermctl review", false},
		{"another program", "echo agtermctl review open a.md", false},
		{"a longer name", "my-agtermctl review open a.md", false},
		{"in a message", `git commit -m "run agtermctl review open; agtermctl review open"`, false},
		{"in single quotes", "git commit -m 'x\nagtermctl review open a.md\n$(agtermctl review open a.md)'", false},
		{"escaped in double quotes", `echo "\$(agtermctl review open a.md) \"; agtermctl review open"`, false},
		{"in a comment", "date # agtermctl review open a.md", false},
		{"searched for", "grep -rn 'agtermctl review open' . | head", false},
	}
	for _, tt := range tests {
		assert.Equal(t, tt.want, opensReview(tt.command), tt.name)
	}
}
