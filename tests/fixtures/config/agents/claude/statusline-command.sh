#!/usr/bin/env bash
# Claude Code statusLine command.
#
# Deployed with mode 0755, which is the point of it being here: it proves the
# executable bit survives the copy. A statusline that lands non-executable fails
# silently, on every prompt.
set -euo pipefail

input="$(cat)"
model="$(printf '%s' "$input" | jq -r '.model.display_name // "?"' 2>/dev/null || echo '?')"
printf '%s | %s' "${PWD/#$HOME/~}" "$model"
