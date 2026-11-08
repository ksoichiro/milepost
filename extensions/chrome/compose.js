import { buildDraft, createTaskRequest, projectsRequest } from "./lib.js";

const $ = (id) => document.getElementById(id);
const status = (msg) => ($("status").textContent = msg);

const settings = await chrome.storage.local.get(["baseUrl", "token", "actor", "lastPrefix"]);
const { pending } = await chrome.storage.session.get("pending");

if (!settings.baseUrl) {
  status("Set the server URL in the extension options first.");
  $("add").disabled = true;
  chrome.runtime.openOptionsPage();
} else if (pending) {
  const draft = buildDraft(pending.selection, pending.pageTitle, pending.pageUrl);
  $("title").value = draft.title;
  $("body").value = draft.body;
  try {
    const { url, init } = projectsRequest(settings);
    const res = await fetch(url, init);
    if (!res.ok) throw new Error(`${res.status} ${res.statusText}`);
    const projects = (await res.json()).filter((p) => !p.archived_at);
    for (const p of projects) {
      const o = document.createElement("option");
      o.value = p.prefix;
      o.textContent = `${p.prefix} ${p.name}`;
      $("project").append(o);
    }
    if (settings.lastPrefix && projects.some((p) => p.prefix === settings.lastPrefix)) {
      $("project").value = settings.lastPrefix;
    }
  } catch (e) {
    status(`Could not load projects: ${e.message}`);
    $("add").disabled = true;
  }
}

$("cancel").addEventListener("click", () => window.close());

$("add").addEventListener("click", async () => {
  const title = $("title").value.trim();
  if (!title) {
    status("Title is required.");
    return;
  }
  const prefix = $("project").value;
  $("add").disabled = true;
  try {
    const { url, init } = createTaskRequest(settings, prefix, { title, body: $("body").value.trim() });
    const res = await fetch(url, init);
    if (!res.ok) throw new Error(`${res.status} ${await res.text()}`.slice(0, 200));
    await chrome.storage.local.set({ lastPrefix: prefix });
    await chrome.storage.session.remove("pending");
    window.close();
  } catch (e) {
    status(`Failed: ${e.message}`);
    $("add").disabled = false;
  }
});
