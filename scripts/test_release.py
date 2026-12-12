"""Offline release checks. Git pushes only to a temporary bare repository."""
import contextlib
import hashlib
import json
import os
from pathlib import Path
import subprocess
import tempfile
import unittest
from unittest.mock import patch

import release
from release_notes import archive_names, git


class ReleaseTests(unittest.TestCase):
    def setUp(self):
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        stack = contextlib.ExitStack()
        self.addCleanup(stack.close)
        stack.enter_context(contextlib.chdir(directory.name))
        stack.enter_context(patch.dict(os.environ, {
            "GITHUB_REPOSITORY": "example/och", "GIT_CONFIG_NOSYSTEM": "1",
            "GIT_CONFIG_GLOBAL": os.devnull,
        }))
        git("init", "-q", "-b", "main")
        git("config", "user.name", "OCH test")
        git("config", "user.email", "test@localhost")
        git("init", "-q", "--bare", "origin.git")
        git("remote", "add", "origin", str(Path("origin.git").resolve()))
        self.before = self.commit(release.VERSION_FILE, 'const Version = "v0.1.0"\n')
        git("tag", "-a", "v0.1.0", "-m", "prior")
        self.main = "refs/heads/main"

    def commit(self, file, body):
        path = Path(file)
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text(body, encoding="utf-8")
        git("add", file)
        git("commit", "-q", "-m", "feat: update CLI")
        return git("rev-parse", "HEAD")

    def bump(self, version):
        return self.commit(release.VERSION_FILE, f'const Version = "{version}"\n')

    def test_plan(self):
        self.commit("README.md", "documentation only")
        self.assertEqual(release.plan("push", self.main, self.before)[1], "skip")
        self.bump("v0.1.1")
        for event, ref in (("pull_request", self.main), ("push", "refs/heads/feature")):
            self.assertEqual(release.plan(event, ref, self.before)[1], "skip")
        self.assertEqual(release.plan("push", self.main, self.before), ("v0.1.1", "release"))
        self.assertEqual(release.plan("push", "refs/tags/v0.1.1", "")[1], "release")
        with self.assertRaises(ValueError):
            release.plan("push", "refs/tags/v0.1.2", "")
        self.bump("v0.0.9")
        self.assertEqual(release.plan("push", self.main, self.before)[1], "skip")

    def test_semver(self):
        versions = ["v0.1.0-alpha", "v0.1.0-rc.2", "v0.1.0-rc.10", "v0.1.0", "v0.10.0"]
        self.assertEqual(sorted(reversed(versions), key=release.version_key), versions)
        for value in ["v01.1.0", "v1.2", "v1.2.3-rc.01", "v1.2.3\nx", "../../oops"]:
            with self.assertRaises(ValueError):
                release.version_key(value)

    def assets(self, version):
        out = Path("dist")
        out.mkdir()
        archives = list(archive_names(version).values())
        for name in archives:
            (out / name).write_bytes(b"fixture")
        digest = hashlib.sha256(b"fixture").hexdigest()
        windows = f"och-cli-{version}-windows-x86_64.zip"
        (out / (windows + ".sha256")).write_text(f"{digest}  {windows}\r\n")
        return archives

    def test_notes_only(self):
        version = "v0.1.0"
        self.commit(f"docs/releases/{version}.md", "## 本次改动\n\n功能说明")
        self.assertEqual(release.plan("push", self.main, self.before)[1], "notes")
        assets = self.assets(version)
        assets.append("och-cli-v0.1.0-windows-x86_64.zip.sha256")
        data = {"tagName": version, "isDraft": False, "assets": [{"name": f} for f in assets], "body": ""}
        original = subprocess.run
        edits = []

        def fake(cmd, **kwargs):
            if cmd[0] != "gh":
                return original(cmd, **kwargs)
            if cmd[2] == "view":
                return subprocess.CompletedProcess(cmd, 0, stdout=json.dumps(data))
            edits.append(cmd)
            data["body"] = kwargs["input"]
            return subprocess.CompletedProcess(cmd, 0)

        with patch("subprocess.run", side_effect=fake):
            release.update_notes(version)
            release.update_notes(version)
        self.assertEqual(edits, [["gh", "release", "edit", version, "--notes-file", "-"]])
        self.assertIn("功能说明", data["body"])
        self.assertIn("升级提示", data["body"])
        self.assertNotIn("SHA256SUMS.txt", data["body"])
        self.assertEqual(git("rev-parse", "v0.1.0^{commit}"), self.before)

    def test_stable_and_prerelease(self):
        for version, option in [("v0.1.1-rc.1", "--prerelease"), ("v0.1.1", "--latest")]:
            sha = self.bump(version)
            self.assets(version)
            original = subprocess.run
            commands = []

            def fake(cmd, **kwargs):
                if cmd[0] != "gh":
                    return original(cmd, **kwargs)
                commands.append(cmd)
                self.assertIn("feat: update CLI", kwargs["input"])
                self.assertIn("下载与使用", kwargs["input"])
                self.assertIn("SHA256SUMS.txt", kwargs["input"])
                return subprocess.CompletedProcess(cmd, 0)

            with patch("subprocess.run", side_effect=fake):
                release.publish(version, sha)
            self.assertEqual(len(commands), 1)
            self.assertEqual(commands[0][:4], ["gh", "release", "create", version])
            self.assertIn(option, commands[0])
            self.assertEqual(git("ls-remote", "origin", f"refs/tags/{version}").split()[0], sha)
            Path("dist").rename(f"dist-{version}")

    def test_invalid_assets_or_conflicting_tag(self):
        version = "v0.1.1"
        sha = self.bump(version)
        with self.assertRaises(ValueError):
            release.publish("v0.1.0", sha)
        with self.assertRaises(ValueError):
            release.publish(version, sha)
        assets = self.assets(version)
        (Path("dist") / archive_names(version)["Windows x64"]).write_bytes(b"changed")
        with self.assertRaises(ValueError):
            release.publish(version, sha)
        self.assertEqual(git("ls-remote", "origin"), "")


if __name__ == "__main__":
    unittest.main()
