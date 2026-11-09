import type { components } from "../../api/schema";

type Schemas = components["schemas"];

export function refinement(overrides: Partial<Schemas["Refinement"]> = {}): Schemas["Refinement"] {
  return {
    id: "01REF1",
    task_id: "01TASKMOD1",
    actor: "owner",
    backend: "claude",
    state: "succeeded",
    base_title: "Add the ore generation config",
    base_body: "Ore veins should be configurable per biome.",
    proposed_title: "Add ore generation config per biome",
    proposed_body: "Make veins configurable.\n\n**[TBD: version]**",
    objection_kind: null,
    objection_label: null,
    objection_reason: null,
    proposed_label: null,
    error_kind: null,
    error_detail: null,
    comment_id: "01CMTREF",
    started_at: "2026-10-24T11:00:00.000000000Z",
    process_started_at: "2026-10-24T11:00:01.000000000Z",
    finished_at: "2026-10-24T11:01:00.000000000Z",
    applied_at: null,
    dismissed_at: null,
    auto_applied: false,
    reviewed_at: null,
    sign_in_retry_at: null,
    ...overrides,
  };
}
