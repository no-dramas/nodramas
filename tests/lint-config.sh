#!/usr/bin/env bash
#
# Static checks on a CONFIG repo — the data half. Reads it, changes nothing.
#
#   tests/lint-config.sh tests/fixtures/config     # what CI runs
#   tests/lint-config.sh ~/nodramas-config         # your own, a local convenience
#
# The engine (tests/lint.sh) and the config it acts on have different rules, so
# they have different linters. These are the rules about *content*: what is in
# the files, not how the playbook is written. They take the config root as an
# argument because the engine has no config of its own — that is the whole point
# of the split, and it is why no pipeline here depends on anyone's private repo.
#
# Two things this must not assume:
#
#   It is not a git repo. The fixture is a subdirectory of the engine's own
#   checkout, so `git grep` and `git ls-files` would silently mean the wrong
#   thing — matching the engine's files, or none at all. Plain grep -r and find.
#
#   It is not YOUR config repo. Every data-shaped check is conditional on the
#   thing existing: a config with no dotfiles/shell/ skips the load-order rules
#   rather than failing them. Skipping loudly beats failing dishonestly.

set -uo pipefail

TESTS_DIR="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"
readonly TESTS_DIR
# shellcheck source=tests/lib.sh disable=SC1091
source "${TESTS_DIR}/lib.sh"

