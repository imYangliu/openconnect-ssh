"""Plan a versioned build and publish its already-tested GitHub Actions assets."""
import hashlib
import json
import os
import re
import subprocess
import sys
from pathlib import Path

from release_notes import archive_names, git, render

VERSION_FILE = "internal/buildinfo/version.go"
VERSION = re.compile(r"v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(?:-([0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*))?")


def version_key(value):
    match = VERSION.fullmatch(value)
    if not match or len(value) > 80:
        raise ValueError(f"Expected a version like v1.2.3 or v1.2.3-rc.1 in {VERSION_FILE}")
    major, minor, patch, pre = match.groups()
    identifiers = []
    for part in pre.split(".") if pre else ():
        if part.isdecimal() and part != str(int(part)):
            raise ValueError("Numeric prerelease identifiers cannot have leading zeros")
        identifiers.append((0, int(part)) if part.isdecimal() else (1, part))
    return int(major), int(minor), int(patch), pre is None, identifiers


def read_version(revision):
    source = git("show", f"{revision}:{VERSION_FILE}")
    values = re.findall(r'^\s*const\s+Version\s*=\s*"([^"\n]+)"\s*(?://.*)?$', source, re.M)
    if len(values) != 1:
        raise ValueError(f"Expected one Version constant in {VERSION_FILE}")
    version_key(values[0])
    return values[0]


def plan(event, ref, before):
    current = read_version("HEAD")
    if event != "push":
        return current, "skip"
    if ref.startswith("refs/tags/v"):
        if ref != "refs/tags/" + current:
            raise ValueError("The pushed tag does not match the compiled version")
        return current, "release"
    if ref != "refs/heads/main" or not before or before == "0" * 40:
        return current, "skip"
    if not re.fullmatch("[0-9a-f]{40}", before):
        raise ValueError("Expected the previous main commit SHA")
    prior = read_version(before)
    if version_key(current) > version_key(prior):
        return current, "release"
    note = Path("docs/releases") / f"{current}.md"
    if current == prior and note.is_file() and git("diff", "--name-only", before, "HEAD", "--", str(note)):
        return current, "notes"
    return current, "skip"


def release_files(directory, version):
    names = archive_names(version)
    archives = [directory / name for name in names.values()]
    checksum = directory / (names["Windows x64"] + ".sha256")
    files = [*archives, checksum]
    for path in files:
        if path.is_symlink() or not path.is_file() or not path.stat().st_size:
            raise ValueError(f"Missing or invalid release artifact: {path}")
    digests = {}
    for path in archives:
        with path.open("rb") as f:
            digest = hashlib.file_digest(f, "sha256").hexdigest()
        digests[path.name] = f"{digest}  {path.name}"
    if checksum.read_text(encoding="ascii").strip() != digests[names["Windows x64"]]:
        raise ValueError("The Windows ZIP failed SHA-256 verification")
    manifest = directory / "SHA256SUMS.txt"
    with manifest.open("x", encoding="ascii") as output:
        output.write("\n".join(digests.values()) + "\n")
    return [*files, manifest]


def publish(version, sha):
    if not re.fullmatch("[0-9a-f]{40}", sha) or git("rev-parse", "HEAD") != sha:
        raise ValueError("The checkout differs from the tested commit")
    tag = "refs/tags/" + version
    exists = git("tag", "--list", version)
    if exists:
        if git("rev-parse", tag + "^{commit}") != sha:
            raise ValueError("Refusing to move a version tag belonging to another commit")
        if subprocess.run(["gh", "release", "view", version], stdout=subprocess.DEVNULL).returncode == 0:
            print(f"{version} already exists, leaving it unchanged")
            return
    files = release_files(Path("dist"), version)
    body = render(os.environ["GITHUB_REPOSITORY"], version, sha, {p.name for p in files})
    if not exists:
        # No force. An unexpected conflicting tag stops publication. A push by
        # GITHUB_TOKEN does not start another tag workflow, so publish here.
        subprocess.run(["git", "push", "origin", f"{sha}:{tag}"], check=True)
    mode = "--prerelease" if "-" in version else "--latest"
    subprocess.run(["gh", "release", "create", version, "--verify-tag",
                    "--title", version, "--notes-file", "-", mode, *map(str, files)],
                   input=body, text=True, check=True)


def update_notes(version):
    tag = f"refs/tags/{version}"
    target = git("rev-parse", tag + "^{commit}")
    subprocess.run(["git", "merge-base", "--is-ancestor", target, "HEAD"], check=True)
    metadata = json.loads(subprocess.check_output(
        ["gh", "release", "view", version, "--json", "tagName,isDraft,assets,body"], text=True))
    if metadata["isDraft"] or metadata["tagName"] != version:
        raise ValueError("Expected an existing published release")
    body = render(os.environ["GITHUB_REPOSITORY"], version, target,
                  {asset["name"] for asset in metadata["assets"]})
    if metadata["body"].strip() != body.strip():
        subprocess.run(["gh", "release", "edit", version, "--notes-file", "-"],
                       input=body, text=True, check=True)


def main():
    event, ref = os.environ["GITHUB_EVENT_NAME"], os.environ["GITHUB_REF"]
    version, mode = plan(event, ref, os.environ.get("BEFORE", ""))
    if sys.argv[1:] == ["plan"]:
        print(f"version={version}")
        print(f"mode={mode}")
    elif sys.argv[1:] == ["publish"] and mode != "skip" and version == os.environ["VERSION"] and mode == os.environ["MODE"]:
        if ref == "refs/heads/main" and read_version("origin/main") != version:
            print("main has already moved to a different version; skipping stale run")
            return
        if mode == "notes":
            file = f"docs/releases/{version}.md"
            if git("diff", "--name-only", "HEAD", "origin/main", "--", file):
                print("A newer release summary exists; skipping stale update")
                return
            update_notes(version)
        else:
            publish(version, os.environ["GITHUB_SHA"])
    else:
        raise SystemExit("No matching versioned push to publish")


if __name__ == "__main__":
    main()
