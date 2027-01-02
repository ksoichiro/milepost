import os
import pathlib
import shutil
import subprocess
import tempfile
import unittest

SCRIPTS = pathlib.Path(__file__).resolve().parents[1]
# Made-up words. Never put a real term here: this file is public.
TERM = 'zebra-host'
PORT = '48151'


class TestPrivateTermHooks(unittest.TestCase):
    """Runs real git in a throwaway repository with the hooks turned on."""

    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.root = pathlib.Path(tmp.name).resolve()
        self.home = self.root / 'home'
        self.terms = self.home / '.config' / 'milepost' / 'private-terms'
        self.terms.parent.mkdir(parents=True)
        self.terms.write_text(f'# hosts\n\n{TERM}\n{PORT}\n')
        # Drop GIT_* so that running the tests from a hook cannot reach the real repository.
        self.variables = {k: v for k, v in os.environ.items()
                          if not k.startswith('GIT_') and k != 'XDG_CONFIG_HOME'}
        self.variables.update(HOME=str(self.home), GIT_CONFIG_GLOBAL=os.devnull, GIT_CONFIG_NOSYSTEM='1')
        self.remote = self.root / 'remote.git'
        self.repo = self.root / 'repo'
        self.run_in(self.root, 'git', 'init', '-q', '--bare', str(self.remote))
        self.run_in(self.root, 'git', 'init', '-q', '-b', 'main', str(self.repo))
        (self.repo / 'scripts').mkdir()
        shutil.copytree(SCRIPTS / 'githooks', self.repo / 'scripts' / 'githooks')
        shutil.copy(SCRIPTS / 'check-private-terms.py', self.repo / 'scripts')
        self.git('config', 'user.name', 'Test')
        self.git('config', 'user.email', 'test@example.com')
        self.git('config', 'core.hooksPath', 'scripts/githooks')
        self.git('remote', 'add', 'origin', str(self.remote))
        self.git('add', '.')
        self.git('commit', '-q', '-m', 'chore: start')
        self.git('push', '-q', 'origin', 'main')

    def run_in(self, directory, *command):
        return subprocess.run(command, cwd=directory, env=self.variables, text=True,
                              stdout=subprocess.PIPE, stderr=subprocess.STDOUT)

    def git(self, *args):
        result = self.run_in(self.repo, 'git', *args)
        self.assertEqual(result.returncode, 0, result.stdout)
        return result.stdout

    def blocked(self, *args):
        result = self.run_in(self.repo, 'git', *args)
        self.assertNotEqual(result.returncode, 0, result.stdout)
        return result.stdout

    def write(self, name, text):
        path = self.repo / name
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text(text)
        self.git('add', name)

    def commit_unchecked(self, message):
        self.git('commit', '-q', '--no-verify', '-m', message)

    def test_commit_stops_on_an_added_line_and_names_file_and_line(self):
        self.write('docs/a b.md', 'one\ntwo\n')
        self.git('commit', '-q', '-m', 'docs: add')
        self.write('docs/a b.md', f'one\ntwo\nssh {TERM.upper()}\n')
        out = self.blocked('commit', '-m', 'docs: change')
        self.assertIn('docs/a b.md:3: matches line 3 of the list', out)
        # The output of an agent's command is stored, so it must not repeat the term.
        self.assertNotIn(TERM, out.lower())

    def test_commit_reports_lines_that_look_like_diff_headers(self):
        self.write('a.txt', f'++ b/other.txt\n{TERM}\n')
        self.assertIn('a.txt:2: ', self.blocked('commit', '-m', 'docs: add'))

    def test_commit_stops_on_a_new_file_name(self):
        self.write(f'docs/{TERM}.md', 'text\n')
        out = self.blocked('commit', '-m', 'docs: add')
        self.assertIn('name of a new file', out)
        self.assertNotIn(TERM, out)

    def test_commit_can_remove_a_term(self):
        self.write('a.txt', f'{TERM}\nkeep\n')
        self.commit_unchecked('docs: add')
        self.write('a.txt', 'keep\n')
        self.git('commit', '-q', '-m', 'docs: remove')

    def test_number_matches_only_as_a_whole_word(self):
        self.write('a.txt', f'9{PORT} a{PORT}f\n')
        self.git('commit', '-q', '-m', 'docs: add')
        self.write('a.txt', f'localhost:{PORT}\n')
        self.assertIn('a.txt:1: ', self.blocked('commit', '-m', 'docs: change'))

    def test_commit_message_stops(self):
        out = self.blocked('commit', '--allow-empty', '-m', 'docs: add', '-m', f'for {TERM}')
        self.assertIn('commit message:3: ', out)

    def test_commit_message_ignores_the_comments_git_puts_in_the_editor(self):
        message = self.root / 'message'
        message.write_text(f'docs: add\n\n# Untracked: {TERM}\n'
                           f'# ------------------------ >8 ------------------------\n-{TERM}\n')
        hook = self.repo / 'scripts' / 'githooks' / 'commit-msg'
        result = self.run_in(self.repo, str(hook), str(message))
        self.assertEqual(result.returncode, 0, result.stdout)

    def test_push_stops_on_a_commit_that_skipped_the_hooks(self):
        self.write('a.txt', f'one\n{TERM}\n')
        self.commit_unchecked('docs: add')
        sha = self.git('rev-parse', '--short', 'HEAD').strip()
        self.write('a.txt', 'one\n')
        self.git('commit', '-q', '-m', 'docs: remove')
        self.assertIn(f'{sha} a.txt:2: ', self.blocked('push', 'origin', 'main'))
        self.assertIn(f'{sha} a.txt:2: ', self.blocked('push', 'origin', 'main:new-branch'))

    def test_push_stops_on_a_commit_message(self):
        self.git('commit', '-q', '--no-verify', '--allow-empty', '-m', f'docs: {TERM}')
        self.assertIn('commit message:1: ', self.blocked('push', 'origin', 'main'))

    def test_push_stops_on_a_line_added_while_merging(self):
        self.git('checkout', '-q', '-b', 'topic')
        self.write('a.txt', 'topic\n')
        self.git('commit', '-q', '-m', 'docs: topic')
        self.git('checkout', '-q', 'main')
        self.write('b.txt', 'main\n')
        self.git('commit', '-q', '-m', 'docs: main')
        self.git('merge', '-q', '--no-commit', 'topic')
        self.write('a.txt', f'topic\n{TERM}\n')
        self.commit_unchecked('merge topic')
        self.assertIn('a.txt:2: ', self.blocked('push', 'origin', 'main'))

    def test_push_does_not_check_commits_the_remote_has(self):
        self.write('a.txt', f'{TERM}\n')
        self.commit_unchecked('docs: add')
        self.git('push', '-q', '--no-verify', 'origin', 'main')
        self.git('commit', '-q', '--allow-empty', '-m', 'docs: next')
        self.git('push', '-q', 'origin', 'main:new-branch')
        self.git('push', '-q', 'origin', ':new-branch')

    def test_everything_passes_without_a_list(self):
        self.terms.unlink()
        self.write('a.txt', f'{TERM}\n')
        self.git('commit', '-q', '-m', f'docs: {TERM}')
        self.git('push', '-q', 'origin', 'main')

    def test_git_config_moves_the_list(self):
        self.terms.rename(self.home / 'terms')
        self.git('config', 'milepost.privateTermsFile', '~/terms')
        self.write('a.txt', f'{TERM}\n')
        self.assertIn('a.txt:1: ', self.blocked('commit', '-m', 'docs: add'))

    def test_a_missing_configured_list_warns_and_passes(self):
        self.git('config', 'milepost.privateTermsFile', '~/nowhere')
        self.write('a.txt', f'{TERM}\n')
        self.assertIn('does not exist', self.git('commit', '-m', 'docs: add'))

    def test_a_list_that_cannot_be_read_stops_the_commit(self):
        self.terms.unlink()
        self.terms.mkdir()
        self.write('a.txt', 'text\n')
        self.assertIn('cannot read', self.blocked('commit', '-m', 'docs: add'))


if __name__ == '__main__':
    unittest.main()
