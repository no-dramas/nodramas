#!/usr/bin/env bash
#
# The integration suite: a real run of the playbook, then assertions about the
# machine it leaves behind.
#
# It rewrites $HOME, so only ever run it somewhere disposable:
#   - tests/integration.sh, in a throwaway Linux container (locally)
#   - a GitHub Actions runner, on Linux and macOS (.github/workflows/ci.yml)
#
# Everything asserted here is either a rule from AGENTS.md or a bug that has
# already happened once. Nothing is eyeballed: each check passes or fails.
#
# It runs against tests/fixtures/config — a small, real config repo that ships
# with this one — and never against anyone's private config. That is the point:
# a clone of this repo goes green on a machine that has no config at all. If this
# suite ever needs yours, the engine/config split has failed.
#
# Because the fixture is the ONLY config it has, the fixture is load-bearing:
# every rule below needs something in there to exercise it. The file list is
# derived from the fixture's own manifest rather than repeated here, so a new
# entry over there is tested here without anyone remembering to add it.

set -uo pipefail

# The container copies the repo to ~/nodramas; CI runs it from the checkout.
readonly REPO="${NODRAMAS_REPO:-${HOME}/nodramas}"
# shellcheck source=tests/lib.sh disable=SC1091
source "${REPO}/tests/lib.sh"

# The config under test. Inside the repo, so it rides along into the container
# and onto a runner with no extra plumbing.
readonly FIXTURE="${REPO}/tests/fixtures/config"
# A named skill in the fixture. Asserted about below; named once, here.
readonly SKILL="commit-messages"
# The fixture module that exists to be deleted, to prove prune: true bites.
readonly DOOMED="30-doomed.sh"

# Put Homebrew on PATH wherever it lives — /opt/homebrew on Apple silicon,
# /usr/local on Intel macOS, /home/linuxbrew on Linux.
for _prefix in /opt/homebrew /usr/local /home/linuxbrew/.linuxbrew; do
  if [[ -x "${_prefix}/bin/brew" ]]; then
    eval "$("${_prefix}/bin/brew" shellenv)"
    break
  fi
done
unset _prefix

# GNU coreutils spells it sha256sum; BSD/macOS spells it shasum -a 256. An array,
# not a function, so it can be handed to find -exec.
if command -v sha256sum > /dev/null 2>&1; then
  HASH=(sha256sum)
else
  HASH=(shasum -a 256)
fi
readonly HASH
hash_file() { "${HASH[@]}" "$@"; }

# `find -lname` is GNU-only; macOS find has no equivalent. Resolve each link and
# match on the target instead, which works the same on both.
links_pointing_at() { # needle
  find "$HOME" -maxdepth 4 -type l 2> /dev/null | while IFS= read -r link; do
    case "$(readlink "$link")" in
      *"$1"*) printf '%s\n' "$link" ;;
    esac
  done
}

# The fixture's manifest, read the same way the playbook reads it: `dest|src` per
# line, for the keys asked for. This used to be an 18-entry list maintained by
# hand next to the var files it duplicated, which is two lists to keep in sync
# and one of them silently wrong. Derive it instead.
# The heredoc is in a function body rather than inline in a `$( )`, and must stay
# there: /bin/bash on macOS is 3.2, and it mis-parses an apostrophe inside a
# quoted heredoc nested in a command substitution — one "isn't" in a comment
# below would break this whole file with an error pointing somewhere else.
manifest() { # key...
  "$PY" - "$FIXTURE" "$HOME" "$@" <<'PY'
import pathlib, sys, yaml

root, home = pathlib.Path(sys.argv[1]), sys.argv[2]
keys = sys.argv[3:]
manifest = yaml.safe_load((root / 'config.yml').read_text()) or {}

# The manifest is written in the engine's variables; Ansible resolves them at
# run time and so must we, or every dest here is a literal "{{ home_dir }}/...".
SUBS = {
    '{{ home_dir }}': home,
    '{{ agents_home }}': f'{home}/.agents',
    '{{ claude_home }}': f'{home}/.claude',
}

# A src is relative to the half of the config repo its key belongs to — that is
# what dotfiles_dir and agents_dir mean to the roles doing the copying. The one
# exception is claude_symlinks, whose src is a link target in $HOME, not a file
# in the repo at all.
BASE = {
    'dotfiles_files': 'dotfiles', 'dotfiles_trees': 'dotfiles',
    'agents_files': 'agents', 'agents_trees': 'agents',
    'claude_files': 'agents', 'claude_trees': 'agents',
}

def expand(value):
    for var, real in SUBS.items():
        value = value.replace(var, real)
    return value

for key in keys:
    for entry in manifest.get(key) or []:
        src = entry['src']
        src = f"{BASE[key]}/{src}" if key in BASE else expand(src)
        print(f"{expand(entry['dest'])}|{src}")
PY
}

# Case 1 runs bootstrap.sh, which runs the whole playbook — homebrew role and all.
# Every case after it re-runs only the roles under test. That is not just speed:
# `brew update` reaches the network on every run, so leaving it in would make the
# suite's result depend on GitHub being up.
#
# The packages role stays out entirely (of case 1 too): installing formulae tests
# Homebrew, not this repo, and the image already has the two the playbook
# genuinely needs — see tests/Dockerfile.
#
# The subshell cd is not cosmetic: ansible.cfg is only auto-loaded from the
# current directory, and the inventory and roles_path inside it are relative.
# Run the playbook from anywhere else and Ansible finds neither.
playbook() {
  (cd "$REPO" && ansible-playbook playbooks/main.yml \
    --tags backup,dotfiles,agents -e config_root="$FIXTURE")
}

# `changed=N` straight out of the PLAY RECAP. The whole idempotency claim rests
# on this number, so read it, don't grep for a word and hope.
recap_field() { # field log
  sed -n 's/.*localhost[^:]*:.*'"$1"'=\([0-9]*\).*/\1/p' "$2" | tail -1
}

LOG="$(mktemp -d)/run.log"

# A content fingerprint of the whole checkout — the engine AND the fixture inside
# it. The playbook reads both and writes to $HOME; if a run ever changes this
# number, something wrote back into the repo, which is exactly the symlink bug
# the copy design removed. The fixture matters most here: it is a config repo, so
# it is where `make pull` would write if capture ever misfired.
repo_fingerprint() {
  find "$REPO" -type f -not -path '*/.git/*' -exec "${HASH[@]}" {} + \
    | sort -k2 | hash_file | cut -d' ' -f1
}
REPO_BEFORE="$(repo_fingerprint)"

