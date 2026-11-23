import { useEffect } from "react";

// Chrome on Android zooms the whole page when a pinch starts outside an
// element with touch-action: none, and keeps a zoom the page had before. A
// full-screen dialog then sits partly off screen and its top cannot be
// reached. Capping the page scale while `active` resets that zoom and leaves
// pinches to the dialog, while the rest of the app stays zoomable.
export function usePageZoomLock(active: boolean): void {
  useEffect(() => {
    if (!active) return;
    const meta = document.querySelector<HTMLMetaElement>('meta[name="viewport"]');
    if (!meta) return;
    const original = meta.content;
    meta.content = `${original}, maximum-scale=1, user-scalable=no`;
    return () => {
      meta.content = original;
    };
  }, [active]);
}
