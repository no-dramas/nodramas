#!/usr/bin/env bash
#
# Runs the integration suite (tests/cases.sh) against a real playbook run inside a
# throwaway Linux container. Nothing touches the machine you invoke it from.
#
# The config it runs against is tests/fixtures/config, which lives inside this
# repo and so rides into the container with it — no mount, no secrets, and no
# dependency on anyone's private config. cases.sh points the playbook at it.
#
#   tests/integration.sh          # fast: Homebrew and Ansible pre-baked into the image
#   tests/integration.sh --full   # from bare Ubuntu, so bootstrap.sh installs them itself
#
# --full is the honest one and takes ~10 minutes (Homebrew on Linux is x86_64
# only, so on Apple Silicon this is emulated). The fast path still runs
# bootstrap.sh end to end — it just finds Homebrew already there, which is also
# what happens on every run after the first.

set -euo pipefail

TESTS_DIR="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"
REPO_DIR="$(dirname -- "$TESTS_DIR")"
readonly TESTS_DIR REPO_DIR
readonly IMAGE="nodramas-test"

FULL=0
[[ "${1:-}" == "--full" ]] && FULL=1

command -v docker > /dev/null 2>&1 || {
  echo "docker is not installed — the Linux suite needs a container to run in." >&2
  exit 1
}
docker info > /dev/null 2>&1 || {
  echo "docker is installed but not running." >&2
  exit 1
}

# The repo goes in read-only and is copied inside, so a bug in the playbook can't
# reach your actual checkout. .git is left behind: it's a worktree pointer here,
# meaningless in the container, and nothing in the suite needs it.
readonly MOUNT=(-v "${REPO_DIR}:/repo:ro")
readonly COPY='mkdir -p ~/nodramas && tar -C /repo --exclude=.git -cf - . | tar -C ~/nodramas -xf -'

if [[ $FULL -eq 1 ]]; then
  echo "==> Bare Ubuntu: bootstrap.sh installs Homebrew and Ansible itself"
  # Only sudo and CA certs — everything else is bootstrap.sh's job, and the point
  # of --full is to check that it really does it.
  exec docker run --rm --platform linux/amd64 "${MOUNT[@]}" ubuntu:24.04 bash -euc "
    apt-get update -qq && apt-get install -y -qq sudo ca-certificates > /dev/null
    useradd -m -s /bin/bash tester
    echo 'tester ALL=(ALL) NOPASSWD:ALL' > /etc/sudoers.d/tester
    su - tester -c '${COPY} && bash ~/nodramas/tests/cases.sh'
  "
fi

echo "==> Building the test image (cached after the first run)"
docker build --platform linux/amd64 -t "$IMAGE" -f "${TESTS_DIR}/Dockerfile" "$TESTS_DIR" > /dev/null

echo "==> Running the suite"
exec docker run --rm --platform linux/amd64 "${MOUNT[@]}" "$IMAGE" \
  bash -euc "${COPY} && bash ~/nodramas/tests/cases.sh"
