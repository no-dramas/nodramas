#!/usr/bin/env bash
#
# Build a starter config repo out of the machine you are standing on.
#
#   scripts/scaffold.sh [DIR]        # or: make scaffold DIR=~/nodramas-config
#
# This engine ships no config: every byte that reaches $HOME comes from a second,
# private repo. This writes the first draft of one.
#
# There is a chicken-and-egg to break. `make pull` copies the machine's config
# into the repo — but only for paths the manifest names, so an empty manifest
# pulls nothing, forever. So the manifest is what gets generated here, from what
# is actually on this machine: probe $HOME against a catalog of well-known paths,
# write an entry for each one that exists, and comment out the rest so adopting a
# tool later is uncommenting a line rather than remembering the syntax.
#
# It writes the manifest, not the files. `make pull` fetches those, and its diff
# is the review step:
#
#   make scaffold DIR=~/nodramas-config
#   ln -s ~/nodramas-config <engine>/config
#   make pull            # fills it in from this machine
#   git diff             # review
#   git commit

set -euo pipefail

SCRIPTS_DIR="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"
REPO_DIR="$(dirname -- "$SCRIPTS_DIR")"
readonly SCRIPTS_DIR REPO_DIR

DIR="${1:-${HOME}/nodramas-config}"

if [[ -t 1 ]]; then
  readonly BOLD=$'\033[1m' DIM=$'\033[2m' RED=$'\033[31m' GREEN=$'\033[32m' RESET=$'\033[0m'
else
  readonly BOLD='' DIM='' RED='' GREEN='' RESET=''
fi
step() { printf '\n%s==>%s %s%s%s\n' "$GREEN" "$RESET" "$BOLD" "$*" "$RESET"; }
info() { printf '    %s\n' "$*"; }
skip() { printf '    %s%s%s\n' "$DIM" "$*" "$RESET"; }
die()  { printf '\n%sError:%s %s\n' "$RED" "$RESET" "$*" >&2; exit 1; }

# Never write into an existing config repo. Its manifest is hand-maintained and
# this would flatten it — and a half-overwritten manifest is worse than none.
if [[ -e "${DIR}/config.yml" ]]; then
  die "${DIR} already has a config.yml — that's a config repo, and this would overwrite its manifest.
       To check it instead:  tests/lint-config.sh ${DIR}
       To see what it's missing:  make requirements CONFIG=${DIR}"
fi

# The catalog: kind|src|path-relative-to-$HOME|prune|mode
#
# Well-known paths, not an exhaustive one. Anything here that exists on this
# machine becomes a live entry; anything that doesn't becomes a commented one, so
# the file doubles as the list of what this could manage.
#
# `prune` deletes files at the destination the repo no longer ships. It is on
# only where a leftover file is actively harmful: a shell module deleted from the
# repo would otherwise be sourced on every shell start forever, and a deleted
# skill would still be offered to every agent. It is off for nvim, which writes
# lazy-lock.json back into its own config dir — the copy already resets that, and
# deleting what nvim put there is a step too far.
#
# A pipe-delimited list, not an associative array: /bin/bash on macOS is 3.2 and
# has none.
CATALOG="
dotfiles_files|zsh/zshrc|.zshrc||
dotfiles_files|git/gitconfig|.gitconfig||
dotfiles_files|git/ignore|.config/git/ignore||
dotfiles_files|starship/starship.toml|.config/starship.toml||
dotfiles_files|ghostty/config|.config/ghostty/config||
dotfiles_files|kitty/kitty.conf|.config/kitty/kitty.conf||
dotfiles_files|alacritty/alacritty.toml|.config/alacritty/alacritty.toml||
dotfiles_files|wezterm/wezterm.lua|.config/wezterm/wezterm.lua||
dotfiles_files|tmux/tmux.conf|.tmux.conf||
dotfiles_files|bat/config|.config/bat/config||
dotfiles_files|lazygit/config.yml|.config/lazygit/config.yml||
dotfiles_files|lazydocker/config.yml|.config/lazydocker/config.yml||
dotfiles_files|btop/btop.conf|.config/btop/btop.conf||
dotfiles_files|mise/config.toml|.config/mise/config.toml||
dotfiles_files|hunk/config.toml|.config/hunk/config.toml||
dotfiles_files|worktrunk/config.toml|.config/worktrunk/config.toml||
dotfiles_files|herdr/config.toml|.config/herdr/config.toml||
dotfiles_files|zed/settings.json|.config/zed/settings.json||
dotfiles_trees|shell|.config/shell|true|
dotfiles_trees|nvim|.config/nvim|false|
agents_files|AGENTS.md|.agents/AGENTS.md||
agents_trees|skills|.agents/skills|true|
claude_files|claude/settings.json|.claude/settings.json||
claude_files|claude/statusline-command.sh|.claude/statusline-command.sh||0755
"

