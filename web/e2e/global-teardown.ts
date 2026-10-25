import { readFileSync } from "node:fs";
import { basePidFile, pidFile } from "./global-setup";

export default function globalTeardown(): void {
  for (const file of [pidFile, basePidFile]) {
    try {
      process.kill(Number(readFileSync(file, "utf8")));
    } catch {
      // Already gone.
    }
  }
}
