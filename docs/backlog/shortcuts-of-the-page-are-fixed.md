---
worth: yes
where: app/web/page/agterm-hub.html:agterms
added: 2027-01-01
---
# the shortcuts of the page cannot be changed

Every key of the page is built in. The page stays off the defaults of agterm, see `.claude/rules/page.md`, but a user who
gave one of its keys, such as ⌃N, to something else in `keymap.conf` loses it on the page, since agterm takes its
shortcuts before a page sees them.

Wanted:

- A setting for each built-in shortcut of the page, with the key of today as its default. The hints on the page show the
  key that is set.
- A notice when a key of the page is taken in the user's agterm. It names the key, what has it there, and the option to
  turn on, or another key to set.
- That option opens the page with `--page-keys-first` of agterm, so the page gets all of its keys first. Off by default.

`keymap.taker` in `app/setup/keys.go` already says what has a key, from `agtermctl keymap list --json`. Setup uses it for
the one key that opens the hub.

Open: when to look for a conflict, since `keymap.conf` can change while the hub runs, and where the notice stands.
