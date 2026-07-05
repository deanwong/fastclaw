/**
 * api/user.ts — User management, API keys, groups, and admin operations.
 */
import { apiFetch } from "./core";

// ── User management (admin) ───────────────────────────────────────────────

export interface AdminListUsersParams {
  limit?: number;
  offset?: number;
  includeAppUsers?: boolean;
}

export async function adminListUsers(params?: AdminListUsersParams) {
  const qs = new URLSearchParams();
  if (params?.limit !== undefined) qs.set("limit", String(params.limit));
  if (params?.offset !== undefined) qs.set("offset", String(params.offset));
  if (params?.includeAppUsers) qs.set("includeAppUsers", "1");
  const suffix = qs.toString();
  const res = await apiFetch(`/api/users${suffix ? `?${suffix}` : ""}`);
  return res.json();
}

export async function adminListAgents() {
  const res = await apiFetch("/api/agents?all=true");
  return res.json();
}

export async function adminCreateUser(req: {
  username: string;
  email: string;
  password: string;
  displayName?: string;
  role?: string;
  agentQuota?: number | null;
}) {
  const res = await apiFetch("/api/users", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(req),
  });
  return res.json();
}

export async function adminUpdateUser(
  id: string,
  req: {
    displayName?: string;
    role?: string;
    status?: string;
    agentQuota?: number | null;
  },
) {
  const res = await apiFetch(`/api/users/${id}`, {
    method: "PUT",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(req),
  });
  return res.json();
}

export async function adminDeleteUser(id: string) {
  const res = await apiFetch(`/api/users/${id}`, { method: "DELETE" });
  return res.json();
}

export async function adminResetPassword(id: string, password: string) {
  const res = await apiFetch(`/api/users/${id}/password`, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ password }),
  });
  return res.json();
}

// ── Per-user API keys ─────────────────────────────────────────────────────

export type ApikeyType = "admin" | "user" | "agent";

export async function listApikeys() {
  const res = await apiFetch("/api/apikeys");
  return res.json();
}

export async function createApikey(req: {
  name: string;
  type: ApikeyType;
  agentIds?: string[];
}) {
  const res = await apiFetch("/api/apikeys", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(req),
  });
  return res.json();
}

export async function deleteApikey(id: string) {
  const res = await apiFetch(`/api/apikeys/${id}`, { method: "DELETE" });
  return res.json();
}

export async function rotateApikey(id: string) {
  const res = await apiFetch(`/api/apikeys/${id}/rotate`, { method: "POST" });
  return res.json();
}

export async function setApikeyAgents(id: string, agentIds: string[]) {
  const res = await apiFetch(`/api/apikeys/${id}/agents`, {
    method: "PUT",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ agentIds }),
  });
  return res.json();
}

// ── Admin API keys (/v1/admin/apikeys) ───────────────────────────────────

/**
 * APIKey is one entry returned by GET /v1/admin/apikeys.
 * The `key` field is masked by the server for list responses.
 */
export interface APIKey {
  id: string;
  name: string;
  key: string; // masked in list responses (e.g. "fc_abcd****wxyz")
  createdAt: string;
}

async function readError(res: Response, fallback: string): Promise<string> {
  try {
    const body = await res.json();
    if (body && typeof body.error === "string") return body.error;
  } catch {
    // ignore
  }
  return `${fallback} (HTTP ${res.status})`;
}

export async function listAPIKeys(): Promise<APIKey[]> {
  const res = await apiFetch("/v1/admin/apikeys");
  if (!res.ok) return [];
  const data = await res.json();
  return data.apikeys || [];
}

export async function createAPIKey(
  id: string,
  name: string,
): Promise<{ apikey: APIKey; key: string }> {
  const res = await apiFetch("/v1/admin/apikeys", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ id, name }),
  });
  if (!res.ok) throw new Error(await readError(res, "create API key failed"));
  const data = await res.json();
  if (!data.apikey || !data.key)
    throw new Error("malformed response from server");
  return data;
}

export async function deleteAPIKey(id: string): Promise<void> {
  const res = await apiFetch(`/v1/admin/apikeys/${id}`, { method: "DELETE" });
  if (!res.ok) throw new Error(await readError(res, "delete API key failed"));
}

export async function rotateAPIKey(id: string): Promise<string> {
  const res = await apiFetch(`/v1/admin/apikeys/${id}/rotate`, {
    method: "POST",
  });
  if (!res.ok) throw new Error(await readError(res, "rotate API key failed"));
  const data = await res.json();
  if (!data.key) throw new Error("malformed response from server");
  return data.key;
}

