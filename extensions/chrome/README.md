# milepost Chrome extension

Select text on a web page, right-click, and choose **Add to milepost**. A small
window lets you pick the project and edit the title and body before the task is
created. The page title and URL are added to the body.

## Install

1. Open `chrome://extensions` and turn on Developer mode.
2. Choose **Load unpacked** and select this directory.
3. In the extension options, enter the milepost server URL (for example the
   Tailscale Serve HTTPS URL), the bearer token if the server sets one, and an
   actor name. Chrome asks for access to that server only.

The token is stored in `chrome.storage.local` of this browser profile and is
not synced. Design: `docs/superpowers/specs/2026-11-08-fuda-chrome-capture-design.md`.

## Test

```
make extension-test
```