# =============================================================================
section "1. A bare machine bootstraps"
# =============================================================================
# The real thing, start to finish: brew -> ansible -> collection -> playbook.
#
# Invoked by absolute path from $HOME, deliberately. bootstrap.sh used to assume
# you had cd'd into the repo first — ansible.cfg is only read from the current
# directory — so `~/nodramas/bootstrap.sh` from anywhere else died with "the role
# 'backup' was not found". Which is exactly how a new machine would run it.
#
# --config is the flag a new machine uses to say where its config lives, so this
# exercises it rather than the fallbacks.
cd "$HOME" || exit 1
if "${REPO}/bootstrap.sh" --config "$FIXTURE" --skip-tags packages > "$LOG" 2>&1; then
  _pass "bootstrap.sh exits 0 on a machine that has never run it"
else
  _fail "bootstrap.sh exits 0 on a machine that has never run it" "$(tail -5 "$LOG")"
fi
assert_eq "the first run fails nothing" "0" "$(recap_field failed "$LOG")"

# Only now: a Mac runner has no Ansible until the run above installs it, and
# PyYAML comes with it. See tests/lint.sh.
PY="$(ansible --version 2> /dev/null |
  sed -n 's/^[[:space:]]*python version = .*(\(\/[^)]*\))[[:space:]]*$/\1/p')"
readonly PY
assert_true "there is a Python that can read the manifest" \
  "$([[ -n "$PY" ]] && "$PY" -c 'import yaml' > /dev/null 2>&1 && echo 0 || echo 1)" \
  "ansible --version named: '${PY}'"

# The agents role installs the harness before its config. The container has no
# Claude Code, so this exercises the real installer, not the skip path.
assert_succeeds "Claude Code is installed on a machine that lacked it" \
  test -x "${HOME}/.local/bin/claude"

# =============================================================================
section "2. Configs are copied, not symlinked into the repo"
# =============================================================================
# The whole point of the copy design: nothing in $HOME may depend on either
# checkout still existing. Every file the fixture's manifest names, checked for
# both realness and content.
file_count=0
while IFS='|' read -r dest src; do
  [[ -n "$dest" ]] || continue
  file_count=$((file_count + 1))
  assert_is_file "$dest"
  assert_same_content "${dest#"$HOME"/} matches the config repo" "${FIXTURE}/${src}" "$dest"
done < <(manifest dotfiles_files agents_files claude_files)
assert_true "the manifest actually named some files" \
  "$([[ $file_count -gt 0 ]] && echo 0 || echo 1)" \
  "derived 0 entries from ${FIXTURE}/config.yml — the fixture or the parser is broken"

while IFS='|' read -r dest src; do
  [[ -n "$dest" ]] || continue
  assert_is_dir "$dest"
  assert_succeeds "${dest#"$HOME"/} matches the config repo" diff -r "${FIXTURE}/${src}" "$dest"
done < <(manifest dotfiles_trees agents_trees claude_trees)

# =============================================================================
section "3. Symlinks point one config at every harness — and coexist with Claude's own"
# =============================================================================
# CLAUDE.md is a single-file link into the shared layer.
while IFS='|' read -r dest src; do
  [[ -n "$dest" ]] || continue
  assert_symlink_to "$dest" "$src"
done < <(manifest claude_symlinks)
assert_succeeds "Claude reads AGENTS.md through the link" test -f "${HOME}/.claude/CLAUDE.md"

# Skills are different: ~/.claude/skills must stay a REAL directory, because
# Claude installs its own skills into it. Each shared skill is symlinked in beside
# whatever Claude put there.
assert_is_dir "${HOME}/.claude/skills"
assert_symlink_to "${HOME}/.claude/skills/${SKILL}" "${HOME}/.agents/skills/${SKILL}"
assert_succeeds "Claude reads a shared skill through its per-skill link" \
  test -f "${HOME}/.claude/skills/${SKILL}/SKILL.md"

# Coexistence — the whole point. A skill Claude installed itself (a real dir it
# writes straight into ~/.claude/skills) must survive a run untouched, and the
# shared links must sit right beside it. This is the case the old single
# ~/.claude/skills -> ~/.agents/skills symlink got wrong: the first such install
# either failed the run or leaked into the shared layer.
mkdir -p "${HOME}/.claude/skills/impeccable-fake"
echo "installed by Claude, not us" > "${HOME}/.claude/skills/impeccable-fake/SKILL.md"
playbook > "$LOG" 2>&1
assert_succeeds "a skill Claude installed itself survives a run" \
  test -f "${HOME}/.claude/skills/impeccable-fake/SKILL.md"
assert_is_dir "${HOME}/.claude/skills/impeccable-fake"
assert_symlink_to "${HOME}/.claude/skills/${SKILL}" "${HOME}/.agents/skills/${SKILL}"
rm -rf "${HOME}/.claude/skills/impeccable-fake"

# The one skill the engine ships itself sits beside them, as a real copy.
readonly OWN_SKILL="${HOME}/.claude/skills/nodramas-config"
assert_is_dir "$OWN_SKILL"
assert_same_content "the engine's own skill is installed" \
  "${REPO}/skills/nodramas-config/SKILL.md" "${OWN_SKILL}/SKILL.md"
# Unless the config repo has its own version, which a run must not write through.
mkdir "${FIXTURE}/agents/skills/nodramas-config"
echo "mine" > "${FIXTURE}/agents/skills/nodramas-config/SKILL.md"
rm -rf "$OWN_SKILL"
playbook > "$LOG" 2>&1
assert_eq "a config repo's own version of that skill wins" "mine" "$(cat "${OWN_SKILL}/SKILL.md")"
rm -rf "${FIXTURE}/agents/skills/nodramas-config"
playbook > "$LOG" 2>&1
assert_is_dir "$OWN_SKILL"

# Migration: a machine that ran the OLD layout has ~/.claude/skills as a whole-dir
# symlink into ~/.agents/skills. The run must turn it back into a REAL directory
# and link each shared skill in — without writing the per-skill links THROUGH the
# old link into the shared layer, and without deleting the link's target. Recreate
# the old layout and let the playbook migrate it.
rm -rf "${HOME}/.claude/skills"
ln -s "${HOME}/.agents/skills" "${HOME}/.claude/skills"
playbook > "$LOG" 2>&1
assert_is_dir "${HOME}/.claude/skills"
assert_symlink_to "${HOME}/.claude/skills/${SKILL}" "${HOME}/.agents/skills/${SKILL}"
assert_succeeds "the migration left the shared skill's real content in place" \
  test -f "${HOME}/.agents/skills/${SKILL}/SKILL.md"

# The regression this design exists to prevent: delete the checkout, keep working.
# Both repos, not just the engine — a link into the config repo would be the same
# bug wearing different clothes. Per-skill links point into ~/.agents, never a repo.
assert_empty "nothing in \$HOME points into the engine repo" \
  "$(links_pointing_at "$REPO")"
assert_empty "nothing in \$HOME points into the config repo" \
  "$(links_pointing_at "$FIXTURE")"

