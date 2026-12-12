"""Choose CI work for the checked-out commit, independently of publishing."""
import os
import re
import subprocess
import sys

from release import plan
from release_notes import git

MAIN = "refs/heads/main"


def open_pr(ref):
    """Let the PR's merge check cover this push only for an exact head match."""
    repo = os.environ["GITHUB_REPOSITORY"]
    head = repo.split("/")[0] + ":" + ref.removeprefix("refs/heads/")
    try:
        heads = subprocess.check_output([
            "gh", "api", "--method", "GET", f"repos/{repo}/pulls",
            "-f", "state=open", "-f", f"head={head}", "--jq", ".[].head.sha",
        ], text=True, timeout=10)
    except (OSError, subprocess.SubprocessError):
        print("Cannot check open PRs, running branch checks", file=sys.stderr)
        return False
    return os.environ["GITHUB_SHA"] in heads.splitlines()


def scope(event, ref, mode, before, pr_base):
    if mode == "release" or ref.startswith("refs/tags/"):
        return "package"
    try:
        if event == "pull_request":
            # Actions checks out the synthetic merge, so compare it to its base.
            base = pr_base
        elif event == "push" and ref == MAIN:
            base = before
        elif event == "push" and ref.startswith("refs/heads/"):
            if open_pr(ref):
                return "duplicate"
            # A docs commit may have just cancelled a code push on this branch.
            base = git("merge-base", "origin/main", "HEAD")
        else:
            return "package"
        if base == "0" * 40 or not re.fullmatch("[0-9a-f]{40}", base):
            return "package"
        # Show both sides of renames, including code moved into docs/.
        diff = subprocess.check_output([
            "git", "diff", "--no-renames", "--name-only", "-z", base, "HEAD", "--",
        ])
    except subprocess.CalledProcessError:
        return "package"
    paths = [os.fsdecode(path) for path in diff.split(b"\0") if path]
    for bundled in ("docs/windows.md", "docs/desktop.md"):
        if bundled in paths and not os.path.isfile(bundled):
            return "package"
    if paths and all(p in ("README.md", "CONTRIBUTING.md", "AGENTS.md") or
                     (p.startswith("docs/") and p.endswith(".md")) for p in paths):
        return "docs"
    if ref == MAIN or not paths or any(
        p.startswith((".github/workflows/", "scripts/", "desktop/", "examples/", "internal/buildinfo/"))
        or p in ("Makefile", "LICENSE", "THIRD_PARTY_NOTICES.md", "go.mod", "go.sum")
        for p in paths
    ):
        return "package"
    return "check"


if __name__ == "__main__":
    event, ref = os.environ["GITHUB_EVENT_NAME"], os.environ["GITHUB_REF"]
    before = os.environ.get("BEFORE", "")
    version, mode = plan(event, ref, before)
    checks = scope(event, ref, mode, before, os.environ.get("PR_BASE", ""))
    print(f"version={version}")
    print(f"mode={mode}")
    print(f"scope={checks}")
