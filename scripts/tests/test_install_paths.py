import os
import pathlib
import plistlib
import shlex
import subprocess
import tempfile
import unittest

ROOT = pathlib.Path(__file__).resolve().parents[2]


class InstallPathsTest(unittest.TestCase):
    def test_plists_use_custom_absolute_install_dir(self):
        with tempfile.TemporaryDirectory() as tmp:
            home = pathlib.Path(tmp) / "home"
            home.mkdir()
            install_dir = pathlib.Path(tmp) / "bin & tools'"
            env = {**os.environ, "HOME": str(home)}
            subprocess.run(["make", "install-plists", f"INSTALL_DIR={install_dir}"], cwd=ROOT, env=env, check=True)
            subprocess.run(["make", "install-runner-plist", f"INSTALL_DIR={install_dir}"], cwd=ROOT, env=env, check=True)
            for source in (ROOT / "deploy/launchd").glob("*.plist"):
                suffix = source.stem.removeprefix("milepost")
                target = home / "Library/LaunchAgents" / f"com.ksoichiro.milepost{suffix}.plist"
                with target.open("rb") as f:
                    plist = plistlib.load(f)
                command = plist["ProgramArguments"][2]
                self.assertEqual(plist["Label"], f"com.ksoichiro.milepost{suffix}")
                tokens = shlex.split(command)
                index = tokens.index("exec")
                self.assertEqual(pathlib.Path(tokens[index + 1]).parent, install_dir)
                self.assertNotIn("@INSTALL_DIR@", command)
                if source.name == "milepost-updater.plist":
                    self.assertIn(str(install_dir), tokens[1])

    def test_label_is_configurable(self):
        with tempfile.TemporaryDirectory() as tmp:
            home = pathlib.Path(tmp) / "home"
            home.mkdir()
            env = {**os.environ, "HOME": str(home)}
            subprocess.run(
                ["make", "install-plists", f"INSTALL_DIR={tmp}/bin", "LAUNCHD_LABEL=org.example.mp"],
                cwd=ROOT, env=env, check=True,
            )
            agents = sorted(p.name for p in (home / "Library/LaunchAgents").iterdir())
            self.assertEqual(
                agents,
                ["org.example.mp-backup.plist", "org.example.mp-preview.plist", "org.example.mp-updater.plist", "org.example.mp.plist"],
            )
            with (home / "Library/LaunchAgents/org.example.mp-updater.plist").open("rb") as f:
                self.assertEqual(plistlib.load(f)["Label"], "org.example.mp-updater")

    def test_a_runner_gets_only_its_own_agent(self):
        # launchd loads every file there at login, so a server's agent on a
        # runner would start a second server.
        with tempfile.TemporaryDirectory() as tmp:
            home = pathlib.Path(tmp) / "home"
            home.mkdir()
            env = {**os.environ, "HOME": str(home)}
            subprocess.run(["make", "install-runner-plist", f"INSTALL_DIR={tmp}/bin"], cwd=ROOT, env=env, check=True)
            agents = [p.name for p in (home / "Library/LaunchAgents").iterdir()]
            self.assertEqual(agents, ["com.ksoichiro.milepost-runner.plist"])

    def test_plugin_finds_local_bin_without_path(self):
        self.assert_plugin_finds(".local/bin/milepost")

    def test_plugin_ignores_the_binary_name_from_before_the_rename(self):
        with tempfile.TemporaryDirectory() as tmp:
            binary = pathlib.Path(tmp) / ".local/bin/fuda"
            binary.parent.mkdir(parents=True)
            binary.write_text("#!/bin/sh\nprintf 'old binary\\n'\n")
            binary.chmod(0o755)
            env = {"HOME": tmp, "PATH": "/usr/bin:/bin"}
            result = subprocess.run([str(ROOT / "plugins/milepost/scripts/milepost")], env=env, capture_output=True, text=True)
            self.assertEqual(result.returncode, 1)
            self.assertIn("milepost binary not found", result.stderr)

    def assert_plugin_finds(self, relative):
        with tempfile.TemporaryDirectory() as tmp:
            binary = pathlib.Path(tmp) / relative
            binary.parent.mkdir(parents=True)
            binary.write_text("#!/bin/sh\nprintf 'local binary\\n'\n")
            binary.chmod(0o755)
            env = {"HOME": tmp, "PATH": "/usr/bin:/bin"}
            result = subprocess.run([str(ROOT / "plugins/milepost/scripts/milepost")], env=env, capture_output=True, text=True)
            self.assertEqual(result.returncode, 0, result.stderr)
            self.assertEqual(result.stdout, "local binary\n")