# =============================================================================
section "4. Executable bits survive the copy"
# =============================================================================
assert_executable "${HOME}/.claude/statusline-command.sh"
assert_succeeds "settings.json is valid JSON" \
  python3 -c "import json;json.load(open('${HOME}/.claude/settings.json'))"

# ~/.claude/hooks belongs to whatever installs and versions its own hook there.
# Managing that directory would ship a stale copy back over it on every run —
# and when it pruned, delete the tool's hook outright.
assert_empty "the playbook does not manage ~/.claude/hooks" \
  "$(grep -E '^\s*-\s*src:\s*"claude/hooks"' "${FIXTURE}/config.yml" || true)"

# =============================================================================
section "5. The shell actually works"
# =============================================================================
assert_succeeds "the installed .zshrc sources cleanly in a pristine zsh" \
  zsh -f -c "source ${HOME}/.zshrc"

# Ask the shell for one value, with everything the startup prints thrown away.
# Without the redirect, a banner from any module (oh-my-zsh's compaudit warning,
# say) lands in the captured output and gets compared against the value — the
# assertion then fails for a reason that has nothing to do with what it tests.
# Startup noise has an assertion of its own, below.
zsh_value() { # zsh-expression
  zsh -f -c "source '${HOME}/.zshrc' > /dev/null 2>&1; ${1}"
}

# The zsh_value arguments below are zsh source, single-quoted so that BASH leaves
# them alone and zsh is the one that expands them. That is the intent, not a bug —
# hence the SC2016 waivers.

# oh-my-zsh owns the git aliases. Redefining gp in the aliases module once
# silently turned `git push` into `git pull`, which is why the fixture ships an
# aliases module and lint-config.sh checks it.
assert_eq "gp is still git push (oh-my-zsh wins)" "gp='git push'" \
  "$(zsh_value 'alias gp')"
# shellcheck disable=SC2016
assert_eq "oh-my-zsh is loaded" "${HOME}/.oh-my-zsh" \
  "$(zsh_value 'printf "%s" "${ZSH:-}"')"
# The whole chain ran, not just the first module that didn't fail.
# shellcheck disable=SC2016
assert_eq "every shell module is sourced, in order" "1" \
  "$(zsh_value 'printf "%s" "${NODRAMAS_FIXTURE_DOOMED:-}"')"
# LC_ALL overrides every other LC_*, and naming a locale a minimal Linux hasn't
# generated warns on every shell start — so no module may force-export it.
#
# With LC_ALL stripped from the environment first: the macOS CI runner exports
# LC_ALL=en_US.UTF-8 itself, and zsh inherits it. Reading it back without this
# tests what the runner did, not what our config did.
assert_empty "LC_ALL is not force-exported" \
  "$(env -u LC_ALL zsh -f -c "source '${HOME}/.zshrc' > /dev/null 2>&1; printf '%s' \"\${LC_ALL:-}\"")"
assert_empty "the shell starts without warnings" \
  "$(zsh -f -c "source ${HOME}/.zshrc" 2>&1)"

# =============================================================================
section "6. Backups happen before anything is overwritten"
# =============================================================================
assert_is_dir "${HOME}/.dotfiles-backup/.git"
assert_succeeds "the backup repo has at least one commit" \
  git -C "${HOME}/.dotfiles-backup" rev-parse HEAD
# The bug: ~/.gitconfig turns on commit signing, the backup's own commit inherits
# it, and on a machine with no key yet — a new one — it dies. Here there is no
# key, so a passing commit proves signing is off for this repo.
assert_absent "${HOME}/.ssh/id_ed25519.pub" "this machine has no signing key (the bug's precondition)"
assert_succeeds "the backup still commits without a signing key" \
  git -C "${HOME}/.dotfiles-backup" log -1 --format=%H
# Nothing is asserted about the CONTENTS of the first snapshot on purpose: this
# machine had no ~/.zshrc before the first run, and a snapshot of a file that did
# not exist yet would be an invention. Backing up what is actually there is the
# behaviour — the snapshot of a managed path is checked after the next run, below,
# once there is one to snapshot.

# =============================================================================
section "7. Re-running changes nothing"
# =============================================================================
playbook > "$LOG" 2>&1
playbook > "$LOG" 2>&1
assert_eq "a repeat run reports changed=0" "0" "$(recap_field changed "$LOG")"
assert_eq "a repeat run reports failed=0" "0" "$(recap_field failed "$LOG")"

# Now that the machine has the files, the run before this one had something to
# snapshot. The backup role reads the same manifest the other roles apply, so a
# new entry in the config repo is backed up without anyone remembering to add it
# — this is the check that that wiring is real.
assert_succeeds "the backup snapshotted a managed path once the machine had one" \
  test -e "${HOME}/.dotfiles-backup/.zshrc"
assert_succeeds "and it stored the content, not a link into a repo" \
  test -f "${HOME}/.dotfiles-backup/.zshrc"

# =============================================================================
section "8. Stale files are pruned"
# =============================================================================
# A shell module deleted from the config repo would otherwise sit in
# ~/.config/shell and be sourced on every shell start, forever. A deleted skill
# would still be offered — and pruning only files leaves a hollow skill/ directory
# that Claude still scans.
#
# The deletion happens in the FIXTURE, not in $HOME: pruning is about the repo no
# longer shipping a file, and planting one on the machine would test something
# else entirely. The fixture ships 30-doomed.sh for exactly this, and it is put
# back below — case 10 proves the checkout came out unchanged, and that has to
# include this.
cp "${FIXTURE}/dotfiles/shell/${DOOMED}" "${LOG%/*}/doomed.bak"
rm -f "${FIXTURE}/dotfiles/shell/${DOOMED}"
mkdir -p "${FIXTURE}/agents/skills/doomed-skill"
echo "gone" > "${FIXTURE}/agents/skills/doomed-skill/SKILL.md"
playbook > "$LOG" 2>&1
assert_succeeds "a skill the config repo ships is deployed" \
  test -f "${HOME}/.agents/skills/doomed-skill/SKILL.md"
# It is also linked into Claude's skills dir, right where Claude looks.
assert_symlink_to "${HOME}/.claude/skills/doomed-skill" "${HOME}/.agents/skills/doomed-skill"

rm -rf "${FIXTURE}/agents/skills/doomed-skill"
playbook > "$LOG" 2>&1
assert_absent "${HOME}/.config/shell/${DOOMED}" \
  "a module the config repo no longer ships is removed"
assert_absent "${HOME}/.agents/skills/doomed-skill" \
  "a skill the config repo no longer ships is removed, directory and all"
# And its per-skill link in Claude's dir goes with it — no dangling link left over.
assert_absent "${HOME}/.claude/skills/doomed-skill" \
  "the dropped skill's link in Claude's dir is pruned too"
assert_succeeds "the skills that remain are untouched" \
  test -f "${HOME}/.agents/skills/${SKILL}/SKILL.md"
