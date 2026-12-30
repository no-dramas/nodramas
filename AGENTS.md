# AGENTS.md

Guidance for coding agents working on **nodramas**. `CLAUDE.md` is a symlink to
this file — edit this one.

## What this repo is

Ansible-driven machine setup for macOS and Linux. It installs Homebrew and CLI
tools, then **copies** configs into `~`.

It is the **engine**, and it is public and generic. It ships **zero bytes that
land in `$HOME`**. Every one of those comes from a second repo — the user's,
private — found at `config_root`.

> The engine is code. The config repo is every byte that reaches `$HOME`.

That sentence settles every "where does this go?" question. If you are about to
add a dotfile, a package, or a path map to this repo: don't. It goes in the
config repo.

One exception: `skills/nodramas-config`, the skill that updates a config repo from
a machine. It is this engine's own manual, so the `agents` role copies it to
`~/.claude/skills/nodramas-config`. Don't add a second skill; `tests/lint.sh`
checks.

Copies, not symlinks — this was deliberate. A symlink farm makes every machine
depend on a checkout staying exactly where it is; move it, delete it, or check
out a branch that renames a file, and every link dangles at once. Real files are
inert. The consequence: **a config edited in `~` is overwritten on the next run.**
Edit it in the config repo and re-run — or pull it back with `make pull` first.

Two directions, one manifest:
- **push** — `playbooks/main.yml` copies the config repo onto the machine.
- **pull** — `playbooks/capture.yml` (`make pull`) copies the machine's live
  config back into the config repo, to review and commit. It never commits and
  never touches the machine.

`make compare` (`scripts/compare.sh`) is the read-only version of a pull: it pulls
into a temporary worktree of the config repo and lists what the machine has that
the repo doesn't. It tells an edit from a machine that is merely behind by looking
for the file in the repo's history. Saving the second kind would undo a merged
change.

Both read the same `dest`/`src` map — `config.yml` in the config repo — so they
cannot drift. A new entry there is picked up by both, and by `backup`, for free.

The symlinks the playbook creates resolve inside `$HOME`, never into either repo
— that's what lets one AGENTS.md and one set of skills serve every harness.
`~/.claude/CLAUDE.md -> ~/.agents/AGENTS.md` is a single link. **Skills are not.**
Claude installs its own skills into `~/.claude/skills/`, so that directory stays a
real directory and the engine symlinks each shared skill from `~/.agents/skills`
*into* it, beside whatever Claude put there. Only the per-skill links the engine
created are pruned — matched on the raw link target, so a real dir Claude
installed is never a candidate. A single `~/.claude/skills -> ~/.agents/skills`
link — which is what this once did — breaks the first time Claude installs a
skill: it finds a link where it needs a directory, and the run fails with
"refusing to convert." A machine still on that old layout is migrated first: the
role unlinks the whole-dir symlink, then recreates `~/.claude/skills` as a real
directory before linking the shared skills in, so the upgrade is clean and
idempotent. See `roles/agents/tasks/main.yml` and the `claude_skill_dir`
manifest key.

`playbooks/main.yml` runs six roles in order:
`preflight` → `backup` → `homebrew` → `packages` → `dotfiles` → `agents`.

## The split, and how it is held together

`config_root` is resolved in `inventory/group_vars/all.yml`, first hit wins:

1. `-e config_root=/path` (also `bootstrap.sh --config /path`)
2. `$NODRAMAS_CONFIG`
3. `<engine>/config` — a gitignored symlink or clone; the everyday case
4. `~/nodramas-config`

`repo_root` is the **engine** checkout. Keep the two strictly separate: backup,
preflight and lint all depend on telling them apart.

`roles/preflight` is what makes a missing or broken config a useful message
rather than a traceback half way through a run. Every failure names the file and
the fix. It is tagged `always`, and it loads the manifest for every role after
it — which is why nothing else does its own `include_vars`.

Three checks in it are load-bearing and easy to get wrong:

