# CLAUDE.md

agterm-hub is a session in agterm where the user gives work to coding agents and follows it. Each task runs in a
terminal session of its own, and the page shows what each one does, asks and has done. macOS, one user, local.

This file only points to the rules. Keep it short.

- `.claude/rules/layout.md`: the packages, who owns which state, what may import what. Read it before adding a file.
- `.claude/rules/go.md`: how the Go code and its tests are written.
- `.claude/rules/page.md`: which shortcuts the page may use. Read it before adding one.
- `.claude/rules/public.md`: what may never be in this repo. It is public.
- `docs/`: how the parts work, one file for each part.

## Commands

```bash
make test    # unit tests with the race detector
make lint    # golangci-lint
make e2e     # the page in WebKit against a stand-in for agterm, see e2e/README.md
make build   # .bin/agterm-hub
```
