# Plan: the server on a Linux VPS

Spec: `docs/superpowers/specs/2026-12-29-milepost-linux-vps-design.md`

- [x] `milepost config require-local`, called first in `make deploy` and
  `make deploy-nobackup` (`TestConfigRequireLocal`, `DeployGuardTest`)
- [x] systemd user units in `deploy/systemd`
- [x] `scripts/vps.sh`, `scripts/vps-remote.sh` and the make targets
  (`scripts/tests/test_vps.py`)
- [x] `deploy/README.md`, "Server on a Linux VPS", and a pointer in `README.md`
- [x] Install, reboot, timer, update and rollback on a Linux VM