assert_symlink_to "${HOME}/.claude/skills/${SKILL}" "${HOME}/.agents/skills/${SKILL}"

# Put the fixture back before anything fingerprints it.
cp "${LOG%/*}/doomed.bak" "${FIXTURE}/dotfiles/shell/${DOOMED}"
playbook > "$LOG" 2>&1
assert_succeeds "restoring the module to the config repo puts it back on the machine" \
  test -f "${HOME}/.config/shell/${DOOMED}"

# nvim writes lazy-lock.json into its own config dir, so that tree must NOT prune.
echo '{"local":"state"}' > "${HOME}/.config/nvim/some-local-state.json"
playbook > "$LOG" 2>&1
assert_succeeds "nvim's own files are left alone (prune is off there)" \
  test -f "${HOME}/.config/nvim/some-local-state.json"
rm -f "${HOME}/.config/nvim/some-local-state.json"

# =============================================================================
section "9. Copying never writes through a symlink into the repo"
# =============================================================================
# The migration hazard: every destination used to be a symlink into the checkout.
# Copy onto one and you write THROUGH it — silently editing the repo instead of
# the machine. Recreate the old layout and prove the run replaces the link.
readonly TRACKED="${FIXTURE}/dotfiles/zsh/zshrc"
sha() { hash_file "$1" | cut -d' ' -f1; }

original="$(sha "$TRACKED")"
cp "$TRACKED" "${LOG%/*}/zshrc.orig"

# First, show the hazard is real rather than taking it on faith: with the old
# layout in place, appending to ~/.zshrc edits the file in the repo.
rm -f "${HOME}/.zshrc"
ln -s "$TRACKED" "${HOME}/.zshrc"
printf '\n# machine-local edit\n' >> "${HOME}/.zshrc"
assert_eq "writing through the old symlink really does reach the repo" \
  "changed" "$([[ "$(sha "$TRACKED")" == "$original" ]] && echo unchanged || echo changed)"

# Now put the machine back into the old layout and let the playbook migrate it.
cp "${LOG%/*}/zshrc.orig" "$TRACKED"
rm -f "${HOME}/.zshrc"
ln -s "$TRACKED" "${HOME}/.zshrc"

playbook > "$LOG" 2>&1
assert_is_file "${HOME}/.zshrc"
assert_eq "the run replaced the symlink without writing through it" "$original" "$(sha "$TRACKED")"

# =============================================================================
section "10. The playbook never writes into either repo"
# =============================================================================
assert_eq "the checkout — engine and fixture — is byte-for-byte what it was" \
  "$REPO_BEFORE" "$(repo_fingerprint)"

# =============================================================================
section "11. Still idempotent after all that"
# =============================================================================
playbook > "$LOG" 2>&1
assert_eq "changed=0" "0" "$(recap_field changed "$LOG")"
assert_eq "failed=0" "0" "$(recap_field failed "$LOG")"

# =============================================================================
section "12. Capture is the faithful reverse of a run"
# =============================================================================
# make pull copies the machine's config back into the CONFIG repo. Right after a
# clean deploy the machine IS the config repo, so a faithful capture must change
# nothing — neither the fingerprint nor its git state. This is what makes the pull
# direction safe to run: it can only ever surface a real difference, never invent
# one. (cd for ansible.cfg, same reason as playbook().)
capture() {
  (cd "$REPO" && ansible-playbook playbooks/capture.yml -e config_root="$FIXTURE")
}
before_capture="$(repo_fingerprint)"
capture > "$LOG" 2>&1
assert_eq "capture after a clean deploy runs without failure" "0" \
  "$(recap_field failed "$LOG")"
# Pull names where it wrote and how that path was chosen, so you diff the repo you
# meant to — the fix for "I ran make pull and don't know if it landed anywhere."
assert_succeeds "capture names the config repo it wrote to, and how it was resolved" \
  grep -q "resolved via" "$LOG"
assert_eq "capture pulls nothing back that isn't already in the repo" \
  "$before_capture" "$(repo_fingerprint)"

# And it genuinely captures a real change: plant one in the machine's copy, pull,
# and it must land in the config repo's source file.
marker="# captured from the machine $$"
printf '%s\n' "$marker" >> "${HOME}/.gitconfig"
capture > "$LOG" 2>&1
assert_succeeds "a change made on the machine reaches the config repo via capture" \
  grep -qF "$marker" "${FIXTURE}/dotfiles/git/gitconfig"

# Undo it, both sides, and prove the fixture is back to what it was. Everything
# after this depends on it.
cp "${LOG%/*}/zshrc.orig" "${FIXTURE}/dotfiles/zsh/zshrc"
"$PY" - "${FIXTURE}/dotfiles/git/gitconfig" "$marker" <<'PY'
import pathlib, sys
p = pathlib.Path(sys.argv[1])
p.write_text(''.join(l for l in p.read_text().splitlines(True) if l.strip() != sys.argv[2]))
PY
playbook > "$LOG" 2>&1
assert_eq "the fixture is back to what it was before capture" \
  "$REPO_BEFORE" "$(repo_fingerprint)"

# =============================================================================
section "13. Preflight explains a config that isn't usable"
# =============================================================================
# The engine ships no config, so "your config is missing or wrong" is its most
# likely failure by a distance — and the one a new user hits first. Each rule
# gets its own case, against a fixture broken in exactly one way.
#
# Broken configs are derived here, never committed: one fixture stays the single
# source of truth, and a committed broken copy would drift out of sync with it
# the first time the real one changed shape.
BROKEN_DIR="$(mktemp -d)"

# Copy the fixture and break exactly one thing. Prints the path.
break_fixture() { # name command...
  local dir="${BROKEN_DIR}/$1"
  shift
  mkdir -p "$dir"
  cp -R "${FIXTURE}/." "$dir/"
  (cd "$dir" && "$@") > /dev/null 2>&1
  printf '%s' "$dir"
}

# Preflight is tagged `always`, so --tags dotfiles still runs it — and --check
# means a config that IS usable changes nothing on the machine on the way past.
preflight_output() { # config_root
  (cd "$REPO" && ansible-playbook playbooks/main.yml --check --tags dotfiles \
    -e config_root="$1") 2>&1
}

# name, config_root, and a string the message must contain. The string matters as
# much as the failure: "it failed" is not the feature, "it told you what to do"
# is.
assert_preflight_fails() { # name config_root expected_substring
  local out
  out="$(preflight_output "$2")"
  if [[ "$out" == *"$3"* ]]; then
    _pass "$1"
  elif grep -q 'failed=1\|fatal:' <<< "$out"; then
    _fail "$1" "failed, but the message never said '${3}':
       $(grep -A4 'fatal:' <<< "$out" | head -5)"
  else
    _fail "$1" "the run did not fail at all"
  fi
}

assert_preflight_fails "a config_root that doesn't exist names all four ways to set one" \
  "${BROKEN_DIR}/not-here" "NODRAMAS_CONFIG"