# --- probe -------------------------------------------------------------------

step "Probing ${HOME} for config worth managing"

emit_entries() { # kind
  local kind="$1" k src rel prune mode dest found=0
  while IFS='|' read -r k src rel prune mode; do
    [[ -n "${k:-}" ]] || continue
    [[ "$k" == "$kind" ]] || continue
    dest="{{ home_dir }}/${rel}"

    if [[ -e "${HOME}/${rel}" ]]; then
      found=1
      printf '  - src: "%s"\n' "$src"
      printf '    dest: "%s"\n' "$dest"
      [[ -n "${prune:-}" ]] && printf '    prune: %s\n' "$prune"
      [[ -n "${mode:-}" ]] && printf '    mode: "%s"\n' "$mode"
    else
      # Commented, not dropped: adopting this tool later is uncommenting a line
      # rather than remembering the syntax, and the file doubles as the list of
      # what this could manage.
      printf '  # ~/%s is not on this machine\n' "$rel"
      printf '  # - src: "%s"\n' "$src"
      printf '  #   dest: "%s"\n' "$dest"
      [[ -n "${prune:-}" ]] && printf '  #   prune: %s\n' "$prune"
      [[ -n "${mode:-}" ]] && printf '  #   mode: "%s"\n' "$mode"
    fi
  done <<< "$CATALOG"
  # A key with no live entries still has to be a list — the engine requires all
  # seven present and list-shaped, and [] is how you say "none of these".
  [[ $found -eq 1 ]] || printf '  []\n'
}

live_count=0
while IFS='|' read -r k src rel prune mode; do
  [[ -n "${k:-}" ]] || continue
  if [[ -e "${HOME}/${rel}" ]]; then
    info "found    ~/${rel}"
    live_count=$((live_count + 1))
  else
    skip "absent   ~/${rel}"
  fi
done <<< "$CATALOG"

[[ $live_count -gt 0 ]] || die "found nothing in ${HOME} worth managing. Is this the right machine?"

# --- write -------------------------------------------------------------------

step "Writing ${DIR}"
mkdir -p "$DIR"

