#!/usr/bin/env bash
#
# What is on this machine that the config repo doesn't have yet?
#
#   make compare                     # the config repo a run would use
#   make compare CONFIG=~/other      # another one
#
# It changes neither the machine nor your config checkout. `make pull` writes
# into whatever happens to be checked out; this pulls into a temporary worktree
# of the config repo's default branch, so half-finished work there stays out of
# the comparison. The worktree is left behind to commit from.
#
# Names only, never contents: a config can hold a token, and this output gets
# pasted and logged. Look at one file at a time with `git diff`.

set -euo pipefail

ENGINE="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)"
readonly ENGINE

die() {
  printf 'compare: %s\n' "$1" >&2
  exit 1
}

# The same four ways as inventory/group_vars/all.yml.
config="${1:-${NODRAMAS_CONFIG:-}}"
if [[ -z "$config" ]]; then
  if [[ -e "${ENGINE}/config" ]]; then config="${ENGINE}/config"; else config="${HOME}/nodramas-config"; fi
fi
CONFIG="$(cd -- "$config" 2> /dev/null && pwd -P)" || die "no config repo at ${config}. See: make requirements"
readonly CONFIG
[[ "$(git -C "$CONFIG" rev-parse --show-toplevel 2> /dev/null)" == "$CONFIG" ]] ||
  die "${CONFIG} is not a git repo yet. Make it one: git -C ${CONFIG} init -b main, then commit what is there"
git -C "$CONFIG" rev-parse -q --verify HEAD > /dev/null ||
  die "${CONFIG} has no commits yet, so there is nothing to compare with. Commit what is there first"

# Ansible's own python, for PyYAML. See tests/lint.sh.
command -v ansible > /dev/null 2>&1 || die "Ansible isn't installed. Run make install first"
PY="$(ansible --version | sed -n 's/^[[:space:]]*python version = .*(\(\/[^)]*\))[[:space:]]*$/\1/p')"
readonly PY

heading() { printf '\n%s\n' "$1"; }
# Prints its input as a list, or that there is nothing.
listed() { awk '{ print "  " $0 } END { if (!NR) print "  none" }'; }

# --- which version to compare with -------------------------------------------
base=HEAD
if git -C "$CONFIG" remote get-url origin > /dev/null 2>&1; then
  git -C "$CONFIG" fetch -q origin ||
    printf 'compare: could not fetch, so this compares with the last version fetched\n' >&2
  # Only a clone sets origin/HEAD; a repo made with `git init` has to guess.
  for ref in "$(git -C "$CONFIG" symbolic-ref -q --short refs/remotes/origin/HEAD || true)" origin/main origin/master; do
    if [[ -n "$ref" ]] && git -C "$CONFIG" rev-parse -q --verify "${ref}^{commit}" > /dev/null; then
      base="$ref"
      break
    fi
  done
fi

TMP="$(mktemp -d "${TMPDIR:-/tmp}/nodramas-compare.XXXXXX")"
readonly TMP
readonly TREE="${TMP}/config"
git -C "$CONFIG" worktree prune
git -C "$CONFIG" worktree add -q --detach "$TREE" "$base"

# The manifest can set a mode the repo's copy doesn't have, and that would show
# up as an edit on every machine.
tree_git() { git -C "$TREE" -c core.fileMode=false -c core.quotePath=false "$@"; }

# The list in the checkout may be newer than the one in the worktree.
export NODRAMAS_SECRETS_LIST="${CONFIG}/secrets.txt"

# --- pull, then sort what came back ------------------------------------------
# From the engine's root, because ansible.cfg is only read from the current one.
if ! (cd "$ENGINE" && ansible-playbook playbooks/capture.yml -e "config_root=${TREE}") > "${TMP}/pull.log" 2>&1; then
  tail -25 "${TMP}/pull.log" >&2
  git -C "$CONFIG" worktree remove --force "$TREE"
  die "could not read this machine's config. The whole log: ${TMP}/pull.log"
fi

# A file that differs isn't always one that was edited. When the repo has moved
# on and this machine hasn't been updated, its older copy differs too, and saving
# that would undo the newer change. So a file that matches any earlier version is
# put back, and one that was edited on top of an earlier version says which.
: > "${TMP}/edited"
: > "${TMP}/behind"
: > "${TMP}/new"

closest_version() { # path
  local sha lines best='' fewest=''
  while IFS= read -r sha; do
    lines="$(tree_git diff --numstat "$sha" -- "$1" | awk '{ n += $1 + $2 } END { print n + 0 }')"
    if [[ -z "$fewest" ]] || ((lines < fewest)); then
      fewest="$lines"
      best="$sha"
    fi
  done < <(tree_git log -n 50 --diff-filter=AM --format=%h -- "$1")
  printf '%s' "$best"
}

seen_before() { # path
  [[ -f "${TREE}/$1" && ! -L "${TREE}/$1" ]] || return 1
  [[ -n "$(tree_git log -n 1 --format=%h --find-object="$(tree_git hash-object -- "$1")" -- "$1" 2> /dev/null)" ]]
}

while IFS= read -r -d '' file; do
  if seen_before "$file"; then
    printf '%s\n' "$file" >> "${TMP}/behind"
    tree_git checkout -q -- "$file"
    continue
  fi
  from="$(closest_version "$file")"
  newest="$(tree_git log -n 1 --format=%h -- "$file")"
  if [[ -n "$from" && "$from" != "$newest" ]]; then
    printf '%s (edited from the older version %s)\n' "$file" "$from" >> "${TMP}/edited"
  else
    printf '%s\n' "$file" >> "${TMP}/edited"
  fi
done < <(tree_git diff -z --name-only)

