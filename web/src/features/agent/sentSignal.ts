import { createContext, useContext } from "react";

// Called when this browser sent something into the conversation (a message, a
// reply choice, a rewind, an answer to a card). The Conversation turns it into
// a jump to the bottom of the timeline, so the owner sees the reply even after
// scrolling up. Only the owner's own actions call it: a message another client
// sent arrives on the stream and must not move the view.
const SentContext = createContext<() => void>(() => {});

export const SentProvider = SentContext.Provider;

export function useNotifySent(): () => void {
  return useContext(SentContext);
}
