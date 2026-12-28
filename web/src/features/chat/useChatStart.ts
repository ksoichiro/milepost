import { useQueryClient } from "@tanstack/react-query";
import { useNavigate } from "@tanstack/react-router";
import { useEffect, useRef, useState } from "react";
import { errorMessage, useStartChat } from "../../api/mutations";
import { queryKeys, useAgentStatus, useProjects, useSettings } from "../../api/queries";
import type { ChatStartInput } from "../../api/types";
import { useOnline } from "../../lib/online";
import {
  effectiveAgentBackend,
  effectiveAgentDefaults,
  effectiveCodexDefaults,
  rememberChatChoices,
  rememberedChatBackend,
  rememberedChatChoices,
  resolveAgentChoices,
  resolveBackend,
  type AgentChoices,
  type Backend,
} from "../agent/choices";
import { repoPathText } from "../../lib/repoPath";

// Owns what starting a chat needs: whether it can start, the Backend, Model and Effort
// choices (remembered per device apart from the task start dialog, prefilled
// by the server-wide agent defaults), the request and the move to the chat.
// A missing prefix starts a help chat (a question about milepost, with no project).
export function useChatStart(
  prefix: string | undefined,
  opts: {
    task?: string;
    // The question left the form, so its saved draft can go.
    onSent?: () => void;
    onStarted?: (sessionId: string) => void;
  } = {},
) {
  const online = useOnline();
  const status = useAgentStatus().data;
  const projects = useProjects().data;
  const project =
    prefix === undefined ? undefined : projects?.find((candidate) => candidate.prefix === prefix);
  const settings = useSettings();
  const backendDefault = settings.data ? effectiveAgentBackend(settings.data) : null;
  // Each backend has its own defaults, since its choices differ.
  const claudeDefaults = settings.data ? effectiveAgentDefaults(settings.data) : null;
  const codexDefaults = settings.data ? effectiveCodexDefaults(settings.data) : null;
  const [rememberedBackend] = useState(rememberedChatBackend);
  const [remembered] = useState(() => ({
    claude: rememberedChatChoices("claude"),
    codex: rememberedChatChoices("codex"),
  }));
  // null until the owner changes a select, so the fields follow the settings
  // when they arrive after the form opened (design: agent defaults 4.5).
  const [editedBackend, setEditedBackend] = useState<Backend | null>(null);
  const backend =
    editedBackend ??
    resolveBackend(rememberedBackend.backend, rememberedBackend.backendDefault, backendDefault);
  const [edited, setEdited] = useState<Record<Backend, AgentChoices | null>>({
    claude: null,
    codex: null,
  });
  const defaults = backend === "codex" ? codexDefaults : claudeDefaults;
  const choices =
    edited[backend] ??
    resolveAgentChoices(
      remembered[backend].choices,
      remembered[backend].defaults,
      defaults,
      backend,
    );
  const [error, setError] = useState<string | null>(null);
  const start = useStartChat();
  const navigate = useNavigate();
  const qc = useQueryClient();
  const mounted = useRef(true);
  useEffect(() => {
    mounted.current = true;
    return () => {
      mounted.current = false;
    };
  }, []);

  // Without a repository the chat runs in an empty directory and works with
  // the project's tasks only; the form says so but still sends.
  const noRepository = project !== undefined && repoPathText(project) === "";
  let blocked: string | null = null;
  if (!online) blocked = "You are offline";
  else if (status?.available === false) blocked = status.reason;

  // keepDraft: the text did not come from the form, so its saved draft stays.
  function submit(prompt: string, imageIds: string[] = [], keepDraft = false) {
    const text = prompt.trim();
    if (text === "" || start.isPending || blocked !== null) return;
    // Empty values are left out so the CLI uses its own defaults, and the
    // backend is left out for Claude Code, which a request without one means.
    const input: ChatStartInput = {
      prompt: text,
      ...(imageIds.length > 0 && { image_ids: imageIds }),
      ...(backend === "codex" && { backend }),
      ...(opts.task !== undefined && { task: opts.task }),
      ...(choices.model !== "" && { model: choices.model }),
      ...(choices.effort !== "" && { effort: choices.effort }),
    };
    rememberChatChoices(choices, defaults, backend, backendDefault);
    setError(null);
    // The per-call callbacks of mutate do not run once the form is unmounted,
    // and claude takes up to 30 seconds to come up, so the owner may have left
    // by then. The promise settles regardless, so the draft is dropped from it,
    // while the move to the chat is only for a form that is still open.
    start.mutateAsync({ prefix, input }).then(
      (session) => {
        if (!keepDraft) opts.onSent?.();
        if (!mounted.current) return;
        // The chat page opens on this instead of waiting for a fetch.
        qc.setQueryData(queryKeys.agentSession(session.id), session);
        // A host that shows the conversation itself (the task's Ask tab)
        // takes over from the move to the chat page.
        if (opts.onStarted) {
          opts.onStarted(session.id);
          return;
        }
        if (prefix === undefined) {
          void navigate({ to: "/help/$sessionId", params: { sessionId: session.id } });
          return;
        }
        void navigate({
          to: "/p/$prefix/ask/$sessionId",
          params: { prefix, sessionId: session.id },
        });
      },
      (failure) => {
        if (mounted.current) setError(errorMessage(failure));
      },
    );
  }

  return {
    backend,
    setBackend: setEditedBackend,
    choices,
    setChoices: (next: AgentChoices) => setEdited({ ...edited, [backend]: next }),
    blocked,
    noRepository,
    pending: start.isPending,
    error,
    submit,
  };
}
