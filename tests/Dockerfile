# A machine that has never seen this repo.
#
# amd64 is not a preference: Homebrew on Linux only supports x86_64, so on Apple
# Silicon this runs emulated. It is slow. It is also the only way to find out
# what a Linux box actually does with these configs.

FROM --platform=linux/amd64 ubuntu:24.04

# sudo is what bootstrap.sh escalates with; the rest is what Homebrew's own
# installer needs before it will run. Deliberately NOT zsh, git config, or
# anything else this repo is supposed to provide.
RUN apt-get update -qq \
    && apt-get install -y -qq --no-install-recommends \
        sudo ca-certificates curl file git build-essential procps \
    && rm -rf /var/lib/apt/lists/*

# Homebrew refuses to run as root, and so does bootstrap.sh.
RUN useradd -m -s /bin/bash tester \
    && echo "tester ALL=(ALL) NOPASSWD:ALL" > /etc/sudoers.d/tester

USER tester
WORKDIR /home/tester

# Pre-run the slow half of bootstrap.sh so the suite can iterate. This is a cache,
# not a shortcut: bootstrap.sh still runs in the container and must find these and
# move on. tests/integration.sh --full skips this image and starts from bare
# Ubuntu, which is what proves the install path itself still works.
ARG BREW_INSTALL=https://raw.githubusercontent.com/Homebrew/install/HEAD/install.sh
RUN NONINTERACTIVE=1 /bin/bash -c "$(curl -fsSL ${BREW_INSTALL})"

# ansible: the playbook needs it. zsh: the packages role installs it, and the
# suite skips that role (29 formulae is a Homebrew test, not a nodramas one).
RUN eval "$(/home/linuxbrew/.linuxbrew/bin/brew shellenv)" \
    && brew install -q ansible zsh \
    && ansible-galaxy collection install community.general

CMD ["bash"]
