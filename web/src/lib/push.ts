import { api, ApiError, expectData } from "../api/client";
import { notificationSupport } from "./notifications";

export type PushState = "unsupported" | "blocked" | "off" | "on";
export type Quiet = { start: string; end: string };

// The service worker registration is absent in dev (no worker is registered),
// which is as good as no push support.
async function registration(): Promise<ServiceWorkerRegistration | undefined> {
  if (
    !globalThis.isSecureContext ||
    !("serviceWorker" in navigator) ||
    !("PushManager" in window)
  ) {
    return undefined;
  }
  return navigator.serviceWorker.getRegistration();
}

// The server hands out its key as base64url, which is also what the push
// service library expects back for p256dh and auth.
function fromBase64Url(text: string): Uint8Array<ArrayBuffer> {
  const base64 = text.replace(/-/g, "+").replace(/_/g, "/");
  const binary = atob(base64.padEnd(Math.ceil(base64.length / 4) * 4, "="));
  return Uint8Array.from(binary, (char) => char.charCodeAt(0));
}

function toBase64Url(buffer: ArrayBuffer | null): string {
  if (buffer === null) return "";
  let binary = "";
  for (const byte of new Uint8Array(buffer)) binary += String.fromCharCode(byte);
  return btoa(binary).replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/, "");
}

function sameBytes(a: ArrayBuffer | null, b: Uint8Array): boolean {
  if (a === null) return false;
  const left = new Uint8Array(a);
  return left.length === b.length && left.every((byte, index) => byte === b[index]);
}

export async function getPushState(): Promise<PushState> {
  try {
    const registered = await registration();
    if (registered === undefined) return "unsupported";
    if (notificationSupport() === "denied") return "blocked";
    const subscription = await registered.pushManager.getSubscription();
    return subscription !== null && notificationSupport() === "granted" ? "on" : "off";
  } catch {
    return "unsupported";
  }
}

// The server rejects a window with only one end, so a half-set one is sent
// as no window at all.
export function completeQuiet(quiet: Quiet): Quiet {
  return quiet.start === "" || quiet.end === "" ? { start: "", end: "" } : quiet;
}

async function serverKey(): Promise<Uint8Array<ArrayBuffer>> {
  const { public_key } = expectData(await api.GET("/api/v1/push/public-key"));
  return fromBase64Url(public_key);
}

async function putSubscription(subscription: PushSubscription, quiet: Quiet): Promise<void> {
  const window = completeQuiet(quiet);
  // The client normally throws on a failed response, but a missing throw must
  // not read as success, so the result is checked as well.
  const result = await api.PUT("/api/v1/push/subscription", {
    body: {
      endpoint: subscription.endpoint,
      p256dh: toBase64Url(subscription.getKey("p256dh")),
      auth: toBase64Url(subscription.getKey("auth")),
      quiet_start: window.start,
      quiet_end: window.end,
      // The server rejects a zone without a window.
      quiet_tz: window.start === "" ? "" : Intl.DateTimeFormat().resolvedOptions().timeZone,
    },
  });
  if (result.error !== undefined) throw new Error("The server did not accept the subscription.");
}

export async function enablePush(quiet: Quiet): Promise<PushState> {
  const registered = await registration();
  if (registered === undefined) return "unsupported";
  const permission = await Notification.requestPermission();
  if (permission !== "granted") return getPushState();
  const subscription = await registered.pushManager.subscribe({
    userVisibleOnly: true,
    applicationServerKey: await serverKey(),
  });
  try {
    await putSubscription(subscription, quiet);
  } catch (error) {
    // Without a server row the browser subscription would only look enabled.
    await subscription.unsubscribe().catch(() => false);
    throw error;
  }
  return "on";
}

export async function disablePush(): Promise<void> {
  const registered = await registration();
  const subscription = await registered?.pushManager.getSubscription();
  if (!subscription) return;
  // Server first: if it fails the subscription stays and the switch stays on,
  // instead of leaving a server row that can never be cleaned up from here.
  // 404 is fine: the row is already gone, which is what was asked for.
  try {
    const result = await api.DELETE("/api/v1/push/subscription", {
      params: { query: { endpoint: subscription.endpoint } },
    });
    if (result.error !== undefined && result.response.status !== 404) {
      throw new Error("The server did not remove the subscription.");
    }
  } catch (error) {
    if (!(error instanceof ApiError && error.status === 404)) throw error;
  }
  await subscription.unsubscribe();
}

// Runs on page load and after preference changes. It must never prompt or
// surface errors: being offline just means the next load tries again.
export async function syncPush(quiet: Quiet): Promise<void> {
  try {
    if ((await getPushState()) !== "on") return;
    const registered = await registration();
    let subscription = await registered?.pushManager.getSubscription();
    if (!registered || !subscription) return;
    const key = await serverKey();
    // A new server key (database reset, say) makes the old subscription
    // useless, so replace it.
    if (!sameBytes(subscription.options.applicationServerKey, key)) {
      await subscription.unsubscribe();
      subscription = await registered.pushManager.subscribe({
        userVisibleOnly: true,
        applicationServerKey: key,
      });
    }
    await putSubscription(subscription, quiet);
  } catch {
    // See above.
  }
}
