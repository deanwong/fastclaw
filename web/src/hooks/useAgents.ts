/**
 * hooks/useAgents.ts — SWR hook for the full agent list.
 */
import useSWR from "swr";
import { getAgents } from "@/api/agent";
import type { AgentDetail } from "@/api/agent";

export function useAgents() {
  return useSWR<AgentDetail[]>("agents", getAgents, {
    revalidateOnFocus: false,
    fallbackData: [],
  });
}
