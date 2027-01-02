// Package hub is the running server, and puts all other packages together.
//
// One process for each state folder serves all windows and is the only writer of the record there. It starts with the
// key in agterm or with a start of agterm, takes over from a server of an older version, and ends some time after its
// last window did.
//
// # How it is used
//
// Run is the server. It opens the record, makes the agents, the forges, the sessions and all else that the windows
// share, and then a board.Window for each window that has a hub. Hooks and commands reach it through the socket of ctl,
// the pages through a port of 127.0.0.1, each with a token of its own.
//
// The other functions are for the program in a terminal: Look reads the record without a server, Reach finds a server
// or starts one, Stop ends it, Judge tries the judge of a forge on one item.
//
// # Why it exists
//
// It is the one package that knows which type stands behind which interface: which agents there are, who judges the
// items, who writes the short texts. The others name what they need in interfaces of their own, or take an earlier
// package as it is.
//
// It also has what concerns several windows or the server as a whole: which window a command is for, who of two servers
// stays, setup and updates as the page shows them, and the commands of ctl.
//
// # What it leaves to others
//
// What happens to a task is decided by board, and what the page asks for is read by web.
package hub
