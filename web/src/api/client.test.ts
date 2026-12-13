import { http, HttpResponse } from "msw";
import { afterEach, describe, expect, it } from "vitest";
import { isOnline, markNetworkError, markNetworkOk } from "../lib/online";
import { setPreferences } from "../lib/preferences";
import { server } from "../test/server";
import { ApiError, api, authEvents } from "./client";

describe("api client", () => {
  const listeners: Array<() => void> = [];
  afterEach(() => {
    for (const remove of listeners.splice(0)) remove();
  });

  function countAuthRequired() {
    const counter = { count: 0 };
    const listener = () => {
      counter.count += 1;
    };
    authEvents.addEventListener("authRequired", listener);
    listeners.push(() => authEvents.removeEventListener("authRequired", listener));
    return counter;
  }

  it("sendsActorHeaderOnWrites", async () => {
    setPreferences({ actor: "soichiro" });
    let actor: string | null = null;
    server.use(
      http.post("*/api/v1/projects/:prefix/tasks", ({ request }) => {
        actor = request.headers.get("X-Milepost-Actor");
        return HttpResponse.json({}, { status: 201 });
      }),
    );

    await api.POST("/api/v1/projects/{prefix}/tasks", {
      params: { path: { prefix: "MOD" } },
      body: { title: "New task" },
    });

    expect(actor).toBe("soichiro");
  });

  it("doesNotSendActorOnReads", async () => {
    setPreferences({ actor: "soichiro" });
    let actor: string | null = "unset";
    server.use(
      http.get("*/api/v1/projects", ({ request }) => {
        actor = request.headers.get("X-Milepost-Actor");
        return HttpResponse.json([]);
      }),
    );

    await api.GET("/api/v1/projects");

    expect(actor).toBeNull();
  });

  it("sendsBearerWhenTokenSet", async () => {
    const seen: Array<string | null> = [];
    server.use(
      http.get("*/api/v1/projects", ({ request }) => {
        seen.push(request.headers.get("Authorization"));
        return HttpResponse.json([]);
      }),
    );

    await api.GET("/api/v1/projects");
    setPreferences({ token: "secret" });
    await api.GET("/api/v1/projects");

    expect(seen).toEqual([null, "Bearer secret"]);
  });

  it("on401DispatchesAuthRequiredOnce", async () => {
    const authRequired = countAuthRequired();
    let calls = 0;
    server.use(
      http.get("*/api/v1/projects", () => {
        calls += 1;
        return HttpResponse.json(
          { title: "Unauthorized", status: 401, detail: "missing or invalid bearer token" },
          { status: 401, headers: { "Content-Type": "application/problem+json" } },
        );
      }),
    );

    const failure = await api.GET("/api/v1/projects").catch((error: unknown) => error);

    expect(failure).toBeInstanceOf(ApiError);
    expect(failure).toMatchObject({ status: 401, detail: "missing or invalid bearer token" });
    expect(authRequired.count).toBe(1);
    expect(calls).toBe(1);
  });

  it("retryAfterTokenSavedUsesNewToken", async () => {
    const authRequired = countAuthRequired();
    server.use(
      http.get("*/api/v1/projects", ({ request }) => {
        if (request.headers.get("Authorization") !== "Bearer secret") {
          return HttpResponse.json(
            { title: "Unauthorized", status: 401, detail: "missing or invalid bearer token" },
            { status: 401 },
          );
        }
        return HttpResponse.json([]);
      }),
    );

    await expect(api.GET("/api/v1/projects")).rejects.toBeInstanceOf(ApiError);
    setPreferences({ token: "secret" });
    const retried = await api.GET("/api/v1/projects");

    expect(retried.data).toEqual([]);
    expect(authRequired.count).toBe(1);
  });

  it("uses the problem detail for other errors and the status text for non-JSON bodies", async () => {
    const authRequired = countAuthRequired();
    server.use(
      http.get("*/api/v1/tasks/:id", ({ params }) =>
        params.id === "MOD-404"
          ? HttpResponse.json(
              { title: "Not Found", status: 404, detail: "task MOD-404 not found" },
              { status: 404 },
            )
          : new HttpResponse("upstream down", { status: 502, statusText: "Bad Gateway" }),
      ),
    );

    await expect(
      api.GET("/api/v1/tasks/{id}", { params: { path: { id: "MOD-404" } } }),
    ).rejects.toMatchObject({ status: 404, detail: "task MOD-404 not found" });
    await expect(
      api.GET("/api/v1/tasks/{id}", { params: { path: { id: "MOD-1" } } }),
    ).rejects.toMatchObject({ status: 502, detail: "Bad Gateway" });
    expect(authRequired.count).toBe(0);
  });

  it("rethrows network failures unchanged", async () => {
    server.use(http.get("*/api/v1/projects", () => HttpResponse.error()));

    const failure = await api.GET("/api/v1/projects").catch((error: unknown) => error);

    expect(failure).toBeInstanceOf(TypeError);
  });

  // The service worker answers from its cache with a 200 when the network
  // fails, so navigator.onLine and the query result both look fine.
  it("marksOfflineWhenTheResponseCameFromTheServiceWorkerCache", async () => {
    let cached = true;
    server.use(
      http.get("*/api/v1/projects", () =>
        HttpResponse.json([], cached ? { headers: { "X-Milepost-Cached": "1" } } : {}),
      ),
    );
    try {
      await api.GET("/api/v1/projects");
      expect(isOnline()).toBe(false);

      cached = false;
      await api.GET("/api/v1/projects");
      expect(isOnline()).toBe(true);
    } finally {
      markNetworkOk();
    }
  });

  // A cache fallback after the 3 second timeout says nothing about
  // reachability; the worker reports the late answer separately.
  it("leavesTheOnlineStateAloneForACacheFallbackAfterATimeout", async () => {
    server.use(
      http.get("*/api/v1/projects", () =>
        HttpResponse.json([], { headers: { "X-Milepost-Cached": "timeout" } }),
      ),
    );
    try {
      await api.GET("/api/v1/projects");
      expect(isOnline()).toBe(true);

      markNetworkError();
      await api.GET("/api/v1/projects");
      expect(isOnline()).toBe(false);
    } finally {
      markNetworkOk();
    }
  });
});
