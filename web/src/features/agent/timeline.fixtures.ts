// Real stream-json lines copied from internal/agent/stream/testdata.
export const lines: Record<string, unknown> = {
  assistant_tool_use: {
    type: "assistant",
    message: {
      model: "claude-haiku-5-5",
      id: "msg_011CgZTJKpJoxkwTkiNTnLR4",
      type: "message",
      role: "assistant",
      content: [
        {
          type: "tool_use",
          id: "toolu_01Hb2g4ZcayroQmesUxSWmFr",
          name: "Write",
          input: {
            file_path: "/tmp/x/hello.txt",
            content: "hi\n",
          },
          caller: {
            type: "direct",
          },
        },
      ],
      container: null,
      stop_reason: null,
      stop_sequence: null,
      stop_details: null,
      usage: {
        input_tokens: 2,
        cache_creation_input_tokens: 3766,
        cache_read_input_tokens: 5006,
        cache_creation: {
          ephemeral_5m_input_tokens: 0,
          ephemeral_1h_input_tokens: 3766,
        },
        output_tokens: 17,
        service_tier: "standard",
        inference_geo: "global",
        speed: "standard",
      },
      input_transformations: [],
      diagnostics: null,
      context_management: null,
    },
    parent_tool_use_id: null,
    session_id: "ab6e534f-2d22-4866-8525-502578574edc",
    uuid: "09fc64cb-d3be-4e56-a27f-ca4a401b54a2",
    timestamp: "2026-10-31T01:33:47.117Z",
    request_id: "req_011CgZTJKcQLscHLiFiaqxBP",
    wire_tool_inputs: {
      toolu_01Hb2g4ZcayroQmesUxSWmFr: {
        file_path: "/tmp/x/hello.txt",
        content: "hi\n",
      },
    },
  },
  tool_result: {
    type: "user",
    message: {
      role: "user",
      content: [
        {
          tool_use_id: "toolu_01Hb2g4ZcayroQmesUxSWmFr",
          type: "tool_result",
          content:
            "File created successfully at: /tmp/x/hello.txt (file state is current in your context — no need to Read it back)",
        },
      ],
    },
    parent_tool_use_id: null,
    session_id: "ab6e534f-2d22-4866-8525-502578574edc",
    uuid: "20a23191-879d-4dbf-a149-1dabd12ea9ec",
    timestamp: "2026-10-31T01:33:47.178Z",
    tool_use_result: {
      type: "create",
      filePath: "/tmp/x/hello.txt",
      content: "hi\n",
      structuredPatch: [],
      originalFile: null,
      userModified: false,
    },
    tool_result_meta: [
      {
        id: "toolu_01Hb2g4ZcayroQmesUxSWmFr",
        permission_decision: {
          decision: "accept",
          source: "user_temporary",
        },
      },
    ],
  },
  can_use_tool_ask: {
    type: "control_request",
    request_id: "1866cf9c-e62f-4640-88eb-37a2199a8391",
    request: {
      subtype: "can_use_tool",
      tool_name: "AskUserQuestion",
      display_name: "AskUserQuestion",
      input: {
        questions: [
          {
            question: "Do you prefer Red or Blue?",
            header: "Color",
            options: [
              {
                label: "Red",
                description: "Choose Red",
              },
              {
                label: "Blue",
                description: "Choose Blue",
              },
            ],
            multiSelect: false,
          },
        ],
      },
      tool_use_id: "toolu_01GtAWv7H3WcysUXpPSh2bpp",
      requires_user_interaction: true,
    },
  },
  result_success: {
    duration_api_ms: 2722,
    stop_reason: "end_turn",
    session_id: "ab6e534f-2d22-4866-8525-502578574edc",
    total_cost_usd: 0.00115837,
    usage: {
      input_tokens: 6,
      cache_creation_input_tokens: 4117,
      cache_read_input_tokens: 22787,
      output_tokens: 213,
      output_tokens_details: {
        thinking_tokens: 0,
      },
      server_tool_use: {
        web_search_requests: 0,
        web_fetch_requests: 0,
      },
      service_tier: "standard",
      cache_creation: {
        ephemeral_1h_input_tokens: 4117,
        ephemeral_5m_input_tokens: 0,
      },
      inference_geo: "global",
      iterations: [
        {
          input_tokens: 2,
          output_tokens: 3,
          cache_read_input_tokens: 9009,
          cache_creation_input_tokens: 114,
          cache_creation: {
            ephemeral_5m_input_tokens: 0,
            ephemeral_1h_input_tokens: 114,
          },
          type: "message",
        },
      ],
      speed: "standard",
      fallback_credit: null,
    },
    modelUsage: {
      "claude-haiku-5-5": {
        inputTokens: 6,
        outputTokens: 213,
        cacheReadInputTokens: 22787,
        cacheCreationInputTokens: 4117,
        webSearchRequests: 0,
        costUSD: 0.00115837,
        contextWindow: 1000000,
        maxOutputTokens: 128000,
        thinkingTokens: 0,
        cacheCreationEphemeral5mInputTokens: 0,
        cacheCreationEphemeral1hInputTokens: 4117,
        canonicalModel: "claude-haiku-5-5",
        provider: "firstParty",
        costBasis: "list",
      },
    },
    permission_denials: [],
    terminal_reason: "completed",
    fast_mode_state: "off",
    fast_mode_disabled_reason: "sdk_opt_in_required",
    subagent_stats: {
      spawned: 0,
      requested: {
        background: 0,
        foreground: 0,
        unset: 0,
      },
      started_in_background: 0,
      max_depth: 0,
      spawned_by_subagents: 0,
      completed: 0,
      failed: 0,
      killed: {
        parent: 0,
        user: 0,
        system: 0,
      },
      refused: {
        depth_limit: 0,
        concurrency_limit: 0,
        budget: 0,
      },
      by_type: {},
    },
    safety_stops: 0,
    is_error: false,
    num_turns: 3,
    subtype: "success",
    api_error_status: null,
    result: "done",
    ttft_ms: 1308,
    type: "result",
    duration_ms: 3284,
    uuid: "190ac0e0-75f7-4b2a-9689-327d444d0928",
    ttft_stream_ms: 998,
    time_to_request_ms: 134,
    first_content_frame_ms: 999,
    queued_turn_count: 0,
    result_index: 0,
    model_usage_since_last_result: {
      "claude-haiku-5-5": {
        inputTokens: 6,
        outputTokens: 213,
        cacheReadInputTokens: 22787,
        cacheCreationInputTokens: 4117,
        webSearchRequests: 0,
        costUSD: 0.00115837,
        contextWindow: 1000000,
        maxOutputTokens: 128000,
        thinkingTokens: 0,
        cacheCreationEphemeral5mInputTokens: 0,
        cacheCreationEphemeral1hInputTokens: 4117,
        canonicalModel: "claude-haiku-5-5",
        provider: "firstParty",
        costBasis: "list",
      },
    },
  },
  result_error: {
    duration_api_ms: 1573,
    stop_reason: "tool_use",
    session_id: "32b151f6-1b51-458d-962d-e575258c6506",
    total_cost_usd: 0.00086816,
    usage: {
      input_tokens: 2,
      cache_creation_input_tokens: 3773,
      cache_read_input_tokens: 4986,
      output_tokens: 127,
      output_tokens_details: {
        thinking_tokens: 0,
      },
      server_tool_use: {
        web_search_requests: 0,
        web_fetch_requests: 0,
      },
      service_tier: "standard",
      cache_creation: {
        ephemeral_1h_input_tokens: 3773,
        ephemeral_5m_input_tokens: 0,
      },
      inference_geo: "global",
      iterations: [
        {
          input_tokens: 2,
          output_tokens: 127,
          cache_read_input_tokens: 4986,
          cache_creation_input_tokens: 3773,
          cache_creation: {
            ephemeral_5m_input_tokens: 0,
            ephemeral_1h_input_tokens: 3773,
          },
          type: "message",
        },
      ],
      speed: "standard",
      fallback_credit: null,
    },
    modelUsage: {
      "claude-haiku-5-5": {
        inputTokens: 2,
        outputTokens: 127,
        cacheReadInputTokens: 4986,
        cacheCreationInputTokens: 3773,
        webSearchRequests: 0,
        costUSD: 0.00086816,
        contextWindow: 1000000,
        maxOutputTokens: 128000,
        thinkingTokens: 0,
        cacheCreationEphemeral5mInputTokens: 0,
        cacheCreationEphemeral1hInputTokens: 3773,
        canonicalModel: "claude-haiku-5-5",
        provider: "firstParty",
        costBasis: "list",
      },
    },
    permission_denials: [
      {
        tool_name: "Write",
        tool_use_id: "toolu_01T9LG3NgNB3PCL3k2SgA2Ez",
        tool_input: {
          file_path: "/tmp/x/hello.txt",
          content: "hi",
        },
      },
    ],
    terminal_reason: "aborted_tools",
    fast_mode_state: "off",
    fast_mode_disabled_reason: "sdk_opt_in_required",
    subagent_stats: {
      spawned: 0,
      requested: {
        background: 0,
        foreground: 0,
        unset: 0,
      },
      started_in_background: 0,
      max_depth: 0,
      spawned_by_subagents: 0,
      completed: 0,
      failed: 0,
      killed: {
        parent: 0,
        user: 0,
        system: 0,
      },
      refused: {
        depth_limit: 0,
        concurrency_limit: 0,
        budget: 0,
      },
      by_type: {},
    },
    safety_stops: 0,
    is_error: true,
    num_turns: 3,
    subtype: "error_during_execution",
    errors: ["[ede_diagnostic] result_type=user last_content_type=n/a stop_reason=tool_use"],
    type: "result",
    duration_ms: 1662,
    uuid: "295afe6c-c485-43e0-8e05-295d97938f8a",
    queued_turn_count: 0,
    result_index: 0,
    model_usage_since_last_result: {
      "claude-haiku-5-5": {
        inputTokens: 2,
        outputTokens: 127,
        cacheReadInputTokens: 4986,
        cacheCreationInputTokens: 3773,
        webSearchRequests: 0,
        costUSD: 0.00086816,
        contextWindow: 1000000,
        maxOutputTokens: 128000,
        thinkingTokens: 0,
        cacheCreationEphemeral5mInputTokens: 0,
        cacheCreationEphemeral1hInputTokens: 3773,
        canonicalModel: "claude-haiku-5-5",
        provider: "firstParty",
        costBasis: "list",
      },
    },
  },
  init: {
    type: "system",
    subtype: "init",
    cwd: "/tmp/x",
    session_id: "ab6e534f-2d22-4866-8525-502578574edc",
    tools: ["Bash", "Write"],
    mcp_servers: [],
    model: "claude-haiku-5-5",
    permissionMode: "default",
    uuid: "951de624-1633-4ffc-b047-7b48e5b3aa0f",
  },
};

import type { AgentEvent } from "../../api/types";

export function ev(
  seq: number,
  source: "claude" | "owner" | "host",
  type: string,
  payload: unknown,
): AgentEvent {
  return {
    seq,
    session_id: "s1",
    source,
    type,
    payload,
    created_at: "2026-10-31T00:00:00Z",
  };
}

export const toolUseId = "toolu_01Hb2g4ZcayroQmesUxSWmFr";
export const askRequestId = "1866cf9c-e62f-4640-88eb-37a2199a8391";

export function ownerUser(text: string) {
  return { type: "user", message: { role: "user", content: text } };
}

export function ownerAnswer(requestId: string, behavior: "allow" | "deny", message = "") {
  return {
    type: "control_response",
    response: {
      subtype: "success",
      request_id: requestId,
      response:
        behavior === "deny"
          ? { behavior, message }
          : { behavior, updatedInput: { answers: { "Do you prefer Red or Blue?": "Blue" } } },
    },
  };
}
