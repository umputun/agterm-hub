package claude

import (
	"regexp"
	"strings"

	"github.com/umputun/agterm-hub/app/agents"
)

const (
	workingPrompt = "A question dialog is one call of the AskUserQuestion tool."

	supervisingPrompt = `## In Claude Code

- Each command of the hub is a Bash call of its own
- A skill that you run yourself, for a question that only looks something up, runs with the Skill tool
- Start the subagent of a chat with the Agent tool, ` + "`subagent_type`" + ` chat, in the background, and record the agentId that its start gives
- SendMessage to that id sends it more, also while it still works on an earlier text`

	chattingPrompt = "Each command of the hub is a Bash call of its own, and a skill runs with the Skill tool."

	skillPrompt = "That is a call of the Skill tool."

	// chatHead is what makes a text the definition of a subagent
	chatHead = `---
name: chat
description: Answers the questions of one chat, for the supervisor of agterm-hub alone
tools: Bash, Read, Grep, Glob, Skill, WebSearch, WebFetch
effort: low
---

`
)

// skill is a /name between other words, as in "fix it /review", but no path such as /home/user: a slash after the name makes
// it one. Claude Code runs a skill by itself only when it is typed into its own box.
var skill = regexp.MustCompile(`(?:^|[\s\v\p{Z}\x{85}])/[a-z][\p{L}\p{N}_:.-]*(?:[^\p{L}\p{N}_:./-]|$)`)

// AddPrompt names the tools of Claude Code for a role.
func (a *Agent) AddPrompt(role agents.Role) string {
	switch role {
	case agents.Supervising:
		return supervisingPrompt
	case agents.Chatting:
		return chattingPrompt
	case agents.Working:
		return workingPrompt
	}
	return ""
}

// SkillUse finds a /name.
func (a *Agent) SkillUse(text string) (how string, calls bool) {
	return skillPrompt, skill.MatchString(text)
}

// definition is the file of the subagent for the chats. A text of the user that has a head of its own keeps that.
func (a *Agent) definition(chats string) string {
	if first, _, _ := strings.Cut(chats, "\n"); strings.TrimSpace(first) == "---" {
		return chats
	}
	return chatHead + chats
}
