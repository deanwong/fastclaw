/**
 * api/usage.ts — Token usage reporting (admin and per-agent).
 */
import { apiFetch } from "./core";

export type TokenUsageRange = "24h" | "7d" | "30d";

export interface TokenUsageTotals {
  inputTokens: number;
  outputTokens: number;
  cacheReadTokens: number;
  cacheCreationTokens: number;
  requestCount: number;
}

export interface TokenUsageRank {
  key: string;
  tokens: number;
  inputTokens: number;
  outputTokens: number;
  requestCount: number;
}

export interface TokenUsageReport {
  range: TokenUsageRange;
  totals: TokenUsageTotals;
  topAgents: TokenUsageRank[];
  topUsers: TokenUsageRank[];
}

export interface AgentTokenUsage {
  range: TokenUsageRange;
  agentId: string;
  sessions: TokenUsageRank[];
}

export async function adminGetTokenUsage(
  range: TokenUsageRange = "7d",
  limit = 10,
): Promise<TokenUsageReport> {
  const res = await apiFetch(`/api/usage?range=${range}&limit=${limit}`);
  return res.json();
}

/**
 * Per-agent session-level usage. Owner-gated server-side;
 * chat viewers of a public agent get a 403.
 */
export async function getAgentTokenUsage(
  agentId: string,
  range: TokenUsageRange = "7d",
  limit = 50,
): Promise<AgentTokenUsage> {
  const res = await apiFetch(
    `/api/agents/${agentId}/usage?range=${range}&limit=${limit}`,
  );
  return res.json();
}
