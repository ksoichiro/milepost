// Deleting a chat drops its conversation with no undo, so both the toolbar and
// the list row ask first.
export function deleteChatConfirmed(title: string): boolean {
  return window.confirm(`Delete the chat "${title}"? Its conversation is removed for good.`);
}
