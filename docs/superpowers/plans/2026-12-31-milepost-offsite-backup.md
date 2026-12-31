# Plan: off-site backup, and moving the server between machines

Spec: `docs/superpowers/specs/2026-12-31-milepost-offsite-backup-design.md`

- [x] `POST /api/v1/push/notifications`, the client method and `milepost push send`
  (`TestEnqueueMessageIsSent`, `TestSendPushNotification`, `TestPushSend`)
- [x] `scripts/offsite.py`: `replicate`, `run`, `restore`, `summary`
  (`scripts/tests/test_offsite.py`)
- [x] Units in `deploy/systemd` and `make install-vps-offsite`
  (`scripts/tests/test_vps.py`)
- [x] `deploy/README.md`: "Off-site backup", "Move the server to the VPS", "Move
  back to the Mac". `docs/configuration.md`: `milepost push send`
- [x] Rehearsal on a Linux VM with a database of the real size
