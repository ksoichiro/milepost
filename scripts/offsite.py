#!/usr/bin/env python3
"""Off-site copy of the milepost database and images (deploy/README.md, "Off-site
backup"). Installed as ~/.local/bin/milepost-offsite. The standard library only,
because `restore` has to work on a new machine before milepost is there."""

import argparse
import datetime
import json
import os
import pathlib
import sqlite3
import subprocess
import sys
import tempfile
import time
import urllib.request

try:
    import tomllib
except ImportError:
    sys.exit("milepost-offsite needs Python 3.11 or later")

IMAGE_DIRS = ("task-images", "agent-images", "agent-images-pending")
REQUIRED = ("endpoint", "region", "bucket", "prefix", "access_key_id", "secret_access_key")
OPTIONAL = ("ping_url", "data_dir")
LITESTREAM_UNIT = "milepost-litestream.service"
# One snapshot a day, and two hours for a late one.
SNAPSHOT_MAX_AGE = datetime.timedelta(hours=26)
POLL_SECONDS = 10
# The least time an upload gets.
SYNC_SECONDS = 30
# With its defaults, rclone tries a dead storage 30 times, and the failure would be
# reported after more than 6 minutes. The next run is an hour away at most.
RCLONE_GIVE_UP = ("--retries", "2", "--low-level-retries", "3", "--contimeout", "15s", "--timeout", "60s")
# rclone's exit status for a directory that is not there.
RCLONE_NO_DIRECTORY = 3


class Failure(Exception):
    """A reason the owner can read."""


def home_dir(variable, default):
    return pathlib.Path(os.environ.get(variable) or pathlib.Path.home() / default) / "milepost"


def config_path():
    return home_dir("XDG_CONFIG_HOME", ".config") / "offsite.toml"


def state_dir():
    path = home_dir("XDG_STATE_HOME", ".local/state")
    path.mkdir(parents=True, exist_ok=True)
    return path


def litestream_socket():
    return state_dir() / "litestream.sock"


def failed_marker():
    return state_dir() / "offsite-failed"


class Config:
    def __init__(self, path):
        try:
            mode = path.stat().st_mode
            with path.open("rb") as f:
                values = tomllib.load(f)
        except FileNotFoundError:
            raise Failure(f"{path} is missing") from None
        except tomllib.TOMLDecodeError as e:
            raise Failure(f"{path}: {e}") from None
        if mode & 0o077:
            raise Failure(f"{path} holds a secret and others can read it: chmod 600 {path}")
        for key in values:
            if key not in REQUIRED + OPTIONAL:
                raise Failure(f"{path}: unknown key {key}")
        for key in REQUIRED + tuple(k for k in OPTIONAL if k in values):
            if not isinstance(values.get(key), str) or not values[key].strip("/ "):
                raise Failure(f"{path}: {key} is missing or not a text")
        for key in REQUIRED:
            setattr(self, key, values[key])
        self.prefix = values["prefix"].strip("/")
        self.ping_url = values.get("ping_url", "").rstrip("/")
        self.data_dir = pathlib.Path(
            values.get("data_dir")
            or os.environ.get("MILEPOST_DATA_DIR")
            or home_dir("XDG_DATA_HOME", ".local/share")
        ).expanduser()
        self.db = self.data_dir / "milepost.db"

    def tool_environment(self):
        """The environment of litestream and rclone. The only place the key goes
        to: arguments can be read by every user of the machine."""
        return {
            **os.environ,
            "AWS_ACCESS_KEY_ID": self.access_key_id,
            "AWS_SECRET_ACCESS_KEY": self.secret_access_key,
            "RCLONE_CONFIG_OFFSITE_TYPE": "s3",
            "RCLONE_CONFIG_OFFSITE_PROVIDER": "Other",
            "RCLONE_CONFIG_OFFSITE_ENV_AUTH": "true",
            "RCLONE_CONFIG_OFFSITE_ENDPOINT": self.endpoint,
            "RCLONE_CONFIG_OFFSITE_REGION": self.region,
            # A key for one bucket may not ask whether the bucket is there.
            "RCLONE_CONFIG_OFFSITE_NO_CHECK_BUCKET": "true",
        }

    def write_litestream(self, directory):
        """Writes the Litestream configuration. JSON is YAML too, and needs no
        thought about quoting."""
        replica = {
            "type": "s3",
            "endpoint": self.endpoint,
            "region": self.region,
            "bucket": self.bucket,
            "path": f"{self.prefix}/db",
        }
        settings = {
            # For `litestream sync`. Only the owner of the file can use it.
            "socket": {"enabled": True, "path": str(litestream_socket())},
            "snapshot": {"interval": "24h", "retention": "168h"},
            # Each look that finds a change is an upload, which providers charge
            # for. The default is a look every second.
            "dbs": [{"path": str(self.db), "monitor-interval": "30s", "replica": replica}],
        }
        path = pathlib.Path(directory) / "litestream.yml"
        path.write_text(json.dumps(settings, indent=2) + "\n")
        return str(path)

    def remote(self, name):
        return f"offsite:{self.bucket}/{self.prefix}/{name}"


