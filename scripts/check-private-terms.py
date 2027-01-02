#!/usr/bin/env python3
"""Stop a commit or a push that contains a term from the owner's private list.

The Git hooks in scripts/githooks call this. The list lives outside the
repository because the repository is public. See "Private terms" in
CONTRIBUTING.md.
"""

import os
import pathlib
import re
import subprocess
import sys

CONFIG_KEY = 'milepost.privateTermsFile'
HUNK = re.compile(r'@@ -\d+(?:,(\d+))? \+(\d+)(?:,(\d+))? @@')
SCISSORS = re.compile(r'# -+ >8 -+$')
# The user's own diff settings must not change the format that added_lines reads.
DIFF_OPTIONS = ['-p', '-U0', '-M', '--no-color', '--no-ext-diff', '--no-textconv',
                '--src-prefix=a/', '--dst-prefix=b/']


def git(*args, check=True):
    result = subprocess.run(['git', '-c', 'core.quotePath=false', *args], stdout=subprocess.PIPE,
                            stderr=None if check else subprocess.DEVNULL, check=check)
    return result.stdout.decode('utf-8', 'replace')


def load_terms():
    """Return (line in the list, pattern) pairs, empty when there is no list."""
    configured = git('config', '--type=path', '--get', CONFIG_KEY, check=False).rstrip('\n')
    if configured:
        path = pathlib.Path(configured)
    else:
        base = os.environ.get('XDG_CONFIG_HOME') or os.path.expanduser('~/.config')
        path = pathlib.Path(base, 'milepost', 'private-terms')
    try:
        text = path.read_text(encoding='utf-8')
    except FileNotFoundError:
        if configured:
            print(f'warning: {CONFIG_KEY} is set, but {path} does not exist. Nothing was checked.',
                  file=sys.stderr)
        return []
    terms = []
    for number, line in enumerate(text.splitlines(), 1):
        term = line.strip()
        if not term or term.startswith('#'):
            continue
        pattern = re.escape(term)
        if term.isdigit():
            # A port number would otherwise match inside hashes and longer numbers.
            pattern = rf'(?<!\w){pattern}(?!\w)'
        terms.append((number, re.compile(pattern, re.IGNORECASE)))
    return terms


def added_lines(diff):
    """Yield (place, text) for each added line."""
    path = ''
    number = removed = added = 0
    for line in diff.split('\n'):
        # Count the lines of a hunk: an added "++ b/x" looks like a file header.
        if removed or added:
            if line.startswith('+'):
                yield f'{path}:{number}', line[1:]
                number += 1
                added -= 1
            elif line.startswith('-'):
                removed -= 1
            continue
        hunk = HUNK.match(line)
        if hunk:
            removed = int(hunk[1] or 1)
            number = int(hunk[2])
            added = int(hunk[3] or 1)
        elif line.startswith('+++ '):
            # Git ends a name that has a space with a tab.
            path = line[4:].rstrip('\t').strip('"')
            path = path[2:] if path.startswith('b/') else path


def new_names(name_status):
    """Yield (place, name) for each added, copied or renamed file."""
    fields = iter(name_status.split('\0'))
    for status in fields:
        if not status:
            continue
        name = next(fields)
        if status[0] in 'RC':
            name = next(fields)
        if status[0] in 'ARC':
            yield 'name of a new file', name


def message_lines(text):
    for number, line in enumerate(text.split('\n'), 1):
        yield f'commit message:{number}', line


def editor_message_lines(text):
    """Leave out what Git adds to the message in the editor and removes again."""
    for place, line in message_lines(text):
        if SCISSORS.match(line):
            return
        if not line.startswith('#'):
            yield place, line


def staged():
    yield from added_lines(git('diff', '--cached', *DIFF_OPTIONS))
    yield from new_names(git('diff', '--cached', '-M', '--name-status', '-z'))


def pushed(remote, refs):
    """Yield the lines of every commit that the remote does not have yet."""
    commits = []
    for ref in refs:
        _, local, _, old = ref.split()
        if not local.strip('0'):
            continue  # deletes the remote branch
        known = [f'--remotes={remote}']
        # After someone else's push, the old commit may not exist here.
        if old.strip('0') and git('rev-parse', '--verify', '--quiet', f'{old}^{{commit}}', check=False):
            known.append(old)
        commits += git('rev-list', local, '--not', *known).split()
    # For a merge, show only what differs from the automatic merge.
    show = ['show', '--format=', '--remerge-diff']
    for commit in dict.fromkeys(commits):
        short = git('rev-parse', '--short', commit).strip()
        for lines in (
            message_lines(git('log', '-1', '--format=%B', commit)),
            added_lines(git(*show, *DIFF_OPTIONS, commit)),
            new_names(git(*show, '-M', '--name-status', '-z', commit)),
        ):
            for place, text in lines:
                yield f'{short} {place}', text


def main(args):
    try:
        terms = load_terms()
    except (OSError, UnicodeDecodeError) as exc:
        print(f'cannot read the list of private terms: {exc}', file=sys.stderr)
        return 1
    if not terms:
        return 0
    hook = args[0]
    if hook == 'pre-commit':
        lines = staged()
    elif hook == 'commit-msg':
        lines = editor_message_lines(pathlib.Path(args[1]).read_text(encoding='utf-8', errors='replace'))
    elif hook == 'pre-push':
        lines = pushed(args[1], sys.stdin.read().splitlines())
    else:
        print(f'unknown hook: {hook}', file=sys.stderr)
        return 2
    found = False
    for place, text in lines:
        for number, pattern in terms:
            if pattern.search(text):
                # Name the place, not the term: this output can end up in a log.
                print(f'{place}: matches line {number} of the list', file=sys.stderr)
                found = True
    if found:
        print('Stopped: private terms must not get into this public repository. '
              'See "Private terms" in CONTRIBUTING.md.', file=sys.stderr)
    return int(found)


if __name__ == '__main__':
    sys.exit(main(sys.argv[1:]))
