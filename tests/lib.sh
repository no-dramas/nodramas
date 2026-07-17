#!/usr/bin/env bash
#
# A tiny assertion library. Every assertion names what it checked and why it
# failed, counts itself, and `summary` sets the exit code — so a test run is a
# pass/fail, not a wall of output for a human to squint at.

# shellcheck disable=SC2034  # sourced; counters are read by summary()
ASSERT_PASSED=0
ASSERT_FAILED=0
ASSERT_FAILURES=()

if [[ -t 1 ]]; then
  _GREEN=$'\033[32m'; _RED=$'\033[31m'; _DIM=$'\033[2m'; _BOLD=$'\033[1m'; _RESET=$'\033[0m'
else
  _GREEN=''; _RED=''; _DIM=''; _BOLD=''; _RESET=''
fi

section() { printf '\n%s%s%s\n' "$_BOLD" "$*" "$_RESET"; }

_pass() {
  ASSERT_PASSED=$((ASSERT_PASSED + 1))
  printf '  %sok%s   %s\n' "$_GREEN" "$_RESET" "$1"
}

_fail() {
  ASSERT_FAILED=$((ASSERT_FAILED + 1))
  ASSERT_FAILURES+=("$1")
  printf '  %sFAIL%s %s\n' "$_RED" "$_RESET" "$1"
  [[ -n "${2:-}" ]] && printf '       %s%s%s\n' "$_DIM" "$2" "$_RESET"
  return 0
}

assert_eq() { # name expected actual
  if [[ "$2" == "$3" ]]; then
    _pass "$1"
  else
    _fail "$1" "expected: ${2}
       actual:   ${3}"
  fi
}

assert_is_file() { # path
  if [[ -f "$1" && ! -L "$1" ]]; then
    _pass "$1 is a real file"
  elif [[ -L "$1" ]]; then
    _fail "$1 is a real file" "it is a symlink -> $(readlink "$1")"
  else
    _fail "$1 is a real file" "does not exist"
  fi
}

assert_is_dir() { # path
  if [[ -d "$1" && ! -L "$1" ]]; then
    _pass "$1 is a real directory"
  elif [[ -L "$1" ]]; then
    _fail "$1 is a real directory" "it is a symlink -> $(readlink "$1")"
  else
    _fail "$1 is a real directory" "does not exist"
  fi
}

assert_symlink_to() { # path expected_target
  if [[ ! -L "$1" ]]; then
    _fail "$1 -> $2" "not a symlink$([[ -e "$1" ]] && echo " (it is a real file/dir)" || echo " (missing)")"
    return 0
  fi
  local actual
  actual="$(readlink "$1")"
  if [[ "$actual" == "$2" ]]; then
    _pass "$1 -> $2"
  else
    _fail "$1 -> $2" "points at: ${actual}"
  fi
}

assert_absent() { # path why
  if [[ ! -e "$1" && ! -L "$1" ]]; then
    _pass "${2:-$1 is gone}"
  else
    _fail "${2:-$1 is gone}" "still exists"
  fi
}

assert_same_content() { # name fileA fileB
  if cmp -s "$2" "$3"; then
    _pass "$1"
  else
    _fail "$1" "$(diff "$2" "$3" | head -3)"
  fi
}

assert_executable() { # path
  if [[ -x "$1" ]]; then
    _pass "$1 is executable"
  else
    _fail "$1 is executable" "mode is $(stat -c '%a' "$1" 2>/dev/null || stat -f '%Lp' "$1" 2>/dev/null || echo '?')"
  fi
}

assert_true() { # name condition_result(0/1) detail
  if [[ "$2" -eq 0 ]]; then
    _pass "$1"
  else
    _fail "$1" "${3:-}"
  fi
}

assert_empty() { # name value
  if [[ -z "$2" ]]; then
    _pass "$1"
  else
    _fail "$1" "got: $2"
  fi
}

assert_succeeds() { # name cmd...
  local name="$1"; shift
  local output status
  output="$("$@" 2>&1)" && status=0 || status=$?
  if [[ $status -eq 0 ]]; then
    _pass "$name"
  else
    _fail "$name" "exit ${status}: $(printf '%s' "$output" | tail -3)"
  fi
}

summary() { # title
  printf '\n%s%s%s: %s%d passed%s' "$_BOLD" "${1:-Result}" "$_RESET" "$_GREEN" "$ASSERT_PASSED" "$_RESET"
  if [[ $ASSERT_FAILED -gt 0 ]]; then
    printf ', %s%d failed%s\n' "$_RED" "$ASSERT_FAILED" "$_RESET"
    local failure
    for failure in "${ASSERT_FAILURES[@]}"; do
      printf '  %s-%s %s\n' "$_RED" "$_RESET" "$failure"
    done
    printf '\n'
    return 1
  fi
  printf '\n\n'
  return 0
}
