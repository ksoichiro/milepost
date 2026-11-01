export type NotificationSupport = NotificationPermission | "unsupported";

// Browsers offer notifications to secure origins only (localhost and the
// tailnet's HTTPS name qualify). Elsewhere the API is missing or refuses
// every request, so it is treated as absent.
export function notificationSupport(): NotificationSupport {
  if (typeof Notification === "undefined" || !globalThis.isSecureContext) return "unsupported";
  return Notification.permission;
}
