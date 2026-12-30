# nodramas

Machine setup for macOS and Linux. It installs Homebrew and your tools, then
**copies** your config into `$HOME`. On a Mac a guided installer takes you through
the rest: Xcode, sign-ins, permissions.

| You want to | Do this |
| --- | --- |
| set up a new Mac | [the one-line install](#quickstart), and [`secrets restore`](#on-a-new-mac) before it if you have a backup |
| put your config on this machine again | `make install` |
| save what you changed on this machine | tell Claude ["update my nodramas config"](#let-claude-do-it), or `make pull` |
| back up SSH keys and tokens | [`make secrets`](#secrets) |
| start from nothing | [`make scaffold`](#quickstart) |

It ships none of that config itself. This repo is the engine — bootstrap,
playbook, roles, tests — and it is generic. Your dotfiles live in a second repo,
which is yours and can stay private.

> The engine is code. The config repo is every byte that reaches `$HOME`.

That one rule decides everything else here.

## The two-repo model

```mermaid
flowchart LR
    subgraph engine["nodramas — public, generic"]
        E1["bootstrap.sh<br/>playbooks/<br/>roles/<br/>tests/"]
    end

    subgraph config["your config repo — private, pure data"]
        C1["config.yml — the manifest<br/>packages.yml<br/>dotfiles/<br/>agents/<br/>steps.yml, secrets.txt"]
    end

    HOME["$HOME<br/>~/.zshrc, ~/.config/…<br/>~/.agents, ~/.claude"]

    engine -- "reads config_root" --> config
    config -- "push: make install" --> HOME
    HOME -- "pull: make pull" --> config
```

Two directions, one manifest:

- **push** — `make install` copies your config repo onto the machine.
- **pull** — `make pull` copies the machine's live config back into your config
  repo, for you to review and commit. It never commits, and never touches the
  machine.

Both read the same `src`/`dest` map in your `config.yml`, so they cannot drift.
Add an entry there and both directions pick it up.

### Why copies, not symlinks

A symlink farm makes every machine depend on your checkout staying exactly where
it is. Move it, delete it, or check out a branch that renames a file, and every
link dangles at once. Real files are inert.

The trade: **a config edited in `$HOME` is overwritten on the next run.** Edit it
in the config repo and re-run — or, if you changed it in `$HOME` (a Claude
setting, a plugin toggle), pull it back with `make pull` before it's lost. That is
what the pull direction is for:

```bash
make pull                                  # copies ~/.claude/settings.json, and the rest
git -C ~/nodramas-config diff              # check it's what you meant
git -C ~/nodramas-config add -A && git -C ~/nodramas-config commit
```

It links Claude at the shared layer inside `$HOME`, never into a repo — which is
what lets one `AGENTS.md` and one set of skills serve every agent harness, and
makes deleting either checkout harmless. `~/.claude/CLAUDE.md` is a single link to
`~/.agents/AGENTS.md`. Skills are handled differently: because Claude installs its
own skills into `~/.claude/skills/`, that stays a **real directory**, and each
shared skill is symlinked in beside whatever Claude put there — so the two
coexist, and only the links nodramas created are ever pruned.

### Let Claude do it

`make install` also gives Claude Code a skill for this. On any machine it has set
up, tell Claude "update my nodramas config". It compares the machine with your
config repo, including packages and apps you installed by hand, asks what to keep,
and opens a pull request. If your config folder isn't a git repo or has nowhere to
push to, it sets up the first and offers a private GitHub repo for the second.

It starts from `make compare`, which you can run yourself. That changes neither
the machine nor your checkout, and it prints names only, never file contents.

## Quickstart

**Already have a config repo?** On a Mac, one command starts a guided install that
stays until the machine is finished:

```bash
curl -fsSL https://raw.githubusercontent.com/no-dramas/nodramas/main/install.sh \
  | bash -s -- --config-repo git@github.com:you/your-config.git
```

See [the guided install](#the-guided-install). On Linux, or to do without the
screens:

```bash
curl -fsSL https://raw.githubusercontent.com/no-dramas/nodramas/main/bootstrap.sh \
  | bash -s -- --config-repo git@github.com:you/your-config.git
```

`--config-repo` clones your config to `~/nodramas-config` (or `$NODRAMAS_CONFIG`),
then runs. A private repo still needs this machine's SSH key or `gh` auth to
clone — the flag removes the manual `git clone`, not the need to authenticate to
your own repo. Re-running fast-forwards it, and never clobbers local edits.

Prefer to see the steps? Clone both by hand — the engine to run, your config for
it to read:

```bash
git clone https://github.com/no-dramas/nodramas ~/nodramas
git clone git@github.com:you/your-config.git    ~/nodramas-config   # resolution step 4
cd ~/nodramas && make check && make install
```

**Don't have a config repo yet?** Build one from the machine you are on:

```bash
git clone https://github.com/no-dramas/nodramas ~/nodramas
cd ~/nodramas

make requirements                        # what does this want from me?
make scaffold DIR=~/nodramas-config      # build a starter config from this machine
ln -s ~/nodramas-config config           # point the engine at it

make pull                                # fill it in from this machine
git -C ~/nodramas-config diff            # review what it pulled
git -C ~/nodramas-config add -A && git -C ~/nodramas-config commit -m "feat: initial config"

make check                               # dry run: what would change?
make install                             # do it
```

`make scaffold` probes `$HOME` against a catalog of well-known paths and writes a
manifest for what it finds, commenting out the rest. It writes the **manifest,
not the files** — that order matters, because `make pull` only copies paths the
manifest names, so an empty manifest would pull nothing, forever.

## The guided install

On a Mac, `make install` runs `cmd/nodramas`: a terminal program that sits on top
of the playbook. It installs what it can, tries again up to three times when
something fails, and shows you what to do when it's your turn. Steps that finish
by themselves, like Xcode arriving from the App Store, are watched while
everything else carries on.

- **Quitting is safe.** It looks at the machine to see what is done, so run it
  again after a crash or a restart and it picks up from there.
- **You see the real output.** In [Rex](https://www.superlogical.com/rex) it opens
  a second terminal beside itself for it, which stays open and takes the focus when
  you quit. Anywhere else it takes half the screen.
- **GitHub sign-in comes first** when your config still has to be cloned from
  there. A `git@github.com:` URL works without an SSH key.

What happens after the packages and dotfiles is up to `steps.yml` in your config
repo:

```yaml
rex: true                     # suggest running this from Rex
xcode: true                   # install Xcode, then set it up
steps:
  - title: Languages
    run: mise install         # the installer runs it
  - title: Sign in to Fly
    terminal: fly auth login  # it asks questions, so it gets the screen
    check: fly auth whoami    # succeeds once this is done
  - title: Allow Karabiner
    do: Allow it in System Settings.   # only you can do this
    open: Karabiner-Elements  # a link or an app, for the "o" key
```

Each step has a `title` and exactly one of `run`, `terminal` and `do`. `check` and
`open` are optional. With a `check`, a step counts as done when it succeeds;
without one, once it has run or you say so. They happen in the order listed.

`make demo` shows the screens and changes nothing. `make install-plain` is the
install without them.

## Secrets

SSH keys and tokens don't belong in your config repo, but a new machine needs them,
and a private config repo may need the SSH key before anything can be installed.
`nodramas secrets` keeps them in one encrypted file that you store in your own cloud
storage.

```bash
make secrets           # choose what goes in, choose a password, and it's made
make secrets-status    # has anything changed since, or is something not in it?
```

It opens the new file again to check it before it says it's done, and keeps the
backup before it as `secrets.previous.enc`. It offers the Google Drive, iCloud Drive,
Dropbox and OneDrive folders it finds. Without one of those, upload the file
yourself.

### What goes in

It looks in about 50 places where tools keep keys and tokens, such as `~/.ssh`,
`~/.aws`, `~/.npmrc` and `~/.pgpass`, and offers the ones on your machine. Press `a`
to add any other file or folder. A file that can hold plain settings is offered only
if there is a token in it.

What you choose is kept in `secrets.txt` in your config repo: one path a line,
relative to your home folder, and **never any contents**. After the backup it offers
to commit that file and push it, and leaves your other changes alone.

**Nothing on that list goes in your config repo**, and neither does anything in the
usual places. `make pull` and `make compare` leave those files out, and pruning
leaves them alone. If your repo saves one anyway, `make install` and
`make lint-config` stop and name it. If a usual place holds no secret for you, say so
with a line like `!.env` in `secrets.txt`.

Sign-ins, like Fly's or Expo's, are offered but not ticked, because signing in again
does the same. On a Mac some tools, `gh` and Docker among them, keep theirs in the
Keychain. No file holds those, so they can't be in the backup.

**Nobody can open the file without the password, and it can't be reset.** Keep the
password somewhere that isn't in the backup and isn't only on that machine.

### On a new Mac

Download `secrets.enc`, then run this before the install:

```bash
curl -fsSL https://raw.githubusercontent.com/no-dramas/nodramas/main/install.sh \
  | bash -s -- secrets restore
```

It leaves files that are already there alone unless you say otherwise. The file is
plain openssl and tar, so this does the same with nothing downloaded, on Linux too:

```bash
openssl enc -d -aes-256-cbc -pbkdf2 -iter 600000 -in ~/Downloads/secrets.enc | tar xzf - -C ~
```

That one replaces files without asking. Leave out `-iter 600000` for a file you made
by hand without it. `secrets restore` opens both kinds.

## Where your config is found

First hit wins:

| # | Where | For |
| --- | --- | --- |
| 1 | `--config /path`, or `-e config_root=/path` | a one-off, and what the tests use |
| 2 | `$NODRAMAS_CONFIG` | a shell that always points somewhere else |
| 3 | `<engine>/config` | a gitignored symlink or clone — the everyday case |
| 4 | `~/nodramas-config` | the default `make scaffold` creates |

If none of them resolve, the run stops before touching anything and tells you all
four. `make requirements` prints the same thing without failing, against whatever
you have.

`--config-repo <url>` is a shortcut, not a fifth location: it clones the repo to
`~/nodramas-config` (or `$NODRAMAS_CONFIG`) and then resolves it as `-e config_root=`.

## What a config repo looks like

```
config.yml     the manifest: every src -> dest pair
packages.yml   what Homebrew installs
dotfiles/      lands in ~ and ~/.config
agents/        lands in ~/.agents and ~/.claude
steps.yml      optional: what the guided install does after all that
secrets.txt    optional: where your secrets are, for `make secrets` (paths only)
next-steps.md  optional: printed when an install without screens succeeds
```

`next-steps.md` is for what no script can do: signing in, allowing permissions.
It is shown with `glow` if that is installed, as plain text if not. Without one,
`steps.yml` is printed instead; without that, the guided install shows
`next-steps.md` as its last step.

`config.yml` needs seven list keys (`[]` if you have none; entries are
`{src, dest}`, trees also take `prune`), plus `claude_skill_dir`:

```yaml
dotfiles_files:                          # single files
  - src: "zsh/zshrc"                     # relative to dotfiles/
    dest: "{{ home_dir }}/.zshrc"        # absolute, under $HOME

dotfiles_trees:                          # whole directories
  - src: "shell"
    dest: "{{ home_dir }}/.config/shell"
    prune: true                          # delete what the repo no longer ships

agents_files: []                         # -> ~/.agents  (src relative to agents/)
agents_trees: []
claude_files: []                         # -> ~/.claude
claude_trees: []
claude_symlinks: []                      # single-file links inside $HOME

claude_skill_dir:                        # link each shared skill into ~/.claude/skills,
  source: "{{ agents_home }}/skills"     # which stays a real dir so Claude's own
  dest: "{{ claude_home }}/skills"       # installed skills coexist
```

`prune: true` deletes anything at the destination the repo no longer ships. Turn
it on only where a stale file is actively harmful — a deleted shell module would
be sourced on every shell start forever, a deleted skill would still be offered.
Leave it off where the app writes its own state into the same directory (nvim and
`lazy-lock.json`).

Prefer a single file over a whole tree when the destination directory also holds
state the app writes itself. Managing `~/.config/zed` would fight Zed's
`conversations/`; managing `~/.config/zed/settings.json` doesn't.

**`tests/fixtures/config/` is a small, working example** of all of the above. It
is what the test suite runs against, so it is kept real rather than illustrative
— read it if this section is too abstract.

## Usage

```bash
make requirements   # what the engine needs, and what your config provides
make scaffold       # build a starter config repo from this machine
make check          # dry run: what would change on this machine?
make install        # run it: guided on a Mac, plain on Linux
make install-plain  # run it without the screens
make demo           # look at the guided install's screens (needs go)
make pull           # copy the machine's live config back into your config repo
make compare        # what does this machine have that your config repo doesn't?
make secrets        # make an encrypted backup of your keys and tokens
make secrets-restore   # put them back
make secrets-status    # is the last backup out of date?
make lint           # static checks on the engine
make lint-config CONFIG=~/nodramas-config   # static checks on a config repo
make test           # integration suite in a Linux container (needs docker)
make ci             # everything, against the fixture
```

`bootstrap.sh` is what `make install-plain` runs. It walks a bare machine up to a full
run — system packages, then Homebrew, then Ansible, then the collection, then the
playbook — and every step is a no-op once done. Any `ansible-playbook` argument
passes straight through:

```bash
./bootstrap.sh --config ~/nodramas-config           # a config repo you already have
./bootstrap.sh --config-repo git@github.com:you/c.git  # clone one, then run
./bootstrap.sh --tags dotfiles
./bootstrap.sh --check --diff
```

A run may ask for your password twice on a new Mac: in the terminal, before
Homebrew is installed, and in a window, when a cask (`karabiner-elements`, say)
installs with a `.pkg`. Over SSH there is no window, so install that cask
yourself with `brew install --cask <name>` and re-run.

`--config` points at a config repo already on disk; `--config-repo` clones one
from git first (to `~/nodramas-config`, or `$NODRAMAS_CONFIG`). Pass one or the
other, not both. Everything else is an `ansible-playbook` argument and passes
straight through.

## How a run goes

`playbooks/main.yml` runs six roles in order:

| role | what it does |
| --- | --- |
| `preflight` | find and validate the config repo, or fail with instructions |
| `backup` | snapshot every managed path **before** anything is overwritten |
| `homebrew` | install Homebrew if it isn't there |
| `packages` | install `packages.yml` |
| `dotfiles` | copy `dotfiles/` into place |
| `agents` | copy `agents/` into place, link Claude to it, and install the `nodramas-config` skill |

Preflight goes first because a run that half-overwrites `$HOME` before noticing
your config is wrong is the failure worth preventing. It checks the repo is
there, that `config.yml` and `packages.yml` exist, that every required key is
present and list-shaped, that **every** `src` exists — all of them, in one
message, so a single run tells you everything you have to create — and that every
`dest` is under `$HOME` and inside neither repo.

That last one is a real safety rule, not a formality. A `dest` inside a repo means
the playbook "installs" a file by overwriting the repo's own copy of it: the
write-through bug the copy design exists to prevent.

## Backups

A run overwrites real files, so this matters. `roles/backup` snapshots every path
the manifest names into `~/.dotfiles-backup` — a standalone git repo — and commits
**before** any role writes anything. Its first commit is your pristine,
pre-nodramas state.

```bash
git -C ~/.dotfiles-backup log --oneline
git -C ~/.dotfiles-backup show <sha>:.zshrc      # any older snapshot
```

It reads the same manifest the other roles do, so a new entry there is backed up
without anyone remembering to add it.

## Tests

```bash
make lint    # static: seconds, changes nothing, safe anywhere
make test    # integration: a real run in a throwaway Linux container
make ci      # both, plus the data rules against the fixture
```

Everything runs against `tests/fixtures/config`. **A clone of this repo goes green
with no config of yours anywhere on the machine** — if CI ever needed a private
repo or a secret, the engine/config split would have failed.

The integration suite is a real playbook run followed by assertions about the
machine it leaves behind: copies are copies, the shared links point where they
should and coexist with a skill Claude installed itself, prune removes what the
repo dropped, a re-run is `changed=0`, preflight fails usefully on each separate
way a config can be broken, and both checkouts come out byte-for-byte unchanged.

**A green run on macOS does not mean it works on Linux**, which is why CI runs
both natively and `make test` uses a container. Every one of these passed on macOS
and only fell over on Linux: zsh is preinstalled on one and absent on the other; a
gitconfig that turns on SSH commit signing made the *backup's* own commit fail on
a machine with no key yet — the one machine where you most want a backup;
`ansible.cfg` is only auto-loaded from the current directory, so `bootstrap.sh`
run from anywhere else found no roles at all.

## Contributing

The engine must keep shipping zero bytes that land in `$HOME`, except the one Claude
skill in `skills/`. `tests/lint.sh` enforces it: no `dotfiles/` or `agents/` at the root, no config paths hardcoded in
the engine's runtime, `/config` gitignored and untracked.

If you add a rule to the suite, add something to `tests/fixtures/config/` that
exercises it. A rule with nothing to bite silently stops being a rule — and the
fixture is the only config the tests have.

Conventional commits (`feat:`, `fix:`, `refactor:`, `chore:`).
