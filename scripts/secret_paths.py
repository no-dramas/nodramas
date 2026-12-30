#!/usr/bin/env python3
"""Keeps keys and tokens out of the config repo.

A secret is what the config repo's secrets.txt lists, plus the usual places in
internal/secrets/known.yml, unless a line like !.env says it isn't one. Those go in the encrypted backup (nodramas secrets)
and must never be in git. This says where the two meet. It prints paths only,
never what is in a file.

  secret_paths.py lint CONFIG           what is wrong in the repo, one per line
  secret_paths.py check CONFIG < json   the same and more, as JSON, for Ansible.
                                        stdin: [{key, index, src, dest}], where
                                        src and dest are absolute
  secret_paths.py here CONFIG           the secrets on this machine, one per line
  secret_paths.py copy FROM TO < json   copies a folder without the paths in stdin
"""

import json
import os
import pathlib
import posixpath
import re
import shutil
import sys

import yaml

ENGINE = pathlib.Path(__file__).resolve().parent.parent
HOME = pathlib.Path(os.environ["HOME"])
BASE = {
    "dotfiles_files": "dotfiles", "dotfiles_trees": "dotfiles",
    "agents_files": "agents", "agents_trees": "agents",
    "claude_files": "agents", "claude_trees": "agents",
}


def under(path, folder):
    return path == folder or path.startswith(folder + "/")


class Secret:
    def __init__(self, path, what="", only=None, fine=(), listed=False, **_):
        self.path, self.what, self.listed = path, what, listed
        self.only = re.compile(only.encode()) if only and not listed else None
        self.fine = [] if listed and path in fine else list(fine)

    def why(self):
        return "it is in secrets.txt" if self.listed else f"that is a usual place for {self.what}"

    def holds(self, rel, *files):
        """Whether rel, a path under the home folder, is this secret or in it.

        files are where copies of it may be: one that usually holds plain settings
        counts only with a token in it."""
        if not under(rel, self.path) or rel in self.fine:
            return False
        return not self.only or any(self.token_in(f) for f in files)

    def token_in(self, file):
        try:
            return pathlib.Path(file).is_file() and bool(self.only.search(pathlib.Path(file).read_bytes()))
        except OSError:
            return False


def load(config):
    known = {k["path"]: k for k in yaml.safe_load((ENGINE / "internal/secrets/known.yml").read_text())}
    listed, never = {}, set()
    # compare works in a worktree of what is committed. The list in the checkout
    # may be newer.
    for name in (config / "secrets.txt", os.environ.get("NODRAMAS_SECRETS_LIST")):
        if not name or not os.path.isfile(name):
            continue
        for line in pathlib.Path(name).read_text().splitlines():
            line = line.strip()
            if not line or line.startswith("#"):
                continue
            no, line = line.startswith("!"), line.removeprefix("!").strip()
            path = posixpath.normpath(line[2:] if line.startswith("~/") else line)
            if path.startswith(("/", "..", "~")) or path == ".":
                continue  # nodramas secrets refuses these, and says why
            if no:
                never.add(path)
                continue
            # Naming .ssh doesn't make .ssh/config one: a backup of it is harmless.
            listed[path] = Secret(path, listed=True, fine=known.get(path, {}).get("fine", ()))
    return list(listed.values()) + [Secret(**k) for p, k in known.items() if p not in listed and p not in never]


def manifest(config):
    """config.yml's entries, with the paths Ansible would fill in."""
    data = yaml.safe_load((config / "config.yml").read_text()) or {}
    names = {"home_dir": HOME, "agents_home": HOME / ".agents", "claude_home": HOME / ".claude"}
    out = []
    for key, base in BASE.items():
        for i, entry in enumerate(data.get(key) or []):
            if not isinstance(entry, dict) or not entry.get("src") or not entry.get("dest"):
                continue  # preflight's to complain about
            dest = re.sub(r"{{\s*(\w+)\s*}}", lambda m: str(names.get(m[1], m[0])), entry["dest"])
            dest = posixpath.normpath(dest)
            out.append({"key": key, "index": i, "src": str(config / base / entry["src"]), "dest": dest})
    return out


def files_in(folder):
    for at, _, names in os.walk(folder):
        for name in names:
            yield pathlib.Path(at, name)


def problems(config, secrets, entries, machine):
    out, seen = [], set()

    def in_repo(file, home_path, secret):
        if file not in seen:
            seen.add(file)
            out.append(f"{file.relative_to(config)} is ~/{home_path}, and {secret.why()}")

    for e in entries:
        if not under(e["dest"], str(HOME)):
            continue
        rel = os.path.relpath(e["dest"], HOME)
        copies = [e["src"]] + ([e["dest"]] if machine else [])
        for s in secrets:
            if s.holds(rel, *copies):
                out.append(f'config.yml, {e["key"]}[{e["index"]}]: ~/{rel}, and {s.why()}')
                seen.update([pathlib.Path(e["src"]), *files_in(e["src"])])
                break
        else:
            for file in files_in(e["src"]):
                path = posixpath.join(rel, file.relative_to(e["src"]).as_posix())
                for s in secrets:
                    if s.holds(path, file):
                        in_repo(file, path, s)
                        break

    # One that somebody copied in without a line in config.yml. The repo spells
    # ~/.config/gh/hosts.yml as dotfiles/gh/hosts.yml, or with the dots.
    for s in secrets:
        names = {s.path, s.path.removeprefix(".config/")}
        # A folder called env or secrets can be anything.
        names |= {n.lstrip(".") for n in names} - {"env", "secrets"}
        for name in sorted(names):
            top = config / "dotfiles" / name
            for file in [top] if top.is_file() else files_in(top):
                path = posixpath.normpath(posixpath.join(s.path, file.relative_to(top).as_posix()))
                if s.holds(path, file):
                    in_repo(file, path, s)
    return out


def on_machine(secrets):
    return [s for s in secrets if os.path.lexists(HOME / s.path) and s.holds(s.path, HOME / s.path)]


def main():
    command, args = sys.argv[1], sys.argv[2:]
    if command == "copy":
        source, to = args
        skip = set(json.load(sys.stdin))
        shutil.copytree(source, to, symlinks=True, dirs_exist_ok=True,
                        ignore=lambda at, names: [n for n in names if os.path.join(at, n) in skip])
        return
    config = pathlib.Path(args[0]).absolute()
    secrets = load(config)
    if command == "here":
        for s in on_machine(secrets):
            print(s.path)
    elif command == "lint":
        print("\n".join(problems(config, secrets, manifest(config), machine=False)))
    elif command == "check":
        entries = [e | {"dest": posixpath.normpath(e["dest"])} for e in json.load(sys.stdin)]
        json.dump({
            "problems": problems(config, secrets, entries, machine=True),
            # In a folder the config repo manages: pull leaves these out, and prune
            # leaves them alone.
            "inside": sorted(str(HOME / s.path) for s in on_machine(secrets)
                             if any(e["key"].endswith("_trees") and str(HOME / s.path).startswith(e["dest"] + "/")
                                    for e in entries)),
        }, sys.stdout)
    else:
        sys.exit(f"secret_paths: no such command: {command}")


if __name__ == "__main__":
    main()
