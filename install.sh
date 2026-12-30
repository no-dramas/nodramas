#!/usr/bin/env bash
#
# Starts the guided install on a Mac. It works on a brand new one: this needs only
# what macOS ships with.
#
#   curl -fsSL https://raw.githubusercontent.com/no-dramas/nodramas/main/install.sh \
#     | bash -s -- --config-repo git@github.com:you/your-config.git
#
# With `secrets restore` in place of --config-repo it puts an encrypted backup of
# your keys back first, which a private config repo may need.
#
# From a checkout it is what `make install` runs. On Linux, or with no terminal to
# show screens in, that hands over to bootstrap.sh, which does the same install
# without them.
#
# /bin/bash is 3.2 on macOS, so this has the same limits bootstrap.sh does.

set -euo pipefail

SELF="${BASH_SOURCE[0]:-}"
REPO_DIR=""
if [[ -n "$SELF" ]]; then
  REPO_DIR="$(cd -- "$(dirname -- "$SELF")" && pwd)"
  [[ -f "${REPO_DIR}/bootstrap.sh" ]] || REPO_DIR=""
fi
readonly BIN="${HOME}/.local/bin/nodramas"
readonly RELEASE="${NODRAMAS_RELEASE_URL:-https://github.com/no-dramas/nodramas/releases/latest/download}"

say() { printf '%s\n' "$*"; }

plain() {
  # bootstrap.sh knows nothing about secrets.
  if [[ "${1:-}" == secrets ]]; then
    say "nodramas: $PLAIN_REASON" >&2
    say "Without this program: https://github.com/no-dramas/nodramas#secrets" >&2
    exit 1
  fi
  if [[ -n "$REPO_DIR" ]]; then
    exec "${REPO_DIR}/bootstrap.sh" "$@"
  fi
  say "nodramas: $PLAIN_REASON" >&2
  say "The install without screens: https://github.com/no-dramas/nodramas#quickstart" >&2
  exit 1
}

# Built from this checkout when that's possible, so the program matches the
# playbooks beside it.
build() {
  [[ -n "$REPO_DIR" ]] && command -v go > /dev/null 2>&1 || return 1
  say "Building the installer"
  (cd "$REPO_DIR" && go build -o "$BIN" ./cmd/nodramas)
}

download() {
  local arch name tmp
  case "$(uname -m)" in
    arm64) arch=arm64 ;;
    *) arch=amd64 ;;
  esac
  name="nodramas-darwin-${arch}"
  tmp="$(mktemp -d)" || return 1
  say "Getting the installer"
  if curl -fsSL -o "${tmp}/${name}" "${RELEASE}/${name}" &&
    curl -fsSL -o "${tmp}/${name}.sha256" "${RELEASE}/${name}.sha256" &&
    (cd "$tmp" && shasum -a 256 -c "${name}.sha256" > /dev/null); then
    chmod 755 "${tmp}/${name}"
    # mv, not cp: writing over a program that is running breaks it.
    mv -f "${tmp}/${name}" "$BIN"
    rm -rf "$tmp"
    return 0
  fi
  rm -rf "$tmp"
  return 1
}

main() {
  PLAIN_REASON="the guided install is for macOS."
  if [[ "$(uname -s)" != "Darwin" ]]; then
    # There is no download for Linux, but the secrets half works there.
    if [[ "${1:-}" == secrets ]]; then
      mkdir -p "$(dirname -- "$BIN")"
      if build; then exec "$BIN" "$@"; fi
      PLAIN_REASON="on Linux this needs Go and a checkout."
    fi
    plain "$@"
  fi
  # Asks nothing and draws nothing, so it can do without a terminal. The program
  # already here may be too old to know it.
  if [[ "${1:-}" == secrets && "${2:-}" == status ]]; then
    if [[ -x "$BIN" ]] && "$BIN" "$@" 2> /dev/null; then exit 0; fi
    mkdir -p "$(dirname -- "$BIN")"
    PLAIN_REASON="couldn't download the program. Check the connection and run this again."
    { build || download; } >&2 || plain "$@"
    exec "$BIN" "$@"
  fi
  # Under curl | bash, stdin is this script. The person is still at the terminal.
  PLAIN_REASON="there is no terminal to show the guided install in."
  { [[ -t 1 ]] && : < /dev/tty; } 2> /dev/null || plain "$@"

  mkdir -p "$(dirname -- "$BIN")"
  if ! build && ! download; then
    PLAIN_REASON="couldn't download the guided installer. Check the connection and run this again."
    [[ -z "$REPO_DIR" || "${1:-}" == secrets ]] || say "Couldn't get the guided installer, so this is the plain one."
    plain "$@"
  fi
  if [[ -n "$REPO_DIR" && "${1:-}" != secrets ]]; then
    set -- --engine "$REPO_DIR" "$@"
  fi
  # The terminal by its own name: macOS can't wait for input on /dev/tty itself, so
  # the program would never see a key.
  local terminal
  { terminal="$(tty <&3)"; } 3>&1
  exec "$BIN" "$@" < "$terminal"
}

main "$@"
