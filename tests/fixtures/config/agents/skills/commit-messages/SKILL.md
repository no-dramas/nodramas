---
name: commit-messages
description: Write a conventional-commit message for the staged diff.
---

# Commit messages

A named skill, so the suite has something concrete to assert about: it proves
`~/.claude/skills` resolves through the symlink to `~/.agents/skills`, and that
pruning removes a skill this repo drops without touching the ones it keeps.

Read the staged diff, then write a single `type: subject` line — `feat`, `fix`,
`docs`, `test`, `refactor` or `chore` — saying why the change was made, not what
the diff already shows.
