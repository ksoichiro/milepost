import { useQueryClient } from "@tanstack/react-query";
import { useNavigate } from "@tanstack/react-router";
import { useState } from "react";
import { errorMessage, useStartChat } from "../../api/mutations";
import { queryKeys, useAgentStatus, useProjects, useSettings } from "../../api/queries";
import type { ChatStartInput } from "../../api/types";
import { useOnline } from "../../lib/online";
import {
  effectiveAgentDefaults,
  rememberChatChoices,
  rememberedChatChoices,
  resolveAgentChoices,
  type AgentChoices,
} from "../agent/choices";

// Owns what starting a chat needs: whether it can start, the Model and Effort
// choices (remembered per device apart from the task start dialog, prefilled
// by the server-wide agent defaults), the request and the move to the chat.
export function useChatStart(
  prefix: string,
  opts: {
    task?: string;
    // The question left the form, so its saved draft can go.
    onSent?: () => void;
    onStarted?: (sessionId: string) => void;
  } = {},
) {
  const online = useOnline();
  const status = useAgentStatus().data;
  const project = useProjects().data?.find((candidate) => candidate.prefix === prefix);
  const settings = useSettings();
  const defaults = settings.data ? effectiveAgentDefaults(settings.data) : null;
  const [remembered] = useState(rememberedChatChoices);
  // null until the owner changes a select, so the fields follow the settings
  // when they arrive after the form opened (design: agent defaults 4.5).
  const [edited, setEdited] = useState<AgentChoices | null>(null);
  const choices = edited ?? resolveAgentChoices(remembered.choices, remembered.defaults, defaults);
  const [error, setError] = useState<string | null>(null);
  const start = useStartChat();
  const navigate = useNavigate();
  const qc = useQueryClient();

  // The chat runs claude in the repository; without one there is nothing to
  // ask about, and the form says where to set it.
  const noRepository = project !== undefined && !project.repo_path;
  let blocked: string | null = null;
  if (!online) blocked = "You are offline";
  else if (status?.available === false) blocked = status.reason;

  function submit(prompt: string) {
    const text = prompt.trim();
    if (text === "" || start.isPending || blocked !== null || noRepository) return;
    // Empty values are left out so claude uses its own defaults.
    const input: ChatStartInput = {
      prompt: text,
      ...(opts.task !== undefined && { task: opts.task }),
      ...(choices.model !== "" && { model: choices.model }),
      ...(choices.effort !== "" && { effort: choices.effort }),
    };
    rememberChatChoices(choices, defaults);
    setError(null);
    start.mutate(
      { prefix, input },
      {
        onSuccess: (session) => {
          opts.onSent?.();
          // The chat page opens on this instead of waiting for a fetch.
          qc.setQueryData(queryKeys.agentSession(session.id), session);
          // A host that shows the conversation itself (the task's Ask tab)
          // takes over from the move to the chat page.
          if (opts.onStarted) {
            opts.onStarted(session.id);
            return;
          }
          void navigate({
            to: "/p/$prefix/ask/$sessionId",
            params: { prefix, sessionId: session.id },
          });
        },
        onError: (failure) => setError(errorMessage(failure)),
      },
    );
  }

  return {
    choices,
    setChoices: setEdited,
    blocked,
    noRepository,
    pending: start.isPending,
    error,
    submit,
  };
}
