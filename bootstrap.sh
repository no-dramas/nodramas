#!/usr/bin/env bash
#
# Bootstrap a machine from nothing to a full nodramas run, on macOS or Linux.
#
#   ./bootstrap.sh                          # everything
#   ./bootstrap.sh --config ~/my-config     # a config repo you already have here
#   ./bootstrap.sh --config-repo <git-url>  # clone your config repo, then run
#   ./bootstrap.sh --tags dotfiles          # any ansible-playbook args pass through
#   ./bootstrap.sh --check --diff           # dry run
#
# This repo is the engine: it ships nothing that lands in your $HOME. Every byte
# of that comes from a config repo, found the same four ways the playbook finds
# it (inventory/group_vars/all.yml). --config points at one you already have;
# --config-repo fetches one from git so a bare machine is a single command:
#
#   curl -fsSL https://raw.githubusercontent.com/no-dramas/nodramas/main/bootstrap.sh \
#     | bash -s -- --config-repo git@github.com:you/your-config.git
#
# Without either, the playbook's preflight role says so and tells you how to make
# a config repo. The two are mutually exclusive: one names a path, one fetches it.
#
# This exists because of a chicken-and-egg: the playbook installs the tools, but
# it needs Ansible to run, and Ansible comes from Homebrew, and on Linux Homebrew
# needs a compiler and curl first. So this script walks up from whatever the
# machine already has:
#
#   system packages Homebrew needs (Linux only)  ->  Homebrew  ->  Ansible
#   ->  the community.general collection         ->  ansible-playbook
#
# Every step is a no-op when it's already done, so re-running is safe and cheap.

set -euo pipefail

# Where the engine checkout is. When this script is a file inside the checkout —
# the normal case — that's the checkout. When it is piped in (curl | bash) there
# is no file: BASH_SOURCE is empty, REPO_DIR stays empty, and main() clones the
# engine before running anything. The `:-` matters: under `set -u`, a bare
# ${BASH_SOURCE[0]} is an unbound-variable error the moment you pipe this in.
SELF="${BASH_SOURCE[0]:-}"
if [[ -n "$SELF" ]]; then
  REPO_DIR="$(cd -- "$(dirname -- "$SELF")" && pwd)"
else
  REPO_DIR=""
fi

# The engine's own repo, for the piped case to clone itself from. Overridable for
# a fork. https, not ssh: the engine is public, so this needs no key.
readonly ENGINE_URL="${NODRAMAS_ENGINE_URL:-https://github.com/no-dramas/nodramas.git}"

# --- output -----------------------------------------------------------------

if [[ -t 1 ]]; then
  readonly BOLD=$'\033[1m' DIM=$'\033[2m' RED=$'\033[31m' GREEN=$'\033[32m' RESET=$'\033[0m'
else
  readonly BOLD='' DIM='' RED='' GREEN='' RESET=''
fi

step() { printf '\n%s==>%s %s%s%s\n' "$GREEN" "$RESET" "$BOLD" "$*" "$RESET"; }
info() { printf '    %s\n' "$*"; }
skip() { printf '    %s%s%s\n' "$DIM" "$*" "$RESET"; }
die()  { printf '\n%sError:%s %s\n' "$RED" "$RESET" "$*" >&2; exit 1; }

# --- platform ---------------------------------------------------------------

OS="$(uname -s)"
case "$OS" in
  Darwin|Linux) ;;
  *) die "unsupported platform: ${OS}. This targets macOS and Linux." ;;
esac

# Homebrew's own installer needs root on Linux, and `brew` refuses to run AS root.
# Get the escalation right once here rather than sprinkling sudo around.
if [[ "$(id -u)" -eq 0 ]]; then
  die "don't run this as root. It escalates with sudo only where it must, and Homebrew refuses to run as root."
fi

sudo_cmd=()
if [[ "$OS" == "Linux" ]]; then
  command -v sudo >/dev/null 2>&1 || die "sudo is required to install Homebrew's prerequisites on Linux."
  sudo_cmd=(sudo)
