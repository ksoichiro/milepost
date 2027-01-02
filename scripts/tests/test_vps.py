"""scripts/vps.sh against a fake VPS: a temporary home, with stand-ins for ssh,
sudo, systemctl and the milepost binary. Nothing leaves this machine."""

import fcntl
import os
import pathlib
import shutil
import subprocess
import tempfile
import unittest

ROOT = pathlib.Path(__file__).resolve().parents[2]

# Runs the command "on the host": the home of the user who logs in, and its tools
# before the real ones.
SSH = """#!/bin/sh
[ "$1" != -o ] || shift 2
echo "$1" >> "$FAKE/ssh-hosts"
shift
cd "$FAKE/$LOGIN_HOME" && HOME="$FAKE/$LOGIN_HOME" PATH="$FAKE/remote-bin:$PATH" exec /bin/sh -c "$*"
"""

# Like the real one it changes HOME but stays in the directory of the caller, and
# never asks for a password.
SUDO = """#!/bin/sh
[ "$1 $2 $3" = "-n -H -u" ] || exit 2
if [ "$4" != milepost ]; then echo "sudo: a password is required" >&2; exit 1; fi
shift 4
HOME="$FAKE/home" exec "$@"
"""

# The server "runs" while the file running exists. Starting a version writes its
# name into the database, like a migration would.
SYSTEMCTL = """#!/bin/sh
echo "$*" >> "$FAKE/systemctl.log"
case "$*" in
*"stop milepost.service"*) rm -f "$FAKE/running" ;;
*"start milepost.service"* | *"enable --now milepost.service"*)
  touch "$FAKE/running"
  rm -f "$FAKE/polls"
  "$HOME/.local/bin/milepost" version >> "$FAKE/db" ;;
*"show milepost.service"*)
  # The version crash dies at the third look and is started again by systemd.
  polls=$(cat "$FAKE/polls" 2>/dev/null || echo 0)
  if [ "$("$HOME/.local/bin/milepost" version)" = "milepost crash" ] && [ "$polls" -ge 3 ]; then
    echo 200
  else
    echo 100
  fi ;;
esac
"""

MILEPOST = """#!/bin/sh
migrating=
case "$1 $2" in
"version ") echo "milepost @VERSION@" ;;
"config check") [ ! -e "$FAKE/bad-config" ] ;;
"push send") [ "@VERSION@" != old ] ;;
"server status")
  [ -e "$FAKE/running" ] && [ "@VERSION@" != broken ] || exit 1
  polls=$(($(cat "$FAKE/polls" 2>/dev/null || echo 0) + 1))
  echo "$polls" > "$FAKE/polls"
  # sleep does nothing here, so one look stands for one second.
  case @VERSION@ in
  crash) migrating=yes ;;
  slow) [ "$polls" -gt 200 ] || migrating=yes ;;
  esac
  if [ -n "$migrating" ]; then
    echo "$polls" > "$FAKE/most-polls"
    echo "error: server at http://127.0.0.1:3832: the database is being migrated" >&2
    exit 1
  fi
  echo "ok @VERSION@ at http://127.0.0.1:3832" ;;
"data backup")
  [ -e "$FAKE/running" ] || exit 1
  cp "$FAKE/db" "$FAKE/backup.db" && echo "$FAKE/backup.db" ;;
"data restore")
  [ ! -e "$FAKE/running" ] && [ ! -e "$FAKE/bad-restore" ] || exit 1
  cp "$3" "$FAKE/db" ;;
*) exit 2 ;;
esac
"""

# Stands in for the build: `make build-linux LINUX_ARCH=x VERSION=y`.
MAKE = """#!/bin/sh
echo "$*" >> "$FAKE/make.log"
arch=${2#LINUX_ARCH=}
sed "s/@VERSION@/${3#VERSION=}/" "$FAKE/milepost.in" > "bin/milepost-linux-$arch"
chmod +x "bin/milepost-linux-$arch"
"""

GO = """#!/bin/sh
case "$1" in
build) echo "$GOOS/$GOARCH" > "$3" ;;
*) [ ! -e "$FAKE/bad-migrations" ] ;;
esac
"""

# macOS has no flock command. This one locks the same way, on the descriptor
# that it shares with the calling shell.
FLOCK = """#!/usr/bin/env python3
import fcntl, sys
assert sys.argv[1] == "-n"
try:
    fcntl.flock(int(sys.argv[2]), fcntl.LOCK_EX | fcntl.LOCK_NB)
except BlockingIOError:
    sys.exit(1)
"""