{
  cat <<'HEADER'
---
# The manifest: every byte this machine's $HOME gets, and where it comes from.
#
# Generated by `make scaffold` from what was already on this machine. It is a
# first draft — read it, delete what you don't want, uncomment what you do.
#
# The engine (the nodramas repo) reads this file and nothing else to decide what
# to copy. `src` is relative to this repo; `dest` is absolute, under $HOME, and
# inside neither repo.
#
# Both directions read this one file, so they cannot drift:
#   push — `make install` copies this repo onto the machine.
#   pull — `make pull` copies the machine's live config back in here.
#
# The files themselves are not here yet: this is the manifest, and `make pull` is
# what fills it in. That is the order — an empty manifest pulls nothing.
#
# All seven keys must be present and list-shaped, even when empty. Check with:
#   <engine>/tests/lint-config.sh <this directory>

# --- dotfiles ---------------------------------------------------------------
#
# Configs are COPIED into place, not symlinked back to this repo. A symlink farm
# means every machine depends on this checkout staying exactly where it is — move
# it and every link dangles at once. The trade: editing a file in ~ no longer
# edits the repo. Edit here and re-run, or `make pull` before it's overwritten.

# Single files. Use these wherever the destination directory also holds state the
# app writes itself (caches, history, sockets) that must not be touched.
dotfiles_files:
HEADER
  emit_entries dotfiles_files

  cat <<'HEADER'

# Whole directories. `prune` deletes files at the destination this repo no longer
# ships — set it only where a leftover file is actively harmful.
dotfiles_trees:
HEADER
  emit_entries dotfiles_trees

  cat <<'HEADER'

# --- agents -----------------------------------------------------------------
#
# The shared, harness-agnostic layer (AGENTS.md, skills/) lands in ~/.agents;
# anything only one harness understands lands in its own home. Adding a second
# harness means a new subdir under agents/ and a new list, not a reshuffle.
agents_files:
HEADER
  emit_entries agents_files

  printf '\nagents_trees:\n'
  emit_entries agents_trees

  cat <<'HEADER'

# ~/.claude is mostly runtime state — projects/, todos/, history.jsonl, caches.
# Only hand-written config goes in it, never the whole directory.
#
# Plugins are deliberately not vendored: settings.json declares them and Claude
# reinstalls them from their sources.
claude_files:
HEADER
  emit_entries claude_files

  cat <<'HEADER'

# ~/.claude/hooks is left unmanaged: herdr installs, versions and overwrites its
# own hook there, so a copy in here would be shipped back over herdr's on every
# run, permanently stale. To manage a hand-written hook, add a tree with
# prune: false, so whatever herdr puts there survives.
claude_trees: []

# Symlinks inside $HOME, so one AGENTS.md and one set of skills serve every
# harness. `src` here is the link target — a path in $HOME that the entries above
# put there — not a file in this repo. Both sides resolve inside $HOME, so
# nothing depends on either repo still being checked out.
claude_symlinks:
  - src: "{{ agents_home }}/AGENTS.md"
    dest: "{{ claude_home }}/CLAUDE.md"

# Skills are linked one by one instead: Claude installs its own into
# ~/.claude/skills, so that has to stay a real directory.
claude_skill_dir:
  source: "{{ agents_home }}/skills"
  dest: "{{ claude_home }}/skills"
HEADER
} > "${DIR}/config.yml"
info "config.yml         ${live_count} live entries, the rest commented out"

# --- packages ----------------------------------------------------------------

# `brew leaves` is what you asked for, not what got dragged in as a dependency —
# the difference between a list you can read and 400 lines of transitive noise.
{
  cat <<'HEADER'
# Everything the engine installs with Homebrew. `state: present`, so a formula
# already on the machine is left alone and a missing one is installed — running
# this on a set-up machine changes nothing.
#
# Generated by `make scaffold` from `brew leaves` and `brew list --cask`: what
# you asked for, not what came along as a dependency.
#
# The rule lint-config.sh enforces: if this repo manages a tool's config, or your
# config invokes the tool, it MUST be listed here. Shipping a config for a tool
# the machine doesn't have is how a new machine ends up half-broken.
homebrew:
  formulae:
HEADER
  if command -v brew > /dev/null 2>&1; then
    { brew leaves 2> /dev/null || true; } | sed 's/^/    - /'
  else
    printf '    # brew was not on PATH when this was generated — add formulae here.\n'
    printf '    - zsh\n'
  fi

  cat <<'HEADER'

  # macOS only — Linuxbrew has no cask support, and the packages role skips these
  # on Linux.
  casks:
HEADER
  if command -v brew > /dev/null 2>&1; then
    casks="$(brew list --cask 2> /dev/null || true)"
    if [[ -n "$casks" ]]; then
      printf '%s\n' "$casks" | sed 's/^/    - /'
    else
      printf '    []\n'
    fi
  else
    printf '    []\n'
  fi
} > "${DIR}/packages.yml"
info "packages.yml       $(grep -c '^    - ' "${DIR}/packages.yml" || echo 0) packages"

# --- the rules that belong to data, not to the engine -------------------------

cat > "${DIR}/.gitignore" <<'EOF'
# Secrets. ~/.zsh_keys holds tokens (GITHUB_PAT and friends) and is sourced by
# dotfiles/shell/90-secrets.sh if it exists. It must never be committed.
.zsh_keys
*.local

# herdr installs, versions and overwrites its own Claude hook — it says so in the
# file's own header. A copy in here would be shipped back over herdr's on every
# run, permanently stale. ~/.claude/hooks is left unmanaged for the same reason.
agents/claude/hooks/

