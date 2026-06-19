/**
 * hooks/useChatSessions.ts — SWR hook for the per-agent session list.
 *
 * The session list is fetched once on mount and shared via SWR's global
 * cache. Whenever a session is created, renamed, or deleted the caller
 * should call `mutate()` (returned from this hook) to trigger a fresh
 * fetch — this replaces the previous ad-hoc loadSessions() callback.
 *
 * The key is ["chat-sessions", agentId], so multiple components
 * subscribing to the same agentId share a single request and update
 * simultaneously when mutate() fires.
 */
import useSWR, { mutate as globalMutate } from "swr";
import { getChatSessions } from "@/api/chat";
import type { ChatSessionEntry } from "@/api/chat";

export type { ChatSessionEntry };

export const chatSessionsKey = (agentId: string) =>
  ["chat-sessions", agentId] as const;

/**
 * useChatSessions returns the full session list for `agentId`.
 *
 * @example
 * const { data: sessions = [], mutate: reloadSessions } = useChatSessions(agentId);
 * // After a rename:
 * await renameChatSession(agentId, sessionId, newTitle);
 * reloadSessions();
 */
export function useChatSessions(agentId: string | null | undefined) {
  return useSWR<ChatSessionEntry[]>(
    agentId ? chatSessionsKey(agentId) : null,
    ([, id]: [string, string]) => getChatSessions(id),
    {
      revalidateOnFocus: false,
      // Keep stale data visible while revalidating — avoids flash of
      // empty list when a rename triggers a fresh fetch.
      revalidateIfStale: true,
      fallbackData: [],
    },
  );
}

/**
 * invalidateChatSessions can be called from outside React components
 * (e.g. from useChatStream callbacks) to trigger a cache refresh for
 * the given agent's session list without needing the hook's mutate ref.
 */
export function invalidateChatSessions(agentId: string) {
  return globalMutate(chatSessionsKey(agentId));
}

/**
 * addOptimisticChatSession appends a new session to the local SWR cache immediately,
 * without triggering a background fetch.
 */
export function addOptimisticChatSession(agentId: string, session: ChatSessionEntry) {
  return globalMutate(chatSessionsKey(agentId), (prev: ChatSessionEntry[] = []) => {
    if (prev.some((s) => s.id === session.id)) return prev;
    return [session, ...prev];
  }, { revalidate: false });
}
