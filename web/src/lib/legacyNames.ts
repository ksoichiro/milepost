// Browser data saved under the names from before the rename to milepost.
// Every browser keeps its own copy, so each one moves its data the first time
// it opens a build with this module. This file is the only place that knows
// the old names: delete it, and the calls in legacyStartup.ts and
// offline/db.ts, once every browser in use has opened such a build. A browser
// that never did loses its saved preferences, drafts and queued writes then.

const legacyPrefix = "fuda.";
const currentPrefix = "milepost.";

// Only keys of the root base move. A preview's keys end in "@<base>" (see
// storageKey in base.ts); previews are disposable, so their old keys are left.
function isLegacyRootKey(key: string): boolean {
  return key.startsWith(legacyPrefix) && !key.includes("@");
}

// Runs before anything reads localStorage, so the saved values are read
// instead of defaults that would then overwrite them under the new names.
export function migrateLegacyStorage(storage: Storage): void {
  let keys: string[];
  try {
    keys = [];
    for (let i = 0; i < storage.length; i++) {
      const key = storage.key(i);
      if (key !== null && isLegacyRootKey(key)) keys.push(key);
    }
  } catch {
    // Storage disabled or denied: there is nothing to move.
    return;
  }
  for (const key of keys) {
    try {
      const value = storage.getItem(key);
      if (value === null) continue;
      const next = currentPrefix + key.slice(legacyPrefix.length);
      // A value saved under the new name is newer than the legacy one.
      if (storage.getItem(next) === null) storage.setItem(next, value);
      storage.removeItem(key);
    } catch {
      // Full or denied storage: keep the legacy key so a later start can retry.
    }
  }
}

const legacyOfflineDb = "fuda-offline";

function request<T>(req: IDBRequest<T>): Promise<T> {
  return new Promise((resolve, reject) => {
    req.onsuccess = () => resolve(req.result);
    req.onerror = () => reject(req.error ?? new Error("IndexedDB request failed"));
  });
}

function done(tx: IDBTransaction): Promise<void> {
  return new Promise((resolve, reject) => {
    tx.oncomplete = () => resolve();
    tx.onerror = () => reject(tx.error ?? new Error("IndexedDB write failed"));
    tx.onabort = () => reject(tx.error ?? new Error("IndexedDB write aborted"));
  });
}

function deleteDatabase(factory: IDBFactory, name: string): Promise<void> {
  return new Promise((resolve) => {
    const req = factory.deleteDatabase(name);
    req.onsuccess = () => resolve();
    req.onerror = () => resolve();
    // An open tab of an older build holds a connection; its onversionchange
    // closes it, and the delete finishes then without being waited for here.
    req.onblocked = () => resolve();
  });
}

// Moves writes queued offline under the old database name into db, after the
// writes already there, then deletes the old database. Only the root base
// moves, like localStorage above. Failures are logged and leave the old
// database in place for the next start.
export async function adoptLegacyOfflineQueue(
  db: IDBDatabase,
  storeName: string,
  base: string,
  factory: IDBFactory = indexedDB,
): Promise<void> {
  if (base !== "/") return;
  try {
    // Opening a missing database would create it, so check first. Browsers
    // without databases() skip the move: the queue is empty unless the
    // device went offline with unsent writes.
    if (typeof factory.databases !== "function") return;
    const names = (await factory.databases()).map((info) => info.name);
    if (!names.includes(legacyOfflineDb)) return;

    const legacyOpen = factory.open(legacyOfflineDb);
    const legacy = await request(legacyOpen);
    let rows: Record<string, unknown>[] = [];
    try {
      if (legacy.objectStoreNames.contains(storeName)) {
        rows = (await request(
          legacy.transaction(storeName).objectStore(storeName).getAll(),
        )) as Record<string, unknown>[];
      }
    } finally {
      legacy.close();
    }
    if (rows.length > 0) {
      rows.sort((a, b) => Number(a.seq) - Number(b.seq));
      const tx = db.transaction(storeName, "readwrite");
      const store = tx.objectStore(storeName);
      for (const row of rows) {
        // A fresh seq puts the moved writes after those already queued.
        const { seq: _seq, ...entry } = row;
        void _seq;
        store.add(entry);
      }
      await done(tx);
    }
    await deleteDatabase(factory, legacyOfflineDb);
  } catch (error) {
    console.warn("milepost: could not move the offline queue from its old name", error);
  }
}

export const legacyCacheNames = ["fuda-api", "fuda-font-css", "fuda-font-files"];

// The service worker's runtime caches were renamed with the product, and
// Workbox never deletes a cache it no longer names.
export async function deleteLegacyCaches(
  cacheStorage: Pick<CacheStorage, "delete"> | undefined,
): Promise<void> {
  if (cacheStorage === undefined) return;
  await Promise.all(legacyCacheNames.map((name) => cacheStorage.delete(name).catch(() => false)));
}
