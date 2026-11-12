#!/usr/bin/env python3
"""Render launchd agents with the selected installation directory."""

import html
import os
from pathlib import Path
import shlex

root = Path(__file__).resolve().parent.parent
install_dir = os.path.abspath(os.environ["INSTALL_DIR"])
destination = Path.home() / "Library/LaunchAgents"
destination.mkdir(parents=True, exist_ok=True)
for source in (root / "deploy/launchd").glob("*.plist"):
    contents = source.read_text().replace(
        "@INSTALL_DIR@", html.escape(shlex.quote(install_dir), quote=False)
    )
    (destination / source.name).write_text(contents)
