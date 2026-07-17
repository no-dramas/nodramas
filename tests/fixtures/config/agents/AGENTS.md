# AGENTS.md

The shared, harness-agnostic agent config for this fixture machine.

This is the real file. It lands at `~/.agents/AGENTS.md`, and `~/.claude/CLAUDE.md`
is a symlink to it — which is how one file serves every harness without anyone
keeping two copies in sync. Both sides of that link resolve inside `$HOME`, so it
survives either repo being moved or deleted.

## Conventions

- Conventional commits (`feat:`, `fix:`, `refactor:`, `chore:`).
- Comments explain *why*, never *what*.