# Stands in for scripts/load-test.py on the host.
LOAD_TEST = """import os, sys
files = sorted(os.listdir("milepost-loadtest-bin"))
print("measured", *files, *sys.argv[1:], open("milepost-loadtest-bin/loaddata").read())
sys.exit(3 if "fail" in sys.argv else 0)
"""


def script(path, body):
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(body)
    path.chmod(0o755)


class VPSTest(unittest.TestCase):
    """One user who logs in and runs the server."""

    login_home = "home"
    run_as = ""

    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.fake = pathlib.Path(tmp.name)
        self.home = self.fake / "home"
        self.home.mkdir()
        self.bin = self.home / ".local/bin/milepost"
        self.db = self.fake / "db"
        # A copy, so that the stand-in for the build writes into its own bin/.
        self.repo = self.fake / "repo"
        shutil.copytree(ROOT / "deploy/systemd", self.repo / "deploy/systemd")
        (self.repo / "scripts").mkdir()
        (self.repo / "bin").mkdir()
        for name in ("vps.sh", "vps-remote.sh", "offsite.py"):
            shutil.copy(ROOT / "scripts" / name, self.repo / "scripts" / name)
        (self.repo / "scripts/load-test.py").write_text(LOAD_TEST)
        (self.fake / "milepost.in").write_text(MILEPOST)
        script(self.fake / "bin/ssh", SSH)
        script(self.fake / "bin/make", MAKE)
        script(self.fake / "bin/go", GO)
        script(self.fake / "bin/git", '#!/bin/sh\ncat "$FAKE/branch"\n')
        script(self.fake / "remote-bin/sudo", SUDO)
        script(self.fake / "remote-bin/systemctl", SYSTEMCTL)
        script(self.fake / "remote-bin/loginctl", '#!/bin/sh\ncat "$FAKE/linger"\n')
        script(self.fake / "remote-bin/journalctl", "#!/bin/sh\necho the server log\n")
        script(self.fake / "remote-bin/flock", FLOCK)
        script(self.fake / "remote-bin/sleep", "#!/bin/sh\n")
        script(self.fake / "remote-bin/uname", '#!/bin/sh\ncat "$FAKE/platform"\n')
        (self.fake / "branch").write_text("main\n")
        (self.fake / "linger").write_text("yes\n")
        (self.fake / "platform").write_text("Linux aarch64\n")

    def vps(self, action, version="v2", host="my-vps", ok=True, **variables):
        env = {k: v for k, v in os.environ.items() if not k.startswith(("XDG_", "MILEPOST_"))}
        env.update(FAKE=str(self.fake), VERSION=version, PATH=f"{self.fake}/bin:{env['PATH']}")
        env.update({"LOGIN_HOME": self.login_home, "VPS_RUN_AS": self.run_as, **variables})
        result = subprocess.run(
            [str(self.repo / "scripts/vps.sh"), action, host], env=env, capture_output=True, text=True, timeout=60
        )
        output = result.stdout + result.stderr
        self.assertEqual(result.returncode == 0, ok, output)
        return output

    def version(self, path=None):
        env = {**os.environ, "FAKE": str(self.fake)}
        out = subprocess.run([str(path or self.bin), "version"], env=env, capture_output=True, text=True, check=True)
        return out.stdout.strip()

    def running(self):
        return (self.fake / "running").exists()

    def installed(self):
        self.vps("install", "v1")
        (self.fake / "systemctl.log").unlink()

    def assert_untouched(self):
        self.assertEqual(self.version(), "milepost v1")
        self.assertTrue(self.running())
        log = self.fake / "systemctl.log"
        self.assertFalse(log.exists(), log.exists() and log.read_text())

    def test_install(self):
        out = self.vps("install", "v1")
        self.assertIn("milepost v1 is running", out)
        self.assertEqual(self.version(), "milepost v1")
        units = sorted(p.name for p in (self.home / ".config/systemd/user").iterdir())
        self.assertEqual(
            units,
            [
                "milepost-backup.service",
                "milepost-backup.timer",
                "milepost-updater.path",
                "milepost-updater.service",
                "milepost.service",
            ],
        )
        log = (self.fake / "systemctl.log").read_text()
        self.assertIn("--user daemon-reload\n--user enable --now milepost.service milepost-backup.timer", log)
        self.assertIn("--user enable milepost-updater.service milepost-updater.path\n--user restart milepost-updater.path", log)
        self.assertEqual(set((self.fake / "ssh-hosts").read_text().split()), {"my-vps"})
        self.assertIn("LINUX_ARCH=arm64 VERSION=v1", (self.fake / "make.log").read_text())

    def test_install_builds_for_the_architecture_of_the_host(self):
        (self.fake / "platform").write_text("Linux x86_64\n")
        self.vps("install", "v1")
        self.assertIn("LINUX_ARCH=amd64", (self.fake / "make.log").read_text())

    def test_install_refuses_before_the_build(self):
        for name, content, want in (
            ("linger", "no\n", "enable-linger"),
            ("platform", "Darwin arm64\n", "only Linux"),
            ("branch", "topic\n", "only main"),
        ):
            with self.subTest(name):
                before = (self.fake / name).read_text()
                (self.fake / name).write_text(content)
                self.assertIn(want, self.vps("install", "v1", ok=False))
                self.assertFalse((self.fake / "make.log").exists())
                self.assertFalse(self.bin.exists())
                (self.fake / name).write_text(before)

    def test_install_refuses_an_installed_server(self):
        self.installed()
        self.assertIn("deploy-vps", self.vps("install", "v2", ok=False))
        self.assert_untouched()

    def test_a_host_is_required(self):
        self.assertIn("set VPS", self.vps("update", host="", ok=False))
        self.assertIn("set VPS", self.vps("update", host="-oProxyCommand=x", ok=False))
        self.assertFalse((self.fake / "ssh-hosts").exists())

    def test_update_and_rollback_keep_the_database(self):
        self.installed()
        self.assertIn("updated from v1 to v2", self.vps("update", "v2"))
        self.assertEqual(self.version(), "milepost v2")
        self.assertEqual(self.version(f"{self.bin}.prev"), "milepost v1")
        with self.db.open("a") as f:
            f.write("written after the update\n")
        self.assertIn("rolled back to v1", self.vps("rollback"))
        self.assertEqual(self.version(), "milepost v1")
        self.assertTrue(self.running())
        self.assertIn("written after the update", self.db.read_text())
        self.assertIn("no previous version", self.vps("rollback", ok=False))
        self.assertTrue(self.running())

    def test_rollback_db_brings_back_the_database_from_before_the_update(self):
        self.installed()
        before = self.db.read_text()
        self.vps("update", "v2")
        # What the retention does the next night.
        (self.fake / "backup.db").unlink()
        self.vps("rollback-db")
        self.assertEqual(self.version(), "milepost v1")
        self.assertTrue(self.running())
        self.assertEqual(self.db.read_text(), before + "milepost v1\n")

    def test_rollback_db_that_cannot_restore_keeps_the_version(self):
        self.installed()
        self.vps("update", "v2")
        (self.fake / "bad-restore").touch()
        self.assertIn("the version was not changed", self.vps("rollback-db", ok=False))
        self.assertEqual(self.version(), "milepost v2")
        self.assertTrue(self.running())

    def test_a_failed_update_goes_back_by_itself(self):
        self.installed()
        before = self.db.read_text()
        out = self.vps("update", "broken", ok=False)
        self.assertIn("the server log", out)
        self.assertIn("the update failed, v1 is running again", out)
        self.assertEqual(self.version(), "milepost v1")
        self.assertTrue(self.running())
        self.assertEqual(self.db.read_text(), before + "milepost v1\n")

    def test_an_update_waits_for_a_long_migration(self):
        self.installed()
        out = self.vps("update", "slow")
        self.assertIn("updated from v1 to slow", out)
        self.assertIn("the database is being migrated", out)
        self.assertEqual((self.fake / "most-polls").read_text(), "200\n")
        self.assertEqual(self.version(), "milepost slow")

    def test_a_server_that_dies_in_a_migration_fails_the_update_at_once(self):
        self.installed()
        before = self.db.read_text()
        out = self.vps("update", "crash", ok=False)
        self.assertIn("the server stopped", out)
        self.assertIn("the update failed, v1 is running again", out)
        self.assertEqual((self.fake / "most-polls").read_text(), "3\n")
        self.assertEqual(self.version(), "milepost v1")
        self.assertEqual(self.db.read_text(), before + "milepost v1\n")

    def test_update_refusals_change_nothing(self):
        self.installed()
        self.assertIn("installed already", self.vps("update", "v1", ok=False))
        self.assert_untouched()
        for name, want in (("bad-config", "config check failed"), ("bad-migrations", "")):
            with self.subTest(name):
                (self.fake / name).touch()
                self.assertIn(want, self.vps("update", "v2", ok=False))
                self.assert_untouched()
                (self.fake / name).unlink()

    def test_load_test_leaves_the_installed_server_alone(self):
        self.installed()
        (self.fake / "branch").write_text("topic\n")
        out = self.vps("load-test", LOAD_TEST_ARGS="--idle 5 -- -tasks 10")
        self.assertIn("measured load-test.py loaddata milepost --bin milepost-loadtest-bin --idle 5 -- -tasks 10", out)
        self.assertIn("linux/arm64", out)
        self.assert_untouched()
        self.assertFalse((self.home / "milepost-loadtest-bin").exists())

    def test_load_test_that_fails_cleans_up_too(self):
        self.vps("load-test", ok=False, LOAD_TEST_ARGS="fail")
        self.assertFalse((self.home / "milepost-loadtest-bin").exists())

    def test_update_of_a_server_that_is_down(self):
        self.installed()
        (self.fake / "running").unlink()
        self.assertIn("deploy-vps-nobackup", self.vps("update", "v2", ok=False))
        self.assertEqual(self.version(), "milepost v1")
        self.vps("update-nobackup", "v2")
        self.assertEqual(self.version(), "milepost v2")
        self.assertTrue(self.running())
        self.assertIn("took no backup", self.vps("rollback-db", ok=False))
        self.assertTrue(self.running())

    def test_an_update_without_a_backup_forgets_the_older_one(self):
        self.installed()
        self.vps("update", "v2")
        self.vps("update-nobackup", "v3")
        self.assertIn("took no backup", self.vps("rollback-db", ok=False))

    def test_units(self):
        self.installed()
        unit = self.home / ".config/systemd/user/milepost.service"
        unit.write_text("old\n")
        self.vps("units")
        self.assertEqual(unit.read_text(), (ROOT / "deploy/systemd/milepost.service").read_text())
        log = (self.fake / "systemctl.log").read_text()
        self.assertIn("daemon-reload", log)
        self.assertNotIn("milepost.service", log)
        self.assertIn("--user enable milepost-updater.service milepost-updater.path\n--user restart milepost-updater.path", log)

    def test_nothing_runs_next_to_an_update_from_the_web_ui(self):
        self.installed()
        self.vps("update", "v2")
        (self.fake / "systemctl.log").unlink()
        (self.fake / "make.log").unlink()
        before = self.db.read_text()
        # The path of internal/cli/updater.go.
        with (self.home / ".local/state/milepost/update.lock").open("w") as lock:
            fcntl.flock(lock, fcntl.LOCK_EX)
            for action in ("update", "update-nobackup", "rollback", "rollback-db"):
                with self.subTest(action):
                    self.assertIn("another update", self.vps(action, "v3", ok=False))
                    self.assertFalse((self.fake / "systemctl.log").exists())
                    self.assertEqual(self.version(), "milepost v2")
            # The check comes before the build, which takes minutes.
            self.assertFalse((self.fake / "make.log").exists())
        self.assertEqual(self.db.read_text(), before)
        self.vps("rollback")
        self.assertEqual(self.version(), "milepost v1")

    def offsite_ready(self):
        self.installed()
        for tool in ("litestream", "rclone"):
            script(self.fake / "remote-bin" / tool, "#!/bin/sh\n")
        config = self.home / ".config/milepost/offsite.toml"
        config.parent.mkdir(parents=True)
        config.touch()
        # The script itself has its own tests.
        script(
            self.repo / "scripts/offsite.py",
            '#!/bin/sh\necho "offsite $*" >> "$FAKE/systemctl.log"\n[ ! -e "$FAKE/bad-offsite" ]\n',
        )

    def test_offsite(self):
        self.offsite_ready()
        self.vps("offsite")
        for name in ("milepost-litestream.service", "milepost-offsite.service", "milepost-offsite.timer"):
            self.assertTrue((self.home / ".config/systemd/user" / name).exists(), name)
        self.assertEqual(
            (self.fake / "systemctl.log").read_text().splitlines(),
            [
                "--user daemon-reload",
                "--user enable milepost-litestream.service",
                "--user restart milepost-litestream.service",
                "offsite run --wait 60",
                "--user enable --now milepost-offsite.timer",
            ],
        )

    def test_offsite_that_fails_does_not_start_the_timer(self):
        self.offsite_ready()
        (self.fake / "bad-offsite").touch()
        self.assertIn("the off-site backup failed", self.vps("offsite", ok=False))
        self.assertNotIn("milepost-offsite.timer", (self.fake / "systemctl.log").read_text())

    def test_offsite_refusals_change_nothing(self):
        self.assertIn("make install-vps", self.vps("offsite", ok=False))
        self.offsite_ready()
        config = self.home / ".config/milepost/offsite.toml"
        config.unlink()
        self.assertIn("offsite.toml is missing", self.vps("offsite", ok=False))
        config.touch()
        (self.fake / "remote-bin/rclone").unlink()
        self.assertIn("rclone is not installed", self.vps("offsite", ok=False))
        self.assert_untouched()
        self.assertFalse((self.home / ".local/bin/milepost-offsite").exists())
        self.vps("update", "old")
        self.assertIn("make deploy-vps", self.vps("offsite", ok=False))


