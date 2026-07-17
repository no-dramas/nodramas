# Completion search path
#
# FPATH must be fully populated *before* compinit runs. oh-my-zsh (15-omz.sh)
# calls compinit for us, so every completion directory has to be registered here,
# ahead of it. Guarded, so this is a no-op on a machine without brew.

if command -v brew &> /dev/null; then
    _brew_prefix="$(brew --prefix)"
    [[ -d "${_brew_prefix}/share/zsh/site-functions" ]] && \
        FPATH="${_brew_prefix}/share/zsh/site-functions:${FPATH}"
    unset _brew_prefix
fi

export FPATH
