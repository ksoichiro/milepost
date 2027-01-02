import { useState } from "react";
import { storageKey } from "../../lib/base";
import type { DiffLayout } from "../agent/diffLines";

const key = storageKey("milepost.diffLayout");

// Storage can be disabled (private mode); the choice then lasts as long as the
// page does.
function load(): DiffLayout {
  try {
    return localStorage.getItem(key) === "split" ? "split" : "unified";
  } catch {
    return "unified";
  }
}

export function useDiffLayout(): [DiffLayout, (layout: DiffLayout) => void] {
  const [layout, setLayout] = useState(load);
  return [
    layout,
    (next) => {
      try {
        localStorage.setItem(key, next);
      } catch {
        // See load.
      }
      setLayout(next);
    },
  ];
}
