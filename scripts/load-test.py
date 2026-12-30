#!/usr/bin/env python3
"""Measures a milepost server with made-up data of a given size, on the Linux
machine it runs on. `make load-test-vps VPS=my-vps` starts it on a VPS.

It works in a directory and on a port of its own, so a server that is installed
on the machine keeps running and its data is not touched. Needs a systemd user
session and nothing beyond the standard library.
"""

import argparse
import json
import os
import pathlib
import secrets
import shutil
import statistics
import subprocess
import sys
import threading
import time
import urllib.parse
import urllib.request

PORT = 3942
URL = f"http://127.0.0.1:{PORT}"
UNIT = "milepost-loadtest"
MIB = 1 << 20
# `make deploy-vps` goes back to the old version when the new one does not
# answer within about this many seconds (scripts/vps-remote.sh).
UPDATE_LIMIT = 60
KEPT_BACKUPS = 34  # internal/backupprune, Default


def meminfo():
    out = {}
    with open("/proc/meminfo") as f:
        for line in f:
            key, value = line.split(":")
            out[key] = int(value.split()[0]) / 1024
    return out


def used_swap():
    m = meminfo()
    return m["SwapTotal"] - m["SwapFree"]


def status_mib(pid, key):
    try:
        with open(f"/proc/{pid}/status") as f:
            for line in f:
                if line.startswith(key + ":"):
                    return int(line.split()[1]) / 1024
    except OSError:
        pass
    return 0.0


class Watch:
    """Samples memory and swap while a step runs. The peak of the server comes
    from the kernel, so a spike between two samples is not missed."""

    def __init__(self, pid=0):
        self.pid = pid

    def __enter__(self):
        if self.pid:
            pathlib.Path(f"/proc/{self.pid}/clear_refs").write_text("5")
        self.swap_before = self.swap = used_swap()
        self.free = meminfo()["MemAvailable"]
        self.stop = threading.Event()
        self.thread = threading.Thread(target=self.sample, daemon=True)
        self.began = time.monotonic()
        self.thread.start()
        return self

    def sample(self):
        while not self.stop.wait(0.2):
            self.swap = max(self.swap, used_swap())
            self.free = min(self.free, meminfo()["MemAvailable"])

    def __exit__(self, *_):
        self.seconds = time.monotonic() - self.began
        self.stop.set()
        self.thread.join()
        self.peak = status_mib(self.pid, "VmHWM")


def first_victim():
    # When memory runs out, the kernel must take the test and not the server
    # that is installed on this machine.
    pathlib.Path("/proc/self/oom_score_adj").write_text("800")


