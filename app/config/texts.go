package config

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

// Text is a built-in text the user can replace.
type Text struct {
	Name  string `json:"name"`
	Group string `json:"group"`
	About string `json:"about"`
	Title string `json:"title"` // of one that users make their own, "" for the inner workings
	With  string `json:"with"`  // the setting it also stands under
	Own   bool   `json:"own"`   // the user has a file of that name
}

const (
	textsYours      = "Most likely yours to change"
	textsSupervisor = "The supervisor"
	textsWork       = "A session at work"
	textsTyped      = "With a text you type"
	textsBeside     = "Tasks at the same time"
	textsForge      = "A task from GitHub, GitLab or Gitea"
	textsMessage    = "A task from a message"
	textsCard       = "The card of a review and of a long command"
	textsJudge      = "What needs you on GitHub and GitLab"
	textsParts      = "Parts"
)

// texts are in the order of docs/texts.md, with its words.
var texts = []Text{
	{Name: "texts/review-item.md", Group: textsYours, With: "github-repos", Title: "Review at GitHub", About: "what the button Review tells a new task. It can call a skill of yours: `/my-review {{.Link}}`"},
	{Name: "texts/work-item.md", Group: textsYours, With: "gitlab-hosts", Title: "Review at GitLab", About: "what the button Review tells a new task about an issue at GitLab"},
	{Name: "texts/judge-github.md", Group: textsYours, Title: "What needs you at GitHub", About: "how an agent decides which PRs, issues and discussions are listed under “Needs you”"},
	{Name: "texts/judge-gitlab.md", Group: textsYours, Title: "What needs you at GitLab", About: "how it decides that for the issues at GitLab"},
	{Name: "texts/judge-messages.md", Group: textsYours, Title: "What needs you in your chats", About: "how it finds in your chats what people want from you"},
	{Name: "texts/parts/message.md", Group: textsYours, With: "messages-command", Title: "Reply to a message", About: "what a task about a message is told of the reply. It can name a skill that sends it"},
	{Name: "texts/decide.md", Group: textsYours, Title: "Autopilot without a pick", About: "what autopilot answers when the agent recommended nothing"},
	{Name: "texts/autopilot-on.md", Group: textsYours, With: "autopilot-seconds", Title: "Autopilot goes on", About: "what a session is told when its task goes on autopilot, such as `/my-skill`. Empty: nothing"},
	{Name: "texts/autopilot-off.md", Group: textsYours, With: "autopilot-seconds", Title: "Autopilot goes off", About: "what it is told when autopilot ends or you step in, if it got the text above. Empty: nothing"},
	{Name: "texts/supervisor.md", Group: textsSupervisor, About: "the rules of the supervisor, the agent under the page: its commands, what is work and what is a question"},
	{Name: "texts/chat.md", Group: textsSupervisor, About: "the subagent that answers questions in one chat. Claude Code keeps your header if you provide one. Otherwise, it adds the default header"},
	{Name: "texts/report.md", Group: textsWork, About: "a new task: the commands that say where it stands, how to ask, how to finish"},
	{Name: "texts/followed.md", Group: textsWork, About: "a session that was at work already and was added to the page"},
	{Name: "texts/joined.md", Group: textsWork, About: "a session another program opened and added: it is asked for its result alone"},
	{Name: "texts/program.md", Group: textsWork, About: "a new task that a program opened with `ctl new`. Ends with `report.md`"},
	{Name: "texts/continues.md", Group: textsWork, About: "a completed task that goes on in a new session. Ends with `report.md`"},
	{Name: "texts/passed-on.md", Group: textsWork, About: "the same, for a text the supervisor passed on. Ends with `continues.md`"},
	{Name: "texts/resumed.md", Group: textsWork, About: "a paused task that goes on in the same conversation"},
	{Name: "texts/past.md", Group: textsWork, About: "stands before the record of another task that a session looks up"},
	{Name: "texts/read-all.md", Group: textsWork, About: "stands before a record too long to be shown at once"},
	{Name: "texts/answer-first.md", Group: textsTyped, About: "asks for an answer on the page before the work"},
	{Name: "texts/own-task.md", Group: textsTyped, About: "when such a text is a task of its own"},
	{Name: "texts/skill.md", Group: textsTyped, About: "added when the text has a `/name`"},
	{Name: "texts/forwarded.md", Group: textsTyped, About: "what a text is that the supervisor passed on, right after its label"},
	{Name: "texts/neighbor.md", Group: textsBeside, About: "tells two tasks of each other, and how they settle who goes first"},
	{Name: "texts/neighbor-again.md", Group: textsBeside, About: "stands after the first line of `neighbor.md` for each further task in one mail"},
	{Name: "texts/tell.md", Group: textsBeside, About: "brings what the session of one task writes to that of another one"},
	{Name: "texts/handed.md", Group: textsBeside, About: "a new task that the session of another one opened, since you asked for it there. Ends with `report.md`"},
	{Name: "texts/typed-item.md", Group: textsForge, About: "goes with words you typed at an item. Ends with `report.md`"},
	{Name: "texts/work-message.md", Group: textsMessage, About: "what the button Start tells a new task about a message. Has `parts/message.md` in it"},
	{Name: "texts/typed-message.md", Group: textsMessage, About: "goes with words you typed at a message. Has `parts/message.md` in it and ends with `report.md`"},
	{Name: "texts/message-news.md", Group: textsMessage, About: "tells a session at work on a message that others wrote more on it"},
	{Name: "texts/summary-review.md", Group: textsCard, About: "how a model without tools says what a review is about"},
	{Name: "texts/summary-command.md", Group: textsCard, About: "how it says what a command does that waits for your yes"},
	{Name: "texts/judge-jev.yaml", Group: textsJudge, About: "the questions the service jev answers in place of an agent"},
	{Name: "texts/parts/stage.md", Group: textsParts, About: "the command `stage`"},
	{Name: "texts/parts/plan.md", Group: textsParts, About: "the command `plan`"},
	{Name: "texts/parts/left.md", Group: textsParts, About: "what `--left` means"},
	{Name: "texts/parts/moved.md", Group: textsParts, About: "the command `moved`"},
	{Name: "texts/parts/outcome.md", Group: textsParts, About: "when a result is `--good` or `--bad`"},
	{Name: "texts/parts/complete.md", Group: textsParts, About: "what keeps a task open and what does not"},
	{Name: "texts/parts/answer.md", Group: textsParts, About: "when a result is an `--answer`"},
	{Name: "texts/parts/confirm.md", Group: textsParts, About: "how to ask for an approval"},
	{Name: "texts/parts/new-task.md", Group: textsParts, About: "that a later text can be a task of its own"},
	{Name: "texts/parts/other-work.md", Group: textsParts, About: "how to tell such a text, and the command that opens the task"},
	{Name: "texts/parts/commands.md", Group: textsParts, About: "commands in a text are marked as code"},
	{Name: "texts/parts/pictures.md", Group: textsParts, About: "how to show a picture on the page"},
}

// Texts are all texts that can be replaced.
func (c *Config) Texts() []Text {
	res := make([]Text, 0, len(texts))
	for _, t := range texts {
		_, err := os.Stat(filepath.Join(c.dir, filepath.FromSlash(t.Name)))
		// one that cannot be looked at is there, and Text says what is wrong with it
		t.Own = !errors.Is(err, fs.ErrNotExist)
		res = append(res, t)
	}
	return res
}
