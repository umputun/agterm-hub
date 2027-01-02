// Package forge finds what needs the user at GitHub, GitLab and Gitea.
//
// Of GitHub and GitLab it makes the two lists on the page: PRs, issues and discussions that wait for the user. What is
// certain, such as a request for a review, it sorts by rules. For the rest it asks a judge, which is an agent or a
// service that the settings name. Of all three it knows the titles of the items that tasks are named by.
//
// # How it is used
//
// There is one Manager for all windows, which share their lists. A window says with Settle which projects it has open.
// Tick starts what is due in the background, and State gives the lists as they are, so nobody waits for the network.
// What was read is kept in a database of its own beside the record, with every judgment, and an item is judged again
// only when it changed.
//
// Hosts tells which item a link or a title names, and Address the repo of a folder, also without a Manager. Try judges
// one item for a user who works on the prompt.
//
// # Limits
//
// Strangers wrote most of what it reads. That is for the page alone: no title, reason or thread may get into a prompt
// of a session, a mail or the title of a task.
//
// # What it leaves to others
//
// It reaches the forges with their programs gh, glab and tea, and is given what runs them. Which agent is the judge is
// decided in app/hub. The numbers of a month are counted by activity.
package forge
