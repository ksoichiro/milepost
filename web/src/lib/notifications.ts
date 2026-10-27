import { getPreferences } from "./preferences";

export type NotificationSupport = NotificationPermission | "unsupported";

// Browsers offer notifications to secure origins only (localhost and the
// tailnet's HTTPS name qualify). Elsewhere the API is missing or refuses
// every request, so it is treated as absent.
export function notificationSupport(): NotificationSupport {
  if (typeof Notification === "undefined" || !globalThis.isSecureContext) return "unsupported";
  return Notification.permission;
}

export async function requestNotificationPermission(): Promise<NotificationSupport> {
  if (notificationSupport() === "unsupported") return "unsupported";
  return Notification.requestPermission();
}

export function refineNotificationsOn(): boolean {
  return getPreferences().refineNotifications && notificationSupport() === "granted";
}

// Shows a notification and returns it, or null where the browser refuses to
// construct one (Chrome on Android requires a service worker for this).
export function notify(title: string, options: NotificationOptions): Notification | null {
  try {
    return new Notification(title, options);
  } catch {
    return null;
  }
}
