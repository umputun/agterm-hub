// Package sessions opens, changes and closes sessions of agterm for the hub.
//
// Sessions makes those of the tasks. Open starts the agents of a task in a companion of its project, out of sight, with
// the panes that the settings ask for, and Reopen tells how a conversation can go on later. It also finds the projects
// that a task can start in, and reads the weekly limits of the accounts.
//
// Center is the session of the hub itself: the supervisor, and the page that lies over it. It opens the page, brings it
// back after a restart of agterm or from another device, and shows files and links over it.
//
// # Why it exists
//
// To open a session takes many steps in agterm, each of which can fail and leave half of it behind. Here they are done
// as one, and a companion that did not start is closed again.
//
// # What it leaves to others
//
// Which command starts an agent, and when it is ready, is known to the agent. When a task gets a session, and what it
// is told, is up to board/tasks. What is said to a session that runs goes through board/mail.
package sessions
