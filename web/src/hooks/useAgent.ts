/**
 * hooks/useAgent.ts — SWR hook for fetching a single agent.
 *
 * Caches the result keyed by agentId and revalidates on focus / reconnect.
 * Use `mutate` from the return value to force a fresh fetch after writes.
 */
import useSWR from "swr";
import { getAgent, getAgentStatus } from "@/api/agent";
import type { AgentDetail } from "@/api/agent";

const AGENT_KEY = (id: string) => ["agent", id] as const;

/**
 * useAgent fetches the full AgentDetail for `id`.
 * Returns `null` when the agent doesn't exist or isn't accessible.
 * Suspends (via SWR) until the first fetch resolves.
 */
export function useAgent(id: string | null | undefined) {
  return useSWR<AgentDetail | null>(
    id ? AGENT_KEY(id) : null,
    ([, agentId]: [string, string]) => getAgent(agentId),
    {
      revalidateOnFocus: false,
      // Don't retry on 404 / 403 — the agent genuinely doesn't exist or
      // isn't accessible.
      shouldRetryOnError: false,
    },
  );
}

/**
 * useAgentStatus is like useAgent but surfaces the HTTP status so callers
 * can distinguish 403 (forbidden) from 404 (not found).
 */
export function useAgentStatus(id: string | null | undefined) {
  return useSWR(
    id ? (["agent-status", id] as const) : null,
    ([, agentId]) => getAgentStatus(agentId),
    {
      revalidateOnFocus: false,
      shouldRetryOnError: false,
    },
  );
}
