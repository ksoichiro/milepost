import { beforeEach, expect, test, vi } from "vitest";
import { dbAll } from "../offline/db";
import { readDraft } from "./drafts";
import {
  adoptLegacyOfflineQueue,
  deleteLegacyCaches,
  legacyCacheNames,
  migrateLegacyStorage,
} from "./legacyNames";
import { getPreferences } from "./preferences";

test("moves a legacy key to the new name and removes the old one", () => {
  localStorage.setItem("fuda.recentTasks", '["MOD-1"]');
  migrateLegacyStorage(localStorage);
  expect(localStorage.getItem("milepost.recentTasks")).toBe('["MOD-1"]');
  expect(localStorage.getItem("fuda.recentTasks")).toBeNull();
});

test("keeps an existing new key and still removes the old one", () => {
  localStorage.setItem("fuda.detailWidth", "500");
  localStorage.setItem("milepost.detailWidth", "640");
  migrateLegacyStorage(localStorage);
  expect(localStorage.getItem("milepost.detailWidth")).toBe("640");
  expect(localStorage.getItem("fuda.detailWidth")).toBeNull();
});

test("does nothing without legacy keys", () => {
  localStorage.setItem("milepost.detailWidth", "640");
  localStorage.setItem("other", "x");
  migrateLegacyStorage(localStorage);
  expect({ ...localStorage }).toEqual({ "milepost.detailWidth": "640", other: "x" });
});

test("leaves preview keys and names that only start alike", () => {
  localStorage.setItem("fuda.lastVisited.project@/pv/", "MOD");
  localStorage.setItem("fudanother", "x");
  migrateLegacyStorage(localStorage);
  expect(localStorage.getItem("fuda.lastVisited.project@/pv/")).toBe("MOD");
  expect(localStorage.getItem("milepost.lastVisited.project@/pv/")).toBeNull();
  expect(localStorage.getItem("fudanother")).toBe("x");
});

test("copies a broken value as it is, and the app falls back to defaults", () => {
  localStorage.setItem("fuda.preferences.v1", "{not json");
  migrateLegacyStorage(localStorage);
  expect(localStorage.getItem("milepost.preferences.v1")).toBe("{not json");
  expect(() => getPreferences()).not.toThrow();
});

test("keeps the old key when writing the new one fails", () => {
  localStorage.setItem("fuda.recentTasks", "[]");
  const setItem = vi.spyOn(Storage.prototype, "setItem").mockImplementation(() => {
    throw new DOMException("full", "QuotaExceededError");
  });
  try {
    expect(() => migrateLegacyStorage(localStorage)).not.toThrow();
  } finally {
    setItem.mockRestore();
  }
  expect(localStorage.getItem("fuda.recentTasks")).toBe("[]");
  expect(localStorage.getItem("milepost.recentTasks")).toBeNull();
});

test("survives storage that cannot be read at all", () => {
  const broken = {
    get length(): number {
      throw new DOMException("denied", "SecurityError");
    },
  } as unknown as Storage;
  expect(() => migrateLegacyStorage(broken)).not.toThrow();
});

test("drafts and preferences read the same after the move", () => {
  localStorage.setItem("fuda.draft.comment.MOD-1", "half a comment");
  localStorage.setItem("fuda.preferences.v1", JSON.stringify({ theme: "dark" }));
  migrateLegacyStorage(localStorage);
  expect(readDraft("comment", "MOD-1")).toBe("half a comment");
  expect(getPreferences().theme).toBe("dark");
});

// The test setup clears the app's offline queue after each test, which opens
// it in the background and runs the same move. Let that open finish first so
// it cannot take the old database a test creates.
beforeEach(async () => {
  await dbAll().catch(() => []);
});

function openDb(name: string, create: boolean): Promise<IDBDatabase> {
  return new Promise((resolve, reject) => {
    const request = indexedDB.open(name, 1);
    request.onupgradeneeded = () => {
      if (create)
        request.result.createObjectStore("writes", { keyPath: "seq", autoIncrement: true });
    };
    request.onsuccess = () => resolve(request.result);
    request.onerror = () => reject(request.error);
  });
}

