---
worth: later
where: app/inbox/forge/judge.go:Asker
added: 2027-01-01
---
# the judge cannot run on a local model

`judge` takes Claude, Codex, Antigravity, jev or plain rules. All but the rules send the thread to a cloud service, so
whoever wants to keep a private repo on the computer has only the rules, or has to put a script of his own in place of
the command of an agent.

**The way to go**: one more judge that asks an OpenAI-compatible server, `/v1/chat/completions` with `response_format`
`json_schema`. It takes the same texts and schemas as the agents (`judge-github.md`, `verdictSchema`, `judge-gitlab.md`,
`ticketSchema`). New settings: the address, and a key file that can be empty. The model goes into `judge-models`, and the
judge can be picked only with an address and a model, since the request has to name one.

**What bounds it**: on an address of this computer “same” can keep private repos with it. Any other address counts as an
outside service, as jev does in `Settings.closed`, and has to be https, or the key and the threads go over the network
in the clear.

**Not the address of jev made a setting**, though oMLX answers `/v1/systemone` as well: that is the API of one vendor,
and the limits in `judge-jev.yaml` are tuned for the scores of one version of jev. In a test with shell commands Qwen4
scored a clear yes much lower, and lower still with four requests at once.

Tried with Qwen4 35B on oMLX, thinking off, on 6 public items that needed a judge. It gave valid JSON for all of them,
in about 1 s each once the model was loaded, and agreed with Haiku on 5. On the sixth it said that a PR with new commits
after the review needs nobody. That is too few to trust it: compare it on more items before it ships. Read those once
and give all judges the saved copy, since each `agterm-hub judge` reads the repos anew and GitHub refuses a burst of them.

What to mind:

- A local server holds one big model at a time. oMLX answers 507 while another model works, and unloads an idle one to
  load that of the judge, so a check every 10 minutes can take the model of a coding session away.
- A model that thinks first took 12 s in place of 1, so the request turns that off. The switch used for Qwen4,
  `chat_template_kwargs`, is not a part of the API that every server has.
- `goesBy` needs the address beside the model, or a verdict of another server is kept.
- The HTTP client in `app/agterm-hub/main.go` stops after 30 s, and loading a big model can take longer.
- It needs places of its own, one or two at once, not the 4 of the agents.
- Strangers wrote what it reads: no tools in the request, and the answer of the server never in the log.

The short texts of `app/summary` could use the same server, as a setting of their own. They have no schema, but only 20 s.
