// The order the server sends chats in, applied again on the client so a
// refetch never reshuffles what is on screen. The Ask list and the command
// palette share it, so "most recent" means the same in both.
export function byRecentActivity<T extends { updated_at: string }>(chats: readonly T[]): T[] {
  return [...chats].sort((a, b) => b.updated_at.localeCompare(a.updated_at));
}
