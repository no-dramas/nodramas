# Homebrew package manager
#
# Loads first: everything downstream probes for brew-installed tools with
# `command -v`, so brew has to be on PATH before those checks run. The order
# covers Apple Silicon, Intel macOS, and Linuxbrew.

for _brew in /opt/homebrew/bin/brew /usr/local/bin/brew /home/linuxbrew/.linuxbrew/bin/brew; do
    if [[ -x "$_brew" ]]; then
        eval "$("$_brew" shellenv)"
        break
    fi
done
unset _brew
