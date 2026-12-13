import { deleteLegacyCaches, migrateLegacyStorage } from "./lib/legacyNames";

// Imported first in main.tsx: ES modules run in import order, so this moves
// the saved data before any other module reads it. See lib/legacyNames.ts.
try {
  migrateLegacyStorage(localStorage);
} catch {
  // Reading the localStorage property itself throws where storage is denied.
}
void deleteLegacyCaches(typeof caches === "undefined" ? undefined : caches);
