---
worth: maybe
where: app/agents/screen/screen.go:Question
added: 2026-12-31
---
# two questions with the same words look alike on the page

A dialog can ask two questions with the same words that differ only in their headers, such as "Deploy?" for `Test` and
for `Production`. The terminal shows the headers. The page does not get them, since `Header` is left out of the JSON, so
the user cannot tell which answer belongs to which.

A fix would send the header and show it when two questions of a dialog have the same words.
