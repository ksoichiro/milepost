import { useState } from "react";
import { useSettings } from "../../api/queries";
import { getPreferences, setPreferences } from "../../lib/preferences";
import {
  BACKEND_CHOICES,
  effectiveAgentBackend,
  effectiveAgentDefaults,
  effectiveCodexDefaults,
  pickAgentChoices,
  resolveAgentChoices,
  resolveBackend,
  type AgentChoices,
  type Backend,
} from "./choices";

// The backend, model, effort and mode a start dialog offers: what this device
// remembered, else the settings. Shared by the dialog for one task and the one
// for several.
export function useAgentChoices() {
  const [saved] = useState(() => getPreferences());
  const settings = useSettings();
  const backendDefault = settings.data ? effectiveAgentBackend(settings.data) : null;
  // Each backend has its own defaults, since its choices differ.
  const claudeDefaults = settings.data ? effectiveAgentDefaults(settings.data) : null;
  const codexDefaults = settings.data ? effectiveCodexDefaults(settings.data) : null;
  // null until the owner changes a select, so the fields follow the settings
  // when they arrive after the dialog opened (design: agent defaults 4.5).
  const [editedBackend, setBackend] = useState<Backend | null>(null);
  const backend =
    editedBackend ?? resolveBackend(saved.agentBackend, saved.agentBackendDefault, backendDefault);
  const [edited, setEdited] = useState<Record<Backend, AgentChoices | null>>({
    claude: null,
    codex: null,
  });
  const defaults = backend === "codex" ? codexDefaults : claudeDefaults;
  const options = BACKEND_CHOICES[backend];
  const choices =
    edited[backend] ??
    (backend === "codex"
      ? resolveAgentChoices(
          pickAgentChoices(
            {
              model: saved.agentCodexModel,
              effort: saved.agentCodexEffort,
              mode: saved.agentCodexMode,
            },
            "codex",
          ),
          saved.agentCodexChoiceDefaults,
          codexDefaults,
          "codex",
        )
      : resolveAgentChoices(
          pickAgentChoices({
            model: saved.agentModel,
            effort: saved.agentEffort,
            mode: saved.agentMode,
          }),
          saved.agentChoiceDefaults,
          claudeDefaults,
        ));

  function edit(next: AgentChoices) {
    setEdited({ ...edited, [backend]: next });
  }

  // Only the chosen backend's fields are written; the other one keeps what
  // this device remembered for it.
  function remember() {
    setPreferences({
      agentBackend: backend,
      // Without settings the defaults are unknown; keep the recorded ones.
      ...(backendDefault !== null && { agentBackendDefault: backendDefault }),
      ...(backend === "codex"
        ? {
            agentCodexModel: choices.model || null,
            agentCodexEffort: choices.effort || null,
            agentCodexMode: choices.mode,
            ...(defaults !== null && { agentCodexChoiceDefaults: defaults }),
          }
        : {
            agentModel: choices.model || null,
            agentEffort: choices.effort || null,
            agentMode: choices.mode,
            ...(defaults !== null && { agentChoiceDefaults: defaults }),
          }),
    });
  }

  return { backend, setBackend, choices, edit, options, remember };
}