assert_preflight_fails "a config_root that doesn't exist points at make scaffold" \
  "${BROKEN_DIR}/not-here" "make scaffold"

assert_preflight_fails "a missing config.yml is named, with the layout" \
  "$(break_fixture no-manifest rm -f config.yml)" "config.yml"
assert_preflight_fails "a missing packages.yml is named" \
  "$(break_fixture no-packages rm -f packages.yml)" "packages.yml"

assert_preflight_fails "a missing required key is named" \
  "$(break_fixture no-key "$PY" -c "
import pathlib
p = pathlib.Path('config.yml')
p.write_text(p.read_text().replace('claude_trees: []', ''))")" \
  "claude_trees"

assert_preflight_fails "a src that doesn't exist is named, with where it was expected" \
  "$(break_fixture missing-src rm -f dotfiles/zsh/zshrc)" "zsh/zshrc"

# Every miss in one message, not the first: the user should be able to create
# every missing file from a single run.
missing_two="$(break_fixture missing-srcs rm -f dotfiles/zsh/zshrc dotfiles/git/ignore)"
out_two="$(preflight_output "$missing_two")"
assert_true "every missing src is reported, not just the first" \
  "$([[ "$out_two" == *"zsh/zshrc"* && "$out_two" == *"git/ignore"* ]] && echo 0 || echo 1)" \
  "one run must show every file to create; got:
       $(grep -A8 'fatal:' <<< "$out_two" | head -8)"

# A dest inside a repo is the write-through bug the copy design exists to
# prevent, and a dest outside $HOME means this playbook is writing to somebody
# else's machine state.
assert_preflight_fails "a dest outside \$HOME is refused" \
  "$(break_fixture dest-escape "$PY" -c "
import pathlib
p = pathlib.Path('config.yml')
p.write_text(p.read_text().replace('{{ home_dir }}/.zshrc', '/etc/zshrc'))")" \
  "/etc/zshrc"

assert_preflight_fails "a dest inside a repo is refused, and says why" \
  "$(break_fixture dest-in-repo "$PY" -c "
import pathlib
p = pathlib.Path('config.yml')
p.write_text(p.read_text().replace('{{ home_dir }}/.zshrc', '${REPO}/dotfiles/zshrc'))")" \
  "overwrite the repo"

# And the control: the unbroken fixture passes all of it. Without this, every
# assertion above would still pass if preflight simply always failed.
out_ok="$(preflight_output "$FIXTURE")"
assert_true "the unbroken fixture passes preflight" \
  "$(grep -q 'failed=0' <<< "$out_ok" && echo 0 || echo 1)" \
  "$(grep -A4 'fatal:' <<< "$out_ok" | head -5)"
assert_true "preflight says what it is about to apply" \
  "$([[ "$out_ok" == *"Config OK"* ]] && echo 0 || echo 1)"
# It names the config repo AND how it was resolved — the line that makes a
# wrong-repo pick obvious instead of silent. preflight_output passes -e, so the
# source must read exactly that.
assert_true "preflight says which config it read and how it was resolved" \
  "$([[ "$out_ok" == *"$FIXTURE"* && "$out_ok" == *"resolved via explicit -e config_root="* ]] && echo 0 || echo 1)" \
  "expected the path and 'resolved via explicit -e config_root=' in:
       $(grep -i 'config ok' <<< "$out_ok" | head -2)"

# =============================================================================
section "14. make requirements explains itself with no config at all"
# =============================================================================
# The one thing that must work on a machine with nothing: it is what a new user
# runs to find out what this wants from them. It explains; it never judges.
req_output="$( (cd "$REPO" && ansible-playbook playbooks/requirements.yml \
  -e config_root="${BROKEN_DIR}/not-here") 2>&1)"
assert_true "it exits 0 with no config whatsoever" \
  "$(grep -q 'failed=0' <<< "$req_output" && echo 0 || echo 1)" \
  "$(tail -5 <<< "$req_output")"
for want in "config.yml" "packages.yml" "make scaffold" "NODRAMAS_CONFIG" "MISSING"; do
  assert_true "it mentions ${want}" \
    "$([[ "$req_output" == *"$want"* ]] && echo 0 || echo 1)"
done

# Against a real config it reports what that config provides, rather than the
# same generic wall of text.
req_ok="$( (cd "$REPO" && ansible-playbook playbooks/requirements.yml \
  -e config_root="$FIXTURE") 2>&1)"
assert_true "it exits 0 against a good config too" \
  "$(grep -q 'failed=0' <<< "$req_ok" && echo 0 || echo 1)"
assert_true "it lists the paths that config actually names" \
  "$([[ "$req_ok" == *"zsh/zshrc"* ]] && echo 0 || echo 1)"

rm -rf "$BROKEN_DIR"

# =============================================================================
section "15. bootstrap --config-repo fetches the config itself"
# =============================================================================
# The one-command path for a bare machine: bootstrap clones the config repo from
# git, then runs. clone_repo is tested directly rather than through a full
# bootstrap — the main() guard makes bootstrap.sh sourceable, so its functions run
# without kicking off a real (slow, network) install. Everything here works on a
# git repo built from the fixture and served over a file:// URL, so it needs no
# network and no remote.
CFGSRC="$(mktemp -d)/cfgsrc"
cp -R "$FIXTURE" "$CFGSRC"
(
  cd "$CFGSRC" \
    && git init -q -b main \
    && git -c commit.gpgsign=false -c user.name=t -c user.email=t@t add -A \
    && git -c commit.gpgsign=false -c user.name=t -c user.email=t@t commit -qm init
) > /dev/null 2>&1
readonly CFGURL="file://${CFGSRC}"

# Clone into a directory that isn't there: the from-scratch case.
DEST_NEW="$(mktemp -d)/landing"
# shellcheck source=/dev/null
( source "${REPO}/bootstrap.sh"; set +e; clone_repo "$CFGURL" "$DEST_NEW" ) > /dev/null 2>&1
assert_succeeds "clones a config repo that isn't on the machine yet" \
  test -f "${DEST_NEW}/config.yml"
assert_succeeds "the clone is a real checkout, not a bare mirror" \
  test -d "${DEST_NEW}/dotfiles"

# Run it again at the same path: updates instead of failing, and never touches
# what's already there. This is what makes re-running bootstrap safe.
rerun_status=0
# shellcheck source=/dev/null
( source "${REPO}/bootstrap.sh"; set +e; clone_repo "$CFGURL" "$DEST_NEW" ) > /dev/null 2>&1 \
  || rerun_status=$?
assert_eq "a second --config-repo into the same dir updates, not errors" "0" "$rerun_status"
assert_succeeds "the config is still there after the update" \
  test -f "${DEST_NEW}/config.yml"

