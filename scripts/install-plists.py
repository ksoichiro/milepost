#!/usr/bin/env python3
"""Render launchd agents with the selected installation directory and label.

The templates in deploy/launchd are named milepost*.plist. The label of the
server agent is LAUNCHD_LABEL (default com.ksoichiro.milepost) and the others
add -backup, -preview, -updater or -runner, so a rendered file is
<label><suffix>.plist.

launchd loads every file in ~/Library/LaunchAgents at login. The agent of a
runner is therefore rendered only with --runner, and then alone: a server
machine does not start a runner that is not registered, and a runner machine
does not start a server.
"""

import html
import os
from pathlib import Path
import shlex
import sys

root = Path(__file__).resolve().parent.parent
install_dir = os.path.abspath(os.environ["INSTALL_DIR"])
label = os.environ.get("LAUNCHD_LABEL") or "com.ksoichiro.milepost"
destination = Path.home() / "Library/LaunchAgents"
destination.mkdir(parents=True, exist_ok=True)
runner_only = "--runner" in sys.argv[1:]
for source in (root / "deploy/launchd").glob("*.plist"):
    if (source.stem == "milepost-runner") != runner_only:
        continue
    contents = (
        source.read_text()
        .replace("@INSTALL_DIR@", html.escape(shlex.quote(install_dir), quote=False))
        .replace("@LABEL@", html.escape(label, quote=False))
    )
    suffix = source.stem.removeprefix("milepost")
    (destination / f"{label}{suffix}.plist").write_text(contents)
