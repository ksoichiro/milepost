import { api } from "../../api/client";
import { useCachedImage } from "../agent/useAgentImage";

// A task image is shown from a blob for the same reason as an agent image:
// a plain <img src> cannot send the bearer token.
export function useTaskImage(
  taskId: string,
  id: string,
  enabled = true,
): { url?: string; error?: boolean } {
  return useCachedImage(
    `task:${taskId}/${id}`,
    async () =>
      (
        await api.GET("/api/v1/tasks/{id}/images/{image}", {
          params: { path: { id: taskId, image: id } },
          parseAs: "blob",
        })
      ).data,
    enabled,
  );
}
