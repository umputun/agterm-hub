# GitHub and GitLab

The hub can list what needs you there, and start a task from an item with one press. It writes nothing to either of
them. What a task posts there, its agent does, by your rules. A list of what people want from you in chat can stand beside
them, see [Messages](messages.md).

## Set it up

1. Log in with the program of the forge: `gh auth login`, or `glab auth login --hostname git.example.com`. The hub has
   no login and no token of its own.
2. For a GitLab of your own, add its host in the settings, under “GitHub and GitLab”.
3. Open a session in agterm in a git checkout from there. The button of the list shows in the bar within two minutes.
   With repos in `github-repos` a window with no session from GitHub or GitLab has the one of GitHub too.
4. Open the list. No list is read before that. From then on the hub looks every 10 minutes, and at once when you press
   the time of the last check.

GitHub takes only so many queries of an account in an hour, those of all programs counted together. When they are used up,
the list stays as it was and says over its items until when GitHub takes no more. The next check after that reads what is
missing.

`agterm-hub doctor` says which list is missing and why.

## What is on the list

| | GitHub | GitLab |
|---|---|---|
| Items | open PRs, issues and discussions | open issues assigned to you |
| Where | the repos in the setting `github-repos`, or those of the open sessions when it is empty | all projects of each host in `gitlab-hosts` that a session is at |

For Gitea and Forgejo there is no list. With the host in `gitea-hosts` the page shows the titles of the items your tasks
are named by.

## Who decides what needs you

A judge reads the thread of each item that changed and puts it under Needs you or under Waiting, with the reason. An
item that did not change is not judged again. When somebody else wrote last on an open issue or PR and nobody has the
next step, it is under Needs you, to decide whether to close it. A discussion like that is not listed. jev has to be
sure of it from the whole thread, or the discussion is under Needs you too. These are the judges:

| Judge | What it reads, and where that goes |
|---|---|
| `claude`, `codex`, `agy` | the thread, on your own subscription, with no tools. Only `agy` can still search the web |
| `local` | the thread, which goes to a model on a server of yours, see below |
| `jev` | the thread, which goes to typesafe.ai. It needs a key in a file of its own |
| `rules` | only who wrote last. Nothing leaves this Mac |

There is one setting for public repos at GitHub, one for private ones and one for GitLab. With jev for the public repos
the two others stay with Claude until you choose something else there.

**A model of your own.** With `local` the threads stay on your computers. It takes any server with the API of OpenAI that
can answer by a JSON schema, such as oMLX, LM Studio or llama.cpp:

```ini
local-url = http://127.0.0.1:8000/v1
judge-models = claude=haiku, local=NAME-OF-THE-MODEL
judge-gitlab = local
```

While the server is down, fails or takes too long, what is new stays without a judgment and the next check tries again.
With `local-fallback = claude` Claude judges it instead, so then the thread does leave your computers. The requests switch
off the thinking of the model with `chat_template_kwargs`, which a strict server can refuse. Small models judge worse: try
yours on a few items first.

`agterm-hub judge LINK` tries your judge on one item, see [texts](texts.md), and changes nothing.

## Start a task from an item

Review starts a task that looks into the item, at GitLab one that works on the issue. Words typed beside an open item
start one that does what they say, with the link of the item. The item needs a checkout on this Mac: that of an open session, or one in `checkout-folders`.

What Review sends is yours to change, for example to a review skill of your own: “Review at GitHub” and “Review at
GitLab” in the settings, `review-item.md` and `work-item.md` in the [texts](texts.md).

## At work

An item leaves Needs you or Waiting for At work while a task works on it. These tasks do:

- one started from the item
- one with the number of the item in its title and the link in a text of yours
- one with the number in its title that a script added with `agterm-hub add --from`
- one whose session wrote to it, which the hub knows of PRs at GitHub

A task that only names the item, such as a question about PR 5, leaves it where it is. The hub knows a task started with
Review by the link too, so keep `{{.Link}}` in a text of your own.

## Hide

Hide takes an item off the list until it changes. This is kept in the hub and not at the forge. Another tool can share
it for GitHub, see `hidden-folder` in the [settings](settings.md).
