# Starship prompt
#
# Last, so the prompt wins: anything that sets PS1 after this would silently
# replace it. Guarded — a machine without starship just keeps zsh's default.

if command -v starship &> /dev/null; then
    eval "$(starship init zsh)"
fi
