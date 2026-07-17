# Aliases
#
# Loaded after oh-my-zsh so these win where they overlap with its plugins.
#
# Do NOT define git aliases here. The oh-my-zsh git plugin owns g/gd/gl/gp/gpu,
# and redefining them here once silently flipped `gp` from `git push` to
# `git pull`. There is a check for it in tests/lint-config.sh.

alias ll='ls -lah'
alias ..='cd ..'

# Guarded, so the same file is a no-op on a machine that lacks the tool. That is
# what makes one shell config work on both macOS and Linux.
if command -v jq &> /dev/null; then
    alias json='jq .'
fi