while IFS= read -r -d '' file; do
  if seen_before "$file"; then
    printf '%s (since removed from the repo)\n' "$file" >> "${TMP}/behind"
    rm -f -- "${TREE:?}/${file}"
  else
    printf '%s\n' "$file" >> "${TMP}/new"
  fi
done < <(tree_git ls-files -z --others --exclude-standard)

printf 'Config repo: %s\nCompared with: %s (%s)\nWorktree: %s\n' \
  "$CONFIG" "$base" "$(tree_git rev-parse --short HEAD)" "$TREE"

heading "Not on ${base} yet, in the config checkout itself:"
{
  git -C "$CONFIG" status --porcelain
  git -C "$CONFIG" log --format='commit %h %s' "${base}..HEAD"
} | listed

heading "Edited on this machine:"
listed < "${TMP}/edited"

heading "New files in folders the config repo manages:"
listed < "${TMP}/new"

heading "Older here than in the repo (make install updates these; nothing to save):"
listed < "${TMP}/behind"

# --- packages -----------------------------------------------------------------
BREW="$(command -v brew || true)"
for candidate in /opt/homebrew /usr/local /home/linuxbrew/.linuxbrew; do
  [[ -z "$BREW" && -x "${candidate}/bin/brew" ]] && BREW="${candidate}/bin/brew"
done

if [[ -n "$BREW" ]]; then
  # A package pulled in by another one isn't a choice anybody made.
  "$BREW" list --formula --installed-on-request > "${TMP}/requested" 2> /dev/null ||
    "$BREW" leaves --installed-on-request > "${TMP}/requested"
  "$BREW" list --formula --full-name > "${TMP}/formulae"
  : > "${TMP}/casks"
  [[ "$(uname -s)" != Darwin ]] || "$BREW" list --cask --full-name > "${TMP}/casks"

  "$PY" - "$TREE" "$TMP" "$(uname -s)" <<'PY'
import pathlib, sys, yaml

tree, tmp, system = pathlib.Path(sys.argv[1]), pathlib.Path(sys.argv[2]), sys.argv[3]
wanted = (yaml.safe_load((tree / 'packages.yml').read_text()) or {}).get('homebrew') or {}
bare = lambda name: name.split('/')[-1]
lines = lambda name: (tmp / name).read_text().split()
names = lambda *keys: {bare(n) for k in keys for n in wanted.get(k) or []}

full = {bare(n): n for n in lines('formulae') + lines('casks')}
formulae, casks = {bare(n) for n in lines('formulae')}, {bare(n) for n in lines('casks')}
requested = {bare(n) for n in lines('requested')}

def show(title, found):
    print(f'\n{title}')
    for name in sorted(found):
        tap = full.get(name, name)
        print(f'  {name}' + (f' (from the tap {tap.rsplit("/", 1)[0]})' if '/' in tap else ''))
    if not found:
        print('  none')

show('Formulae installed here, not in packages.yml:',
     requested - names('formulae', 'macos_formulae'))
if system == 'Darwin':
    show('Casks installed here, not in packages.yml:', casks - names('casks'))
    gone = (names('formulae', 'macos_formulae') - formulae) | (names('casks') - casks)
else:
    gone = names('formulae') - formulae
show('In packages.yml, not installed here:', gone)
PY
fi

# --- things nothing manages ---------------------------------------------------
if [[ "$(uname -s)" == Darwin ]]; then
  heading "Apps not installed by Homebrew:"
  # Homebrew leaves a link in the Caskroom to each app it moves. An app that a
  # .pkg installed has none, so it can show up here as well as under casks.
  caskroom="$([[ -z "$BREW" ]] || "$BREW" --caskroom)"
  for app in /Applications/*.app; do
    name="${app##*/}"
    [[ -e "$app" ]] || continue
    if [[ -n "$caskroom" ]] && compgen -G "${caskroom}/*/*/${name// /\\ }" > /dev/null; then continue; fi
    if [[ -e "${app}/Contents/_MASReceipt" ]]; then
      printf '%s (App Store)\n' "$name"
    else
      printf '%s\n' "$name"
    fi
  done | listed
fi

# Read as whole lines: ~/.config/op being one says nothing about ~/.config/opencode.
"$PY" "${ENGINE}/scripts/secret_paths.py" here "$TREE" > "${TMP}/secrets"

heading "In \$HOME, not in config.yml:"
{
  for path in "$HOME"/.config/* "$HOME"/.zprofile "$HOME"/.zshenv "$HOME"/.zlogin \
    "$HOME"/.profile "$HOME"/.bashrc "$HOME"/.bash_profile "$HOME"/.zshrc.local \
    "$HOME"/.claude/agents "$HOME"/.claude/commands "$HOME"/.claude/keybindings.json; do
    [[ -e "$path" ]] || continue
    rel="${path#"$HOME"/}"
    if grep -qxF -e "$rel" "${TMP}/secrets"; then continue; fi
    # config.yml spells ~/.claude as claude_home.
    grep -qF -e "/${rel}\"" -e "/${rel}/" -e "}}/${rel#.claude/}\"" "${TREE}/config.yml" ||
      printf '%s\n' "\$HOME/${rel}"
  done
  # Ours are links; a real directory is one Claude or a tool put there.
  for path in "$HOME"/.claude/skills/*/; do
    path="${path%/}"
    [[ -d "$path" && ! -L "$path" && "${path##*/}" != nodramas-config ]] || continue
    printf '%s\n' "\$HOME/${path#"$HOME"/}"
  done
} | listed

heading "Left out, because they are secrets (make secrets backs them up):"
sed "s|^|\$HOME/|" "${TMP}/secrets" | listed

printf '\nLook at one file:  git -C %s diff -- <file>\n' "$TREE"
printf 'When done:         git -C %s worktree remove --force %s\n' "$CONFIG" "$TREE"
