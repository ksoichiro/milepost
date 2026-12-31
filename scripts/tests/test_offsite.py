"""scripts/offsite.py with stand-ins for litestream, rclone, systemctl, milepost
and the monitoring service. The storage is a directory."""

import datetime
import http.server
import json
import os
import pathlib
import sqlite3
import subprocess
import sys
import tempfile
import threading
import unittest

SCRIPT = pathlib.Path(__file__).resolve().parents[1] / "offsite.py"

SECRET = "the-secret"

# What litestream knows is in the files local (a transaction) and ltx.json.
LITESTREAM = """#!/bin/sh
echo "litestream $*" >> "$FAKE/log"
[ "$AWS_SECRET_ACCESS_KEY" = the-secret ] || { echo "no key" >&2; exit 1; }
[ ! -e "$FAKE/storage-down" ] || { echo "first line
storage refused" >&2; exit 1; }
conf=$3
case "$1" in
replicate) cat "$conf" ;;
sync)
	[ -s "$FAKE/local" ] || { echo "no socket" >&2; exit 1; }
	echo '{"txid": '"$(cat "$FAKE/local")"'}'
	;;
ltx) cat "$FAKE/ltx.json" ;;
restore) cp "$FAKE/storage/db" "$7" ;;
esac
"""

# Copies between the storage directory and the disk.
RCLONE = """#!/bin/sh
echo "rclone $*" >> "$FAKE/log"
[ "$AWS_SECRET_ACCESS_KEY" = the-secret ] && [ "$RCLONE_CONFIG_OFFSITE_ENDPOINT" = https://s3.example.com ] || exit 1
[ ! -e "$FAKE/storage-down" ] || { echo "storage refused" >&2; exit 1; }
for dest; do from=$to; to=$dest; done
path() { case "$1" in offsite:*) echo "$FAKE/storage/${1#offsite:}" ;; *) echo "$1" ;; esac }
from=$(path "$from") to=$(path "$to")
[ -d "$from" ] || exit 3
mkdir -p "$to" && cp -R "$from/." "$to/"
"""

MILEPOST = """#!/bin/sh
[ ! -e "$FAKE/server-down" ] || { echo "no server" >&2; exit 1; }
echo "$*" >> "$FAKE/pushes"
"""


class Pings(http.server.BaseHTTPRequestHandler):
    def do_GET(self):
        self.server.paths.append(self.path)
        self.send_response(200)
        self.end_headers()

    def log_message(self, *args):
        pass


def script(path, body):
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(body)
    path.chmod(0o755)