# Refuse to clone over a directory that exists but isn't a git repo — clobbering
# it would be the kind of surprise this whole project is named against.
DEST_OCCUPIED="$(mktemp -d)/occupied"
mkdir -p "$DEST_OCCUPIED"
echo "not a repo" > "${DEST_OCCUPIED}/something"
occupied_status=0
# shellcheck source=/dev/null
( source "${REPO}/bootstrap.sh"; set +e; clone_repo "$CFGURL" "$DEST_OCCUPIED" ) > /dev/null 2>&1 \
  || occupied_status=$?
assert_true "refuses to clone over a non-git directory" \
  "$([[ $occupied_status -ne 0 ]] && echo 0 || echo 1)" \
  "it should have failed rather than overwrite ${DEST_OCCUPIED}"

# The two flags do one job two ways; giving both is a contradiction. This fails
# in parse_args, before a single tool is installed — so the check is also proof
# the argument handling rejects it up front, not half way through a run.
both_out="$("${REPO}/bootstrap.sh" --config "$FIXTURE" --config-repo "$CFGURL" 2>&1 || true)"
assert_true "--config and --config-repo together is refused, fast" \
  "$([[ "$both_out" == *"pass one"* ]] && echo 0 || echo 1)" \
  "got: $(tail -1 <<< "$both_out")"

# And --config-repo with nothing after it names what it wanted.
noval_out="$("${REPO}/bootstrap.sh" --config-repo 2>&1 || true)"
assert_true "--config-repo with no URL says it needs one" \
  "$([[ "$noval_out" == *"git URL"* ]] && echo 0 || echo 1)" \
  "got: $(tail -1 <<< "$noval_out")"

# Piped via stdin — `curl | bash` — there is no file, so BASH_SOURCE is empty.
# That once tripped `set -u` with "unbound variable" before a single line ran.
# Feed the script in on stdin with an arg that fails fast in parse_args, and prove
# the crash is gone and control reached the parser. This is the exact bug report.
# shellcheck disable=SC2002  # the pipe is what is under test
piped_out="$(cat "${REPO}/bootstrap.sh" | bash -s -- --config-repo 2>&1 || true)"
assert_true "piped via stdin, no 'unbound variable' from BASH_SOURCE" \
  "$([[ "$piped_out" != *"unbound variable"* ]] && echo 0 || echo 1)" \
  "got: $piped_out"
assert_true "piped via stdin, main still runs and reaches arg parsing" \
  "$([[ "$piped_out" == *"git URL"* ]] && echo 0 || echo 1)" \
  "got: $(tail -1 <<< "$piped_out")"

# The piped path also has to fetch the ENGINE: curl|bash has bootstrap.sh but none
# of the playbooks or roles it runs. ensure_engine clones them. Test it against a
# git repo built from this very engine, served over file:// — no network.
ENGSRC="$(mktemp -d)/engsrc"
cp -R "$REPO" "$ENGSRC"
rm -rf "${ENGSRC}/.git"
(
  cd "$ENGSRC" \
    && git init -q -b main \
    && git -c commit.gpgsign=false -c user.name=t -c user.email=t@t add -A \
    && git -c commit.gpgsign=false -c user.name=t -c user.email=t@t commit -qm init
) > /dev/null 2>&1
ENGDEST="$(mktemp -d)/enginedest"
# REPO_DIR is forced empty inside the subshell to stand in for the piped case,
# where there is no checkout on disk. NODRAMAS_ENGINE_URL is read at source time,
# so it's exported before the source.
# shellcheck source=/dev/null
(
  export NODRAMAS_ENGINE_URL="file://${ENGSRC}" NODRAMAS_ENGINE="$ENGDEST"
  source "${REPO}/bootstrap.sh"
  set +e
  # shellcheck disable=SC2034  # read by ensure_engine, in the sourced file
  REPO_DIR=""
  ensure_engine
) > /dev/null 2>&1
assert_succeeds "ensure_engine clones the engine when no checkout is present" \
  test -f "${ENGDEST}/playbooks/main.yml"

# The installer runs non-interactively, so it aborts on a machine where nobody has
# typed a password yet. ensure_sudo must ask first, and only when it has to. sudo
# is a stub: `-n` answers "password needed" or not, and every call is logged.
SUDO_STUB="$(mktemp -d)"
cat > "${SUDO_STUB}/sudo" <<'STUB'
#!/bin/sh
echo "$*" >> "$SUDO_LOG"
[ "$1" = "-n" ] && exit "$SUDO_NEEDS_PASSWORD"
exit 0
STUB
chmod +x "${SUDO_STUB}/sudo"
sudo_calls() { # needs_password(0/1)
  local log="${SUDO_STUB}/log"
  : > "$log"
  # shellcheck source=/dev/null disable=SC2030
  (
    export PATH="${SUDO_STUB}:${PATH}" SUDO_LOG="$log" SUDO_NEEDS_PASSWORD="$1"
    unset SUDO_ASKPASS
    source "${REPO}/bootstrap.sh"
    ensure_sudo
  ) > /dev/null 2>&1
  tr '\n' ';' < "$log"
}
assert_eq "asks for the password before Homebrew's installer needs it" \
  "-n true;-v;" "$(sudo_calls 1)"
assert_eq "doesn't ask when sudo needs no password" "-n true;" "$(sudo_calls 0)"

# The same problem inside the playbook, where there is no terminal at all: brew
# calls sudo for a .pkg cask, and SUDO_ASKPASS is how it asks. The suite installs
# no casks, so check the helper and its wiring. osascript is a stub: macOS's own
# would put a window on screen and wait.
ASKPASS="${REPO}/scripts/sudo-askpass.sh"
assert_executable "$ASKPASS"
assert_succeeds "the cask task tells sudo how to ask" \
  grep -q 'SUDO_ASKPASS: "{{ sudo_askpass }}"' "${REPO}/roles/packages/tasks/main.yml"
# The stub never reads the AppleScript, so have macOS compile the real one.
if command -v osacompile > /dev/null 2>&1; then
  sed -n "/APPLESCRIPT' && exit 0$/,/^APPLESCRIPT$/p" "$ASKPASS" | sed '1d;$d' \
    > "${SUDO_STUB}/ask.applescript"
  assert_succeeds "the password window's AppleScript compiles" \
    osacompile -o "${SUDO_STUB}/ask.scpt" "${SUDO_STUB}/ask.applescript"
fi
printf '#!/bin/sh\ncat > /dev/null\necho "a pass  word"\n' > "${SUDO_STUB}/osascript"
chmod +x "${SUDO_STUB}/osascript"
# shellcheck disable=SC2031
assert_eq "the helper hands sudo exactly what was typed" 'a pass  word' \
  "$(env PATH="${SUDO_STUB}:${PATH}" "$ASKPASS" 'Password:' 2> /dev/null)"
