# oh-my-zsh
#
# Sourced before 20-aliases.sh so our own aliases override the ones its bundled
# plugins define — and after 12-fpath.sh, because oh-my-zsh runs compinit itself
# and FPATH has to be complete by then.

export ZSH="${ZSH:-$HOME/.oh-my-zsh}"

if [[ -d "$ZSH" ]]; then
    plugins=(git)
    ZSH_THEME=""  # the prompt is starship's job (900-starship.sh)
    source "$ZSH/oh-my-zsh.sh"
else
    # No oh-my-zsh on this machine — still need completions initialised.
    autoload -Uz compinit && compinit
fi
