---
worth: maybe
where: app/agents/claude/plugin/check.go:hooks
added: 2026-12-30
---
# a policy that allows only managed hooks goes unnoticed

A company can set `allowManagedHooksOnly` in the managed settings of Claude Code. Then the hooks of the plugin do not
run: the hub gets no reports from its sessions, and a text for one is refused with "Its Claude is still starting".
Nothing names the cause. Setup and `agterm-hub doctor` check only `disableAllHooks`, and only in the `settings.json` of
a config folder.

The managed settings are a file of their own on macOS, and a server of the company can send them too, so a check of the
file alone would not find every case.
