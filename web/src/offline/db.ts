import { basePath, storageKey } from "../lib/base";
import { adoptLegacyOfflineQueue } from "../lib/legacyNames";
import type { Entry } from "./types";

// Thin promise wrapper over IndexedDB. The queue is small (tens of entries at
// most), so every operation reads or writes whole entries.
const storeName = "writes";
let opening: Promise<IDBDatabase> | undefined;

function open(): Promise<IDBDatabase> {
  opening ??= new Promise<IDBDatabase>((resolve, reject) => {
    if (typeof indexedDB === "undefined") {
      reject(new Error("IndexedDB is not available"));
      return;
    }
    const request = indexedDB.open(storageKey("milepost-offline"), 1);
    request.onupgradeneeded = () => {
      request.result.createObjectStore(storeName, { keyPath: "seq", autoIncrement: true });
    };
    request.onsuccess = () => {
      // A connection the browser closed (storage cleared, another tab
      // upgrading) must not stay cached as the open one.
      request.result.onclose = () => {
        opening = undefined;
      };
      request.result.onversionchange = () => {
        request.result.close();
        opening = undefined;
      };
      resolve(request.result);
    };
    request.onerror = () => reject(request.error ?? new Error("could not open IndexedDB"));
  })
    .then(async (db) => {
      await adoptLegacyOfflineQueue(db, storeName, basePath);
      return db;
    })
    .catch((error: unknown) => {
      // A failed open is retried by the next call instead of staying failed.
      opening = undefined;
      throw error;
    });
  return opening;
}

async function run<T>(mode: IDBTransactionMode, fn: (store: IDBObjectStore) => IDBRequest<T>) {
  const db = await open();
  return new Promise<T>((resolve, reject) => {
    const tx = db.transaction(storeName, mode);
    const request = fn(tx.objectStore(storeName));
    let result: T;
    request.onsuccess = () => {
      result = request.result;
    };
    // Resolve on commit, not on the request, so a caller that reads next sees
    // the write.
    tx.oncomplete = () => resolve(result);
    tx.onerror = () => reject(tx.error ?? new Error("IndexedDB write failed"));
    tx.onabort = () => reject(tx.error ?? new Error("IndexedDB write aborted"));
  });
}

export async function dbAll(): Promise<Entry[]> {
  const rows = await run<Entry[]>("readonly", (store) => store.getAll());
  return rows.sort((a, b) => a.seq - b.seq);
}

// Adds an entry and returns it with the sequence number IndexedDB assigned.
export async function dbAdd(entry: Omit<Entry, "seq">): Promise<number> {
  return Number(await run<IDBValidKey>("readwrite", (store) => store.add(entry)));
}

// Replaces an entry that is still stored. If another tab has removed it (it
// was sent), it stays removed: a put from a stale mirror must not bring it back.
export async function dbPut(entry: Entry): Promise<boolean> {
  const db = await open();
  return new Promise<boolean>((resolve, reject) => {
    const tx = db.transaction(storeName, "readwrite");
    const store = tx.objectStore(storeName);
    let replaced = false;
    store.count(entry.seq).onsuccess = (event) => {
      if ((event.target as IDBRequest<number>).result > 0) {
        store.put(entry);
        replaced = true;
      }
    };
    tx.oncomplete = () => resolve(replaced);
    tx.onerror = () => reject(tx.error ?? new Error("IndexedDB write failed"));
    tx.onabort = () => reject(tx.error ?? new Error("IndexedDB write aborted"));
  });
}

export async function dbDelete(seq: number): Promise<void> {
  await run("readwrite", (store) => store.delete(seq));
}

export async function dbClear(): Promise<void> {
  await run("readwrite", (store) => store.clear());
}
