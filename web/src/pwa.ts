// A service worker needs a secure context (the Tailscale HTTPS URL), and the
// dev server must keep serving fresh modules, so it is production-only.
//
// Registered by hand instead of through virtual:pwa-register, which imports
// workbox-window (not installed). registerType "autoUpdate" makes the
// generated worker skip waiting and claim clients, so a plain register is
// enough for updates to apply.
if (import.meta.env.PROD && window.isSecureContext && "serviceWorker" in navigator) {
  void navigator.serviceWorker.register("/sw.js");
}
