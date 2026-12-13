#!/usr/bin/env python3
"""Render launchd agents with the selected installation directory and label.

The templates in deploy/launchd are named milepost*.plist. The label of the
server agent is LAUNCHD_LABEL (default com.ksoichiro.milepost) and the others
add -backup, -preview or -updater, so a rendered file is <label><suffix>.plist.
"""

import html
import os
from pathlib import Path
import shlex

root = Path(__file__).resolve().parent.parent
install_dir = os.path.abspath(os.environ["INSTALL_DIR"])
label = os.environ.get("LAUNCHD_LABEL") or "com.ksoichiro.milepost"
destination = Path.home() / "Library/LaunchAgents"
destination.mkdir(parents=True, exist_ok=True)
for source in (root / "deploy/launchd").glob("*.plist"):
    contents = (
        source.read_text()
        .replace("@INSTALL_DIR@", html.escape(shlex.quote(install_dir), quote=False))
        .replace("@LABEL@", html.escape(label, quote=False))
    )
    suffix = source.stem.removeprefix("milepost")
    (destination / f"{label}{suffix}.plist").write_text(contents)
