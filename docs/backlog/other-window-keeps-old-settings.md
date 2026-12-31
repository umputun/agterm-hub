---
worth: maybe
where: app/web/page/settings.js:TAKEN
added: 2026-12-31
---
# the hub in another window keeps the old value of a setting

The page gets the settings it needs once, as it loads, and later only for those that are changed in the page itself.
The hub in another window, and a change made in the file of the settings, are not told: the buttons of the tasks stay
as they were there, and with `switch-tasks` turned off that page goes on taking ⌃⇥ from agterm. It lasts until the page
loads again.

A fix would send these values with the state that every page asks for, for all entries of `TAKEN` and not for one alone.