- **It reads the manifest twice, on purpose.** Once raw
  (`lookup('file') | from_yaml`) to see *which keys were written down* — through
  `include_vars` a key that is absent and a key set to `[]` are indistinguishable,
  and "you forgot `dotfiles_files`" is worth being able to say. Then through
  `include_vars` for the *values* — Ansible does not template a string that
  arrives via a lookup, so the raw copy holds the literal text
  `{{ home_dir }}/.zshrc`, not a path. Check shapes against the raw copy, values
  against the loaded vars. Mixing them up gives confident nonsense.
- **A `src` is relative to `dotfiles/` or `agents/`, not to the config root.**
  That is what `dotfiles_dir` and `agents_dir` mean. `preflight_path_key_dirs`
  maps each key to its base; resolving against the root instead reports every src
  in a perfectly good config as missing.
- **Every missing `src` is reported in one message.** Failing on the first means
  the user fixes it, re-runs, and finds the second. One run must tell them
  everything to create.

`make requirements` (`playbooks/requirements.yml`) prints the same contract and
changes nothing. It must stay green against a config that is absent or broken —
its job is to explain, not to judge. When it and preflight disagree, it is the
one that's wrong.

## Hard rules

- **The engine ships no config.** No `dotfiles/`, no `agents/`, no
  `packages.yml`, no path maps in `roles/*/vars/`. `tests/lint.sh` enforces it,
  including that `/config` stays gitignored and untracked. That check is the only
  thing standing between this repo and slowly becoming the old one again —
  publicly.
- **Never bake absolute home paths into tracked files.** Use `$HOME` or `~`.
  This applies to generated files too: `scripts/scaffold.sh` writes a README, and
  it must not put `/Users/someone` in it — a generated repo that fails its own
  linter teaches the wrong lesson on day one.
- **Unlink before you copy.** Copying onto a symlink writes *through* it — into a
  repo — instead of replacing it. Both roles remove a symlinked destination
  first; that's also what migrates a machine off the old layout. Keep it.
- **`~/.claude` is mostly runtime state** — `projects/`, `todos/`,
  `history.jsonl`, caches. Only hand-written config goes into it. Never manage
  the whole directory.
- **Everything must stay idempotent.** A second `ansible-playbook` run must
  report `changed=0`. The backup role stages files with `changed_when: false`
  and lets the commit task decide; keep that honesty.
- **Never commit secrets.** The engine holds no config, so this mostly lands on
  the config repo — but `scaffold.sh` writes the `.gitignore` that keeps
  `.zsh_keys` out of every generated one. Don't drop those rules.

## bash 3.2

`/bin/bash` on macOS is 3.2, and `bootstrap.sh` and `scripts/scaffold.sh` run
before anything newer exists. `tests/lint.sh` parses both under it.

One wart worth knowing, because it has already cost an afternoon: **3.2
mis-parses an apostrophe inside a quoted heredoc nested in a command
substitution.**

```bash
x="$(python3 - <<'PY'
# it isn't here          <-- kills the whole file, with an error pointing elsewhere
PY
)"
```

Put the heredoc in a function and call that in the `$( )` instead. `lint.sh`,
`lint-config.sh` and `cases.sh` all do; keep it that way, and don't "tidy" it
back.

## bootstrap.sh runs three ways

It can be executed as a file, piped in (`curl | bash`), or sourced. Only the last
must skip `main`:

```bash
_nodramas_sourced=0
if [[ -n "${BASH_SOURCE[0]:-}" && "${BASH_SOURCE[0]}" != "${0}" ]]; then
  _nodramas_sourced=1
fi
[[ "$_nodramas_sourced" -eq 0 ]] && main "$@"
```

The `:-` is load-bearing, not caution: piped via stdin there is no file, so
`BASH_SOURCE` is **empty**, and a bare `${BASH_SOURCE[0]}` under `set -u` is an
"unbound variable" crash before the first real line — the exact bug this once
shipped with. The same `:-` guards the `REPO_DIR` derivation at the top.

Two consequences of the piped path, both tested in `cases.sh` section 15:

