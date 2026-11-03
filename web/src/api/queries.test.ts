import { renderHook, waitFor } from "@testing-library/react";
import { http, HttpResponse } from "msw";
import { describe, expect, it } from "vitest";
import { tasks } from "../test/handlers";
import { createTestQueryClient, createWrapper } from "../test/render";
import { server } from "../test/server";
import {
  chatRefetchInterval,
  queryTouchesFinished,
  queryKeys,
  taskRefetchInterval,
  usePaseoStatus,
  useTaskChats,
  useTasks,
} from "./queries";

function captureTaskQueries() {
  const seen: URLSearchParams[] = [];
  server.use(
    http.get("*/api/v1/tasks", ({ request }) => {
      seen.push(new URL(request.url).searchParams);
      return HttpResponse.json({ items: [], next_cursor: "" });
    }),
  );
  return seen;
}

async function runTasks(prefix: string, q: string, done: boolean) {
  const { result } = renderHook(() => useTasks(prefix, q, done), { wrapper: createWrapper() });
  await waitFor(() => expect(result.current.isSuccess).toBe(true));
  return result.current.data;
}

describe("useTasks", () => {
  it("useTasksAppendsOpenAllWhenDone", async () => {
    const seen = captureTaskQueries();

    await runTasks("MOD", "", true);
    await runTasks("MOD", "  priority:P0 ", true);
    await runTasks("MOD", "priority:P0", false);

    expect(seen.map((params) => params.get("q"))).toEqual([
      "project:MOD open:all",
      "project:MOD priority:P0 open:all",
      "project:MOD priority:P0",
    ]);
    for (const params of seen) {
      expect(params.get("sort")).toBe("rank");
      expect(params.get("limit")).toBe("200");
    }
  });

  it("useTasksLeavesQueryAloneWhenUserFiltersCategory", async () => {
    const seen = captureTaskQueries();

    await runTasks("MOD", "category:done", true);
    await runTasks("MOD", "-category:done", true);
    await runTasks("MOD", "open:true", true);

    expect(seen.map((params) => params.get("q"))).toEqual([
      "project:MOD category:done",
      "project:MOD -category:done",
      "project:MOD open:true",
    ]);
  });

  it("useTasksFollowsCursor", async () => {
    const [first, second, third] = tasks;
    const cursors: Array<string | null> = [];
    server.use(
      http.get("*/api/v1/tasks", ({ request }) => {
        const cursor = new URL(request.url).searchParams.get("cursor");
        cursors.push(cursor);
        return cursor === "page-2"
          ? HttpResponse.json({ items: [third], next_cursor: "" })
          : HttpResponse.json({ items: [first, second], next_cursor: "page-2" });
      }),
    );

    const data = await runTasks("MOD", "", false);

    expect(cursors).toEqual([null, "page-2"]);
    expect(data?.map((task) => task.display_id)).toEqual([
      first?.display_id,
      second?.display_id,
      third?.display_id,
    ]);
  });

  it("serves the fixture tasks of a project through the default handlers", async () => {
    const data = await runTasks("MOD", "", false);

    expect(data?.length).toBeGreaterThan(0);
    expect(data?.every((task) => task.prefix === "MOD")).toBe(true);
    expect(data?.every((task) => task.status_category !== "done")).toBe(true);
  });
});

describe("queryTouchesFinished", () => {
  it.each([
    ["category:done", true],
    ["open:true", true],
    ["-category:done", true],
    ["login category:canceled", true],
    ["priority:P0", false],
    ["", false],
    ["subcategory:x", false],
  ])("%j -> %s", (q, expected) => {
    expect(queryTouchesFinished(q)).toBe(expected);
  });
});

describe("usePaseoStatus", () => {
  it("paseoStatusParses", async () => {
    server.use(
      http.get("*/api/v1/paseo/status", () =>
        HttpResponse.json({ available: false, reason: "Starting agents requires a server token" }),
      ),
    );

    const { result } = renderHook(() => usePaseoStatus(), { wrapper: createWrapper() });

    await waitFor(() => expect(result.current.isSuccess).toBe(true));
    expect(result.current.data).toEqual({
      available: false,
      reason: "Starting agents requires a server token",
    });
  });
});

describe("tasksPollWhileAgentStateSet", () => {
  it("tasksPollWhileAgentStateSet", () => {
    const [task] = tasks;
    if (task === undefined) throw new Error("no fixture task");
    expect(taskRefetchInterval([task])).toBe(30_000);
    expect(taskRefetchInterval([{ ...task, agent_state: null }])).toBe(30_000);
    expect(taskRefetchInterval([task, { ...task, agent_state: "running" }])).toBe(10_000);
    expect(taskRefetchInterval(undefined)).toBe(30_000);
  });
});

describe("taskRefetchInterval", () => {
  const [first] = tasks as [(typeof tasks)[number]];

  it("pollsFasterWhileAPullRequestIsWatched", () => {
    const watched = {
      ...first,
      agent_state: null,
      pr_badges: [
        {
          number: 1,
          url: "u",
          state: "OPEN",
          is_draft: false,
          checks: "pending",
          mergeable: "UNKNOWN",
          checked_at: null,
          watching: true,
        },
      ],
    };
    expect(taskRefetchInterval([watched])).toBe(10_000);
    expect(
      taskRefetchInterval([
        { ...watched, pr_badges: [{ ...watched.pr_badges[0]!, watching: false }] },
      ]),
    ).toBe(30_000);
    expect(taskRefetchInterval([{ ...first, agent_state: null }])).toBe(30_000);
  });
});

describe("chatRefetchInterval", () => {
  const chat = {
    id: "c1",
    title: "t",
    state: "idle",
    badge: "your_turn",
    done: false,
    created_at: "2026-11-01T00:00:00Z",
    updated_at: "2026-11-01T00:00:00Z",
  };

  it("pollsOnlyWhileAChatWorksOrNeedsTheOwner", () => {
    expect(chatRefetchInterval(undefined)).toBe(false);
    expect(chatRefetchInterval([chat, { ...chat, badge: "failed" }])).toBe(false);
    expect(chatRefetchInterval([chat, { ...chat, badge: "working" }])).toBe(10_000);
    expect(chatRefetchInterval([{ ...chat, badge: "needs_you" }])).toBe(10_000);
  });
});

describe("useTaskChats", () => {
  it("asksForTheTaskAndFollowsTheProjectChatsKey", async () => {
    const seen: (string | null)[] = [];
    server.use(
      http.get("*/api/v1/projects/MOD/chats", ({ request }) => {
        seen.push(new URL(request.url).searchParams.get("task"));
        return HttpResponse.json({ items: [] });
      }),
    );
    const queryClient = createTestQueryClient();
    const { result } = renderHook(() => useTaskChats("MOD", "MOD-1"), {
      wrapper: createWrapper(queryClient),
    });
    await waitFor(() => expect(result.current.isSuccess).toBe(true));
    expect(seen).toEqual(["MOD-1"]);

    await queryClient.invalidateQueries({ queryKey: queryKeys.projectChats("MOD") });
    await waitFor(() => expect(seen).toEqual(["MOD-1", "MOD-1"]));
  });
});
