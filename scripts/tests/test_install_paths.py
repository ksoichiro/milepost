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
            for source in (ROOT / "deploy/launchd").glob("*.plist"):
                target = home / "Library/LaunchAgents" / source.name
                with target.open("rb") as f:
                    command = plistlib.load(f)["ProgramArguments"][2]
                tokens = shlex.split(command)
                index = tokens.index("exec")
                self.assertEqual(pathlib.Path(tokens[index + 1]).parent, install_dir)
                self.assertNotIn("@INSTALL_DIR@", command)
                if source.name == "com.ksoichiro.fuda-updater.plist":
                    self.assertIn(str(install_dir), tokens[1])

    def test_plugin_finds_local_bin_without_path(self):
        with tempfile.TemporaryDirectory() as tmp:
            binary = pathlib.Path(tmp) / ".local/bin/fuda"
            binary.parent.mkdir(parents=True)
            binary.write_text("#!/bin/sh\nprintf 'local binary\\n'\n")
            binary.chmod(0o755)
            env = {"HOME": tmp, "PATH": "/usr/bin:/bin"}
            result = subprocess.run([str(ROOT / "plugins/fuda/scripts/fuda")], env=env, capture_output=True, text=True)
            self.assertEqual(result.returncode, 0, result.stderr)
            self.assertEqual(result.stdout, "local binary\n")
