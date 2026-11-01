import { HttpResponse, http } from "msw";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { server } from "../test/server";
import { FakeNotification, stubNotifications } from "../test/notifications";
import { disablePush, enablePush, getPushState, syncPush } from "./push";

// Bytes 251, 255, 190 encode to "-_--" in base64url and "+/++" in base64, so
// the alphabet and the missing padding are both exercised.
const keyBytes = new Uint8Array([251, 255, 190, 1, 2]);
const keyText = "-_--AQI";

class FakeSubscription {
  endpoint = "https://push.example/abc";
  unsubscribed = false;
  options: { applicationServerKey: ArrayBuffer | null };
  constructor(applicationServerKey: Uint8Array) {
    this.options = { applicationServerKey: applicationServerKey.slice().buffer };
  }
  getKey(name: string): ArrayBuffer {
    return new Uint8Array(name === "p256dh" ? [251, 255, 190] : [1, 2, 3]).buffer;
  }
  unsubscribe(): Promise<boolean> {
    this.unsubscribed = true;
    order.push("unsubscribe");
    return Promise.resolve(true);
  }
}

let order: string[];
let current: FakeSubscription | null;
let subscribeCalls: unknown[];

function installWorker(registered = true) {
  const pushManager = {
    getSubscription: () => Promise.resolve(current),
    subscribe: (options: { applicationServerKey: Uint8Array }) => {
      subscribeCalls.push(options);
      current = new FakeSubscription(options.applicationServerKey);
      return Promise.resolve(current);
    },
  };
  Object.defineProperty(navigator, "serviceWorker", {
    configurable: true,
    value: { getRegistration: () => Promise.resolve(registered ? { pushManager } : undefined) },
  });
}

function serverKey(text = keyText) {
  server.use(http.get("*/api/v1/push/public-key", () => HttpResponse.json({ public_key: text })));
}

let putBodies: unknown[];

beforeEach(() => {
  order = [];
  current = null;
  subscribeCalls = [];
  putBodies = [];
  stubNotifications("granted");
  vi.stubGlobal("PushManager", class {});
  installWorker();
  serverKey();
  server.use(
    http.put("*/api/v1/push/subscription", async ({ request }) => {
      order.push("put");
      putBodies.push(await request.json());
      return new HttpResponse(null, { status: 204 });
    }),
    http.delete("*/api/v1/push/subscription", ({ request }) => {
      order.push(`delete ${new URL(request.url).searchParams.get("endpoint")}`);
      return new HttpResponse(null, { status: 204 });
    }),
  );
});

afterEach(() => {
  vi.unstubAllGlobals();
  Reflect.deleteProperty(navigator, "serviceWorker");
});

const quiet = { start: "22:00", end: "07:00" };

test("unsupportedWithoutAServiceWorkerRegistration", async () => {
  installWorker(false);
  expect(await getPushState()).toBe("unsupported");
});

test("unsupportedWithoutASecureContext", async () => {
  vi.stubGlobal("isSecureContext", false);
  expect(await getPushState()).toBe("unsupported");
});

test("blockedWhenPermissionIsDenied", async () => {
  stubNotifications("denied");
  expect(await getPushState()).toBe("blocked");
});

test("offWithoutASubscription", async () => {
  expect(await getPushState()).toBe("off");
});

test("onWithASubscriptionAndPermission", async () => {
  current = new FakeSubscription(keyBytes);
  expect(await getPushState()).toBe("on");
});

test("enablePushSubscribesAndPutsTheSubscription", async () => {
  stubNotifications("default");
  const state = await enablePush(quiet);

  expect(state).toBe("on");
  expect(FakeNotification.permission).toBe("granted");
  expect(subscribeCalls).toEqual([
    { userVisibleOnly: true, applicationServerKey: expect.any(Uint8Array) },
  ]);
  expect(
    Array.from((subscribeCalls[0] as { applicationServerKey: Uint8Array }).applicationServerKey),
  ).toEqual(Array.from(keyBytes));
  expect(putBodies).toEqual([
    {
      endpoint: "https://push.example/abc",
      p256dh: "-_--",
      auth: "AQID",
      quiet_start: "22:00",
      quiet_end: "07:00",
      quiet_tz: Intl.DateTimeFormat().resolvedOptions().timeZone,
    },
  ]);
});

test("enablePushStopsWhenPermissionIsRefused", async () => {
  stubNotifications("default");
  FakeNotification.answer = "denied";
  expect(await enablePush(quiet)).toBe("blocked");
  expect(subscribeCalls).toEqual([]);
  expect(putBodies).toEqual([]);
});

