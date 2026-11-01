import type { AgentSession } from "../../api/types";

// The tab labels of spec 4.6.
// attention is the reason fuda waits for the owner after giving up on a pull
// request ("CI failing", "Conflict"). It replaces the waiting labels but never
// hides a session that has ended.
export function stateLabel(
  state: AgentSession["state"],
  question: boolean,
  attention = "",
): string {
  if (attention !== "" && state !== "failed" && state !== "finished") {
    return attention;
  }
  switch (state) {
    case "starting":
      return "Starting";
    case "running":
      return "Working";
    case "requires_action":
      return question ? "Question" : "Approval needed";
    case "idle":
      return "Your turn";
    case "stopped":
      return "Stopped";
    case "failed":
      return "Failed";
    case "finished":
      return "Finished";
    default:
      return String(state);
  }
}
