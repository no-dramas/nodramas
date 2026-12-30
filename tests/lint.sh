#!/usr/bin/env bash
#
# Static checks on the ENGINE. Reads the repo, changes nothing, runs anywhere in
# seconds. Everything here is a rule from AGENTS.md that a machine can enforce.
#
# The rules about config *contents* — secrets, absolute home paths, shell load
# order — are not here. They belong to data, and this repo has none: they live in
# tests/lint-config.sh, which takes a config root as an argument. CI points that
# at tests/fixtures/config; you point it at yours.
#
# This file's last section is the one that keeps that true.

set -uo pipefail

TESTS_DIR="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"
REPO_DIR="$(dirname -- "$TESTS_DIR")"
readonly TESTS_DIR REPO_DIR
# shellcheck source=tests/lib.sh disable=SC1091
source "${TESTS_DIR}/lib.sh"

cd "$REPO_DIR" || exit 1

# The python checks below need PyYAML, so they run under Ansible's interpreter,
# not whatever `python3` PATH resolves to — that's the machine's version manager
# talking (mise, here), and it has no PyYAML, which made every check fail with
# ModuleNotFoundError. Ansible's own python always has it, since PyYAML is a hard
# dependency of Ansible. Nothing to install: lint already syntax-checks the
# playbook, so a machine without Ansible fails this run either way.
PY="$(ansible --version 2>/dev/null |
  sed -n 's/^[[:space:]]*python version = .*(\(\/[^)]*\))[[:space:]]*$/\1/p')"
if ! { [[ -n "$PY" ]] && "$PY" -c 'import yaml' > /dev/null 2>&1; }; then
  printf 'lint: no usable python — install Ansible first (see README), or run: ./bootstrap.sh\n' >&2
  exit 1
fi
readonly PY

section "YAML parses"
while IFS= read -r yml; do
  if "$PY" -c "import yaml,sys; yaml.safe_load(open(sys.argv[1]))" "$yml" 2>/dev/null; then
    _pass "$yml"
  else
    _fail "$yml" "$("$PY" -c "import yaml,sys; yaml.safe_load(open(sys.argv[1]))" "$yml" 2>&1 | tail -2)"
  fi
done < <(git ls-files '*.yml' '*.yaml')

section "Ansible"
# All three, not just main.yml: capture and requirements are the two that are
# easy to break and slow to notice, because nothing runs them on the way past.
for playbook in playbooks/*.yml; do
  assert_succeeds "${playbook} passes --syntax-check" \
    ansible-playbook "$playbook" --syntax-check
done

section "Shell syntax"
# /bin/bash on macOS is still 3.2, and bootstrap.sh runs before anything newer
# is installed — so it must parse there, not just under whatever bash is on PATH.
assert_succeeds "bootstrap.sh parses under bash 3.2" /bin/bash -n bootstrap.sh
assert_succeeds "install.sh parses under bash 3.2" /bin/bash -n install.sh
# scaffold.sh has the same constraint for the same reason: it is what someone
# runs on a machine that has nothing yet, to build their first config repo.
assert_succeeds "scripts/scaffold.sh parses under bash 3.2" /bin/bash -n scripts/scaffold.sh
# tests/fixtures/ is excluded from both shell globs here: it is a config repo, and
# the .sh files in it are zsh modules, not bash scripts. Parsing them as bash
# fails on zsh syntax that is perfectly correct. lint-config.sh checks them, with
# zsh, against whatever config root it is pointed at.
while IFS= read -r script; do
  assert_succeeds "$script parses" bash -n "$script"
done < <(git ls-files 'tests/*.sh' 'scripts/*.sh' ':!tests/fixtures/')

# The shell modules are config, not engine, so parsing them is lint-config.sh's
# job — it does it for whatever config root it is pointed at, fixture or yours.

if command -v shellcheck > /dev/null 2>&1; then
  section "shellcheck"
  while IFS= read -r script; do
    assert_succeeds "$script is clean" shellcheck "$script"
  done < <(git ls-files 'bootstrap.sh' 'install.sh' 'tests/*.sh' 'scripts/*.sh' ':!tests/fixtures/')
fi

# =============================================================================
section "The engine ships no config"
# =============================================================================
# The rule the whole split rests on, and the only one that can quietly undo it.
#
# This repo is code: bootstrap, playbook, roles, tests. Every byte that lands in
# a $HOME comes from a separate, private config repo. Nothing enforces that but
# this check — and the failure mode is silent. Someone adds "just one" dotfile
# here because it's convenient, then another, and the repo drifts back to what it
# was, except now it's public and the drift is a privacy leak rather than a mess.
#
# So: no config-shaped directories at the root, and no code outside tests/
# reaching for one by name.
assert_empty "no dotfiles/ or agents/ at the engine root" \
  "$(git ls-files 'dotfiles/*' 'agents/*' 'packages.yml' 2>/dev/null | head -5)"

# The one exception, and it stays one: the skill for updating a config repo. It is
# about this engine, not about anyone's setup.
assert_eq "the engine ships its own skill and no other" \
  "skills/nodramas-config/SKILL.md" "$(git ls-files 'skills/*')"

# The two var files that used to hold the path maps. Data living in engine
# directories is exactly what the split moved out; a new one is the same mistake
# wearing the old name.
assert_empty "no path maps in roles/*/vars/main.yml" \
  "$(git ls-files 'roles/dotfiles/vars/*' 'roles/agents/vars/*' 2>/dev/null)"

# The engine's runtime — everything that actually runs against a real machine —
# must reach config only through config_root. A hardcoded dotfiles/… path in here
# is the split rotting shut: it silently makes the engine depend on one config
# repo's shape, and the first person whose config looks different finds out the
# hard way.
#
# tests/ is exempt, and has to be: the fixture IS a config repo, and cases.sh
# asserts about its contents by name. That is the whole reason the fixture is
# checked in — so the suite has real config paths to name without needing yours.
assert_empty "the engine's runtime hardcodes no config paths" \
  "$(git grep -nE '(^|[^/_a-z.])(dotfiles|agents)/(zsh|shell|git|nvim|claude|skills|starship)/' \
      -- 'bootstrap.sh' 'install.sh' 'cmd/' 'internal/' 'callback_plugins/' 'Makefile' 'ansible.cfg' 'playbooks/' 'roles/' 'inventory/' \
      2>/dev/null | head -5)"

# The everyday way to point the engine at a config is a symlink or clone at
# <engine>/config. Tracking a byte of it would put someone's private config into
# this public history — which is the one mistake with no clean undo.
assert_empty "/config is not tracked" \
  "$(git ls-files 'config' 'config/*' 2>/dev/null)"
assert_succeeds "/config is gitignored" \
  git check-ignore -q config

section "The fixture is a real config repo"
# The suite has exactly one config to test against, so anything missing here is a
# rule that silently stops being enforced. tests/lint-config.sh checks its
# contents; this checks it exists at all.
for f in config.yml packages.yml dotfiles/zsh/zshrc agents/AGENTS.md \
  agents/claude/settings.json dotfiles/shell/30-doomed.sh; do
  assert_succeeds "tests/fixtures/config/${f} exists" test -e "tests/fixtures/config/${f}"
done

summary "Static checks"