// ── Agent ↔ apikey bindings ───────────────────────────────────────────────

/** Map of agent id → apikey id. Empty value means agent is admin-only. */
export type AgentBindings = Record<string, string>;

export async function listAgentBindings(): Promise<AgentBindings> {
  const res = await apiFetch("/api/agent-bindings");
  if (!res.ok) return {};
  const data = await res.json();
  return data.bindings || {};
}

/** Pass apiKeyId="" to unbind (agent returns to admin-only access). */
export async function bindAgent(
  agentId: string,
  apiKeyId: string,
): Promise<{ ok: boolean; error?: string }> {
  const res = await apiFetch(`/api/agents/${agentId}/binding`, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ apiKeyId }),
  });
  return res.json();
}

// ── Groups & user search ──────────────────────────────────────────────────

export interface GroupDetail {
  id: string;
  scope: "user" | "system";
  userId: string;
  name: string;
  members: string[];
  memberUsers: UserSummary[];
  memberCount: number;
  createdAt: string;
  updatedAt: string;
}

export interface GroupSummary {
  id: string;
  scope: "user" | "system";
  userId: string;
  name: string;
  memberCount: number;
  createdAt: string;
  updatedAt: string;
}

export interface GroupOption {
  id: string;
  scope: "user" | "system";
  name: string;
  memberCount: number;
}

export interface GroupListPage {
  groups: GroupSummary[];
  total: number;
  limit: number;
  offset: number;
  hasMore: boolean;
}

export interface UserSummary {
  id: string;
  username: string;
  email: string;
  displayName?: string;
}

export async function listGroupsPage(params?: {
  scope?: "all" | "user" | "system";
  q?: string;
  limit?: number;
  offset?: number;
}): Promise<GroupListPage> {
  const qs = new URLSearchParams();
  if (params?.scope) qs.set("scope", params.scope);
  if (params?.q) qs.set("q", params.q);
  if (params?.limit !== undefined) qs.set("limit", String(params.limit));
  if (params?.offset !== undefined) qs.set("offset", String(params.offset));
  const suffix = qs.toString();
  const res = await apiFetch(`/api/groups${suffix ? `?${suffix}` : ""}`);
  if (!res.ok) {
    return { groups: [], total: 0, limit: params?.limit ?? 20, offset: params?.offset ?? 0, hasMore: false };
  }
  const data = await res.json();
  return {
    groups: Array.isArray(data?.groups) ? (data.groups as GroupSummary[]) : [],
    total: typeof data?.total === "number" ? data.total : 0,
    limit: typeof data?.limit === "number" ? data.limit : (params?.limit ?? 20),
    offset: typeof data?.offset === "number" ? data.offset : (params?.offset ?? 0),
    hasMore: !!data?.hasMore,
  };
}

export async function searchGroupOptions(params?: {
  scope?: "all" | "user" | "system";
  q?: string;
  limit?: number;
}): Promise<GroupOption[]> {
  const qs = new URLSearchParams();
  if (params?.scope) qs.set("scope", params.scope);
  if (params?.q) qs.set("q", params.q);
  if (params?.limit !== undefined) qs.set("limit", String(params.limit));
  const suffix = qs.toString();
  const res = await apiFetch(`/api/groups/options${suffix ? `?${suffix}` : ""}`);
  if (!res.ok) return [];
  const data = await res.json();
  return Array.isArray(data?.groups) ? (data.groups as GroupOption[]) : [];
}

export async function getGroupDetail(id: string): Promise<GroupDetail | null> {
  const res = await apiFetch(`/api/groups/${encodeURIComponent(id)}`);
  if (!res.ok) return null;
  const data = await res.json();
  return (data?.group as GroupDetail) || null;
}

export async function createGroup(req: {
  scope?: "user" | "system";
  name: string;
  members?: string[];
}) {
  const res = await apiFetch("/api/groups", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(req),
  });
  return res.json();
}

export async function updateGroup(
  id: string,
  req: { name?: string; members?: string[] },
) {
  const res = await apiFetch(`/api/groups/${encodeURIComponent(id)}`, {
    method: "PUT",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(req),
  });
  return res.json();
}

export async function deleteGroup(id: string) {
  const res = await apiFetch(`/api/groups/${encodeURIComponent(id)}`, {
    method: "DELETE",
  });
  return res.json();
}

export async function searchUsers(q: string): Promise<UserSummary[]> {
  const res = await apiFetch(
    `/api/users/search?q=${encodeURIComponent(q)}`,
  );
  if (!res.ok) return [];
  const data = await res.json();
  return (data?.users as UserSummary[]) || [];
}
