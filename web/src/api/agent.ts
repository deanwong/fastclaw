/**
 * api/agent.ts — Agent CRUD, ACL, registered tools, hooks, and config.
 * Imports ProviderData from config.ts (no circular dependency).
 */
import type { ProviderData } from "./config";
import { apiFetch } from "./core";

export interface AgentDetail {
  id: string;
  name?: string;
  description?: string;
  avatarUrl?: string;
  userId?: string;
  ownerUsername?: string;
  ownerEmail?: string;
  ownerDisplayName?: string;
  role?: "owner" | "viewer";
  isPublic?: boolean;
  visibility?: "private" | "restricted" | "public";
  shareModelConfig?: boolean;
  model: string;
  workspace?: string;
  maxTokens?: number;
  temperature?: number;
  maxToolIterations?: number;
  thinking?: string;
  promptMode?: string;
  splitReplies?: boolean | null;
  autoPersist?: boolean | null;
  plugins?: Record<string, boolean> | null;
  soul?: string;
  skills?: string[];
  tools?: string[];
}

export interface AgentRegisteredTool {
  name: string;
  description: string;
  source: "builtin" | "mcp" | "plugin" | string;
}

export interface AgentSkillsConfig {
  disabled?: string[];
  alwaysLoad?: string[];
}

export interface AgentUpdatePayload {
  name?: string;
  description?: string;
  model?: string;
  soul?: string;
  skills?: AgentSkillsConfig;
  providers?: Record<string, ProviderData>;
  isPublic?: boolean;
  visibility?: "private" | "restricted" | "public";
  shareModelConfig?: boolean;
  promptMode?: "" | "agent" | "chatbot" | "customize";
  splitReplies?: boolean;
  splitRepliesReset?: boolean;
  autoPersist?: boolean;
  autoPersistReset?: boolean;
  plugins?: Record<string, boolean>;
  pluginsReset?: boolean;
  mcpServers?: Record<string, MCPServerConfig>;
  mcpServersReset?: boolean;
}

export interface MCPServerConfig {
  type: "http";
  url: string;
  headers?: Record<string, string>;
}

export interface AgentFileConfig {
  model?: string;
  maxTokens?: number;
  temperature?: number;
  maxToolIterations?: number;
  workspace?: string;
  skills?: AgentSkillsConfig;
  providers?: Record<string, ProviderData>;
  mcpServers?: Record<string, MCPServerConfig>;
}

export interface AgentACLItem {
  agentId: string;
  principalType: "user" | "group";
  principalId: string;
  permission: "chat" | string;
  createdByUserId?: string;
  createdAt?: string;
}

export interface HookPlugin {
  id: string;
  name?: string;
  description?: string;
  version?: string;
}

export interface SharedAgentsPage {
  agents: AgentDetail[];
  offset: number;
  limit: number;
  hasMore: boolean;
}

// ── Functions ─────────────────────────────────────────────────────────────

export async function getAgents(): Promise<AgentDetail[]> {
  const res = await apiFetch("/api/agents");
  if (!res.ok) throw new Error(`getAgents failed: ${res.status}`);
  const data = await res.json();
  if (Array.isArray(data?.agents)) return data.agents as AgentDetail[];
  return Array.isArray(data) ? (data as AgentDetail[]) : [];
}

async function getSharedAgentsPage(path: string, offset = 0, limit = 20): Promise<SharedAgentsPage> {
  const qs = new URLSearchParams();
  qs.set("offset", String(offset));
  qs.set("limit", String(limit));
  const res = await apiFetch(`${path}?${qs.toString()}`);
  if (!res.ok) {
    return { agents: [], offset, limit, hasMore: false };
  }
  const data = await res.json();
  return {
    agents: Array.isArray(data?.agents) ? (data.agents as AgentDetail[]) : [],
    offset: typeof data?.offset === "number" ? data.offset : offset,
    limit: typeof data?.limit === "number" ? data.limit : limit,
    hasMore: !!data?.hasMore,
  };
}

