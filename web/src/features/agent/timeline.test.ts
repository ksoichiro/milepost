import { describe, expect, it } from "vitest";
import { buildTimeline } from "./timeline";
import { askRequestId, ev, lines, ownerAnswer, ownerUser, toolUseId } from "./timeline.fixtures";

const wt = "/tmp/x";

describe("buildTimeline", () => {
  it("ownerMessagesOnce", () => {
    const replay = {
      type: "user",
      isReplay: true,
      message: { role: "user", content: "hello" },
    };
    const items = buildTimeline(
      [ev(1, "owner", "user", ownerUser("hello")), ev(2, "claude", "user", replay)],
      "running",
      wt,
    );
    expect(items).toEqual([
      {
        kind: "owner",
        key: "owner-1",
        seq: 1,
        at: "2026-10-31T00:00:00Z",
        text: "hello",
        images: [],
      },
    ]);
  });

  it("rewindHidesTheDiscardedTurn", () => {
    const events = [
      ev(1, "owner", "user", ownerUser("first")),
      ev(2, "claude", "assistant", {
        type: "assistant",
        message: { content: [{ type: "text", text: "kept" }] },
      }),
      ev(3, "owner", "user", ownerUser("wrong")),
      ev(4, "claude", "assistant", {
        type: "assistant",
        message: { content: [{ type: "text", text: "dropped" }] },
      }),
      ev(5, "host", "host/rewind", { from_seq: 3, restore_files: false }),
      ev(6, "owner", "user", ownerUser("right")),
    ];
    const items = buildTimeline(events, "running", wt);
    expect(items.map((item) => ("text" in item ? item.text : item.kind))).toEqual([
      "first",
      "kept",
      "Conversation rewound to before your last message",
      "right",
    ]);
  });

  it("failedRewindHidesNothing", () => {
    const events = [
      ev(1, "owner", "user", ownerUser("first")),
      ev(2, "claude", "assistant", {
        type: "assistant",
        message: { content: [{ type: "text", text: "kept" }] },
      }),
      ev(3, "owner", "user", ownerUser("wrong")),
      ev(4, "host", "host/rewind", { from_seq: 3, restore_files: false }),
      ev(5, "host", "host/exit", { code: 1, message: "claude refused" }),
      ev(6, "host", "host/rewind_failed", { rewind_seq: 4 }),
    ];
    const items = buildTimeline(events, "failed", wt);
    const texts = items.map((item) => ("text" in item ? item.text : item.kind));
    expect(texts).toContain("wrong");
    expect(texts).toContain("Rewind failed, the conversation is shown in full again");
    expect(texts).not.toContain("Conversation rewound to before your last message");
  });

  it("toolResultAttaches", () => {
    const items = buildTimeline(
      [
        ev(1, "claude", "assistant", lines.assistant_tool_use),
        ev(2, "claude", "user", lines.tool_result),
      ],
      "running",
      wt,
    );
    expect(items).toHaveLength(1);
    expect(items[0]).toMatchObject({
      kind: "tool",
      id: toolUseId,
      name: "Write",
      summary: "hello.txt",
      isError: false,
    });
    expect((items[0] as { result: string }).result).toContain("File created successfully");
  });

  it("subagentFoldsUnderTool", () => {
    const parent = {
      type: "assistant",
      parent_tool_use_id: null,
      message: {
        content: [{ type: "tool_use", id: "t1", name: "Task", input: { description: "dig" } }],
      },
    };
    const child = {
      type: "assistant",
      parent_tool_use_id: "t1",
      message: { content: [{ type: "text", text: "inner" }] },
    };
    const items = buildTimeline(
      [ev(1, "claude", "assistant", parent), ev(2, "claude", "assistant", child)],
      "running",
      wt,
    );
    expect(items).toHaveLength(1);
    expect(items[0]).toMatchObject({
      kind: "tool",
      summary: "dig",
      children: [{ kind: "text", text: "inner" }],
    });
  });

  it("thinkingHidden", () => {
    const thinking = {
      type: "assistant",
      parent_tool_use_id: null,
      message: {
        content: [
          { type: "thinking", thinking: "secret", signature: "x" },
          { type: "text", text: "visible" },
        ],
      },
    };
    const items = buildTimeline(
      [ev(1, "claude", "system/init", lines.init), ev(2, "claude", "assistant", thinking)],
      "running",
      wt,
    );
    expect(items).toEqual([
      { kind: "text", key: "text-2-1", seq: 2, at: "2026-10-31T00:00:00Z", text: "visible" },
    ]);
  });

  it("initShowsModelEffortAndMode", () => {
    const items = buildTimeline([ev(1, "claude", "system/init", lines.init)], "running", wt, {
      effort: "",
      permissionMode: "auto",
    });
    expect(items).toEqual([
      {
        kind: "system",
        key: "system-1",
        seq: 1,
        at: "2026-10-31T00:00:00Z",
        text: "Model claude-haiku-5-5 · effort default · mode auto · session ab6e534f-2d22-4866-8525-502578574edc",
      },
    ]);
  });

  it("initUsesStoredEffort", () => {
    const items = buildTimeline([ev(1, "claude", "system/init", lines.init)], "running", wt, {
      effort: "high",
      permissionMode: "plan",
    });
    expect(items[0]).toMatchObject({
      text: "Model claude-haiku-5-5 · effort high · mode plan · session ab6e534f-2d22-4866-8525-502578574edc",
    });
  });

  it("initWithoutSessionIdLeavesItOut", () => {
    const init = { ...(lines.init as Record<string, unknown>), session_id: "" };
    const items = buildTimeline([ev(1, "claude", "system/init", init)], "running", wt, {
      effort: "",
      permissionMode: "auto",
    });
    expect(items[0]).toMatchObject({ text: "Model claude-haiku-5-5 · effort default · mode auto" });
  });

  it("initKeepsSessionIdWhenFinished", () => {
    const items = buildTimeline([ev(1, "claude", "system/init", lines.init)], "finished", wt, {
      effort: "",
      permissionMode: "auto",
    });
    expect(items[0]).toMatchObject({
      text: "Model claude-haiku-5-5 · effort default · mode auto · session ab6e534f-2d22-4866-8525-502578574edc",
    });
  });

  it("pendingCard", () => {
    const items = buildTimeline(
      [ev(1, "claude", "control_request/can_use_tool", lines.can_use_tool_ask)],
      "requires_action",
      wt,
    );
    expect(items[0]).toMatchObject({
      kind: "card",
      requestId: askRequestId,
      toolName: "AskUserQuestion",
      pending: true,
    });
    expect((items[0] as { answer?: unknown }).answer).toBeUndefined();
  });

  it("answeredCard", () => {
    const items = buildTimeline(
      [
        ev(1, "claude", "control_request/can_use_tool", lines.can_use_tool_ask),
        ev(2, "owner", "control_response", ownerAnswer(askRequestId, "allow")),
      ],
      "running",
      wt,
    );
    expect(items[0]).toMatchObject({
      kind: "card",
      pending: false,
      answer: { behavior: "allow", text: "Blue" },
    });
  });

  it("deniedCardKeepsMessage", () => {
    const items = buildTimeline(
      [
        ev(1, "claude", "control_request/can_use_tool", lines.can_use_tool_ask),
        ev(2, "owner", "control_response", ownerAnswer(askRequestId, "deny", "no thanks")),
      ],
      "requires_action",
      wt,
    );
    expect(items[0]).toMatchObject({
      pending: false,
      answer: { behavior: "deny", text: "no thanks" },
    });
  });

  // Without session_state_changed events the state may never read
  // requires_action, so an unanswered request of a live session is pending.
  it("pendingCardWhileStateLags", () => {
    const items = buildTimeline(
      [ev(1, "claude", "control_request/can_use_tool", lines.can_use_tool_ask)],
      "starting",
      wt,
    );
    expect(items[0]).toMatchObject({ kind: "card", pending: true });
  });

  // Auto mode: claude runs the tool without waiting for the owner, so the
  // tool_result of the request's tool_use_id withdraws the card.
  it("selfResolvedCardAfterToolResult", () => {
    const request = {
      type: "control_request",
      request_id: "r1",
      request: {
        subtype: "can_use_tool",
        tool_name: "Bash",
        input: { command: "git push" },
        tool_use_id: toolUseId,
      },
    };
    const items = buildTimeline(
      [
        ev(1, "claude", "control_request/can_use_tool", request),
        ev(2, "claude", "user", lines.tool_result),
      ],
      "running",
      wt,
    );
    expect(items[0]).toMatchObject({ kind: "card", pending: false, selfResolved: true });
    expect((items[0] as { answer?: unknown }).answer).toBeUndefined();
  });

  it("cardStaysPendingWithoutItsToolResult", () => {
    const request = {
      type: "control_request",
      request_id: "r1",
      request: { subtype: "can_use_tool", tool_name: "Bash", input: {}, tool_use_id: "other" },
    };
    const items = buildTimeline(
      [
        ev(1, "claude", "control_request/can_use_tool", request),
        ev(2, "claude", "user", lines.tool_result),
      ],
      "requires_action",
      wt,
    );
    expect(items[0]).toMatchObject({ kind: "card", pending: true, selfResolved: false });
  });

  it("voidCardAfterTurnEnded", () => {
    const items = buildTimeline(
      [
        ev(1, "claude", "control_request/can_use_tool", lines.can_use_tool_ask),
        ev(2, "claude", "result/error_during_execution", lines.result_error),
      ],
      "idle",
      wt,
    );
    expect(items[0]).toMatchObject({ kind: "card", pending: false });
  });

  it("voidCardAfterFailure", () => {
    const items = buildTimeline(
      [ev(1, "claude", "control_request/can_use_tool", lines.can_use_tool_ask)],
      "failed",
      wt,
    );
    expect(items[0]).toMatchObject({ kind: "card", pending: false });
    expect((items[0] as { answer?: unknown }).answer).toBeUndefined();
  });

  it("voidCardAfterResume", () => {
    // A resumed claude is a new process: the old request can no longer be
    // answered, even though the session is live again.
    const items = buildTimeline(
      [
        ev(1, "claude", "control_request/can_use_tool", lines.can_use_tool_ask),
        ev(2, "host", "host/start", { argv: ["claude", "--resume", "abc"], resume: true }),
      ],
      "running",
      wt,
    );
    expect(items[0]).toMatchObject({ kind: "card", pending: false });
  });

  it("pendingCardRequestedAfterResume", () => {
    const items = buildTimeline(
      [
        ev(1, "host", "host/start", { argv: ["claude", "--resume", "abc"], resume: true }),
        ev(2, "claude", "control_request/can_use_tool", lines.can_use_tool_ask),
      ],
      "requires_action",
      wt,
    );
    expect(items.find((i) => i.kind === "card")).toMatchObject({ pending: true });
  });

  it("turnDivider", () => {
    const items = buildTimeline(
      [
        ev(1, "claude", "result/success", lines.result_success),
        ev(2, "claude", "result/error_during_execution", lines.result_error),
      ],
      "idle",
      wt,
    );
    expect(items[0]).toEqual({
      kind: "turn",
      key: "turn-1",
      seq: 1,
      at: "2026-10-31T00:00:00Z",
      durationMs: 3284,
      error: undefined,
    });
    expect(items[1]).toMatchObject({ kind: "turn", durationMs: 1662 });
    expect((items[1] as { error?: string }).error).toContain("ede_diagnostic");
  });

  it("skipsSuccessfulResultWithoutTurns", () => {
    // claude emits these when a prompt is refused (for example by a
    // UserPromptSubmit hook): no turn ran, so there is nothing to divide.
    const empty = { ...(lines.result_success as object), num_turns: 0, duration_ms: undefined };
    const items = buildTimeline(
      [
        ev(1, "claude", "result/success", lines.result_success),
        ev(2, "claude", "result/success", empty),
        ev(3, "claude", "result/success", empty),
      ],
      "idle",
      wt,
    );
    expect(items.map((i) => i.kind)).toEqual(["turn"]);
  });

  it("keepsErrorResultWithoutTurns", () => {
    const failed = { ...(lines.result_error as object), num_turns: 0 };
    const items = buildTimeline(
      [ev(1, "claude", "result/error_during_execution", failed)],
      "idle",
      wt,
    );
    expect(items.map((i) => i.kind)).toEqual(["turn"]);
  });

  it("showsInformationalNotice", () => {
    const blocked = {
      type: "system",
      subtype: "informational",
      content:
        "UserPromptSubmit operation blocked by hook:\n[hook.py]: Possible secret detected\n\n\nOriginal prompt: <agent-message>long report</agent-message>",
    };
    const items = buildTimeline([ev(1, "claude", "system/informational", blocked)], "idle", wt);
    expect(items).toHaveLength(1);
    expect(items[0]).toMatchObject({ kind: "system", seq: 1 });
    const text = (items[0] as { text: string }).text;
    expect(text).toContain("blocked by hook");
    expect(text).toContain("Possible secret detected");
    // The refused prompt can be a whole subagent report; it is not repeated.
    expect(text).not.toContain("long report");
  });

  it("ignoresEmptyInformationalNotice", () => {
    const items = buildTimeline(
      [ev(1, "claude", "system/informational", { type: "system", subtype: "informational" })],
      "idle",
      wt,
    );
    expect(items).toEqual([]);
  });

  it("hostLines", () => {
    const items = buildTimeline(
      [
        ev(1, "host", "host/start", { argv: ["claude"] }),
        ev(2, "host", "host/start", { argv: ["claude", "--resume", "abc"] }),
        ev(8, "host", "host/start", { argv: ["codex"], resume: true }),
        ev(9, "host", "host/start", { argv: ["codex"], resume: false }),
        ev(3, "host", "host/worktree", { worktree: "/w/new", branch: "b" }),
        ev(10, "host", "host/worktree_cleaned", { message: "Removed ignored files" }),
        ev(4, "host", "host/exit", { code: 2 }),
        ev(5, "host", "host/exit", { code: -1, reason: "idle_timeout" }),
        ev(6, "host", "host/exit", { code: 0, reason: "stop" }),
        ev(7, "host", "host/exit", { code: -1, reason: "something_new" }),
      ],
      "stopped",
      wt,
    );
    expect(items.map((i) => (i as { text: string }).text)).toEqual([
      "Agent started",
      "Agent resumed",
      "Agent resumed",
      "Agent started",
      "Worktree recreated: /w/new",
      "Removed ignored files",
      "Agent exited (code 2)",
      "Agent exited (code -1), idle timeout",
      "Agent exited (code 0), stop",
      "Agent exited (code -1), something new",
    ]);
  });

  it("multiBlockEventGetsUniqueKeys", () => {
    const multi = {
      type: "assistant",
      parent_tool_use_id: null,
      message: {
        content: [
          { type: "text", text: "one" },
          { type: "text", text: "two" },
          { type: "tool_use", id: "t1", name: "Bash", input: {} },
          { type: "tool_use", id: "t2", name: "Bash", input: {} },
        ],
      },
    };
    const items = buildTimeline([ev(5, "claude", "assistant", multi)], "running", wt);
    const ids = items.map(({ key }) => key);
    expect(items).toHaveLength(4);
    expect(new Set(ids).size).toBe(4);
  });

  it("reusedRequestIdIsPendingAgain", () => {
    // After a resume claude numbers its requests from the start, so the second
    // request carries the ID the owner answered before.
    const items = buildTimeline(
      [
        ev(1, "claude", "control_request/can_use_tool", lines.can_use_tool_ask),
        ev(2, "owner", "control_response", ownerAnswer(askRequestId, "allow")),
        ev(3, "claude", "control_request/can_use_tool", lines.can_use_tool_ask),
      ],
      "requires_action",
      wt,
    );
    expect(items).toHaveLength(2);
    expect(items[0]).toMatchObject({ kind: "card", seq: 1, pending: false });
    expect((items[0] as { answer?: unknown }).answer).toBeDefined();
    expect(items[1]).toMatchObject({ kind: "card", seq: 3, pending: true });
    expect((items[1] as { answer?: unknown }).answer).toBeUndefined();
    expect(new Set(items.map(({ key }) => key)).size).toBe(2);
  });

  describe("images", () => {
    const ref = (id: string, mediaType: string) => ({
      type: "image",
      source: { type: "milepost_ref", id, media_type: mediaType },
    });
    const ownerBlocks = (...content: unknown[]) => ({
      type: "user",
      message: { role: "user", content },
    });
    const assistantBlocks = (...content: unknown[]) => ({
      type: "assistant",
      parent_tool_use_id: null,
      message: { content },
    });

    it("owner event with text and images", () => {
      const items = buildTimeline(
        [
          ev(
            1,
            "owner",
            "user",
            ownerBlocks(
              { type: "text", text: "look" },
              ref("a1", "image/png"),
              ref("b2", "image/jpeg"),
            ),
          ),
        ],
        "running",
        wt,
      );
      expect(items).toEqual([
        {
          kind: "owner",
          key: "owner-1",
          seq: 1,
          at: "2026-10-31T00:00:00Z",
          text: "look",
          images: [
            { id: "a1", mediaType: "image/png" },
            { id: "b2", mediaType: "image/jpeg" },
          ],
        },
      ]);
    });

    it("image-only owner message is kept", () => {
      const items = buildTimeline(
        [ev(1, "owner", "user", ownerBlocks(ref("a1", "image/png")))],
        "running",
        wt,
      );
      expect(items).toEqual([
        {
          kind: "owner",
          key: "owner-1",
          seq: 1,
          at: "2026-10-31T00:00:00Z",
          text: "",
          images: [{ id: "a1", mediaType: "image/png" }],
        },
      ]);
    });

    it("assistant milepost_ref image block becomes an image item", () => {
      const items = buildTimeline(
        [
          ev(
            3,
            "claude",
            "assistant",
            assistantBlocks({ type: "text", text: "here" }, ref("c3", "image/webp")),
          ),
        ],
        "running",
        wt,
      );
      expect(items).toEqual([
        { kind: "text", key: "text-3-0", seq: 3, at: "2026-10-31T00:00:00Z", text: "here" },
        { kind: "image", key: "image-3-1", id: "c3", mediaType: "image/webp" },
      ]);
    });

    it("tool result images are kept on the tool item", () => {
      const items = buildTimeline(
        [
          ev(1, "claude", "assistant", lines.assistant_tool_use),
          ev(2, "claude", "user", {
            type: "user",
            message: {
              content: [
                {
                  type: "tool_result",
                  tool_use_id: toolUseId,
                  content: [{ type: "text", text: "ok" }, ref("d4", "image/png")],
                },
              ],
            },
          }),
        ],
        "running",
        wt,
      );
      expect(items).toHaveLength(1);
      expect(items[0]).toMatchObject({
        kind: "tool",
        result: "ok",
        resultImages: [{ id: "d4", mediaType: "image/png" }],
      });
    });

    it("a base64 image block without a ref is ignored", () => {
      const base64 = {
        type: "image",
        source: { type: "base64", media_type: "image/png", data: "AAAA" },
      };
      const items = buildTimeline(
        [
          ev(1, "claude", "assistant", assistantBlocks(base64)),
          ev(2, "owner", "user", ownerBlocks(base64)),
        ],
        "running",
        wt,
      );
      expect(items).toEqual([]);
    });
  });

  it("shows a host/shell event as a shell item", () => {
    const items = buildTimeline(
      [
        ev(1, "host", "host/shell", {
          command: "git status",
          output: "clean\n",
          exit_code: 1,
          duration_ms: 1500,
          timed_out: false,
        }),
      ],
      "idle",
      wt,
    );
    expect(items).toEqual([
      expect.objectContaining({
        kind: "shell",
        command: "git status",
        output: "clean\n",
        exitCode: 1,
        durationMs: 1500,
        timedOut: false,
      }),
    ]);
  });
});
