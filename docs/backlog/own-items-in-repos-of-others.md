---
worth: yes
where: app/inbox/forge/github.go:check
added: 2027-01-01
---
# the GitHub list does not show what the user opened in repos of others

The list reads the repos in `github-repos`. When that is empty it reads those of the open sessions, without the ones
where the user can only read or triage. So a PR or an issue he opened in a project of somebody else is not there, and
nothing tells that it got a review or an answer. At GitLab all open issues assigned to him are listed.

Naming such a repo in `github-repos` is no way around it: that brings all its items, each judged as if he had to answer it.

**The way to go**: a search for the open items he wrote, such as `is:open author:@me`, beside the repos that are read.
Only items in repos the list does not read come from it, so none is there twice.

What to mind:

- `judge-github.md` is written for the maintainer. It never drops an own PR and has him finish it, merging included. In a
  repo of others such a PR waits for its maintainer, so the judge has to know which of the two the user is there.
- The code assumes the maintainer too: `orClose` turns a drop into "decide whether to close it" when somebody else wrote
  last, `ruled` puts every PR under Needs you, and `judge-jev.yaml` asks for the maintainer.
- `forget` takes items of repos that are not watched off the list. A report for each of these repos would keep them, but
  then `month` counts the merges, releases and builds of others. So they need a way of their own to stay and to leave.
- Old PRs nobody answers stay open for years in some projects. They belong under Waiting and must not fill Needs you.
- A task needs a checkout to start in. That of a fork has another address as its `origin` than the item, so the hub does
  not find it.
- GitHub counts the queries of all programs of an account together. This is one search for each check, and a thread is
  read only when its item changed.