export async function getPublicSharedAgents(offset = 0, limit = 20): Promise<SharedAgentsPage> {
  return getSharedAgentsPage("/api/agents/shared/public", offset, limit);
}

export async function getRestrictedSharedAgents(offset = 0, limit = 20): Promise<SharedAgentsPage> {
  return getSharedAgentsPage("/api/agents/shared/restricted", offset, limit);
}

/**
 * Single-agent detail. Falls back through the same permission rules as
 * the rest of /api/agents/{id} — owner or super_admin can fetch.
 */
export async function getAgent(id: string): Promise<AgentDetail | null> {
  const res = await apiFetch(`/api/agents/${encodeURIComponent(id)}`);
  if (!res.ok) return null;
  const data = await res.json();
  return (data?.agent as AgentDetail) || null;
}

/**
 * getAgentStatus surfaces the raw HTTP status alongside the agent so
 * callers can branch on 403 vs 404 vs success.
 */
export async function getAgentStatus(
  id: string,
): Promise<{ status: number; agent: AgentDetail | null }> {
  const res = await apiFetch(`/api/agents/${encodeURIComponent(id)}`);
  if (!res.ok) return { status: res.status, agent: null };
  const data = await res.json();
  return { status: res.status, agent: (data?.agent as AgentDetail) || null };
}

export async function listAgentRegisteredTools(
  id: string,
): Promise<AgentRegisteredTool[] | null> {
  const res = await apiFetch(
    `/api/agents/${encodeURIComponent(id)}/tools/registered`,
  );
  if (!res.ok) return null;
  const data = await res.json();
  return (data?.tools as AgentRegisteredTool[]) || [];
}

export async function createAgent(agent: Partial<AgentDetail>) {
  const res = await apiFetch("/api/agents", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(agent),
  });
  return res.json();
}

export async function updateAgent(id: string, agent: AgentUpdatePayload) {
  const res = await apiFetch(`/api/agents/${id}`, {
    method: "PUT",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(agent),
  });
  return res.json();
}

export async function deleteAgent(id: string) {
  const res = await apiFetch(`/api/agents/${id}`, { method: "DELETE" });
  return res.json();
}

export async function getAgentConfig(id: string): Promise<AgentFileConfig> {
  const res = await apiFetch(`/api/agents/${id}/config`);
  return res.json();
}

export async function getAgentACL(agentId: string): Promise<{
  acl: AgentACLItem[];
  visibility?: "private" | "restricted" | "public";
}> {
  const [agentRes, aclRes] = await Promise.all([
    apiFetch(`/api/agents/${encodeURIComponent(agentId)}`),
    apiFetch(`/api/agents/${encodeURIComponent(agentId)}/acl`),
  ]);
  let visibility: "private" | "restricted" | "public" | undefined;
  if (agentRes.ok) {
    const agentData = await agentRes.json();
    visibility = agentData?.agent?.visibility as
      | "private"
      | "restricted"
      | "public"
      | undefined;
  }
  if (!aclRes.ok) return { acl: [], visibility };
  const aclData = await aclRes.json();
  return {
    acl: (aclData?.acl as AgentACLItem[]) || [],
    visibility,
  };
}

export async function updateAgentACL(
  agentId: string,
  req: {
    visibility?: "private" | "restricted" | "public";
    entries: Array<{
      principalType: "user" | "group";
      principalId: string;
      permission?: "chat";
    }>;
  },
) {
  const res = await apiFetch(
    `/api/agents/${encodeURIComponent(agentId)}/acl`,
    {
      method: "PUT",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(req),
    },
  );
  return res.json();
}

export async function listHookPlugins(): Promise<HookPlugin[]> {
  try {
    const res = await apiFetch("/api/plugins/hook");
    if (!res.ok) return [];
    return (await res.json()) as HookPlugin[];
  } catch {
    return [];
  }
}
