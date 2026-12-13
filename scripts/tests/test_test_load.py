import importlib.util
import pathlib
import sys
import unittest
from unittest import mock

sys.dont_write_bytecode = True
path = pathlib.Path(__file__).resolve().parents[1] / 'check-test-load.py'
spec = importlib.util.spec_from_file_location('test_load', path)
load = importlib.util.module_from_spec(spec)
spec.loader.exec_module(load)


class TestProcessCounting(unittest.TestCase):
    def test_counts_roots_and_ignores_children_and_unrelated_commands(self):
        processes = [
            (10, 1, '/usr/local/go/bin/go test -race ./...'),
            (11, 10, '/tmp/package.test -test.v'),
            (20, 1, 'node /repo/node_modules/.bin/vitest run'),
            (21, 20, 'node /repo/node_modules/.bin/vitest worker'),
            (30, 1, 'node /repo/node_modules/.bin/playwright test'),
            (40, 1, 'echo go test ./...'),
        ]
        self.assertEqual(load.count_runs(processes), 3)

    def test_counts_playwright_test_package_cli(self):
        self.assertEqual(load.count_runs([(1, 0, 'node /repo/node_modules/@playwright/test/cli.js test')]), 1)

    def test_does_not_count_playwright_browser_or_vitest_editor(self):
        self.assertEqual(load.count_runs([(1, 0, 'node playwright-helper.js'), (2, 0, 'vim vitest')]), 0)


class TestGuard(unittest.TestCase):
    @mock.patch.dict('os.environ', {'MILEPOST_TEST_MAX_RUNS': '2'}, clear=True)
    @mock.patch.object(load.time, 'sleep')
    @mock.patch.object(load.subprocess, 'check_output', side_effect=[
        '10 1 go test ./...\n20 1 go test ./...\n',
        '10 1 go test ./...\n',
    ])
    def test_waits_until_capacity_is_available(self, check_output, sleep):
        self.assertEqual(load.main(), 0)
        sleep.assert_called_once()
        self.assertEqual(check_output.call_count, 2)

    @mock.patch.dict('os.environ', {'MILEPOST_TEST_MAX_RUNS': '0'}, clear=True)
    def test_rejects_invalid_limit(self):
        self.assertEqual(load.main(), 1)

    @mock.patch.dict('os.environ', {'MILEPOST_SKIP_LOAD_CHECK': '1'}, clear=True)
    @mock.patch.object(load.subprocess, 'check_output')
    def test_skip_bypasses_process_check(self, check_output):
        self.assertEqual(load.main(), 0)
        check_output.assert_not_called()

    @mock.patch.dict('os.environ', {'MILEPOST_TEST_MAX_RUNS': '1'}, clear=True)
    @mock.patch.object(load.time, 'monotonic', side_effect=[0, 600])
    @mock.patch.object(load.subprocess, 'check_output', return_value='10 1 go test ./...\n')
    def test_times_out(self, check_output, monotonic):
        self.assertEqual(load.main(), 1)


if __name__ == '__main__':
    unittest.main()
