// Package forge finds what needs the user at GitHub and GitLab, and the titles of items there and at Gitea.
//
// Of GitHub and GitLab it makes the two lists on the page: PRs, issues and discussions that wait for the user. What is
// certain, such as a request for a review, it sorts by rules. For the rest it can ask a judge, which is an agent or a
// service that the settings name. The titles are for tasks that are named by an item.
//
// # How it is used
//
// There is one Manager for all windows, so that each forge is read once. Each window gets its own lists from that. A
// window says with Settle which projects it has open. Tick starts what is due in the background, and State gives the
// lists as they are, so nobody waits for the network. What was read is kept in a database of its own beside the record,
// with every judgment, and an item is judged again only when it or the rules of the judge changed.
//
// Hosts tells which item a link or a title names, and Origin the repo of a folder, also without a Manager. Try judges
// one item for a user who works on the prompt.
//
// # Limits
//
// Strangers wrote most of what it reads. That is for the page alone: no title, reason or thread may get into a prompt
// of a session, a mail or the title of a task.
//
// # What it leaves to others
//
// It reaches the forges with their programs gh, glab and tea, and is given what runs them. Only a title at Gitea it can
// read by itself. Which agents can be the judge is known to app/hub. The numbers of a month are counted by activity.
package forge
