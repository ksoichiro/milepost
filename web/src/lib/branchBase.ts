import type { BranchBase } from "../api/types";

// The server sends null when git could not tell, and a record from before
// this field has none. The generated type does not say so.
export function baseOf(item: { base?: BranchBase | null }): BranchBase | null {
  return item.base ?? null;
}
