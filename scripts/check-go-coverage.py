#!/usr/bin/env python3
"""Print the total Go statement coverage and fail when it is below the floor.

Usage: scripts/check-go-coverage.py [PROFILE] [FLOOR_FILE]

`go tool cover -func` cannot leave packages out, so the total is computed here
from the profile that `go test -coverprofile` wrote.
"""

import pathlib
import sys

ROOT = pathlib.Path(__file__).resolve().parents[1]

# Paths relative to the module root. Entry points (main packages) and the stub
# binaries that tests run as child processes are exercised through other
# processes, which the profile never sees, so they would count as uncovered.
EXCLUDED = (
    'cmd/',
    'internal/cmd/',
    'internal/agent/stubclaude/',
)


def module_path():
    for line in (ROOT / 'go.mod').read_text().splitlines():
        if line.startswith('module '):
            return line.split()[1]
    raise ValueError('module line not found in go.mod')


def total(lines, module):
    """Return (covered, total) statements over the blocks not excluded."""
    prefix = module + '/'
    blocks = {}
    for line in lines:
        line = line.strip()
        if not line or line.startswith('mode:'):
            continue
        block, statements, count = line.rsplit(' ', 2)
        name = block.split(':', 1)[0]
        relative = name[len(prefix):] if name.startswith(prefix) else name
        if relative.startswith(EXCLUDED):
            continue
        # A block can appear once per test binary that loaded its package.
        hit = int(count) > 0
        blocks[block] = (int(statements), blocks.get(block, (0, False))[1] or hit)
    covered = sum(n for n, hit in blocks.values() if hit)
    return covered, sum(n for n, _ in blocks.values())


def main(argv):
    profile = pathlib.Path(argv[0]) if argv else ROOT / 'coverage.out'
    floor_file = pathlib.Path(argv[1]) if len(argv) > 1 else ROOT / 'scripts' / 'go-coverage-floor'
    covered, statements = total(profile.read_text().splitlines(), module_path())
    if statements == 0:
        print(f'check-go-coverage: no statements in {profile}', file=sys.stderr)
        return 1
    floor = float(floor_file.read_text().strip())
    percent = 100 * covered / statements
    print(f'Go coverage: {percent:.1f}% of statements ({covered}/{statements}), floor {floor:g}%')
    if percent < floor:
        print(f'check-go-coverage: {percent:.1f}% is below the floor of {floor:g}% in {floor_file}',
              file=sys.stderr)
        return 1
    if int(percent) > floor:
        print(f'Coverage is up: raise the floor in {floor_file} to {int(percent)}')
    return 0


if __name__ == '__main__':
    sys.exit(main(sys.argv[1:]))
