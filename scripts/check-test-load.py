#!/usr/bin/env python3
"""Wait until fewer than the configured number of test runs are active."""

import os
import re
import subprocess
import sys
import time


def is_test_command(command):
    parts = command.split()
    if not parts:
        return False
    executable = os.path.basename(parts[0])
    if executable == 'go':
        return len(parts) > 1 and parts[1] == 'test'
    if executable in ('vitest', 'playwright'):
        return True
    if executable in ('node', 'node.exe') and len(parts) > 1:
        return bool(re.search(r'/(?:vitest(?:\.mjs)?|playwright(?:/cli\.js)?|@playwright/test/cli\.js|\.bin/(?:vitest|playwright))$', parts[1]))
    return False


def count_runs(processes):
    parents = {pid: parent for pid, parent, _ in processes}
    matches = {pid for pid, _, command in processes if is_test_command(command)}
    count = 0
    for pid in matches:
        parent = parents.get(pid, 0)
        seen = {pid}
        while parent and parent not in seen and parent not in matches:
            seen.add(parent)
            parent = parents.get(parent, 0)
        if parent not in matches:
            count += 1
    return count


def main():
    if os.environ.get('MILEPOST_SKIP_LOAD_CHECK') == '1':
        return 0
    try:
        limit = int(os.environ.get('MILEPOST_TEST_MAX_RUNS', '2'))
        if limit < 1:
            raise ValueError
    except ValueError:
        print('MILEPOST_TEST_MAX_RUNS must be a positive integer', file=sys.stderr)
        return 1
    deadline = time.monotonic() + 600
    while True:
        try:
            output = subprocess.check_output(['ps', '-A', '-o', 'pid=,ppid=,command='], text=True)
            processes = []
            for line in output.splitlines():
                fields = line.strip().split(None, 2)
                if len(fields) == 3:
                    processes.append((int(fields[0]), int(fields[1]), fields[2]))
            count = count_runs(processes)
        except (OSError, subprocess.CalledProcessError, ValueError) as exc:
            print(f'Cannot check test load: {exc}', file=sys.stderr)
            return 1
        if count < limit:
            return 0
        remaining = deadline - time.monotonic()
        if remaining <= 0:
            print(f'Timed out after 10 minutes waiting for test capacity ({count} runs, limit {limit})', file=sys.stderr)
            return 1
        print(f'Waiting for {count} other test runs (limit {limit})', flush=True)
        time.sleep(min(10, remaining))


if __name__ == '__main__':
    sys.exit(main())