if [[ $# -lt 1 ]]; then
  printf 'usage: %s <config-root>\n\n' "${0##*/}" >&2
  printf '  the directory holding config.yml, packages.yml, dotfiles/ and agents/.\n' >&2
  printf '  CI checks the fixture:  %s tests/fixtures/config\n' "${0##*/}" >&2
  printf '  yours:                  %s ~/nodramas-config\n' "${0##*/}" >&2
  exit 2
fi

CONFIG_ROOT="$(cd -- "$1" 2> /dev/null && pwd)" || {
  printf 'lint-config: no such directory: %s\n' "$1" >&2
  printf '  to build one:  make scaffold DIR=%s\n' "$1" >&2
  exit 1
}
readonly CONFIG_ROOT

# Same reasoning as tests/lint.sh: these checks need PyYAML, and Ansible's own
# python always has it — PyYAML is a hard dependency of Ansible. Whatever python3
# is on PATH is the machine's version manager talking, and it has no PyYAML.
PY="$(ansible --version 2>/dev/null |
  sed -n 's/^[[:space:]]*python version = .*(\(\/[^)]*\))[[:space:]]*$/\1/p')"
if ! { [[ -n "$PY" ]] && "$PY" -c 'import yaml' > /dev/null 2>&1; }; then
  printf 'lint-config: no usable python — install Ansible first, or run: ./bootstrap.sh\n' >&2
  exit 1
fi
readonly PY

printf '%schecking %s%s\n' "$_BOLD" "$CONFIG_ROOT" "$_RESET"

# Everything below walks real files. Keep the repo's own metadata out of it: .git
# is full of packed objects that look like anything you grep for.
find_files() { find "$CONFIG_ROOT" -name .git -prune -o -type f -print "$@"; }
grep_config() { grep -rI --exclude-dir=.git "$@" "$CONFIG_ROOT" 2> /dev/null; }
rel() { printf '%s' "${1#"$CONFIG_ROOT"/}"; }

# =============================================================================
section "5. The manifest is there and parses"
# =============================================================================
for f in config.yml packages.yml; do
  if [[ ! -f "${CONFIG_ROOT}/${f}" ]]; then
    _fail "${f} exists" "not found — a config repo needs it. See: make requirements"
    continue
  fi
  if "$PY" -c "import yaml,sys; yaml.safe_load(open(sys.argv[1]))" "${CONFIG_ROOT}/${f}" 2> /dev/null; then
    _pass "${f} parses"
  else
    _fail "${f} parses" \
      "$("$PY" -c "import yaml,sys; yaml.safe_load(open(sys.argv[1]))" "${CONFIG_ROOT}/${f}" 2>&1 | tail -2)"
  fi
done

# steps.yml is optional. The guided installer refuses a broken one, but by then
# there is a new Mac waiting on it.
if [[ -f "${CONFIG_ROOT}/steps.yml" ]]; then
  py_bad_steps() {
    "$PY" - "$CONFIG_ROOT" 2>&1 <<'PY'
import pathlib, re, sys, yaml

data = yaml.safe_load((pathlib.Path(sys.argv[1]) / 'steps.yml').read_text()) or {}
for key in set(data) - {'rex', 'xcode', 'steps'}:
    print(f'unknown key: {key}')
seen = set()
for i, step in enumerate(data.get('steps') or [], 1):
    name = step.get('title') or f'step {i}'
    if not step.get('title'):
        print(f'step {i} has no title')
    if sum(bool(str(step.get(k) or '').strip()) for k in ('run', 'terminal', 'do')) != 1:
        print(f'{name}: needs exactly one of run, terminal or do')
    for key in set(step) - {'title', 'run', 'terminal', 'do', 'check', 'open'}:
        print(f'{name}: unknown key {key}')
    slug = re.sub('[^a-z0-9]+', '-', name.lower()).strip('-')
    if slug in seen:
        print(f'{name}: two steps have this title')
    seen.add(slug)
PY
  }
  assert_empty "steps.yml is a list the guided installer can follow" "$(py_bad_steps)"
fi

# =============================================================================
section "6. No secrets"
# =============================================================================
# Real tokens, not the word "token": GitHub's own prefixes. If one of these is in
# a tracked file it is live and needs rotating, not just deleting.
assert_empty "no GitHub tokens" \
  "$(grep_config -lE '(ghp_|gho_|ghs_|github_pat_)[A-Za-z0-9_]{20,}')"
assert_empty "no PRIVATE KEY blocks" \
  "$(grep_config -l 'BEGIN [A-Z ]*PRIVATE KEY')"
assert_empty "no tokens from other services" \
  "$(grep_config -lE '(^|[^A-Za-z0-9_-])((sk|rk)_(live|test)_[A-Za-z0-9]{16,}|sk-(ant|proj)-[A-Za-z0-9_-]{20,}|xox[abprs]-[A-Za-z0-9-]{10,}|(AKIA|ASIA)[0-9A-Z]{16}|AIza[0-9A-Za-z_-]{35}|glpat-[A-Za-z0-9_-]{20,}|npm_[A-Za-z0-9]{36}|dp\.(pt|st|ct|sa)\.[A-Za-z0-9_.-]{20,}|AGE-SECRET-KEY-1[0-9A-Z]{20,})')"
# What `make secrets` puts in the encrypted backup has no place here. The same
# script stops a run and a pull.
if [[ -f "${CONFIG_ROOT}/config.yml" ]]; then
  assert_empty "nothing on the secrets list is saved here" \
    "$("$PY" "${TESTS_DIR}/../scripts/secret_paths.py" lint "$CONFIG_ROOT" 2>&1)"
fi
# ~/.zsh_keys holds live tokens and is sourced by the shell config only if it
# exists. It must never be in the repo — gitignored is not the same as absent,
# and this is the check that proves it.
assert_empty ".zsh_keys is not in the repo" \
  "$(find "$CONFIG_ROOT" -name .git -prune -o -name '.zsh_keys' -print 2> /dev/null)"

# =============================================================================
section "7. No absolute home paths"
# =============================================================================
# These files are copied onto machines with a different username, so a baked-in
# /Users/someone or /home/someone works on exactly one machine. Use $HOME or ~.
# (git does expand ~, including in user.signingkey.)
#
# Two ways out, both deliberate:
#
#   /home/linuxbrew   Homebrew's own install prefix on Linux. Not a home
#                     directory: fixed, and identical for every user everywhere.
#
#   a waiver marker   Some paths genuinely describe another machine — a project
#                     path on a remote host you reach over SSH, say. Put
#                     `nodramas-lint: allow-abs-path` in a comment on the line,
#                     or the line above it, and this stops asking. It is a
#                     waiver, not a hiding place: it names itself in the diff.
#
# The heredoc lives in a function rather than straight inside the `$( )` below,
# and must keep doing so. /bin/bash on macOS is 3.2, and it mis-parses an
# apostrophe inside a quoted heredoc nested in a command substitution — "isn't"
# in a python comment is enough to kill the whole file with a syntax error 200
# lines away. In a function body it parses everywhere. Same for the two blocks
# further down.
py_abs_paths() {
  "$PY" - "$CONFIG_ROOT" <<'PY'
import pathlib, re, sys

root = pathlib.Path(sys.argv[1])
BAD = re.compile(r'(/Users/|/home/)[a-z][a-z0-9_-]+/')
WAIVER = 'nodramas-lint: allow-abs-path'

for path in sorted(root.rglob('*')):
    if not path.is_file() or '.git' in path.parts:
        continue
    try:
        lines = path.read_text().splitlines()
    except (UnicodeDecodeError, OSError):
        continue                                  # binary, or unreadable: not our business
    for n, line in enumerate(lines):
        if not BAD.search(line) or '/home/linuxbrew' in line:
            continue
        if WAIVER in line or (n and WAIVER in lines[n - 1]):
            continue
        print(f'{path.relative_to(root)}:{n + 1}: {line.strip()[:90]}')
PY
}
assert_empty "no /Users/<name> or /home/<name>" "$(py_abs_paths)"

# =============================================================================
section "8. Every path the manifest names exists"
# =============================================================================
# A manifest pointing at a file that isn't there fails at run time, on the
# machine, part way through a run. The preflight role catches it there; this
# catches it here, in seconds, before it ever reaches a machine.
#
# claude_symlinks is excluded on purpose: its `src` is the link target, a path in
# $HOME that another entry puts there — not a file in this repo.
if [[ -f "${CONFIG_ROOT}/config.yml" ]]; then
  py_missing_srcs() {
    "$PY" - "$CONFIG_ROOT" <<'PY'
import pathlib, sys, yaml

root = pathlib.Path(sys.argv[1])
manifest = yaml.safe_load((root / 'config.yml').read_text()) or {}

# src is relative to the half of the config repo the key belongs to, not to its
# root: dotfiles_* entries resolve under dotfiles/, the agent ones under agents/.
# That is what dotfiles_dir and agents_dir mean to the engine, and resolving
# against the root instead reports every single src as missing.
PATH_KEYS = {
    'dotfiles_files': 'dotfiles',
    'dotfiles_trees': 'dotfiles',
    'agents_files': 'agents',
    'agents_trees': 'agents',
    'claude_files': 'agents',
    'claude_trees': 'agents',
}

for key, subdir in PATH_KEYS.items():
    for i, entry in enumerate(manifest.get(key) or []):
        if not isinstance(entry, dict) or not entry.get('src'):
            print(f'{key}[{i}]: no src')
            continue
        if not (root / subdir / entry['src']).exists():
            print(f"{key}[{i}]: src \"{entry['src']}\" "
                  f"is not at {subdir}/{entry['src']}")
PY
  }
  assert_empty "every src: in config.yml exists on disk" "$(py_missing_srcs)"
else
  printf '  %sskip%s no config.yml — nothing to check\n' "$_DIM" "$_RESET"
fi

# =============================================================================
section "9. Shell modules parse"
# =============================================================================
# -f, not a bare `zsh -n`: without it zsh reads the invoking user's own .zshenv
# first, so the check depends on the machine running it rather than the file
# being checked.
if [[ -d "${CONFIG_ROOT}/dotfiles/shell" ]] || [[ -d "${CONFIG_ROOT}/dotfiles/zsh" ]]; then
  if command -v zsh > /dev/null 2>&1; then
    while IFS= read -r module; do
      [[ -n "$module" ]] || continue
      assert_succeeds "$(rel "$module") parses" zsh -f -n "$module"
    done < <(find "${CONFIG_ROOT}/dotfiles/shell" "${CONFIG_ROOT}/dotfiles/zsh" \
      -type f 2> /dev/null | sort)
  else
    printf '  %sskip%s zsh is not installed, cannot parse the shell modules\n' "$_DIM" "$_RESET"
  fi
else
  printf '  %sskip%s no dotfiles/shell or dotfiles/zsh in this config\n' "$_DIM" "$_RESET"
fi

# =============================================================================
section "10. Every tool we configure is a tool we install"
# =============================================================================
# Shipping a config for a tool the machine doesn't have leaves a new machine
# half-broken. For a guarded shell module that is a silent no-op; for a Claude
# hook that shells out on every tool call, it is not.
if [[ -f "${CONFIG_ROOT}/packages.yml" ]]; then
  py_unlisted() {
    "$PY" - "$CONFIG_ROOT" <<'PY'
import json, pathlib, sys, yaml

root = pathlib.Path(sys.argv[1])
spec = yaml.safe_load((root / 'packages.yml').read_text()) or {}
pkgs = spec.get('homebrew') or {}
# Formulae may be tap-qualified (modem-dev/tap/hunk); compare on the bare name.
installed = ({f.split('/')[-1] for f in (pkgs.get('formulae') or []) + (pkgs.get('macos_formulae') or [])}
             | set(pkgs.get('casks') or []))

missing = []

# dotfiles/<dir>/ is a config for a tool of the same name, with these exceptions.
NOT_A_TOOL = {'shell', 'zsh', 'git'}   # the shell itself, and git, which is everywhere
ALIASES = {'nvim': 'neovim'}           # directory name -> formula name

dotfiles = root / 'dotfiles'
if dotfiles.is_dir():
    for d in sorted(dotfiles.iterdir()):
        if not d.is_dir() or d.name in NOT_A_TOOL:
            continue
        if ALIASES.get(d.name, d.name) not in installed:
            missing.append(f'dotfiles/{d.name}/ is managed, but {d.name} is not in packages.yml')

# Anything the Claude config actually shells out to. This is the case the rule is
# really for: a hook naming a tool that isn't installed breaks every session.
settings = root / 'agents' / 'claude' / 'settings.json'
if settings.is_file():
    try:
        conf = json.loads(settings.read_text())
    except json.JSONDecodeError as e:
        print(f'agents/claude/settings.json is not valid JSON: {e}')
        conf = {}
    commands = [h['command'] for ev in (conf.get('hooks') or {}).values()
                for group in ev for h in (group.get('hooks') or [])
                if h.get('command')]
    if (conf.get('statusLine') or {}).get('command'):
        commands.append(conf['statusLine']['command'])
    ALWAYS_PRESENT = {'bash', 'sh', 'python3', 'env', 'echo', 'true'}
    for tool in sorted({c.split()[0] for c in commands if c.strip()}):
        if tool in ALWAYS_PRESENT:
            continue
        if tool not in installed:
            missing.append(
                f'agents/claude/settings.json runs `{tool}`, which is not in packages.yml')

print('\n'.join(missing))
PY
  }
  assert_empty "every managed config has its tool in packages.yml" "$(py_unlisted)"

  # brew refuses a formula from a tap that isn't tapped yet, and the engine taps
  # nothing. So user/tap/name works on the machine it was written on and stops
  # the run on a new one.
  py_tapped() {
    "$PY" - "$CONFIG_ROOT" <<'PY'
import pathlib, sys, yaml

root = pathlib.Path(sys.argv[1])
pkgs = (yaml.safe_load((root / 'packages.yml').read_text()) or {}).get('homebrew') or {}
for key in ('formulae', 'macos_formulae', 'casks'):
    for name in pkgs.get(key) or []:
        if '/' in name:
            print(f'homebrew.{key}: {name}')
PY
  }
  assert_empty "no package needs a tap a new machine doesn't have" "$(py_tapped)"
else
  printf '  %sskip%s no packages.yml — nothing to check against\n' "$_DIM" "$_RESET"
fi

# =============================================================================
section "11. Shell module load order"
# =============================================================================
# The numeric prefixes ARE the load order, and it is load-bearing. Matched by
# suffix rather than by exact filename: the prefix is the thing under test, so
# hardcoding `05-homebrew.sh` would make the check pass by definition. A config
# without one of these modules skips the rule that needs it.
SHELL_DIR="${CONFIG_ROOT}/dotfiles/shell"
if [[ -d "$SHELL_DIR" ]]; then
  # Prints the numeric prefix of the one module matching *-<name>.sh, or nothing.
  order_of() { # name
    local match
    match="$(find "$SHELL_DIR" -maxdepth 1 -name "*-${1}.sh" 2> /dev/null | head -1)"
    [[ -n "$match" ]] || return 1
    basename "$match" | grep -oE '^[0-9]+'
  }

  # name_a must load before name_b, when this config has both.
  assert_order() { # description name_a name_b
    local a b
    if ! a="$(order_of "$2")" || ! b="$(order_of "$3")"; then
      printf '  %sskip%s %s (no %s-*.sh module here)\n' "$_DIM" "$_RESET" "$1" \
        "$(order_of "$2" > /dev/null 2>&1 && printf '%s' "$3" || printf '%s' "$2")"
      return 0
    fi
    # Base 10 forced: 05 is not octal, and bash would read it as such.
    if ((10#$a < 10#$b)); then
      _pass "$1"
    else
      _fail "$1" "${2} loads at ${a}, ${3} at ${b}"
    fi
  }

  # Everything downstream probes for brew-installed tools with `command -v`.
  assert_order "homebrew loads before everything that looks for its tools" homebrew fpath
  # oh-my-zsh runs compinit, and FPATH must be complete before it does.
  assert_order "FPATH is complete before oh-my-zsh runs compinit" fpath omz
  # Load omz first and our aliases win. Load it after and it overwrites them.
  assert_order "oh-my-zsh loads before our aliases" omz aliases
  # Anything setting PS1 after starship silently replaces the prompt.
  assert_order "starship loads last, so the prompt wins" aliases starship
else
  printf '  %sskip%s no dotfiles/shell in this config\n' "$_DIM" "$_RESET"
fi

# =============================================================================
section "12. Git aliases stay out of the aliases module"
# =============================================================================
# Defining them there once silently flipped `gp` from `git push` to `git pull`.
# The oh-my-zsh git plugin owns them.
aliases_module="$(find "${CONFIG_ROOT}/dotfiles/shell" -maxdepth 1 -name '*-aliases.sh' 2> /dev/null | head -1)"
if [[ -n "$aliases_module" ]]; then
  assert_empty "no git aliases redefined in $(rel "$aliases_module")" \
    "$(grep -nE "^\s*alias\s+(g|ga|gc|gd|gl|gp|gpu|gs|gst|gco|gb)=" "$aliases_module" || true)"
else
  printf '  %sskip%s no *-aliases.sh module in this config\n' "$_DIM" "$_RESET"
fi

summary "Config checks"