@unittest.skipIf(sys.version_info < (3, 11), "offsite.py needs tomllib")
class OffsiteTest(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.fake = pathlib.Path(tmp.name)
        self.home = self.fake / "home"
        self.data = self.home / ".local/share/milepost"
        self.storage = self.fake / "storage/bkt/pre"
        self.log = self.fake / "log"
        self.pushes = self.fake / "pushes"
        script(self.fake / "bin/litestream", LITESTREAM)
        script(self.fake / "bin/rclone", RCLONE)
        script(self.fake / "bin/systemctl", '#!/bin/sh\n[ ! -e "$FAKE/litestream-stopped" ]\n')
        script(self.home / ".local/bin/milepost", MILEPOST)

        self.pings = http.server.HTTPServer(("127.0.0.1", 0), Pings)
        self.pings.paths = []
        threading.Thread(target=self.pings.serve_forever, args=(0.01,), daemon=True).start()
        self.addCleanup(self.pings.server_close)
        self.addCleanup(self.pings.shutdown)

        self.config = self.home / ".config/milepost/offsite.toml"
        self.config.parent.mkdir(parents=True)
        self.write_config()

        (self.data / "task-images/t1").mkdir(parents=True)
        (self.data / "task-images/t1/a.png").write_text("image")
        self.make_db(self.data / "milepost.db")
        self.set_txids(local=0x1F, remote=0x1F)

    def write_config(self, **changes):
        values = {
            "endpoint": "https://s3.example.com",
            "region": "auto",
            "bucket": "bkt",
            "prefix": "pre",
            "access_key_id": "key",
            "secret_access_key": SECRET,
            "ping_url": f"http://127.0.0.1:{self.pings.server_port}/check",
            **changes,
        }
        self.config.write_text("".join(f"{k} = {json.dumps(v)}\n" for k, v in values.items() if v is not None))
        self.config.chmod(0o600)

    def make_db(self, path):
        db = sqlite3.connect(path)
        db.executescript(
            "CREATE TABLE tasks (id TEXT, updated_at TEXT);"
            "CREATE TABLE task_images (task_id TEXT, comment_id TEXT, image_id TEXT);"
            "INSERT INTO tasks VALUES ('t1', '2026-12-30T00:00:00Z'), ('t2', '2026-12-31T00:00:00Z');"
            "INSERT INTO task_images VALUES ('t1', '', 'a.png'), ('t1', 'c', 'a.png'), ('t2', '', 'b.png');"
        )
        db.close()

    def set_txids(self, local, remote, snapshot_age=1):
        (self.fake / "local").write_text(str(local or ""))
        time = datetime.datetime.now(datetime.timezone.utc) - datetime.timedelta(hours=snapshot_age)
        files = [{"max_txid": f"{t:016x}", "timestamp": f"{time:%Y-%m-%dT%H:%M:%SZ}"} for t in (1, remote) if remote]
        (self.fake / "ltx.json").write_text(json.dumps(files))

    def offsite(self, *args, ok=True):
        dropped = ("XDG_", "MILEPOST_", "AWS_", "RCLONE_")
        environment = {k: v for k, v in os.environ.items() if not k.startswith(dropped)}
        environment.update(FAKE=str(self.fake), HOME=str(self.home), PATH=f"{self.fake}/bin:/usr/bin:/bin", no_proxy="*")
        done = subprocess.run(
            [sys.executable, "-B", str(SCRIPT), *args], env=environment, capture_output=True, text=True, timeout=30
        )
        output = done.stdout + done.stderr
        self.assertEqual(done.returncode == 0, ok, output)
        self.assertNotIn("Traceback", output)
        return output

    def run_once(self, ok=True):
        return self.offsite("run", "--wait", "0", ok=ok)

    def test_run_copies_the_images_and_checks_the_database(self):
        self.assertIn("up to date", self.run_once())
        self.assertEqual((self.storage / "task-images/t1/a.png").read_text(), "image")
        self.assertEqual(self.pings.paths, ["/check"])
        self.assertFalse(self.pushes.exists())
        self.assertNotIn(SECRET, self.log.read_text())

    def test_run_keeps_deleted_images_in_the_storage(self):
        self.run_once()
        (self.data / "task-images/t1/a.png").unlink()
        self.run_once()
        self.assertTrue((self.storage / "task-images/t1/a.png").exists())
        self.assertNotIn("rclone sync", self.log.read_text())

    def test_run_without_a_ping_url(self):
        self.write_config(ping_url=None)
        self.run_once()
        self.assertEqual(self.pings.paths, [])

    def test_run_that_cannot_ping_is_still_a_success(self):
        self.write_config(ping_url="http://127.0.0.1:1/check")
        self.assertIn("the ping did not get through", self.run_once())

    def assert_run_fails(self, want):
        self.assertIn(want, self.run_once(ok=False))
        self.assertEqual(self.pings.paths, ["/check/fail"])
        self.assertIn("push send Off-site backup failed --body", self.pushes.read_text())
        self.assertIn(want, self.pushes.read_text())

    def test_run_fails_when_the_storage_refuses(self):
        (self.fake / "storage-down").touch()
        self.assert_run_fails("storage refused")

    def test_run_fails_without_litestream(self):
        (self.fake / "litestream-stopped").touch()
        self.assert_run_fails("milepost-litestream.service is not running")

    def test_run_does_not_wait_for_a_litestream_that_stopped(self):
        # It is there for the first look only, as when it refuses to start.
        script(self.fake / "bin/systemctl", '#!/bin/sh\nmkdir "$FAKE/looked" 2>/dev/null\n')
        self.set_txids(local=0, remote=0)
        self.assertIn("is not running", self.offsite("run", "--wait", "60", ok=False))

    def test_run_fails_when_the_storage_is_behind(self):
        self.set_txids(local=0x1F, remote=0x1E)
        self.assert_run_fails("transaction 30 of 31")

    def test_run_fails_when_nothing_was_uploaded(self):
        self.set_txids(local=0, remote=0)
        self.assert_run_fails("litestream sync failed: no socket")

    def test_run_uploads_the_latest_writes_before_it_looks(self):
        # The status of litestream is not enough: just after a start it names the
        # transaction it found in the storage, not the newest one of the database.
        self.run_once()
        log = self.log.read_text()
        socket = json.loads(self.offsite("replicate"))["socket"]
        self.assertTrue(socket["enabled"])
        call = f"litestream sync -json -wait -timeout [1-9][0-9]* -socket {socket['path']} {self.data}/milepost.db"
        self.assertRegex(log, call)
        self.assertLess(log.index("litestream sync"), log.index("litestream ltx"))

    def test_run_fails_when_the_snapshot_is_old(self):
        self.set_txids(local=0x1F, remote=0x1F, snapshot_age=27)
        self.assert_run_fails("the newest snapshot")

    def test_run_gives_up_on_a_dead_storage_soon(self):
        # rclone tries 30 times by default: over 6 minutes until the notification.
        self.run_once()
        for option in ("--retries 2", "--low-level-retries 3", "--contimeout 15s", "--timeout 60s"):
            self.assertIn(option, self.log.read_text())

    def test_run_fails_without_rclone(self):
        (self.fake / "bin/rclone").unlink()
        self.assert_run_fails("rclone is not installed")

    def test_one_push_per_failure(self):
        down = self.fake / "storage-down"
        down.touch()
        self.run_once(ok=False)
        self.run_once(ok=False)
        self.assertEqual(len(self.pushes.read_text().splitlines()), 1)
        self.assertEqual(self.pings.paths, ["/check/fail"] * 2)
        down.unlink()
        self.run_once()
        down.touch()
        self.run_once(ok=False)
        self.assertEqual(len(self.pushes.read_text().splitlines()), 2)

    def test_a_push_the_server_did_not_take_is_sent_by_the_next_run(self):
        (self.fake / "storage-down").touch()
        (self.fake / "server-down").touch()
        self.assertIn("the next run tries again", self.run_once(ok=False))
        self.assertEqual(self.pings.paths, ["/check/fail"])
        (self.fake / "server-down").unlink()
        self.run_once(ok=False)
        self.assertEqual(len(self.pushes.read_text().splitlines()), 1)

    def test_config_refusals(self):
        for want, change in {
            "is missing": self.config.unlink,
            "chmod 600": lambda: self.config.chmod(0o644),
            "bucket is missing": lambda: self.write_config(bucket=None),
            "prefix is missing": lambda: self.write_config(prefix="/"),
            "unknown key buket": lambda: self.write_config(buket="x"),
            "offsite.toml:": lambda: self.config.write_text("bucket = \n"),
        }.items():
            with self.subTest(want):
                self.write_config()
                self.pushes.unlink(missing_ok=True)
                (self.home / ".local/state/milepost/offsite-failed").unlink(missing_ok=True)
                change()
                self.assertIn(want, self.run_once(ok=False))
                self.assertIn(want, self.pushes.read_text())
                self.assertIn(want, self.offsite("replicate", ok=False))

    def test_replicate_does_not_put_an_empty_server_over_a_copy(self):
        refusal = "restore it first, or set another prefix"
        db = self.data / "milepost.db"
        db.unlink()
        self.assertIn(refusal, self.offsite("replicate", ok=False))
        self.make_db(db)
        with sqlite3.connect(db) as conn:
            conn.execute("DELETE FROM tasks")
        conn.close()
        self.assertIn(refusal, self.offsite("replicate", ok=False))
        self.assertNotIn("litestream replicate", self.log.read_text())
        # Its own copy, and an empty storage.
        (self.data / ".milepost.db-litestream").mkdir()
        self.offsite("replicate")
        (self.data / ".milepost.db-litestream").rmdir()
        self.set_txids(local=0, remote=0)
        self.offsite("replicate")

    def test_replicate_starts_litestream_without_the_key_in_its_file(self):
        out = self.offsite("replicate")
        conf = json.loads(out)
        self.assertEqual(conf["dbs"][0]["path"], str(self.data / "milepost.db"))
        self.assertEqual(conf["dbs"][0]["replica"]["path"], "pre/db")
        self.assertNotIn(SECRET, out + self.log.read_text())

    def test_restore(self):
        self.run_once()
        (self.fake / "storage/db").write_bytes((self.data / "milepost.db").read_bytes())
        target = self.fake / "new"
        out = self.offsite("restore", str(target))
        self.assertIn("tasks: 2\n", out)
        self.assertIn("files in task-images: 1 (5 bytes)", out)
        self.assertIn("task images without a file: 1\n", out)
        self.assertRegex(out, r"restored to .* in \d+ s")
        self.assertIn("-integrity-check full", self.log.read_text())
        self.assertEqual((target / "task-images/t1/a.png").read_text(), "image")
        self.assertEqual(target.stat().st_mode & 0o077, 0)
        self.assertIn("is not empty", self.offsite("restore", str(target), ok=False))

    def test_restore_from_a_storage_that_refuses(self):
        (self.fake / "storage-down").touch()
        self.assertIn("storage refused", self.offsite("restore", str(self.fake / "new"), ok=False))

    def test_summary(self):
        out = self.offsite("summary", str(self.data))
        self.assertIn("task_images: 3\ntasks: 2\nnewest change of a task: 2026-12-31T00:00:00Z\n", out)
        self.assertIn("is missing", self.offsite("summary", str(self.fake), ok=False))


if __name__ == "__main__":
    unittest.main()
