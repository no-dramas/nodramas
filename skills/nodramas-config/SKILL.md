---
name: nodramas-config
description: Save this computer's setup to its nodramas config repo. Compares installed packages, apps, dotfiles and agent settings with the repo, lets the user pick what to keep, and opens a pull request. Sets up the config repo first if there is none. Use when the user says "update my nodramas config", "compare my Mac with my config", "save my setup" or "add X to my setup", and before wiping a computer.
---

# Update a nodramas config

nodramas sets up a computer from two repos: the engine (public code, usually
`~/nodramas`) and the user's config repo (usually `~/nodramas-config`).
`make install` copies the config repo onto the computer and overwrites what is
there, so an edit made directly in `~` is lost unless it is saved first. This
skill saves it.

Don't run `make install` as part of this, and don't edit or switch branches in
the user's config checkout. All the work happens in the worktree from step 1.

## 0. Make sure there is a repo to save to

The config folder is `$NODRAMAS_CONFIG` if set, else `~/nodramas/config` if that
exists, else `~/nodramas-config`. Check it with
`git -C <config> log -1` and `git -C <config> remote -v`.

- **No folder**: `make -C ~/nodramas scaffold DIR=~/nodramas-config` writes a first
  draft from this computer and makes it a git repo. Show the user what `config.yml`
  and `packages.yml` list, then `make -C ~/nodramas pull` copies the files in.
- **Not a git repo**: `git -C <config> init -b main`. This only adds history, so
  there is no need to ask.
- **No commits**: check it for secrets (see below), run
  `make -C ~/nodramas lint-config CONFIG=<config>`, show the user the list of files,
  and commit them once they agree.
- **No remote**: carry on. It works without one; step 5 offers a private repo.

## 1. Compare

```bash
make -C ~/nodramas compare
```

If the engine isn't at `~/nodramas`, find it or ask. If `make` has no `compare`
target, the engine is out of date: `git -C ~/nodramas pull --ff-only`. Add
`CONFIG=<path>` only if the user names a different config repo.

It prints names only, and the path of a temporary worktree of the config repo's
default branch that already has this computer's files copied in. Read that repo's
`AGENTS.md` or `README.md` before going on: it says what the user has decided not
to save, and those rules win over this file.

If the user only asked to add one thing, still run the comparison, make that one
change, and mention what else is unsaved in one line.

## 2. Work out what is worth saving

Look at each edited or new file with `git -C <worktree> diff -- <file>`.

- **Edited from an older version**: the plain diff would also undo newer changes.
  See the real edit with `git -C <worktree> diff <version> -- <file>`, and apply
  only that to the repo's current file.
- **Older here than in the repo**: nothing to save. Never commit these.
- **Written by an app, not the user** (window sizes, timestamps, caches, a file or
  hook that a tool installs and updates itself): recommend leaving it out.
- **Packages**: `brew info <name>` says what one is. An app that Homebrew didn't
  install may have a cask: `brew search --cask <name>`. If it is also in the
  casks list, or came with macOS, drop it.
- **In packages.yml but not installed**: either removed on purpose or never
  installed. Ask. A formula that was renamed can show up here too.
- **Not in config.yml**: most of `~/.config` is not worth saving. Suggest only what
  the user wrote by hand or would miss on a new computer.
- **Not on the default branch yet**: the user's own unfinished work. Tell them,
  and leave it alone.

The comparison can't see macOS System Settings, or files deleted from this
computer. Say so if the user asks for a full backup.

### Secrets

Never put a password, token, key or private hostname in the repo, a commit
message or the chat, and don't open `~/.zsh_keys`, `~/.zshrc.local` or similar
files. If a changed file contains a secret, tell the user the file and the
setting's name, not its value, and keep that line out. If the rest of the file is
worth saving, have the config read the value from an environment variable.

Never save a file on the user's secrets list (`secrets.txt` in the config repo, and
the ones the comparison says it left out), or anything in a folder on it, even if
they ask to save "everything" and even if it looks harmless. If they want one saved,
it goes in the encrypted backup. Pull, install and `lint-config` refuse a config repo
that holds one. If you find one there, tell the user its name, and that the key or
token has to be replaced if it was ever committed. Don't rewrite git history unless
they ask.

Secrets have their own encrypted backup, outside the repo. Run
`make -C ~/nodramas secrets-status` and pass on what it says, including any files it
lists that aren't in the backup. To make a new backup
the user runs `make -C ~/nodramas secrets` in their own terminal, because it asks
for a password. Never ask for that password, type it, or run that command yourself.

## 3. Let the user pick

Show one short list grouped as edits, packages, apps and new files. For each item
give what changed in plain words and whether you recommend saving it. Ask which to
keep, and wait for the answer. Skip this only if they already said exactly what
to save.

## 4. Make the change

In the worktree, on a new branch:

```bash
git -C <worktree> switch -c config/<short-description>
```

Undo every copied-in change the user didn't pick
(`git -C <worktree> restore <file>`, or delete it if it is new), then:

| What | Where |
| --- | --- |
| Command-line tool | `packages.yml`, `homebrew.formulae` |
| Tool that only exists for macOS | `packages.yml`, `homebrew.macos_formulae` |
| Mac app | `packages.yml`, `homebrew.casks` |
| Config file | copy to `dotfiles/<tool>/`, add an entry to `config.yml` |
| Shell setting | a module in `dotfiles/shell/` if there is one, not `zshrc` |
| Skill or agent instructions | `agents/`, plus `config.yml` if no entry covers it |
| Something only a person can do (sign in, allow a permission, App Store app) | a step in `steps.yml` |

- Follow the comments and order already in each file.
- Name packages without a tap (`name`, not `user/tap/name`): a new computer doesn't
  have the tap and the install stops. Look for the package in Homebrew's main
  catalogue; if it isn't there, tell the user and use a step in `steps.yml`.
- A tool whose config is saved must also be in `packages.yml`.
- Manage a single file when an app also writes its own state to that folder.
- Write `$HOME` or `~`, never `/Users/<name>` or `/home/<name>`.
- The format of `steps.yml` is in the engine's `README.md`, under "The guided
  install".

Then check it, and fix what fails:

```bash
make -C ~/nodramas lint-config CONFIG=<worktree>
```

## 5. Open a pull request

Read the whole `git -C <worktree> diff` once more for secrets and for anything the
user didn't pick. Stage files by name, not with `git add -A`, and commit.

**With a GitHub remote**: push the branch and open a pull request with
`gh pr create`. Don't merge it. If `gh` isn't signed in, push if you can, name the
branch and say what is left to do.

**With no remote**: bring the commit into the config folder with
`git -C <config> merge --ff-only <branch>`. If that is refused, leave the branch and
say so. Then tell the user their config exists only on this computer, and suggest
pushing it to a private repo. If they say yes:

```bash
gh repo create nodramas-config --private --source <config> --push
```

Always `--private`, and only after they agree, because it uploads their setup. If
`gh` isn't signed in, ask them to run `gh auth login` first. If they say no, leave
it there.

If the remote turns out to be a public repo
(`gh repo view <owner>/<repo> --json visibility`), tell the user before pushing.

Once the branch is committed, remove the worktree with the command the comparison
printed. The branch stays.

## 6. Tell the user

Give the pull request link, or say it is committed on this computer only. Say what
it saves, and which edits they chose not to save, since the next install overwrites
those. After merging, this brings the computer up to date:

```bash
git -C ~/nodramas-config pull --ff-only && make -C ~/nodramas install
```

Without a remote, leave out the first half.
