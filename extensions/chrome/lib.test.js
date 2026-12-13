import assert from "node:assert/strict";
import { test } from "node:test";
import { baseUrl, buildDraft, createTaskRequest, moveActive, originPattern, projectsRequest, TITLE_MAX } from "./lib.js";

test("short selection becomes the title and the source goes to the body", () => {
  const d = buildDraft("  hello  ", "Page", "https://example.com/a");
  assert.equal(d.title, "hello");
  assert.equal(d.body, "Source: [Page](https://example.com/a)");
});

test("multi-line selection is flattened and kept whole in the body", () => {
  const d = buildDraft("line one\nline two", "", "https://example.com/");
  assert.equal(d.title, "line one line two");
  assert.equal(d.body, "line one\nline two\n\nSource: https://example.com/");
});

test("long selection is cut at the limit and kept whole in the body", () => {
  const text = "あ".repeat(TITLE_MAX + 50);
  const d = buildDraft(text, "P", "");
  assert.equal([...d.title].length, TITLE_MAX);
  assert.ok(d.title.endsWith("…"));
  assert.equal(d.body, `${text}\n\nSource: P`);
});

test("no page info gives an empty body", () => {
  assert.equal(buildDraft("x", "", "").body, "");
});

test("baseUrl accepts http(s) and trims trailing slashes", () => {
  assert.equal(baseUrl(" https://mac.tail.ts.net/ "), "https://mac.tail.ts.net");
  assert.equal(baseUrl("http://127.0.0.1:3832"), "http://127.0.0.1:3832");
  assert.equal(baseUrl("https://h/fuda/"), "https://h/fuda");
  assert.equal(baseUrl("ftp://h"), null);
  assert.equal(baseUrl("nonsense"), null);
});

test("originPattern drops the path", () => {
  assert.equal(originPattern("https://h:8443/fuda"), "https://h:8443/*");
});

test("requests carry actor, optional token and encoded prefix", () => {
  const s = { baseUrl: "http://x", token: "t", actor: "" };
  const p = projectsRequest(s);
  assert.equal(p.url, "http://x/api/v1/projects");
  assert.equal(p.init.headers["X-Milepost-Actor"], "chrome-extension");
  assert.equal(p.init.headers.Authorization, "Bearer t");

  const c = createTaskRequest({ ...s, token: "" }, "A B", { title: "t", body: "" });
  assert.equal(c.url, "http://x/api/v1/projects/A%20B/tasks");
  assert.equal(c.init.headers.Authorization, undefined);
  assert.deepEqual(JSON.parse(c.init.body), { title: "t" });
});

test("moveActive steps, jumps and clamps like the Web UI listbox", () => {
  const labels = ["FUDA fuda", "FOO foo", "BAR bar"];
  assert.equal(moveActive(labels, 0, "ArrowDown"), 1);
  assert.equal(moveActive(labels, 2, "ArrowDown"), 2);
  assert.equal(moveActive(labels, 2, "ArrowUp"), 1);
  assert.equal(moveActive(labels, 0, "ArrowUp"), 0);
  assert.equal(moveActive(labels, 1, "Home"), 0);
  assert.equal(moveActive(labels, 1, "End"), 2);
});

test("moveActive cycles through the labels that start with a typed letter", () => {
  const labels = ["FUDA fuda", "FOO foo", "BAR bar"];
  assert.equal(moveActive(labels, 0, "f"), 1);
  assert.equal(moveActive(labels, 1, "F"), 0);
  assert.equal(moveActive(labels, 0, "b"), 2);
  assert.equal(moveActive(labels, 0, "z"), 0);
});

test("moveActive ignores keys it does not own", () => {
  assert.equal(moveActive(["A a"], 0, "Enter"), null);
  assert.equal(moveActive(["A a"], 0, "Tab"), null);
  assert.equal(moveActive(["A a"], 0, " "), null);
});
