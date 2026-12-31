"""scripts/verify-server.sh with a stand-in for the milepost binary and the seed.
Both write down the environment they were started with."""

import json
import os
import pathlib
import shutil
import subprocess
import sys
import tempfile
import unittest

ROOT = pathlib.Path(__file__).resolve().parents[2]

SERVER = f"""#!{sys.executable}
import http.server, json, os
with open("server-env.json", "w") as f:
    json.dump(dict(os.environ), f)
class Handler(http.server.BaseHTTPRequestHandler):
    def do_GET(self):
        self.send_response(200)
        self.end_headers()
    def log_message(self, *args):
        pass
host, port = os.environ["MILEPOST_LISTEN"].split(":")
http.server.HTTPServer((host, int(port)), Handler).serve_forever()
"""

SEED = f"""#!{sys.executable}
import json, os
with open("seed-env.json", "w") as f:
    json.dump(dict(os.environ), f)
"""

# What an agent session on a runner has in its environment.
SESSION = {
    "MILEPOST_URL": "https://production.invalid",
    "MILEPOST_TOKEN": "secret",
    "MILEPOST_TOKEN_FILE": "/nonexistent/session-token",
    "MILEPOST_AGENT_ID": "session",
    "MILEPOST_AGENT_SPOOL": "/nonexistent/spool",
}


class VerifyServerTest(unittest.TestCase):
    def test_session_variables_reach_neither_the_server_nor_the_seed(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = pathlib.Path(tmp)
            (root / "scripts").mkdir()
            (root / "bin").mkdir()
            script = root / "scripts/verify-server.sh"
            shutil.copy(ROOT / "scripts/verify-server.sh", script)
            for path, text in ((root / "bin/milepost", SERVER), (root / "scripts/seed.sh", SEED)):
                path.write_text(text)
                path.chmod(0o755)
            # MILEPOST_BASE_PATH stands for a setting the caller passes on purpose.
            env = {**os.environ, **SESSION, "TMPDIR": tmp, "MILEPOST_BASE_PATH": "/pv/"}
            try:
                subprocess.run([script, "start"], env=env, check=True, capture_output=True, timeout=60)
            finally:
                subprocess.run([script, "stop"], env=env, check=True, timeout=60)
            for name in ("server", "seed"):
                got = json.loads((root / f"{name}-env.json").read_text())
                for key, value in SESSION.items():
                    with self.subTest(process=name, variable=key):
                        self.assertNotEqual(got.get(key), value)
                self.assertEqual(got["MILEPOST_BASE_PATH"], "/pv/")


if __name__ == "__main__":
    unittest.main()