# herdr's runtime state lives beside its config in ~/.config/herdr. Only
# config.toml is worth tracking; the rest is sockets, logs and live session data.
dotfiles/herdr/*.log
dotfiles/herdr/*.sock
dotfiles/herdr/session.json
dotfiles/herdr/release-notes.json

.DS_Store
EOF
info ".gitignore         secrets, and the state apps write next to their config"

# Written with ~ rather than the real paths, deliberately. This README is a file
# in the config repo, and the config repo's own rule is that no tracked file
# bakes in an absolute home path — a generated repo that fails its own linter on
# the first run is a bad first impression and a wrong lesson. `~` is also just
# true for longer: this directory gets cloned onto other machines.
tildefy() { # path
  case "$1" in
    "$HOME") printf '~' ;;
    "$HOME"/*) printf '~%s' "${1#"$HOME"}" ;;
    *) printf '%s' "$1" ;;
  esac
}
DIR_TILDE="$(tildefy "$DIR")"
ENGINE_TILDE="$(tildefy "$REPO_DIR")"
readonly DIR_TILDE ENGINE_TILDE

cat > "${DIR}/README.md" <<EOF
# nodramas-config

My machine's config. Private, and pure data — every byte in here is something
that ends up in \`\$HOME\`.

The code that acts on it is [nodramas](https://github.com/), a separate public
repo. There is no Makefile, no CI and no tests here; the engine owns all of that.

## Layout

\`\`\`
config.yml     the manifest: every src -> dest pair the engine copies
packages.yml   what Homebrew installs
dotfiles/      lands in ~ and ~/.config
agents/        lands in ~/.agents and ~/.claude
\`\`\`

\`config.yml\` is the only file the engine reads to decide what to do. Add a file,
add an entry, and both directions — push and pull — pick it up.

## Using it

The engine finds this repo at \`~/nodramas-config\`, or through a \`config\` symlink
inside its own checkout. From the engine (\`${ENGINE_TILDE}\`):

\`\`\`bash
make check     # dry run: what would change on this machine?
make install   # push this config onto the machine
make pull      # copy the machine's live config back in here, to review
\`\`\`

## Checking a change

The engine ships the linter; point it at this repo:

\`\`\`bash
${ENGINE_TILDE}/tests/lint-config.sh ${DIR_TILDE}
\`\`\`

No secrets, no absolute home paths, every \`src\` exists, every configured tool is
in \`packages.yml\`, shell load order, git aliases out of \`20-aliases.sh\`.

## Rules worth keeping

- **Never commit secrets.** Keep tokens in \`~/.zsh_keys\`, which is gitignored.
- **Never bake absolute home paths in.** Use \`\$HOME\` or \`~\` — these files get
  copied onto machines with a different username.
- **\`prune: true\` only where a stale file is harmful.** It deletes anything at
  the destination this repo no longer ships.
- **Prefer a single file over a whole tree** when the destination directory also
  holds state the app writes itself.
EOF
info "README.md"

if [[ -d "${DIR}/.git" ]]; then
  skip "git            already a repo, left alone"
else
  git -C "$DIR" init -q -b main
  info "git                initialised, nothing committed yet"
fi

# --- what to do with it ------------------------------------------------------

step "Done — ${DIR}"
cat <<EOF

    It has a manifest and no files yet. That is the right order: pull only
    copies paths the manifest names, so the manifest had to come first.

    ${BOLD}1.${RESET} Read the manifest, and say what you actually want:

           \$EDITOR ${DIR}/config.yml

    ${BOLD}2.${RESET} Point the engine at it:

           ln -s ${DIR} ${REPO_DIR}/config

    ${BOLD}3.${RESET} Fill it in from this machine:

           cd ${REPO_DIR} && make pull

    ${BOLD}4.${RESET} Review what it pulled, and keep what you meant to:

           git -C ${DIR} status
           git -C ${DIR} add -A && git -C ${DIR} commit -m "feat: initial config"

    ${BOLD}5.${RESET} Keep a copy off this machine, in a private repo:

           gh repo create nodramas-config --private --source ${DIR} --push

    Check it any time with:  ${REPO_DIR}/tests/lint-config.sh ${DIR}
    See the whole contract:  cd ${REPO_DIR} && make requirements

EOF
