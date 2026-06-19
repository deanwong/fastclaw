/**
 * hooks/useSkills.ts — SWR hooks for global and per-agent skills.
 *
 * Using SWR here means:
 *  - The skills list is fetched once per session and shared across
 *    all components that call the same hook.
 *  - Background revalidation (revalidateOnFocus: false — skills don't
 *    change frequently enough to need every-focus refetch).
 *  - `mutate()` triggers a fresh fetch after installing/deleting skills.
 */
import useSWR from "swr";
import { getSkills, getAgentSkills } from "@/api/skill";
import type { SkillInfo } from "@/api/skill";

/** Global skills installed on this server instance. */
export function useGlobalSkills() {
  return useSWR<SkillInfo[]>("skills", getSkills, {
    revalidateOnFocus: false,
    // Fall back to empty array while loading — avoids null checks downstream.
    fallbackData: [],
  });
}

/** Skills available to a specific agent (global + agent-scoped). */
export function useAgentSkills(agentId: string | null | undefined) {
  return useSWR<SkillInfo[]>(
    agentId ? (["agent-skills", agentId] as const) : null,
    ([, id]: [string, string]) => getAgentSkills(id),
    {
      revalidateOnFocus: false,
      fallbackData: [],
    },
  );
}
