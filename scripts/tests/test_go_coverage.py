import importlib.util
import io
import pathlib
import sys
import tempfile
import unittest
from contextlib import redirect_stderr, redirect_stdout

sys.dont_write_bytecode = True
path = pathlib.Path(__file__).resolve().parents[1] / 'check-go-coverage.py'
spec = importlib.util.spec_from_file_location('go_coverage', path)
cov = importlib.util.module_from_spec(spec)
spec.loader.exec_module(cov)

MODULE = 'github.com/ksoichiro/milepost'


class TestTotal(unittest.TestCase):
    def test_weights_blocks_by_statement_count(self):
        profile = [
            'mode: atomic',
            f'{MODULE}/internal/a/a.go:1.1,2.2 3 5',
            f'{MODULE}/internal/a/a.go:3.1,4.2 1 0',
        ]
        self.assertEqual(cov.total(profile, MODULE), (3, 4))

    def test_counts_a_block_listed_twice_once(self):
        profile = [
            'mode: atomic',
            f'{MODULE}/internal/a/a.go:1.1,2.2 2 0',
            f'{MODULE}/internal/a/a.go:1.1,2.2 2 4',
        ]
        self.assertEqual(cov.total(profile, MODULE), (2, 2))

    def test_skips_excluded_paths(self):
        profile = [
            'mode: atomic',
            f'{MODULE}/internal/a/a.go:1.1,2.2 1 1',
            f'{MODULE}/cmd/milepost/main.go:1.1,2.2 5 0',
            f'{MODULE}/internal/cmd/openapi/main.go:1.1,2.2 5 0',
            f'{MODULE}/internal/agent/stubclaude/stub.go:1.1,2.2 5 0',
        ]
        self.assertEqual(cov.total(profile, MODULE), (1, 1))

    def test_does_not_exclude_a_path_that_only_starts_like_an_excluded_one(self):
        profile = ['mode: atomic', f'{MODULE}/cmdline/x.go:1.1,2.2 1 0']
        self.assertEqual(cov.total(profile, MODULE), (0, 1))


class TestMain(unittest.TestCase):
    def run_main(self, profile_lines, floor):
        with tempfile.TemporaryDirectory() as tmp:
            profile = pathlib.Path(tmp, 'coverage.out')
            profile.write_text('\n'.join(profile_lines) + '\n')
            floor_file = pathlib.Path(tmp, 'floor')
            floor_file.write_text(f'{floor}\n')
            out, err = io.StringIO(), io.StringIO()
            with redirect_stdout(out), redirect_stderr(err):
                code = cov.main([str(profile), str(floor_file)])
            return code, out.getvalue(), err.getvalue()

    def profile(self, covered, total):
        return [
            'mode: atomic',
            f'{MODULE}/internal/a/a.go:1.1,2.2 {covered} 1',
            f'{MODULE}/internal/a/a.go:3.1,4.2 {total - covered} 0',
        ]

    def test_passes_at_or_above_the_floor_and_prints_the_total(self):
        code, out, _ = self.run_main(self.profile(3, 4), 75)
        self.assertEqual(code, 0)
        self.assertIn('75.0%', out)

    def test_fails_below_the_floor(self):
        code, _, err = self.run_main(self.profile(3, 4), 76)
        self.assertEqual(code, 1)
        self.assertIn('below the floor', err)

    def test_suggests_raising_the_floor_when_a_whole_point_above_it(self):
        _, out, _ = self.run_main(self.profile(4, 5), 75)
        self.assertIn('raise', out)
        self.assertIn('80', out)

    def test_fails_when_the_profile_is_empty(self):
        code, _, err = self.run_main(['mode: atomic'], 0)
        self.assertEqual(code, 1)
        self.assertIn('no statements', err)


if __name__ == '__main__':
    unittest.main()