function all(db: IDBDatabase): Promise<Record<string, unknown>[]> {
  return new Promise((resolve, reject) => {
    const request = db.transaction("writes").objectStore("writes").getAll();
    request.onsuccess = () => resolve(request.result as Record<string, unknown>[]);
    request.onerror = () => reject(request.error);
  });
}

function add(db: IDBDatabase, value: object): Promise<void> {
  return new Promise((resolve, reject) => {
    const tx = db.transaction("writes", "readwrite");
    tx.objectStore("writes").add(value);
    tx.oncomplete = () => resolve();
    tx.onerror = () => reject(tx.error);
  });
}

async function databaseNames(): Promise<string[]> {
  return (await indexedDB.databases()).map((d) => d.name ?? "");
}

function deleteDb(name: string): Promise<void> {
  return new Promise((resolve) => {
    const request = indexedDB.deleteDatabase(name);
    request.onsuccess = () => resolve();
    request.onerror = () => resolve();
  });
}

test("moves queued offline writes into the new database and deletes the old one", async () => {
  const legacy = await openDb("fuda-offline", true);
  await add(legacy, { kind: "comment", taskId: "MOD-1", body: "first" });
  await add(legacy, { kind: "comment", taskId: "MOD-1", body: "second" });
  legacy.close();
  const db = await openDb("milepost-offline-t1", true);
  await add(db, { kind: "comment", taskId: "MOD-2", body: "already new" });

  await adoptLegacyOfflineQueue(db, "writes", "/");

  const rows = await all(db);
  expect(rows.map((r) => r.body)).toEqual(["already new", "first", "second"]);
  expect(await databaseNames()).not.toContain("fuda-offline");
  db.close();
  await deleteDb("milepost-offline-t1");
});

test("leaves the queue alone when there is no old database", async () => {
  const db = await openDb("milepost-offline-t2", true);
  await adoptLegacyOfflineQueue(db, "writes", "/");
  expect(await all(db)).toEqual([]);
  expect(await databaseNames()).not.toContain("fuda-offline");
  db.close();
  await deleteDb("milepost-offline-t2");
});

test("does not move the queue of a preview", async () => {
  const legacy = await openDb("fuda-offline", true);
  await add(legacy, { kind: "comment", taskId: "MOD-1", body: "root" });
  legacy.close();
  const db = await openDb("milepost-offline-t3", true);
  await adoptLegacyOfflineQueue(db, "writes", "/pv/");
  expect(await all(db)).toEqual([]);
  expect(await databaseNames()).toContain("fuda-offline");
  db.close();
  await deleteDb("milepost-offline-t3");
  await deleteDb("fuda-offline");
});

test("an old database without the store is deleted and nothing moves", async () => {
  (await openDb("fuda-offline", false)).close();
  const db = await openDb("milepost-offline-t4", true);
  await expect(adoptLegacyOfflineQueue(db, "writes", "/")).resolves.toBeUndefined();
  expect(await all(db)).toEqual([]);
  expect(await databaseNames()).not.toContain("fuda-offline");
  db.close();
  await deleteDb("milepost-offline-t4");
});

test("deletes the service worker caches of the old names", async () => {
  const deleted: string[] = [];
  const caches = { delete: vi.fn(async (name: string) => (deleted.push(name), true)) };
  await deleteLegacyCaches(caches);
  expect(deleted).toEqual(legacyCacheNames);
  expect(legacyCacheNames).toEqual(["fuda-api", "fuda-font-css", "fuda-font-files"]);
});

test("cache deletion that fails or is unavailable does not throw", async () => {
  await expect(deleteLegacyCaches(undefined)).resolves.toBeUndefined();
  const caches = { delete: vi.fn(async () => Promise.reject(new Error("no"))) };
  await expect(deleteLegacyCaches(caches)).resolves.toBeUndefined();
});
