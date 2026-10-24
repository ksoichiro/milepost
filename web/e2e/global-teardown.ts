import { readFileSync } from "node:fs";
import { pidFile } from "./global-setup";

export default function globalTeardown(): void {
  try {
    process.kill(Number(readFileSync(pidFile, "utf8")));
  } catch {
    // Already gone.
  }
}
