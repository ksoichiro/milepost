"""The version and the commit that the Makefile puts into a binary."""

import os
import pathlib
import shutil
import subprocess
import tempfile
import unittest

ROOT = pathlib.Path(__file__).resolve().parents[2]


class VersionStampTest(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.repo = pathlib.Path(tmp.name)
        self.env = {k: v for k, v in os.environ.items() if k != "VERSION" and not k.startswith("GIT_")}
        self.env.update(GIT_CONFIG_GLOBAL=os.devnull, GIT_CONFIG_SYSTEM=os.devnull)
        shutil.copy(ROOT / "Makefile", self.repo)
        self.git("init", "-q")
        self.git("add", ".")
        self.git("-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-qm", "one")
        self.commit = self.git("rev-parse", "HEAD")

    def git(self, *args):
        return subprocess.run(
            ["git", *args], cwd=self.repo, env=self.env, check=True, capture_output=True, text=True
        ).stdout.strip()

    def stamp(self):
        """What a build would get, as the names and values of -X."""
        out = subprocess.run(
            ["make", "-n", "build-darwin"], cwd=self.repo, env=self.env, check=True, capture_output=True, text=True
        ).stdout
        words = out.replace('"', " ").split()
        return dict(w.rsplit(".", 1)[1].split("=") for w in words if "internal/cli." in w)

    def test_the_tag_of_the_builds_does_not_change_the_version(self):
        before = self.stamp()
        self.assertTrue(self.commit.startswith(before["Version"]))
        self.assertEqual((before["Commit"], before["Tree"]), (self.commit, "clean"))
        self.git("tag", "builds")
        self.assertEqual(self.stamp(), before)

    def test_a_version_tag_still_counts(self):
        self.git("tag", "v1")
        self.git("tag", "builds")
        self.assertEqual(self.stamp()["Version"], "v1")

    def test_an_untracked_file_is_a_local_change(self):
        (self.repo / "new.go").write_text("package x\n")
        self.assertEqual(self.stamp()["Tree"], "dirty")


if __name__ == "__main__":
    unittest.main()
