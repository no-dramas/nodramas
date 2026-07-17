#!/usr/bin/env bash
#
# Bootstrap a machine from nothing to a full nodramas run, on macOS or Linux.
#
#   ./bootstrap.sh                       # everything
#   ./bootstrap.sh --config ~/my-config  # where your config repo lives
#   ./bootstrap.sh --tags dotfiles       # any ansible-playbook args pass straight through
#   ./bootstrap.sh --check --diff        # dry run
#
# This repo is the engine: it ships nothing that lands in your $HOME. Every byte
# of that comes from a config repo, found the same four ways the playbook finds
# it (inventory/group_vars/all.yml) — --config here is the first of them. Without
# one, the playbook's preflight role says so and tells you how to make one.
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

REPO_DIR="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"
readonly REPO_DIR
readonly PLAYBOOK="${REPO_DIR}/playbooks/main.yml"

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

install_homebrew() {
  step "Homebrew"

  local brew
  if brew="$(find_brew)"; then
    skip "found at ${brew}"
  else
    info "installing from brew.sh"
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
  step "Running the playbook"
  info "${PLAYBOOK}${*:+ $*}"
  printf '\n'
  [[ -f "$PLAYBOOK" ]] || die "no playbook at ${PLAYBOOK} — is this script still inside the repo?"

  # From the repo root, always. Ansible only auto-loads ansible.cfg from the
  # current directory, and the inventory and roles_path inside it are relative —
  # so `~/nodramas/bootstrap.sh` run from anywhere else finds no inventory and
  # no roles. cd, don't assume the caller was standing in the right place.
  cd "$REPO_DIR" || die "cannot enter ${REPO_DIR}"
  ansible-playbook "$PLAYBOOK" "$@"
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

# --config is ours; everything else is ansible-playbook's and passes through
# untouched. Translated to -e config_root=, which outranks every other way of
# resolving it — so the flag means what it looks like it means.
parse_args() {
  PLAYBOOK_ARGS=()
  while [[ $# -gt 0 ]]; do
    case "$1" in
      --config)
        [[ $# -ge 2 ]] || die "--config needs a path (your config repo: config.yml, packages.yml, dotfiles/, agents/)"
        # Absolute, because Ansible is not run from where you are standing —
        # run_playbook cds to the repo root first, and a relative path would
        # then resolve against the wrong directory.
        [[ -d "$2" ]] || die "--config ${2}: no such directory. To build one: make scaffold DIR=${2}"
        PLAYBOOK_ARGS+=(-e "config_root=$(cd -- "$2" && pwd)")
        shift 2
        ;;
      --config=*)
        set -- --config "${1#--config=}" "${@:2}"
        ;;
      *)
        PLAYBOOK_ARGS+=("$1")
        shift
        ;;
    esac
  done
}

main() {
  printf '%snodramas%s — bootstrapping %s\n' "$BOLD" "$RESET" "$OS"

  parse_args "$@"
  set -- ${PLAYBOOK_ARGS[@]+"${PLAYBOOK_ARGS[@]}"}

  if [[ "$OS" == "Darwin" ]]; then
    install_macos_prereqs
  else
    install_linux_prereqs
  fi

  install_homebrew
  install_ansible
  install_collections
  run_playbook "$@"

  step "Done"
  report_login_shell
  info "Open a new shell, or: exec zsh"
}

main "$@"