printf '#!/bin/sh\ncat > /dev/null\nexit 1\n' > "${SUDO_STUB}/osascript"
cancel_status=0
# shellcheck disable=SC2031
env PATH="${SUDO_STUB}:${PATH}" "$ASKPASS" 'Password:' > /dev/null 2>&1 || cancel_status=$?
assert_eq "cancelling the window fails instead of sending an empty password" \
  "1" "$cancel_status"
rm -rf "$SUDO_STUB"

# next-steps.md is printed after a successful run. glow is a stub that echoes its
# stdin, and stdin here is a pipe, as under curl | bash: real glow would then read
# the pipe rather than a file argument, and print the rest of bootstrap.sh.
NEXT_DIR="$(mktemp -d)"
mkdir "${NEXT_DIR}/bin" "${NEXT_DIR}/config"
printf '#!/bin/sh\necho rendered; cat\n' > "${NEXT_DIR}/bin/glow"
chmod +x "${NEXT_DIR}/bin/glow"
next_steps() { # playbook args...
  # shellcheck source=/dev/null disable=SC2030,SC2031
  echo "not the file" | (
    export PATH="${NEXT_DIR}/bin:${PATH}" NODRAMAS_CONFIG="${NEXT_DIR}/config"
    source "${REPO}/bootstrap.sh"
    show_next_steps "$@"
  ) 2>&1
}
assert_empty "no next-steps.md prints nothing, and is not an error" "$(next_steps || echo failed)"
echo "sign in to things" > "${NEXT_DIR}/config/next-steps.md"
assert_eq "next-steps.md is shown through glow" $'rendered\nsign in to things' \
  "$(next_steps | tail -2)"
printf '#!/bin/sh\nexit 1\n' > "${NEXT_DIR}/bin/glow"
assert_eq "it falls back to plain text when glow fails" "sign in to things" \
  "$(next_steps | tail -1)"
assert_empty "a dry run has no next steps" "$(next_steps --check --diff)"
rm -rf "$NEXT_DIR"

rm -rf "$(dirname "$CFGSRC")" "$(dirname "$DEST_NEW")" "$(dirname "$DEST_OCCUPIED")" \
  "$(dirname "$ENGSRC")" "$(dirname "$ENGDEST")"

# =============================================================================
section "16. A scaffolded config folder is a git repo"
# =============================================================================
SCAFFOLDED="$(mktemp -d)/config"
"${REPO}/scripts/scaffold.sh" "$SCAFFOLDED" > "$LOG" 2>&1
assert_eq "scaffold makes the config folder a git repo" "true" \
  "$(git -C "$SCAFFOLDED" rev-parse --is-inside-work-tree 2>&1)"
assert_empty "with no remote, so nothing is uploaded unasked" "$(git -C "$SCAFFOLDED" remote)"
assert_succeeds "its manifest keeps ~/.claude/skills a real directory" \
  grep -q '^claude_skill_dir:' "${SCAFFOLDED}/config.yml"
assert_eq "compare says a repo with no commits needs one" "1" \
  "$("${REPO}/scripts/compare.sh" "$SCAFFOLDED" 2>&1 | grep -c 'no commits yet')"
rm -rf "$(dirname "$SCAFFOLDED")"

# =============================================================================
section "17. Compare finds what isn't saved, and changes nothing"
# =============================================================================
CMP_DIR="$(mktemp -d)"
CMP="${CMP_DIR}/config"
cp -R "$FIXTURE" "$CMP"
cmp_commit() {
  git -C "$CMP" add -A
  git -C "$CMP" -c commit.gpgsign=false -c user.name=t -c user.email=t@t commit -q -m "$1"
}
assert_eq "compare says a folder that is not a git repo should be one" "1" \
  "$("${REPO}/scripts/compare.sh" "$CMP" 2>&1 | grep -c 'not a git repo yet')"
git -C "$CMP" init -q -b main
cmp_commit one
playbook > "$LOG" 2>&1