def run_tool(cfg, args, ok=(0,), timeout=None):
    """Runs a tool and returns its output. Its last lines are the reason when it
    fails."""
    try:
        done = subprocess.run(args, env=cfg.tool_environment(), capture_output=True, text=True, timeout=timeout)
    except FileNotFoundError:
        raise Failure(f"{args[0]} is not installed") from None
    except subprocess.TimeoutExpired:
        raise Failure(f"{args[0]} {args[1]} did not finish in {timeout} seconds") from None
    if done.returncode not in ok:
        lines = (done.stderr.strip() or done.stdout.strip()).splitlines()
        raise Failure(f"{args[0]} {args[1]} failed: {' '.join(lines[-2:])[-500:]}")
    return done.stdout


def rclone_copy(cfg, source, dest):
    # Images never change, so the size tells enough. Comparing times would take
    # a request per image.
    run_tool(
        cfg,
        ["rclone", "copy", "--config", "", "--size-only", "--fast-list", *RCLONE_GIVE_UP, str(source), str(dest)],
        ok=(0, RCLONE_NO_DIRECTORY),
    )


def ltx_files(cfg, conf, level):
    out = run_tool(cfg, ["litestream", "ltx", "-config", conf, "-json", "-level", level, str(cfg.db)], timeout=120)
    return json.loads(out) or []


def check_litestream():
    if subprocess.run(["systemctl", "--user", "is-active", "--quiet", LITESTREAM_UNIT]).returncode:
        raise Failure(f"{LITESTREAM_UNIT} is not running, see: journalctl --user -u milepost-litestream")


def sync_database(cfg, deadline):
    """Has Litestream upload the latest writes and returns their transaction. Its
    status is no replacement: after a start it names what it found in the storage,
    before it has looked at the database."""
    while True:
        timeout = max(SYNC_SECONDS, int(deadline - time.monotonic()))
        args = ["-json", "-wait", "-timeout", str(timeout), "-socket", str(litestream_socket()), str(cfg.db)]
        try:
            return json.loads(run_tool(cfg, ["litestream", "sync", *args]))["txid"]
        except Failure:
            check_litestream()
            if time.monotonic() >= deadline:
                raise
        time.sleep(POLL_SECONDS)


def check_database(cfg, conf, wait):
    check_litestream()
    deadline = time.monotonic() + wait
    want = sync_database(cfg, deadline)
    # Ask the storage itself, too.
    have = max((int(f["max_txid"], 16) for f in ltx_files(cfg, conf, "all")), default=0)
    if have < want:
        raise Failure(f"the storage is behind the database: transaction {have} of {want}")
    while True:
        times = [datetime.datetime.fromisoformat(f["timestamp"]) for f in ltx_files(cfg, conf, "9")]
        if times or time.monotonic() >= deadline:
            break
        time.sleep(POLL_SECONDS)
    if not times:
        raise Failure("the storage has no snapshot of the database")
    if datetime.datetime.now(datetime.timezone.utc) - max(times) > SNAPSHOT_MAX_AGE:
        raise Failure(f"the newest snapshot of the database is from {max(times):%Y-%m-%d %H:%M} UTC")


def ping(url):
    # Without the reason: it would go to another company.
    for attempt in range(3):
        try:
            with urllib.request.urlopen(url, timeout=10):
                return
        except OSError as e:
            error = e
            if attempt < 2:
                time.sleep(2)
    # The monitoring service raises the alarm by itself when no ping arrives.
    print(f"the ping did not get through: {error}", file=sys.stderr)


def notify(reason):
    """Sends one push per failure. The marker is written only when the server took
    the push, so that the next run tries again."""
    marker = failed_marker()
    if marker.exists():
        return
    milepost = pathlib.Path.home() / ".local/bin/milepost"
    try:
        done = subprocess.run(
            [str(milepost), "push", "send", "Off-site backup failed", "--body", reason[:900]],
            capture_output=True,
            text=True,
            timeout=60,
        )
        error = (done.stderr.strip() or f"exit status {done.returncode}") if done.returncode else ""
    except (OSError, subprocess.TimeoutExpired) as e:
        error = str(e)
    if error:
        print(f"the notification was not sent, the next run tries again: {error}", file=sys.stderr)
    else:
        marker.write_text(reason + "\n")


def has_tasks(path):
    if not path.is_file():
        return False
    db = sqlite3.connect(f"{path.resolve().as_uri()}?mode=ro", uri=True)
    try:
        return db.execute("SELECT EXISTS (SELECT 1 FROM tasks)").fetchone() == (1,)
    except sqlite3.OperationalError:
        # A server that is just creating its tables.
        return False
    finally:
        db.close()


