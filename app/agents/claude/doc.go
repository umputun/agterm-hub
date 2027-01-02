// Package claude is Claude Code as the hub sees it.
//
// Agent fulfills agents.Agent: it builds the commands that start Claude Code on one of the accounts of the settings,
// tells from the screen how far a start has come, reads the logs of its conversations, and brings mail to its sessions.
// Headless asks it one question without a terminal, which judges items and writes the short texts of the cards.
//
// # Why it exists
//
// What the hub knows of Claude Code is here and in the packages under this one, but for the look of its dialogs. So a
// change of it is looked for in few places.
//
// # How it is used
//
// New takes Params. The server gives them a Live, which is what an agent needs to talk to sessions that run now: the
// record, the texts and the file that outlives a restart. A command that only reads the past leaves it out. RunHook is
// the other side: Claude Code runs the hub's program at each hook, and that ends up there.
//
// The work is done by two packages that nobody else can import: internal/hooks has the talk with the running sessions,
// and internal/transcript reads the logs.
//
// # What it leaves to others
//
// What has to be installed for it, and whether that is in order, is in the package plugin. Its dialogs on the screen
// are read by agents/screen.
package claude