- **The engine isn't on disk yet.** `curl | bash` has `bootstrap.sh` but none of
  the `playbooks/` or `roles/` it runs. `ensure_engine` clones the engine (from
  `ENGINE_URL`, overridable via `$NODRAMAS_ENGINE_URL`) to `~/nodramas` — *after*
  the prereq step, because a bare box has no git until then — and sets `REPO_DIR`
  to it. Inside a real checkout it's a no-op. That is what makes the one-command
  install genuinely one command: the piped script fetches the rest of itself.
- **Sourcing is only for tests.** It loads the functions so section 15 can call
  `clone_repo` and `ensure_engine` directly, without a real, slow, network
  bootstrap. Keep the guard.

`clone_repo` returns its result in `CLONED_PATH`, not on stdout — it prints
progress as it goes, and a `$(...)` caller would swallow the path along with it.

`--config` and `--config-repo` are the only two flags `bootstrap.sh` owns;
everything else passes through to `ansible-playbook`. They are mutually exclusive
(one names a path, one fetches it), and `--config-repo` clones *after* the prereq
step, same reason as the engine.

## The guided installer

`cmd/nodramas` is a Go program (Bubble Tea) that `install.sh` starts on a Mac. It
does not replace the playbook, it runs it: anything that installs a package or
copies a file stays in the roles.

- `internal/steps` is the logic: what the steps are, and whether each is done.
  `internal/term` runs commands on a pseudo-terminal and opens the Rex pane.
  `internal/ui` only draws and reads keys.
- **A step is done when `Check` says so**, not because a file says it ran. The
  state file holds only what can't be checked. Give a new step a `Check` if there
  is any way to.
- **It runs before Homebrew, git and Python.** Only what ships with macOS can be
  assumed until the `homebrew` step is done.
- **Commands get no controlling terminal**, so one that asks a question fails
  rather than hangs. One that has to ask is a `Terminal` step.
- **The licence before `xcode-select`.** Once Xcode is the selected one, an
  unaccepted licence stops Homebrew and git.
- What a person's own steps are belongs in their `steps.yml`, never here.
- `scripts/sudo-askpass.sh` is embedded in the program (`scripts/embed.go`), so
  there is one copy of it.

## Secrets

`nodramas secrets` (`internal/secrets`, screens in `internal/secretsui`) makes and
restores an encrypted file of keys and tokens. It is separate from the installer
on purpose: that keeps a log of everything it runs, and a password must never
reach it.

- **The format is openssl's, and stays that way.** The README's one-line restore
  has to work on a machine with nothing installed. `TestTheReadmeCommandOpensABackup`
  runs it with the system's own openssl, which is LibreSSL on a Mac.
- **Nothing unencrypted is written on the way**, and no screen, error or log shows
  a password or what is in a file. File names are fine.
- **`internal/secrets/known.yml` is the list of usual places.** Mark a session that
  signing in again replaces as `sign_in`, and give a file that often holds no secret an
  `only` pattern. A tool that uses the macOS Keychain has no file to add.
- **Nothing on the list is ever in a config repo.** `scripts/secret_paths.py` decides,
  from `secrets.txt` and `known.yml`. Preflight and `lint-config.sh` refuse a repo
  that holds one, a pull leaves them out, and a prune leaves them alone: a secret is
  missing from the repo on purpose. A new way to copy files has to ask it too.
- **Git gets `secrets.txt` and nothing else**, when the person asks. `SaveList`
  commits that one path, whatever else is staged, and pushes it to the branch of the
  same name, never by force. It refuses a list with something like a token in it.
- **The person types the password here.** Never take it as an argument or from the
  environment, and never let an agent handle it.

A new Mac has no Go, so `install.sh` downloads the program from the latest
release. `release.yml` makes one whenever a change to it reaches `main`. In a
checkout with Go installed, it is built from there.

CI runs a real install on a macOS runner (`TestRealMac`). It can't cover the App
Store, the sign-ins, the password window or Rex.

## Testing a change

```bash
make lint                          # engine: syntax, and that it ships no config
make lint-config CONFIG=<path>     # a config repo's data rules
make test-go                       # the guided installer's unit tests
make test                          # a real run in a throwaway Linux container
make compare                       # what does this machine have that its config repo doesn't?
make check                         # what would the playbook change on THIS machine?
make ci                            # all of it, against the fixture
```

