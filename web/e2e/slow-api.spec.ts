import { createServer, request as httpRequest, type Server } from "node:http";
import type { AddressInfo } from "node:net";
import type { BrowserContext, Page } from "@playwright/test";
import { expect, rows, test } from "./fixtures";

// Longer than the 3 seconds after which the service worker answers from its cache.
const delayMs = 4_000;

// Passes everything on to the server under test and holds GET /api/v1/projects
// back once `slow` is set. A proxy, because the requests of the service worker
// have to be slow, not those of the page.
async function startProxy(target: string) {
  const state = { slow: false, lastProjects: 0 };
  const server: Server = createServer((incoming, outgoing) => {
    const held = incoming.method === "GET" && incoming.url === "/api/v1/projects";
    if (held) state.lastProjects = Date.now();
    const forward = () => {
      const upstream = httpRequest(
        new URL(incoming.url ?? "/", target),
        {
          method: incoming.method,
          headers: { ...incoming.headers, host: new URL(target).host },
        },
        (answer) => {
          outgoing.writeHead(answer.statusCode ?? 502, answer.headers);
          answer.pipe(outgoing);
        },
      );
      upstream.on("error", () => outgoing.destroy());
      outgoing.on("close", () => upstream.destroy());
      incoming.pipe(upstream);
    };
    if (held && state.slow) setTimeout(forward, delayMs);
    else forward();
  });
  await new Promise<void>((done) => server.listen(0, "127.0.0.1", done));
  const close = () =>
    new Promise<void>((done) => {
      server.close(() => done());
      server.closeAllConnections();
    });
  return { url: `http://127.0.0.1:${(server.address() as AddressInfo).port}`, state, close };
}

// The worker has to control the page and hold the answers before they get slow.
async function openCached(context: BrowserContext, url: string): Promise<Page> {
  const page = await context.newPage();
  await page.goto(`${url}/p/MOD`);
  await page.evaluate(() => navigator.serviceWorker.ready.then(() => undefined));
  await page.reload();
  await expect(rows(page).first()).toBeVisible();
  return page;
}

test("slow API: idle tabs show the late answer and do not keep refetching", async ({
  context,
  request,
  baseURL,
}) => {
  test.setTimeout(90_000);
  const target = baseURL ?? "";
  const proxy = await startProxy(target);
  const projects = `${target}/api/v1/projects`;
  const headers = { "X-Milepost-Actor": "e2e" };
  const before = (
    (await (await request.get(projects)).json()) as { prefix: string; name: string }[]
  ).find((project) => project.prefix === "MOD");
  const name = `Late ${Date.now()}`;
  try {
    const page = await openCached(context, proxy.url);
    const other = await openCached(context, proxy.url);

    const renamed = await request.patch(`${projects}/MOD`, { headers, data: { name } });
    expect(renamed.ok()).toBeTruthy();
    proxy.state.slow = true;
    await Promise.all([page.reload(), other.reload()]);

    // The cache still has the old name, so only the late answer can bring this.
    await expect(page).toHaveTitle(new RegExp(name), { timeout: 15_000 });
    await expect(page.getByRole("status").filter({ hasText: "Offline" })).toHaveCount(0);

    // The requests end. In a chain the next one would come every 4 seconds for
    // as long as the server is slow. Not a count: Chromium queues the same
    // request of two tabs, so how many there are depends on the timing.
    await expect
      .poll(() => Date.now() - proxy.state.lastProjects, { timeout: 30_000 })
      .toBeGreaterThan(9_000);
  } finally {
    await request.patch(`${projects}/MOD`, { headers, data: { name: before?.name } });
    await proxy.close();
  }
});
