import type { AgentSession } from "../../api/types";

// The tab labels of spec 4.6.
export function stateLabel(state: AgentSession["state"], question: boolean): string {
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
