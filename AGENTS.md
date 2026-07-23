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

Both read the same `dest`/`src` map — `config.yml` in the config repo — so they
cannot drift. A new entry there is picked up by both, and by `backup`, for free.

The only symlinks the playbook creates are `~/.claude/CLAUDE.md ->
~/.agents/AGENTS.md` and `~/.claude/skills -> ~/.agents/skills`. Both resolve
inside `$HOME`, never into either repo. That's what lets one AGENTS.md and one
set of skills serve every harness.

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

## bootstrap.sh is sourceable

`bootstrap.sh` guards its last line — `main` runs only when the file is executed,
not when it is sourced:

```bash
if [[ "${BASH_SOURCE[0]}" == "${0}" ]]; then
  main "$@"
fi
```

That is what lets `cases.sh` (section 15) source it and call `clone_config_repo`
directly, testing the `--config-repo` clone/pull/refuse logic without a real,
slow, network bootstrap. Keep the guard. And keep `clone_config_repo` returning
its result in `CONFIG_TARGET` rather than on stdout — it prints progress as it
goes, and a `$(...)` caller would swallow the path along with it.

`--config` and `--config-repo` are the only two flags `bootstrap.sh` owns;
everything else passes through to `ansible-playbook`. They are mutually exclusive
(one names a path, one fetches it), and `--config-repo` clones *after* the prereq
step, because a bare Linux box has no git until then.

## Testing a change

```bash
make lint                          # engine: syntax, and that it ships no config
make lint-config CONFIG=<path>     # a config repo's data rules
make test                          # a real run in a throwaway Linux container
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
