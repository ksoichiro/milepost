import { buildDraft, createTaskRequest, moveActive, projectsRequest } from "./lib.js";

const $ = (id) => document.getElementById(id);
const status = (msg) => ($("status").textContent = msg);

// Project dropdown: a button plus a listbox, so the page needs no build step
// and still matches the Web UI Select. `selected` is the prefix that is sent.
let selected = "";
let options = [];
let active = 0;

function renderPicker() {
  const current = options.find((o) => o.prefix === selected);
  $("project").querySelector(".value").textContent = current ? current.label : "";
  $("project").disabled = options.length === 0;
}

function setActive(i) {
  active = i;
  const list = $("project-list");
  for (const [n, el] of [...list.children].entries()) {
    if (n === i) {
      el.dataset.active = "";
      el.scrollIntoView({ block: "nearest" });
    } else delete el.dataset.active;
  }
  list.setAttribute("aria-activedescendant", `project-opt-${i}`);
}

function closePicker(refocus) {
  $("project-list").hidden = true;
  $("project").setAttribute("aria-expanded", "false");
  if (refocus) $("project").focus();
}

function pick(i) {
  selected = options[i].prefix;
  renderPicker();
  closePicker(true);
}

function openPicker() {
  const list = $("project-list");
  list.replaceChildren(
    ...options.map((o, i) => {
      const el = document.createElement("div");
      el.id = `project-opt-${i}`;
      el.setAttribute("role", "option");
      el.setAttribute("aria-selected", String(o.prefix === selected));
      el.textContent = o.label;
      el.addEventListener("mousemove", () => setActive(i));
      el.addEventListener("click", () => pick(i));
      return el;
    }),
  );
  list.hidden = false;
  $("project").setAttribute("aria-expanded", "true");
  setActive(Math.max(options.findIndex((o) => o.prefix === selected), 0));
  list.focus();
}

$("project").addEventListener("click", () => {
  if ($("project-list").hidden) openPicker();
  else closePicker(false);
});
$("project").addEventListener("keydown", (ev) => {
  if ((ev.key === "ArrowDown" || ev.key === "ArrowUp") && $("project-list").hidden) {
    ev.preventDefault();
    openPicker();
  }
});
$("project-list").addEventListener("keydown", (ev) => {
  if (ev.altKey || ev.ctrlKey || ev.metaKey) return;
  if (ev.key === "Enter") pick(active);
  else if (ev.key === "Escape") closePicker(true);
  else if (ev.key === "Tab") closePicker(false);
  else {
    const next = moveActive(options.map((o) => o.label), active, ev.key);
    if (next === null) return;
    setActive(next);
  }
  if (ev.key !== "Tab") ev.preventDefault();
  ev.stopPropagation();
});
document.addEventListener("click", (ev) => {
  if (!ev.target.closest(".picker")) closePicker(false);
});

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
    options = projects.map((p) => ({ prefix: p.prefix, label: `${p.prefix} ${p.name}` }));
    // A native select preselects its first option, so keep that default.
    selected = options.some((o) => o.prefix === settings.lastPrefix) ? settings.lastPrefix : (options[0]?.prefix ?? "");
    renderPicker();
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
  const prefix = selected;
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