Run them before claiming anything works.

**The fixture is the whole suite's only config**, which raises the bar on it:
every rule the suite enforces needs something in `tests/fixtures/config/` that
exercises it. A rule with nothing to bite silently stops being a rule — that is
the main way this test suite can rot. It is also the reference example for anyone
adopting the project, so keep it realistic; don't let it degenerate into stubs.

Broken configs are **derived at test time** — copy the fixture, break exactly one
thing — never committed. One fixture stays the single source of truth.

`cases.sh` derives its file list by parsing the fixture's `config.yml`. It used
to be an 18-entry list maintained by hand next to the maps it duplicated. Don't
re-introduce one.

**A green run on this Mac does not mean it works on Linux.** Every one of these
passed on macOS and only fell over in the container:

- zsh is preinstalled on macOS and absent on Ubuntu — the oh-my-zsh install died,
  and zsh wasn't in `packages.yml`, so no new machine could finish a run.
- `~/.gitconfig` turns on SSH commit signing, so the *backup* role's own `git
  commit` inherited it and failed on a machine with no key yet. The one machine
  where you most want a backup.
- `LC_ALL=en_US.UTF-8` is fine on macOS, which generates every locale, and warns
  on every shell start on a minimal Linux, which generates almost none.
- `ansible.cfg` is only auto-loaded from the *current directory*, and its
  inventory and roles_path are relative — so `~/nodramas/bootstrap.sh` run from
  anywhere but the repo root died with "the role 'backup' was not found".

**Nor does a green CI run mean it works on a new Mac.** Neither CI nor the
container ever has to type a password, so two prompts nobody could answer went
unnoticed until a real one: Homebrew's installer under `NONINTERACTIVE`
(`ensure_sudo` asks first), and brew's own sudo for a `.pkg` cask, which has no
terminal under Ansible (`scripts/sudo-askpass.sh`).

Add a case to `tests/cases.sh` for every bug you fix. That is why they're there.

Never test shell changes by editing `~/.zshrc` and opening a terminal. Load the
chain in a pristine shell instead and diff `PATH`, aliases and functions against
the old config — silently dropping a `PATH` entry or redefining an alias is the
main way to break a config repo. Note `-f`: without it, zsh reads your own
`.zshenv` first and you are testing your machine, not the file.

```bash
zsh -f -c 'for f in <config>/dotfiles/shell/*.sh; do source "$f"; done; alias gp; echo $PATH'
```

## Backups

A run overwrites real files, so this matters more than it did under symlinks.
`roles/backup` snapshots every path the manifest names into `~/.dotfiles-backup`
— a standalone git repo — and commits **before** any role writes anything.

```bash
git -C ~/.dotfiles-backup log --oneline
git -C ~/.dotfiles-backup show <sha>:.zshrc
```

It reads the manifest preflight loaded, so a new entry in the config repo is
backed up automatically. Don't give it a list of its own.

## Adding things

Almost nothing gets added *here*. Check which repo you're in:

- **A package, a dotfile, agent config** — the **config repo**. `packages.yml`
  for the first; a file under `dotfiles/` or `agents/` plus an entry in
  `config.yml` for the rest. Nothing in the engine changes.
- **A new well-known path worth scaffolding** — `CATALOG` in
  `scripts/scaffold.sh`. That is the engine's opinion about what a config repo
  *could* manage, which is code.
- **A new manifest key** — `roles/preflight/vars/main.yml`, then the role that
  consumes it, then something in the fixture that exercises it. Do not invent a
  new schema or a generic plugin system; the current shape works.

## Conventions

- Conventional commits (`feat:`, `fix:`, `refactor:`, `chore:`).
- Read facts as `ansible_facts['...']`, not the injected `ansible_*` top-level
  vars — those stop being auto-injected in ansible-core 2.24.
- Comments explain *why*, never *what*. The bash 3.2 note above is the kind of
  thing worth a comment; `# set the editor` is not.
