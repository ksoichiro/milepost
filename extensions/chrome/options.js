import { baseUrl, originPattern } from "./lib.js";

const $ = (id) => document.getElementById(id);
const status = (msg) => ($("status").textContent = msg);

const saved = await chrome.storage.local.get(["baseUrl", "token", "actor"]);
$("url").value = saved.baseUrl ?? "";
$("token").value = saved.token ?? "";
$("actor").value = saved.actor ?? "";

$("save").addEventListener("click", async () => {
  const base = baseUrl($("url").value);
  if (!base) {
    status("Enter an http(s) URL.");
    return;
  }
  // Must run inside this click handler: Chrome only shows the permission
  // prompt for a user gesture.
  const granted = await chrome.permissions.request({ origins: [originPattern(base)] });
  if (!granted) {
    status("Host permission was not granted, so the extension cannot reach the server.");
    return;
  }
  // local, not sync: the token must not leave this browser profile.
  await chrome.storage.local.set({
    baseUrl: base,
    token: $("token").value.trim(),
    actor: $("actor").value.trim(),
  });
  status("Saved.");
});