test("disablePushDeletesOnTheServerBeforeUnsubscribing", async () => {
  current = new FakeSubscription(keyBytes);
  await disablePush();
  expect(order).toEqual(["delete https://push.example/abc", "unsubscribe"]);
});

test("syncPushPutsTheCurrentQuietHours", async () => {
  current = new FakeSubscription(keyBytes);
  await syncPush({ start: "", end: "" });
  expect(subscribeCalls).toEqual([]);
  expect(putBodies).toEqual([
    {
      endpoint: "https://push.example/abc",
      p256dh: "-_--",
      auth: "AQID",
      quiet_start: "",
      quiet_end: "",
      quiet_tz: "",
    },
  ]);
});

test("syncPushResubscribesWhenTheServerKeyChanged", async () => {
  const old = new FakeSubscription(new Uint8Array([9, 9, 9]));
  current = old;
  await syncPush(quiet);
  expect(old.unsubscribed).toBe(true);
  expect(subscribeCalls).toHaveLength(1);
  expect(putBodies).toHaveLength(1);
});

test("syncPushDoesNothingWhenBlocked", async () => {
  current = new FakeSubscription(keyBytes);
  stubNotifications("denied");
  await syncPush(quiet);
  expect(putBodies).toEqual([]);
  expect(subscribeCalls).toEqual([]);
});

test("syncPushSwallowsNetworkErrors", async () => {
  current = new FakeSubscription(keyBytes);
  server.use(http.put("*/api/v1/push/subscription", () => HttpResponse.error()));
  await expect(syncPush(quiet)).resolves.toBeUndefined();
});

test("enablePushRollsBackTheBrowserSubscriptionWhenThePutFails", async () => {
  server.use(
    http.put("*/api/v1/push/subscription", () =>
      HttpResponse.json({ title: "Unprocessable", status: 422 }, { status: 422 }),
    ),
  );
  await expect(enablePush(quiet)).rejects.toThrow();
  expect(current?.unsubscribed).toBe(true);
});

test("enablePushFailsWhenTheKeyCannotBeFetched", async () => {
  server.use(
    http.get("*/api/v1/push/public-key", () =>
      HttpResponse.json({ title: "Unavailable", status: 503 }, { status: 503 }),
    ),
  );
  await expect(enablePush(quiet)).rejects.toThrow();
  expect(subscribeCalls).toEqual([]);
  expect(putBodies).toEqual([]);
});

test("enablePushFailsWhenSubscribeThrows", async () => {
  const registered = await navigator.serviceWorker.getRegistration();
  vi.spyOn(registered!.pushManager, "subscribe").mockRejectedValue(
    new Error("denied by push service"),
  );
  await expect(enablePush(quiet)).rejects.toThrow("denied by push service");
  expect(putBodies).toEqual([]);
});

test("enablePushSendsNoWindowWhenOnlyOneTimeIsSet", async () => {
  await enablePush({ start: "22:00", end: "" });
  expect(putBodies).toEqual([
    {
      endpoint: "https://push.example/abc",
      p256dh: "-_--",
      auth: "AQID",
      quiet_start: "",
      quiet_end: "",
      quiet_tz: "",
    },
  ]);
});

test("syncPushSendsNoWindowWhenOnlyOneTimeIsSet", async () => {
  current = new FakeSubscription(keyBytes);
  await syncPush({ start: "", end: "07:00" });
  expect(putBodies).toEqual([
    {
      endpoint: "https://push.example/abc",
      p256dh: "-_--",
      auth: "AQID",
      quiet_start: "",
      quiet_end: "",
      quiet_tz: "",
    },
  ]);
});

test("disablePushKeepsTheSubscriptionWhenTheServerFails", async () => {
  current = new FakeSubscription(keyBytes);
  server.use(
    http.delete("*/api/v1/push/subscription", () =>
      HttpResponse.json({ title: "Boom", status: 500 }, { status: 500 }),
    ),
  );
  await expect(disablePush()).rejects.toThrow();
  expect(current.unsubscribed).toBe(false);
});

test("disablePushUnsubscribesWhenTheServerRowIsAlreadyGone", async () => {
  current = new FakeSubscription(keyBytes);
  server.use(
    http.delete("*/api/v1/push/subscription", () =>
      HttpResponse.json({ title: "Not Found", status: 404 }, { status: 404 }),
    ),
  );
  await disablePush();
  expect(current.unsubscribed).toBe(true);
});
