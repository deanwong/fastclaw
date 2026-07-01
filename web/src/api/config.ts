/**
 * api/config.ts — System configuration, status, providers, and scoped
 * channels. Depends on skill.ts for SkillEntryCfg (used in ConfigResponse).
 */
import type { SkillEntryCfg } from "./skill";
import { apiFetch } from "./core";

// ── Status & lightweight types referenced by StatusResponse ──────────────

export interface AgentInfo {
  id: string;
  name?: string;
  model: string;
  workspace: string;
}

export interface ChannelInfo {
  type: string;
  botUsername: string;
  enabled?: boolean;
  status?: string;
}

export interface ProviderInfo {
  name: string;
  model: string;
  apiBase: string;
  apiKey: string;
}

export interface StatusResponse {
  configured: boolean;
  registrationOpen?: boolean;
  running: boolean;
  port: number;
  mode?: string;
  version?: string;
  uptime: string;
  agents: AgentInfo[];
  channels: ChannelInfo[];
  provider: ProviderInfo;
  cronJobs?: number;
  plugins?: number;
  userId?: string;
  isAdmin?: boolean;
  users?: number;
}

// ── Model / Provider types ────────────────────────────────────────────────

export interface ModelCost {
  input: number;
  output: number;
  cacheRead: number;
  cacheWrite: number;
}

export interface ModelEntry {
  id: string;
  name: string;
  reasoning: boolean;
  input: string[];
  cost: ModelCost;
  contextWindow: number;
  maxTokens: number;
}

export interface ProviderData {
  apiKey: string;
  apiBase: string;
  apiType?: string;
  authType?: string;
  models?: ModelEntry[];
}

export interface ConfigResponse {
  providers: Record<string, ProviderData>;
  agents: {
    defaults: {
      model: string;
      maxTokens: number;
      temperature: number;
      maxToolIterations: number;
    };
  };
  channels: Record<string, { enabled: boolean; botToken?: string }>;
  storage: { type: string; dsn?: string };
  sandbox?: {
    enabled: boolean;
    backend?: string;
    image?: string;
    dockerImage?: string;
    e2bTemplate?: string;
    boxliteSnapshot?: string;
    e2bKey?: string;
    boxliteUrl?: string;
    boxliteClientId?: string;
    boxliteKey?: string;
    boxlitePrefix?: string;
  };
  wechat?: {
    splitReplies?: boolean;
  };
  hooks: { enabled: boolean; token?: string; path?: string; port?: number };
  cronJobs?: Array<Record<string, unknown>>;
  skills?: {
    entries?: Record<string, SkillEntryCfg>;
    agentEntries?: Record<string, Record<string, SkillEntryCfg>>;
  };
  meta?: {
    systemDefaultModel?: string;
    maasProvider?: {
      key?: string;
      label?: string;
      apiBase?: string;
      apiType?: string;
      authType?: string;
    };
    providerVendors?: Array<{ id: string; displayName: string }>;
  };
}

// ── Scoped providers / channels ───────────────────────────────────────────

export type ScopeName = "system" | "user" | "agent";

export interface ProviderRow {
  id: string;
  scope: ScopeName;
  scopeId: string;
  name: string;
  profileId?: string;
  vendorId: string;
  vendorDisplayName?: string;
  displayName: string;
  apiBase?: string;
  apiKey?: string;
  apiType?: string;
  authType?: string;
  models?: ModelEntry[];
  updatedAt?: string;
}

export interface ChannelRow {
  id: string;
  scope: ScopeName;
  scopeId: string;
  type: string;
  enabled: boolean;
  botToken?: string;
  appToken?: string;
  credentialKey?: string;
  updatedAt?: string;
}

// ── Functions ─────────────────────────────────────────────────────────────

export async function getStatus(): Promise<StatusResponse> {
  const res = await apiFetch("/api/status");
  return res.json();
}

export async function testProvider(config: {
  name?: string;
  vendorId?: string;
  apiBase: string;
  apiKey: string;
  model: string;
  apiType?: string;
  authType?: string;
}) {
  const res = await apiFetch("/api/test-provider", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(config),
  });
  return res.json();
}

export async function saveConfig(config: Record<string, unknown>) {
  const res = await apiFetch("/api/config", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(config),
  });
  return res.json();
}

export async function getConfig(): Promise<ConfigResponse> {
  const res = await apiFetch("/api/config");
  return res.json();
}

export async function updateConfig(config: Record<string, unknown>) {
  const res = await apiFetch("/api/config", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(config),
  });
  return res.json();
}

export async function listProviders(scope?: ScopeName, scopeId?: string) {
  const params = new URLSearchParams();
  if (scope) params.set("scope", scope);
  if (scopeId) params.set("scopeId", scopeId);
  params.set("_t", String(Date.now())); // Bypass browser cache
  const qs = params.toString();
  const res = await apiFetch("/api/providers" + (qs ? `?${qs}` : ""), {
    cache: "no-store",
    headers: {
      "Cache-Control": "no-cache"
    }
  });
  return res.json();
}

export async function createProvider(req: {
  scope: ScopeName;
  scopeId: string;
  name?: string;
  profileId?: string;
  vendorId: string;
  displayName?: string;
  apiBase?: string;
  apiKey?: string;
  apiType?: string;
  authType?: string;
  models?: ModelEntry[];
}) {
  const res = await apiFetch("/api/providers", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(req),
  });
  return res.json();
}

export async function updateProvider(id: string, req: Partial<ProviderRow>) {
  const res = await apiFetch(`/api/providers/${id}`, {
    method: "PUT",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(req),
  });
  return res.json();
}

export async function deleteProvider(id: string) {
  const res = await apiFetch(`/api/providers/${id}`, { method: "DELETE" });
  return res.json();
}

/**
 * testStoredProvider hits the saved provider row server-side using its
 * own apiKey, so the Edit dialog can verify a model id without forcing
 * the user to re-paste the secret.
 */
export async function testStoredProvider(
  providerId: string,
  model: string,
  overrides?: { apiBase?: string; apiType?: string; authType?: string },
): Promise<{ ok: boolean; error?: string }> {
  const res = await apiFetch(`/api/providers/${providerId}/test`, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ model, ...(overrides ?? {}) }),
  });
  return res.json();
}

export async function listScopedChannels(
  scope?: ScopeName,
  scopeId?: string,
) {
  const params = new URLSearchParams();
  if (scope) params.set("scope", scope);
  if (scopeId) params.set("scopeId", scopeId);
  const qs = params.toString();
  const res = await apiFetch("/api/scoped-channels" + (qs ? `?${qs}` : ""));
  return res.json();
}

export async function createScopedChannel(req: {
  scope: ScopeName;
  scopeId: string;
  type: string;
  enabled: boolean;
  botToken?: string;
  appToken?: string;
  credentialKey?: string;
}) {
  const res = await apiFetch("/api/scoped-channels", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(req),
  });
  return res.json();
}

export async function updateScopedChannel(
  id: string,
  req: Partial<ChannelRow>,
) {
  const res = await apiFetch(`/api/scoped-channels/${id}`, {
    method: "PUT",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(req),
  });
  return res.json();
}

export async function deleteScopedChannel(id: string) {
  const res = await apiFetch(`/api/scoped-channels/${id}`, {
    method: "DELETE",
  });
  return res.json();
}