class LoadTest:
    def __init__(self, args):
        self.args = args
        self.home = args.dir
        self.data = self.home / "data"
        self.milepost = str(args.bin / "milepost")
        self.loaddata = str(args.bin / "loaddata")
        self.pid = 0
        self.version = "?"
        self.rows = []
        self.latency = []
        self.backup_mib = 0
        self.token = secrets.token_hex(16)
        self.settings = {
            "XDG_CONFIG_HOME": str(self.home / "config"),
            "XDG_DATA_HOME": str(self.home / "share"),
            "MILEPOST_LISTEN": f"127.0.0.1:{PORT}",
            "MILEPOST_URL": URL,
            "MILEPOST_TOKEN": self.token,
            "MILEPOST_ACTOR": "load-test",
        }
        self.variables = {k: v for k, v in os.environ.items() if not k.startswith("MILEPOST_")}
        # ssh without a login shell can leave this out, and systemctl needs it.
        self.variables.setdefault("XDG_RUNTIME_DIR", f"/run/user/{os.getuid()}")

    # Processes

    def systemctl(self, *args):
        return subprocess.run(["systemctl", "--user", *args], env=self.variables, text=True,
                              stdout=subprocess.PIPE, stderr=subprocess.DEVNULL).stdout.strip()

    def start_unit(self, name, data, *command):
        self.stop_unit(name)
        settings = {**self.settings, "MILEPOST_DATA_DIR": str(data)}
        subprocess.run(["systemd-run", "--user", "--quiet", f"--unit={name}", "-p", "OOMScoreAdjust=800",
                        *(f"--setenv={k}={v}" for k, v in settings.items()), self.milepost, *command],
                       env=self.variables, check=True)
        return int(self.systemctl("show", "-p", "MainPID", "--value", name) or 0)

    def stop_unit(self, name):
        self.systemctl("stop", name)
        self.systemctl("reset-failed", name)

    def start_server(self, data, limit=1800):
        """Returns the pid once the server answers."""
        began = time.monotonic()
        pid = self.start_unit(UNIT, data, "server", "run")
        while time.monotonic() - began < limit:
            try:
                self.get("/api/v1/health")
                return pid
            except OSError:
                pass
            if self.systemctl("is-active", UNIT) not in ("active", "activating"):
                raise RuntimeError("the server ended before it answered")
            time.sleep(0.05)
        raise RuntimeError(f"the server did not answer within {limit} s")

    def cli(self, *args, stdin=""):
        """Runs the client and returns its output and its peak memory."""
        p = subprocess.Popen([self.milepost, *args], env={**self.variables, **self.settings}, text=True,
                             preexec_fn=first_victim, stdin=subprocess.PIPE,
                             stdout=subprocess.PIPE, stderr=subprocess.STDOUT)
        p.stdin.write(stdin)
        p.stdin.close()
        out = p.stdout.read().strip()
        # wait4 and not p.wait: it has the peak of this one process.
        _, code, usage = os.wait4(p.pid, 0)
        p.returncode = os.waitstatus_to_exitcode(code)
        if p.returncode != 0:
            raise RuntimeError(f"milepost {' '.join(args[:2])} ended with {p.returncode}, "
                               f"peak {usage.ru_maxrss / 1024:.0f} MiB: {out[-300:]}")
        return out, usage.ru_maxrss / 1024

    def get(self, path):
        request = urllib.request.Request(URL + path, headers={"Authorization": "Bearer " + self.token})
        with urllib.request.urlopen(request, timeout=300) as r:
            return r.read()

    def timed_get(self, path):
        began = time.monotonic()
        self.get(path)
        return (time.monotonic() - began) * 1000

    # Results

    def row(self, step, watch, note="", client=0.0):
        self.rows.append((step, f"{watch.seconds:.1f}", f"{watch.peak:.0f}" if watch.peak else "-",
                          f"{client:.0f}" if client else "-", f"{watch.swap - watch.swap_before:.0f}",
                          f"{watch.free:.0f}", note))
        print(f"  {watch.seconds:.1f} s, server peak {watch.peak:.0f} MiB. {note}", file=sys.stderr, flush=True)

    def attempt(self, step, fn):
        """A step that fails, out of memory for example, is a result too."""
        print(step, file=sys.stderr, flush=True)
        try:
            fn(step)
        except Exception as e:
            reason = " ".join(str(e).split())
            if self.systemctl("is-active", UNIT) != "active":
                result = self.systemctl("show", "-p", "Result", "--value", UNIT)
                reason += f" (the server is down: {result})"
            self.rows.append((step, "-", "-", "-", "-", "-", "FAILED: " + reason))
            print(f"  FAILED: {reason}", file=sys.stderr, flush=True)

    # Steps

    def generate(self, data, *extra):
        data.mkdir()
        subprocess.run([self.loaddata, "-dir", data, *self.args.data, *extra], check=True, preexec_fn=first_victim)
        # A start after a reboot reads from the disk, not from memory.
        fd = os.open(data / "milepost.db", os.O_RDONLY)
        try:
            os.fsync(fd)
            os.posix_fadvise(fd, 0, 0, os.POSIX_FADV_DONTNEED)
        finally:
            os.close(fd)

    def startup(self, step):
        with Watch() as w:
            self.pid = self.start_server(self.data)
        w.peak = status_mib(self.pid, "VmHWM")
        self.version = json.loads(self.get("/api/v1/health"))["version"]
        self.row(step, w)

    def idle(self, step):
        code = json.loads(self.cli("runner", "add", "load", "--json")[0])["code"]
        self.cli("runner", "register", stdin=code + "\n")
        self.start_unit(UNIT + "-runner", self.home / "runner", "runner", "run")
        for _ in range(150):
            runners = json.loads(self.get("/api/v1/runners"))
            if any(r["name"] == "load" and r["status"] == "online" for r in runners):
                break
            time.sleep(0.2)
        else:
            raise RuntimeError("the runner did not come online")
        with Watch(self.pid) as w:
            time.sleep(self.args.idle)
        self.row(step, w, f"{status_mib(self.pid, 'VmRSS'):.0f} MiB at the end")

    def paths(self):
        q = urllib.parse.quote
        tasks = json.loads(self.get("/api/v1/tasks?limit=50"))["items"]
        details = [json.loads(self.get(f"/api/v1/tasks/{t['display_id']}")) for t in tasks]
        detail = max(details, key=lambda d: len(d["agent_sessions"]))
        task = detail["display_id"]
        words = " ".join(d["title"] for d in details).split()
        common = max(set(words), key=words.count)
        rare = max(set(words), key=lambda w: (-words.count(w), len(w)))
        paths = {
            "health": "/api/v1/health",
            "projects": "/api/v1/projects",
            "task list": "/api/v1/tasks?limit=100",
            "task list of a project": "/api/v1/tasks?limit=100&q=" + q("project:LOAD1"),
            "task detail": f"/api/v1/tasks/{task}",
            "search, common word": "/api/v1/search?q=" + q(common),
            "search, rare word": "/api/v1/search?q=" + q(rare),
        }
        if detail["agent_sessions"]:
            session = detail["agent_sessions"][0]["id"]
            paths["events of a session"] = f"/api/v1/agent-sessions/{session}/events?latest=true"
        return paths

    def requests(self, step):
        paths = self.paths()
        with Watch(self.pid) as w:
            for name, path in paths.items():
                times = [self.timed_get(path) for _ in range(20)]
                self.latency.append((name, times[0], statistics.median(times), max(times)))
        self.row(step, w, f"{len(paths)} kinds, 20 of each")

    def backup(self, step):
        times, stop = [], threading.Event()

        def browse():
            while not stop.is_set():
                times.append(self.timed_get("/api/v1/tasks?limit=100"))
                stop.wait(0.5)

        browser = threading.Thread(target=browse, daemon=True)
        with Watch(self.pid) as w:
            browser.start()
            try:
                path = self.cli("data", "backup")[0].splitlines()[-1]
            finally:
                stop.set()
                browser.join()
        self.backup_mib = os.path.getsize(path) / MIB
        self.row(step, w, f"{self.backup_mib:.0f} MiB file. Task list meanwhile: "
                          f"median {statistics.median(times):.0f} ms, max {max(times):.0f} ms")
        copy = self.home / "pre-update.db"
        with Watch() as w:
            shutil.copyfile(path, copy)
        self.row("copy of the backup, as deploy-vps makes", w)
        copy.unlink()

    def export(self, step):
        out = self.home / "export.json"
        with Watch(self.pid) as w:
            client = self.cli("data", "export", "--out", str(out))[1]
        self.row(step, w, f"{out.stat().st_size / MIB:.0f} MiB file", client)

    def import_(self, step):
        out = self.home / "export.json"
        if not out.exists():
            raise RuntimeError("there is no export to import")
        self.pid = self.start_server(self.home / "imported")
        with Watch(self.pid) as w:
            client = self.cli("data", "import", str(out))[1]
        self.row(step, w, "into an empty database", client)

    def migrate(self, step):
        self.stop_unit(UNIT)
        data = self.home / "old"
        self.generate(data, "-schema", str(self.args.schema), "-images-mib", "0")
        with Watch() as w:
            self.pid = self.start_server(data)
        w.peak = status_mib(self.pid, "VmHWM")
        verdict = "within" if w.seconds < UPDATE_LIMIT else "OVER"
        self.row(step, w, f"from migration {self.args.schema}, {verdict} the {UPDATE_LIMIT} s that deploy-vps waits")

    def run(self):
        before = meminfo()
        print("making the data", file=sys.stderr, flush=True)
        self.generate(self.data)
        db_mib = os.path.getsize(self.data / "milepost.db") / MIB
        for step, fn in [("start, nothing cached", self.startup), ("idle with a runner", self.idle),
                         ("requests", self.requests), ("data backup", self.backup), ("restart", self.startup),
                         ("data export", self.export), ("data import", self.import_),
                         ("start that migrates", self.migrate)]:
            self.attempt(step, fn)
        self.report(before, db_mib)

    def report(self, before, db_mib):
        disk = shutil.disk_usage(self.home)
        print(f"\n## Load test of milepost {self.version}\n")
        print(f"- Machine: {os.uname().machine}, {os.cpu_count()} CPU, {before['MemTotal']:.0f} MiB of memory "
              f"({before['MemAvailable']:.0f} available before the test), {before['SwapTotal']:.0f} MiB of swap")
        print(f"- Database: {db_mib:.0f} MiB, options of loaddata: {' '.join(self.args.data) or 'none'}\n")
        table(["Step", "Seconds", "Server peak MiB", "Client peak MiB", "Swap added MiB",
               "Lowest available MiB", "Note"], self.rows)
        print()
        table(["Request", "First ms", "Median ms", "Max ms"],
              [(name, *(f"{v:.0f}" for v in values)) for name, *values in self.latency])
        if self.backup_mib:
            print(f"\n{KEPT_BACKUPS} backups of this size take {self.backup_mib * KEPT_BACKUPS / 1024:.1f} GiB. "
                  f"The disk has {disk.total / 1024 / MIB:.0f} GiB.")

    def clean_up(self):
        self.stop_unit(UNIT + "-runner")
        self.stop_unit(UNIT)
        shutil.rmtree(self.home, ignore_errors=True)


def table(head, rows):
    for r in [head, ["---"] * len(head), *rows]:
        print("| " + " | ".join(str(c).replace("|", "\\|") for c in r) + " |")


def main():
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument("--bin", type=pathlib.Path, required=True, help="directory with the milepost and loaddata binaries")
    p.add_argument("--dir", type=pathlib.Path, default=pathlib.Path.home() / "milepost-loadtest-data",
                   help="work directory, must not exist, removed at the end")
    p.add_argument("--idle", type=float, default=30, help="seconds to watch the idle server")
    p.add_argument("--schema", type=int, default=52,
                   help="migration that the last step starts from; 52 is before one that copies all agent events")
    p.add_argument("data", nargs="*", help="options for loaddata, after --")
    args = p.parse_args()
    args.bin = args.bin.resolve()
    args.dir = args.dir.absolute()
    try:
        args.dir.mkdir(parents=True)
    except FileExistsError:
        sys.exit(f"{args.dir} exists already. Remove it first if it is left from an earlier test.")
    test = LoadTest(args)
    try:
        test.run()
    finally:
        test.clean_up()


if __name__ == "__main__":
    main()
