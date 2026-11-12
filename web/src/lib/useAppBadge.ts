import { useEffect } from "react";
import { useAttentionCounts } from "../api/queries";

// Mirrors the owner's Needs you total (every project, tasks and chats) on the
// installed app's icon. The service worker updates it while the app is closed
// (push-sw.js); this keeps it right while the app is open, including when the
// count drops. Browsers without the Badging API, and ones that refuse it,
// are left alone.
export function useAppBadge() {
  const counts = useAttentionCounts();
  let total = 0;
  for (const c of counts.values()) total += c.tasks + c.chats;
  useEffect(() => {
    if (!("setAppBadge" in navigator)) return;
    const done = total > 0 ? navigator.setAppBadge(total) : navigator.clearAppBadge();
    // A rejection (no permission) is not worth reporting.
    done.catch(() => undefined);
  }, [total]);
}
