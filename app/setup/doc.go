// Package setup puts the hub into agterm and the agents, takes it out again, and says what is missing.
//
// It looks after the key that opens the page, the hook that brings the page back after a start of agterm, the skills
// that tell agents about the hub, and what each agent of the settings needs, such as the plugin of Claude Code.
//
// # How it is used
//
// Inspect looks at everything and gives the checks and a plan: a list of Changes, each with the file or command it is
// about. The caller shows that to the user, and Apply carries it out. Doctor gives the checks alone, Renew brings what
// is installed up to date after an update, and Removal and Remove take it out.
//
// A receipt in the state folder notes what was written. By that, setup tells its own files from those of the user, and
// leaves one that the user has edited since. In the files of agterm it adds and takes out its own lines alone. A plan
// can name files that are always written, such as those with a version.
//
// An agent that needs something fulfills the interface Agent. It gets a Kit, which has what all of them use: run a
// program, find one, note a file in the receipt.
//
// # What it leaves to others
//
// What an agent needs is known to its package, and which agents there are to app/hub. How a plan is shown is up to the
// command line and the page.
package setup