class SeparateUsersTest(VPSTest):
    """The same with a login user who switches to the user of the server."""

    login_home = "login"
    run_as = "milepost"

    def setUp(self):
        super().setUp()
        self.login = self.fake / "login"
        self.login.mkdir()

    def vps(self, *args, **kwargs):
        output = super().vps(*args, **kwargs)
        self.assertEqual(list(self.login.iterdir()), [], "nothing may land in the home of the login user")
        return output

    def test_a_user_it_may_not_switch_to_stops_before_the_build(self):
        for action in ("install", "units", "offsite", "update", "load-test", "rollback"):
            with self.subTest(action):
                out = self.vps(action, ok=False, VPS_RUN_AS="other")
                self.assertIn("cannot switch to other", out)
                self.assertFalse((self.fake / "make.log").exists())
        self.assertEqual(list(self.home.iterdir()), [])

    def test_a_name_that_the_shell_would_read_is_refused(self):
        for name in ("a b", "x;reboot", "-i", "#0"):
            with self.subTest(name):
                self.assertIn("VPS_RUN_AS", self.vps("update", ok=False, VPS_RUN_AS=name))
        self.assertFalse((self.fake / "ssh-hosts").exists())

    def test_a_forgotten_user_is_named(self):
        self.installed()
        self.assertIn("VPS_RUN_AS", self.vps("update", "v2", ok=False, VPS_RUN_AS=""))
        (self.fake / "linger").write_text("no\n")
        self.assertIn("VPS_RUN_AS", self.vps("install", "v2", ok=False, VPS_RUN_AS=""))
        self.assert_untouched()

    def test_make_passes_the_user_on(self):
        for args in (["VPS_RUN_AS=a b"], []):
            with self.subTest(args):
                env = {**os.environ, "VPS_RUN_AS": "a b"}
                result = subprocess.run(
                    ["make", "rollback-vps", "VPS=my-vps", *args], cwd=ROOT, env=env, capture_output=True, text=True
                )
                self.assertIn("VPS_RUN_AS", result.stderr)