# The repo moves on and this machine doesn't: aliases is only behind, zshrc is
# behind and edited too, and starship is edited and current.
echo '# added in the repo later' >> "${CMP}/dotfiles/shell/20-aliases.sh"
echo '# added in the repo later' >> "${CMP}/dotfiles/zsh/zshrc"
cmp_commit two
echo '# typed on the machine' >> "${HOME}/.zshrc"
echo '# typed on the machine' >> "${HOME}/.config/shell/900-starship.sh"
echo '# new on the machine' > "${HOME}/.config/shell/99-mine.sh"
home_state() { hash_file "${HOME}/.zshrc" "${HOME}"/.config/shell/*.sh; }
CMP_HOME_BEFORE="$(home_state)"

# A brew that has one more formula than packages.yml, and one from a tap.
mkdir "${CMP_DIR}/bin"
cat > "${CMP_DIR}/bin/brew" <<'STUB'
#!/bin/sh
case "$*" in
  *--caskroom*) echo /nonexistent ;;
  *--cask*) ;;
  *--full-name*) printf 'zsh\nhtop\nacme/tap/widget\n' ;;
  *) printf 'zsh\nhtop\nwidget\n' ;;
esac
STUB
chmod +x "${CMP_DIR}/bin/brew"
# shellcheck disable=SC2031
CMP_OUT="$(PATH="${CMP_DIR}/bin:${PATH}" "${REPO}/scripts/compare.sh" "$CMP" 2>&1)"
# The lines of one section of the output.
cmp_section() { printf '%s\n' "$CMP_OUT" | awk -v t="$1" 'index($0, t) == 1 { on = 1; next } /^$/ { on = 0 } on'; }

assert_eq "an edited file is listed, with the version it was edited from" \
  "  dotfiles/shell/900-starship.sh
  dotfiles/zsh/zshrc (edited from the older version $(git -C "$CMP" rev-parse --short HEAD~1))" \
  "$(cmp_section 'Edited on this machine')"
assert_eq "a new file in a managed folder is listed" "  dotfiles/shell/99-mine.sh" \
  "$(cmp_section 'New files')"
assert_eq "a file that is only out of date is not offered as an edit" \
  "  dotfiles/shell/20-aliases.sh" "$(cmp_section 'Older here')"
assert_eq "packages that aren't saved are listed, naming a tap" \
  "  htop
  widget (from the tap acme/tap)" "$(cmp_section 'Formulae installed here')"
assert_empty "it never prints what is in a file" \
  "$(printf '%s\n' "$CMP_OUT" | grep 'typed on the machine')"
assert_eq "compare leaves the machine alone" "$CMP_HOME_BEFORE" "$(home_state)"
assert_empty "compare leaves the config checkout alone" "$(git -C "$CMP" status --porcelain)"
CMP_TREE="$(printf '%s\n' "$CMP_OUT" | sed -n 's/^Worktree: //p')"
assert_succeeds "the worktree it names can be removed" \
  git -C "$CMP" worktree remove --force "$CMP_TREE"
rm -rf "$CMP_DIR" "$(dirname "$CMP_TREE")" "${HOME}/.config/shell/99-mine.sh"
playbook > "$LOG" 2>&1

# =============================================================================
section "18. A secret never reaches the config repo"
# =============================================================================
SEC_DIR="$(mktemp -d)"
SEC="${SEC_DIR}/config"
cp -R "$FIXTURE" "$SEC"
printf '# mine\n~/.config/shell/91-tokens.sh\n.config/shell/private\n.ssh\n' > "${SEC}/secrets.txt"
sec_run() { # playbook args...
  (cd "$REPO" && ansible-playbook "$@" -e config_root="$SEC") 2>&1
}
sec_lint() { "${REPO}/tests/lint-config.sh" "$SEC" 2>&1; }

# In a folder the repo manages, and prunes: two on the list beside one that isn't.
mkdir -p "${HOME}/.config/shell/private/deep"
echo 'export T=hidden' > "${HOME}/.config/shell/91-tokens.sh"
echo 'hidden' > "${HOME}/.config/shell/private/deep/key"
echo '# keep me' > "${HOME}/.config/shell/92-mine.sh"
sec_run playbooks/capture.yml > "$LOG"
assert_eq "a pull with secrets around works" "0" "$(recap_field failed "$LOG")"
assert_succeeds "it takes the ordinary new file" test -f "${SEC}/dotfiles/shell/92-mine.sh"
assert_empty "and leaves out the secrets beside it" "$(grep -rl hidden "$SEC")"
assert_succeeds "a mode survives that way too" test -x "${SEC}/agents/claude/statusline-command.sh"

rm "${SEC}/dotfiles/shell/92-mine.sh"
sec_run playbooks/main.yml --tags dotfiles > "$LOG"
assert_absent "${HOME}/.config/shell/92-mine.sh" "an ordinary file is still pruned"
assert_succeeds "a secret is not pruned, though the repo doesn't have it" \
  test -f "${HOME}/.config/shell/91-tokens.sh"
assert_succeeds "nor is one in a folder on the list" \
  test -f "${HOME}/.config/shell/private/deep/key"

git -C "$SEC" init -q -b main
git -C "$SEC" add -A
git -C "$SEC" -c commit.gpgsign=false -c user.name=t -c user.email=t@t commit -q -m one
echo '.config/shell/93-late.sh' >> "${SEC}/secrets.txt"
echo 'hidden' > "${HOME}/.config/shell/93-late.sh"
mkdir "${SEC_DIR}/bin"
printf '#!/bin/sh\n' > "${SEC_DIR}/bin/brew"
chmod +x "${SEC_DIR}/bin/brew"
# shellcheck disable=SC2031
SEC_CMP="$(PATH="${SEC_DIR}/bin:${PATH}" "${REPO}/scripts/compare.sh" "$SEC" 2>&1)"
SEC_TREE="$(printf '%s\n' "$SEC_CMP" | sed -n 's/^Worktree: //p')"
assert_succeeds "compare works with secrets around" test -f "${SEC_TREE}/config.yml"
assert_empty "compare copies none of them, even one listed but not committed" \
  "$(grep -rl hidden "$SEC_TREE")"
assert_eq "compare says what it left out" "1" \
  "$(printf '%s\n' "$SEC_CMP" | awk '/^Left out/ { on = 1 } on' | grep -c '93-late.sh')"
git -C "$SEC" worktree remove --force "$SEC_TREE"
rm -rf "$(dirname "$SEC_TREE")" "${HOME}"/.config/shell/{private,91-tokens.sh,93-late.sh}

# Saved on purpose, or by hand. Each breaks one thing in a fresh copy.
sec_break() { # command...
  rm -rf "$SEC"
  cp -R "$FIXTURE" "$SEC"
  (cd "$SEC" && "$@") > /dev/null 2>&1
}
assert_refused() { # name path
  local out
  out="$(preflight_output "$SEC")"
  assert_true "a run refuses ${1}" \
    "$([[ "$out" == *"encrypted secrets backup"* && "$out" == *"$2"* ]] && echo 0 || echo 1)" \
    "$(grep -A4 'fatal:' <<< "$out" | head -5)"
  assert_true "the linter refuses ${1}" "$([[ "$(sec_lint)" == *"FAIL nothing on the secrets list"*"$2"* ]] && echo 0 || echo 1)"
}
SEC_ENTRY='dotfiles_files:\n  - src: "%s"\n    dest: "{{ home_dir }}/%s"\n'
sec_add() { # src dest text
  mkdir -p "$(dirname "dotfiles/$1")"
  printf '%s\n' "$3" > "dotfiles/$1"
  # shellcheck disable=SC2059
  { printf "$SEC_ENTRY" "$1" "$2"; sed '1,/^dotfiles_files:/d' config.yml; } > new.yml
  mv new.yml config.yml
}
sec_break sec_add netrc .netrc 'machine example.com'
assert_refused "a file where passwords are kept" ".netrc"
sec_break sec_add npm .npmrc '//registry.npmjs.org/:_authToken=x'
assert_refused "a settings file with a token in it" ".npmrc"
sec_break sec_add npm .npmrc 'save-exact=true'
assert_true "one without a token is fine" "$([[ "$(sec_lint)" == *"ok   nothing on the secrets list"* ]] && echo 0 || echo 1)"
sec_break sec_add ssh/config .ssh/config 'Host *'
echo .ssh > "${SEC}/secrets.txt"
assert_true "so is ~/.ssh/config, with .ssh on the list" "$([[ "$(sec_lint)" == *"ok   nothing on the secrets list"* ]] && echo 0 || echo 1)"
sec_break sec_add env .env 'EDITOR=nvim'
assert_refused "a usual place" ".env"
echo '!.env' > "${SEC}/secrets.txt"
assert_true "unless secrets.txt says it is no secret" "$([[ "$(sec_lint)" == *"ok   nothing on the secrets list"* ]] && echo 0 || echo 1)"
sec_break bash -c 'echo .config/nvim/init.lua > secrets.txt'
assert_refused "a file of a managed folder that is on the list" "dotfiles/nvim/init.lua"
sec_break bash -c 'mkdir -p dotfiles/aws && echo x > dotfiles/aws/credentials'
assert_refused "one that config.yml doesn't mention" "dotfiles/aws/credentials"
rm -rf "$SEC_DIR"
playbook > "$LOG" 2>&1

# =============================================================================
section "19. The fixture survived the suite"
# =============================================================================
# Everything above ran against it, and several cases deliberately broke and
# restored it. If it did not come out identical, some assertion above tested a
# fixture that had already been mangled by the one before it. Section 15 clones
# the fixture elsewhere and works entirely outside the checkout, so it must not
# move this number either.
assert_eq "the checkout is byte-for-byte what it was at the start" \
  "$REPO_BEFORE" "$(repo_fingerprint)"

summary "Integration"
