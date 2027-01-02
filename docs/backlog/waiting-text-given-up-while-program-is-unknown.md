---
worth: later
where: app/board/mail/delivery.go:ready
added: 2026-12-31
---
# a waiting text is given up while agterm does not know the program of its pane

After a start of agterm a pane can have its id and its saved log before agterm reports its program. `live` asks for a
known agent, so it is false then. `unheard` is false too, since there is a log. `ready` therefore gives the text up with
"That conversation ended" at once, without the time that a session gets to come back. `left` already treats such a pane
as neither gone nor on another conversation.

The user sees a text come back as not sent although its session is there a moment later. A fix would let `ready` wait
while the program of the pane is not known, as it does for `unheard`, with a test for a text that waits over a start of
agterm.