class DeployGuardTest(unittest.TestCase):
    def test_deploy_stops_when_the_server_is_elsewhere(self):
        go = shutil.which("go")
        for target in ("deploy", "deploy-nobackup"):
            with self.subTest(target), tempfile.TemporaryDirectory() as tmp:
                tmp = pathlib.Path(tmp)
                config = tmp / "config/milepost/config.toml"
                config.parent.mkdir(parents=True)
                config.write_text('url = "https://vps.example.ts.net"\n')
                script(tmp / "bin/git", "#!/bin/sh\necho main\n")
                # Only the guard may run. Everything else is noted and fails.
                script(tmp / "bin/go", f'#!/bin/sh\n[ "$1" = run ] && exec "{go}" "$@"\necho "go $*" >> "{tmp}/reached"\nexit 1\n')
                for name in ("launchctl", "pnpm", "milepost"):
                    script(tmp / "bin" / name, f'#!/bin/sh\necho "{name} $*" >> "{tmp}/reached"\nexit 1\n')
                env = {k: v for k, v in os.environ.items() if not k.startswith("MILEPOST_")}
                env.update(XDG_CONFIG_HOME=str(tmp / "config"), PATH=f"{tmp}/bin:{env['PATH']}")
                result = subprocess.run(
                    ["make", target, f"INSTALL_DIR={tmp}/bin"], cwd=ROOT, env=env, capture_output=True, text=True
                )
                self.assertNotEqual(result.returncode, 0)
                self.assertIn("make deploy-vps", result.stderr)
                reached = tmp / "reached"
                self.assertFalse(reached.exists(), reached.exists() and reached.read_text())


if __name__ == "__main__":
    unittest.main()