def cmd_replicate(args):
    cfg = Config(config_path())
    conf = cfg.write_litestream(state_dir())
    # On a new machine the server starts with an empty database. Copied over the old
    # one it would be what `restore` gets.
    known = (cfg.data_dir / ".milepost.db-litestream").exists()
    if not known and not has_tasks(cfg.db) and ltx_files(cfg, conf, "all"):
        raise Failure("this server has no tasks, but the storage has a copy: restore it first, or set another prefix")
    try:
        os.execvpe("litestream", ["litestream", "replicate", "-config", conf], cfg.tool_environment())
    except FileNotFoundError:
        raise Failure("litestream is not installed") from None


def cmd_run(args):
    cfg = None
    start = time.monotonic()
    try:
        cfg = Config(config_path())
        for name in IMAGE_DIRS:
            if (cfg.data_dir / name).is_dir():
                rclone_copy(cfg, cfg.data_dir / name, cfg.remote(name))
        with tempfile.TemporaryDirectory() as tmp:
            check_database(cfg, cfg.write_litestream(tmp), args.wait * 60)
    except (Failure, OSError, ValueError, KeyError) as e:
        reason = str(e) if isinstance(e, Failure) else f"{type(e).__name__}: {e}"
        if cfg and cfg.ping_url:
            ping(cfg.ping_url + "/fail")
        notify(reason)
        raise Failure(reason) from None
    failed_marker().unlink(missing_ok=True)
    if cfg.ping_url:
        ping(cfg.ping_url)
    print(f"the off-site backup is up to date (checked in {time.monotonic() - start:.0f} s)")


def print_summary(directory):
    db_path = directory / "milepost.db"
    if not db_path.is_file():
        raise Failure(f"{db_path} is missing")
    db = sqlite3.connect(f"{db_path.resolve().as_uri()}?mode=ro", uri=True)
    try:
        # Without the tables of the search index, which follow from the others.
        tables = [
            name
            for (name,) in db.execute(
                "SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%'"
                " AND name NOT LIKE '%_fts%' ORDER BY name"
            )
        ]
        for table in tables:
            (rows,) = db.execute(f'SELECT count(*) FROM "{table}"').fetchone()
            print(f"{table}: {rows}")
        (newest,) = db.execute("SELECT max(updated_at) FROM tasks").fetchone()
        print(f"newest change of a task: {newest}")
        used = db.execute("SELECT DISTINCT task_id, image_id FROM task_images").fetchall()
    except sqlite3.Error as e:
        raise Failure(f"{db_path}: {e}") from None
    finally:
        db.close()
    for name in IMAGE_DIRS:
        sizes = [p.stat().st_size for p in (directory / name).rglob("*") if p.is_file()]
        print(f"files in {name}: {len(sizes)} ({sum(sizes)} bytes)")
    missing = sum(not (directory / "task-images" / task / image).is_file() for task, image in used)
    print(f"task images without a file: {missing}")


def cmd_summary(args):
    print_summary(args.dir)


def cmd_restore(args):
    cfg = Config(config_path())
    target = args.dir
    if target.exists() and (not target.is_dir() or any(target.iterdir())):
        raise Failure(f"{target} is not empty")
    start = time.monotonic()
    target.mkdir(parents=True, exist_ok=True)
    with tempfile.TemporaryDirectory() as tmp:
        conf = cfg.write_litestream(tmp)
        print("restoring the database", flush=True)
        out = str(target / "milepost.db")
        run_tool(cfg, ["litestream", "restore", "-config", conf, "-integrity-check", "full", "-o", out, str(cfg.db)])
    print("restoring the images", flush=True)
    for name in IMAGE_DIRS:
        rclone_copy(cfg, cfg.remote(name), target / name)
    print_summary(target)
    print(f"restored to {target} in {time.monotonic() - start:.0f} s")


def main():
    # What it writes is the database and images of the owner.
    os.umask(0o077)
    parser = argparse.ArgumentParser(prog="milepost-offsite", description="Off-site copy of the milepost data")
    commands = parser.add_subparsers(dest="command", required=True)
    replicate = commands.add_parser("replicate", help="copy the database all the time (started by systemd)")
    replicate.set_defaults(func=cmd_replicate)
    run = commands.add_parser("run", help="copy the images and check the copy of the database")
    run.add_argument("--wait", type=float, default=3, help="minutes the storage may be behind (default 3)")
    run.set_defaults(func=cmd_run)
    for name, func, text in (
        ("restore", cmd_restore, "fill an empty directory from the storage"),
        ("summary", cmd_summary, "count the rows and images of a data directory"),
    ):
        command = commands.add_parser(name, help=text)
        command.add_argument("dir", type=pathlib.Path)
        command.set_defaults(func=func)
    args = parser.parse_args()
    try:
        args.func(args)
    except (Failure, OSError) as e:
        sys.exit(f"milepost-offsite: {e}")


if __name__ == "__main__":
    main()