fi

# --- 1. prerequisites for Homebrew itself -----------------------------------

install_macos_prereqs() {
  step "Xcode command line tools"
  if xcode-select -p >/dev/null 2>&1; then
    skip "already installed"
    return
  fi
  info "requesting install — a GUI dialog will open"
  xcode-select --install || true
  die "finish the Xcode command line tools install, then run this script again."
}

install_linux_prereqs() {
  # Straight from https://docs.brew.sh/Homebrew-on-Linux — brew builds from source
  # more often on Linux, so it wants a compiler even for bottled formulae.
  local -r packages=(build-essential procps curl file git)

  step "Homebrew's Linux prerequisites"
  if ! command -v apt-get >/dev/null 2>&1; then
    info "no apt-get here; make sure these exist: ${packages[*]}"
    for cmd in curl file git gcc; do
      command -v "$cmd" >/dev/null 2>&1 || die "missing '${cmd}', and I don't know this distro's package manager. Install ${packages[*]} by hand, then re-run."
    done
    skip "all present"
    return
  fi

  local missing=()
  for pkg in "${packages[@]}"; do
    dpkg -s "$pkg" >/dev/null 2>&1 || missing+=("$pkg")
  done

  if [[ ${#missing[@]} -eq 0 ]]; then
    skip "already installed: ${packages[*]}"
    return
  fi

  info "installing: ${missing[*]}"
  "${sudo_cmd[@]}" apt-get update -qq
  DEBIAN_FRONTEND=noninteractive "${sudo_cmd[@]}" apt-get install -y -qq "${missing[@]}"
}

# --- 2. Homebrew ------------------------------------------------------------

# brew may be installed but not on PATH yet — this is the first shell of a fresh
# machine, and the shell config that would add it hasn't been written yet.
find_brew() {
  if command -v brew >/dev/null 2>&1; then
    command -v brew
    return
  fi
  local prefix
  for prefix in /opt/homebrew /usr/local /home/linuxbrew/.linuxbrew "${HOME}/.linuxbrew"; do
    if [[ -x "${prefix}/bin/brew" ]]; then
      printf '%s\n' "${prefix}/bin/brew"
      return
    fi
  done
  return 1
}

# Homebrew's installer needs sudo, and NONINTERACTIVE makes it use `sudo -n`,
# which fails rather than ask. On a new machine nothing has asked yet, so the
# installer aborts. Ask here, while there is still a terminal to ask on.
ensure_sudo() {
  # The installer uses SUDO_ASKPASS itself when it is set.
  [[ -z "${SUDO_ASKPASS:-}" ]] || return 0
  # Not `sudo -v` first: that can prompt even where NOPASSWD is configured.
  sudo -n true 2>/dev/null && return 0
  info "Homebrew needs your password (nothing shows as you type)"
  sudo -v || die "Homebrew can't be installed without sudo. Run this in a terminal, as a user who can administer this machine."
}

install_homebrew() {
  step "Homebrew"

  local brew
  if brew="$(find_brew)"; then
    skip "found at ${brew}"
  else
    info "installing from brew.sh"
    ensure_sudo
    # NONINTERACTIVE stops the installer waiting on a RETURN nobody is there to press.
    NONINTERACTIVE=1 /bin/bash -c \
      "$(curl -fsSL https://raw.githubusercontent.com/Homebrew/install/HEAD/install.sh)"
    brew="$(find_brew)" || die "Homebrew installed but I can't find the brew binary. Open a new shell and re-run."
  fi

  # Puts brew (and everything it installs) on PATH for the rest of THIS script.
  # Making it permanent is the playbook's job, via whatever shell config your
  # config repo ships.
  eval "$("$brew" shellenv)"
}

# --- 3. Ansible -------------------------------------------------------------

install_ansible() {
  step "Ansible"

  # Only what the playbook actually needs to start. Everything else is its job,
  # not ours — packages.yml is the list, and re-implementing it here would mean
  # two lists to keep in sync.
  local -r formulae=(ansible)

  local missing=()
  local formula
  for formula in "${formulae[@]}"; do
    brew list --formula --versions "$formula" >/dev/null 2>&1 || missing+=("$formula")
  done

  if [[ ${#missing[@]} -eq 0 ]]; then
    skip "already installed: ${formulae[*]}"
  else
    info "installing: ${missing[*]}"
    brew install "${missing[@]}"
  fi

  command -v ansible-playbook >/dev/null 2>&1 \
    || die "ansible-playbook is still not on PATH after installing it. Open a new shell and re-run."
}

# The Homebrew modules the packages role uses live in this collection, and it is
# not bundled with the ansible-core that brew installs. Says "Nothing to do" when
# it's already there.
install_collections() {
  step "Ansible collections"
  ansible-galaxy collection install community.general
}

# --- 4. the playbook --------------------------------------------------------

run_playbook() {
  local playbook="${REPO_DIR}/playbooks/main.yml"
  step "Running the playbook"
  info "${playbook}${*:+ $*}"
  printf '\n'
  [[ -f "$playbook" ]] || die "no playbook at ${playbook} — is this script still inside the repo?"

  # From the repo root, always. Ansible only auto-loads ansible.cfg from the
  # current directory, and the inventory and roles_path inside it are relative —
  # so `~/nodramas/bootstrap.sh` run from anywhere else finds no inventory and
  # no roles. cd, don't assume the caller was standing in the right place.
  cd "$REPO_DIR" || die "cannot enter ${REPO_DIR}"
  ansible-playbook "$playbook" "$@"
}

# The config repo this run used, for the closing summary — resolved in the same
# order group_vars/all.yml does, so this line agrees with the playbook's own
# "Config OK — ..." output. --config and --config-repo both set the override.
config_repo_path() {
  if   [[ -n "${CONFIG_PATH_OVERRIDE:-}" ]]; then printf '%s' "$CONFIG_PATH_OVERRIDE"
  elif [[ -n "${NODRAMAS_CONFIG:-}" ]];      then printf '%s' "$NODRAMAS_CONFIG"
  elif [[ -e "${REPO_DIR}/config" ]];        then printf '%s' "${REPO_DIR}/config"
  else printf '%s' "${HOME}/nodramas-config"
  fi
}

# What a person still has to do by hand (sign in, allow permissions) is specific
# to their config, so the words live there: next-steps.md, optional.
show_next_steps() {
  local arg file
  # A dry run installed nothing, so there is nothing to do next.
  for arg in "$@"; do
    case "$arg" in --check|-C) return 0 ;; esac
  done
  file="$(config_repo_path)/next-steps.md"
  # steps.yml is the same list for the guided installer. It reads well enough.
  [[ -f "$file" ]] || file="$(config_repo_path)/steps.yml"
  [[ -f "$file" ]] || return 0

  step "Next steps"
  # On stdin, not as an argument: under curl | bash stdin is this script, and glow
  # reads a piped stdin in preference to the file it was given.
  if [[ "$file" == *.md ]] && command -v glow >/dev/null 2>&1 && glow - < "$file" 2>/dev/null; then
    return 0
  fi
  cat "$file"
}

# Everything this repo installs is zsh config. macOS already logs you into zsh;
# a fresh Ubuntu logs you into bash, and none of it would ever load. Changing
# someone's login shell is not a thing to do behind their back, so say it instead.
report_login_shell() {
  case "${SHELL:-}" in
    *zsh) return ;;
  esac

  local zsh_path
  zsh_path="$(command -v zsh 2>/dev/null || true)"
  [[ -n "$zsh_path" ]] || return

  info "your login shell is ${SHELL:-unknown}, so none of this config will load."
  info "to switch to zsh:"
  printf '\n'
  if ! grep -qxF "$zsh_path" /etc/shells 2>/dev/null; then
    info "  echo '${zsh_path}' | sudo tee -a /etc/shells"
  fi
  info "  chsh -s '${zsh_path}'"
  printf '\n'
}

# Make the git repo at `url` present and current at `target`, and leave that path
# in CLONED_PATH. Clones it if it isn't there; fast-forwards it if it is; and
# never clobbers local edits — that directory may be your config, not ours to
# reset. Used for both halves of a piped run: the engine and the config repo.
#
# The result comes back in a global rather than on stdout because this prints
# progress as it goes, and a caller capturing "$(clone_repo ...)" would swallow
# those lines along with the path.
#
# Runs AFTER the prerequisite step, not during argument parsing: it needs git,
# which a bare Linux box doesn't have until install_linux_prereqs puts it there.
clone_repo() { # url target
  local url="$1" target="$2"
  CLONED_PATH=""

  if [[ -e "${target}/.git" ]]; then
    local origin
    origin="$(git -C "$target" remote get-url origin 2>/dev/null || true)"
    if [[ -n "$origin" && "$origin" != "$url" ]]; then
      info "note: ${target} tracks ${origin}, not the URL you gave — leaving its remote alone"
    fi
    # --ff-only, and tolerate failure: a fast-forward is a safe update, but if the
    # checkout has local commits or edits, refusing to touch it beats surprising
    # you by resetting your own work. Use what's there and say so.
    if git -C "$target" pull --ff-only --quiet 2>/dev/null; then
      skip "updated ${target}"
    else
      info "using ${target} as it is (local changes, or history has diverged)"
    fi
  elif [[ -e "$target" ]]; then
    die "${target} exists but is not a git repo. Move it aside, or clone there yourself and point at it with --config ${target}."
  else
    info "cloning ${url} -> ${target}"
    git clone --quiet "$url" "$target" \
      || die "could not clone ${url}. Check the URL, and that this machine can reach it (SSH key / gh auth for a private repo)."
  fi

  CLONED_PATH="$target"
}

# Guarantee there is an engine checkout to run from, and leave its path in
# REPO_DIR. When this script is a file inside the checkout, there already is one
# and this is a no-op. When it was piped in (curl | bash), there is nothing on
# disk yet — clone the engine so its playbooks and roles exist. This is what makes
# the one-command install real: the piped script fetches the rest of itself.
ensure_engine() {
  if [[ -n "$REPO_DIR" && -f "${REPO_DIR}/playbooks/main.yml" ]]; then
    return
  fi
  step "Engine"
  info "no engine checkout here — fetching it so there's a playbook to run"
  clone_repo "$ENGINE_URL" "${NODRAMAS_ENGINE:-${HOME}/nodramas}"
  REPO_DIR="$CLONED_PATH"
  [[ -f "${REPO_DIR}/playbooks/main.yml" ]] \
    || die "cloned ${ENGINE_URL} to ${REPO_DIR}, but it has no playbooks/main.yml — is that the engine repo?"
}

# --config and --config-repo are ours; everything else is ansible-playbook's and
# passes through untouched. --config is translated to -e config_root= here;
# --config-repo can't be, because the clone needs git and so must wait for the
# prereq step — parse_args only records the URL, and main does the clone.
#
# -e config_root= outranks every other way of resolving it, so either flag means
# exactly what it looks like it means.
parse_args() {
  PLAYBOOK_ARGS=()
  CONFIG_REPO_URL=""
  CONFIG_PATH_OVERRIDE=""
  local config_path_given=0
  while [[ $# -gt 0 ]]; do
    case "$1" in
      --config)
        [[ $# -ge 2 ]] || die "--config needs a path (your config repo: config.yml, packages.yml, dotfiles/, agents/)"
        # Absolute, because Ansible is not run from where you are standing —
        # run_playbook cds to the repo root first, and a relative path would
        # then resolve against the wrong directory.
        [[ -d "$2" ]] || die "--config ${2}: no such directory. To build one: make scaffold DIR=${2}"
        CONFIG_PATH_OVERRIDE="$(cd -- "$2" && pwd)"
        PLAYBOOK_ARGS+=(-e "config_root=${CONFIG_PATH_OVERRIDE}")
        config_path_given=1
        shift 2
        ;;
      --config=*)
        set -- --config "${1#--config=}" "${@:2}"
        ;;
      --config-repo)
        [[ $# -ge 2 ]] || die "--config-repo needs a git URL to clone (e.g. git@github.com:you/your-config.git)"
        CONFIG_REPO_URL="$2"
        shift 2
        ;;
      --config-repo=*)
        set -- --config-repo "${1#--config-repo=}" "${@:2}"
        ;;
      *)
        PLAYBOOK_ARGS+=("$1")
        shift
        ;;
    esac
  done

  # One names a path you have, the other fetches one — giving both is a
  # contradiction, not a merge. Say so rather than silently picking a winner.
  if [[ -n "$CONFIG_REPO_URL" && "$config_path_given" -eq 1 ]]; then
    die "--config and --config-repo do the same job two ways — pass one. --config uses a path you already have; --config-repo clones a URL."
  fi
}

main() {
  printf '%snodramas%s — bootstrapping %s\n' "$BOLD" "$RESET" "$OS"

  parse_args "$@"

  if [[ "$OS" == "Darwin" ]]; then
    install_macos_prereqs
  else
    install_linux_prereqs
  fi

  # git exists now (prereqs put it there), so a piped run can clone the engine it
  # needs. A normal run inside the checkout skips this.
  ensure_engine

  install_homebrew
  install_ansible
  install_collections

  # Fetch the config repo if one was named by --config-repo, and point the
  # playbook at it. Its default home is ~/nodramas-config — which is also where
  # the playbook looks by default (resolution step 4) — or wherever $NODRAMAS_CONFIG
  # says. -e config_root= is added last, so it wins outright.
  if [[ -n "${CONFIG_REPO_URL:-}" ]]; then
    step "Config repo"
    clone_repo "$CONFIG_REPO_URL" "${NODRAMAS_CONFIG:-${HOME}/nodramas-config}"
    CONFIG_PATH_OVERRIDE="$CLONED_PATH"
    PLAYBOOK_ARGS+=(-e "config_root=${CLONED_PATH}")
  fi

  run_playbook ${PLAYBOOK_ARGS[@]+"${PLAYBOOK_ARGS[@]}"}

  step "Done"
  # Where the config was read from — the piped one-command install scrolls the
  # playbook's own "Config OK — ..." line off the screen, so echo it once more at
  # the bottom, which is what a curl user actually reads. Resolved the same order
  # group_vars/all.yml does, so the two lines agree.
  info "Config repo: $(config_repo_path)"
  report_login_shell
  info "Open a new shell, or: exec zsh"
  show_next_steps ${PLAYBOOK_ARGS[@]+"${PLAYBOOK_ARGS[@]}"}
}

# Run main unless this file was *sourced* — which is only what the tests do, to
# load the functions above and exercise them in isolation (tests/cases.sh does
# this for clone_repo) without kicking off a real bootstrap.
#
# Three ways in, and only one must skip main:
#   executed as a file   BASH_SOURCE[0] == $0            -> run
#   piped via curl|bash  BASH_SOURCE[0] empty, $0="bash" -> run (this is the
#                        one-command install; there is no file, but it's not a source)
#   sourced by a test    BASH_SOURCE[0] set and != $0    -> skip
# So: skip only when BASH_SOURCE is non-empty AND differs from $0.
_nodramas_sourced=0
if [[ -n "${BASH_SOURCE[0]:-}" && "${BASH_SOURCE[0]}" != "${0}" ]]; then
  _nodramas_sourced=1
fi
if [[ "$_nodramas_sourced" -eq 0 ]]; then
  main "$@"
fi
