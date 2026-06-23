/**
 * api/plugin.ts — Plugins, tools config, global cron jobs,
 * and per-agent cron job management.
 */
import { apiFetch } from "./core";

export interface PluginInfo {
  id: string;
  type: string;
  version: string;
  status: string;
  enabled: boolean;
  config?: Record<string, unknown>;
}

export interface CronJobInfo {
  id: string;
  name: string;
  type: string;
  schedule: string;
  agentId: string;
  channel: string;
  chatId: string;
  message: string;
  enabled: boolean;
  lastRun?: string;
  nextRun?: string;
}

export interface AgentCronJob {
  id: string;
  agentId: string;
  name: string;
  type: string;
  schedule: string;
  message: string;
  channel: string;
  chatId: string;
  accountId?: string;
  timezone: string;
  enabled: boolean;
  lastRun?: string;
  nextRun?: string;
  createdAt: string;
}

export interface ToolProviderCatalog {
  name: string;
  label: string;
  needsKey: boolean;
  needsUrl: boolean;
  models: string[];
}

export interface ToolCategoryCatalog {
  name: string;
  label: string;
  providers: ToolProviderCatalog[];
}

export interface ToolProviderSettings {
  apiKey?: string;
  endpoint?: string;
  options?: Record<string, string>;
}

export interface ToolCategorySettings {
  primary?: string;
  fallbacks?: string[];
  autoFallback?: boolean;
}

export interface ToolsConfig {
  categories: ToolCategoryCatalog[];
  toolProviders: Record<string, ToolProviderSettings>;
  tools: Record<string, ToolCategorySettings>;
}

// ── Plugin functions ──────────────────────────────────────────────────────

export async function getPlugins(): Promise<PluginInfo[]> {
  const res = await apiFetch("/api/plugins");
  return res.json();
}

export async function updatePlugin(id: string, data: Partial<PluginInfo>) {
  const res = await apiFetch(`/api/plugins/${id}`, {
    method: "PUT",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(data),
  });
  return res.json();
}

// ── Global cron jobs ──────────────────────────────────────────────────────

export async function getCronJobs(): Promise<CronJobInfo[]> {
  const res = await apiFetch("/api/cron");
  return res.json();
}

export async function createCronJob(job: Partial<CronJobInfo>) {
  const res = await apiFetch("/api/cron", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(job),
  });
  return res.json();
}

export async function updateCronJob(id: string, job: Partial<CronJobInfo>) {
  const res = await apiFetch(`/api/cron/${id}`, {
    method: "PUT",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(job),
  });
  return res.json();
}

export async function deleteCronJob(id: string) {
  const res = await apiFetch(`/api/cron/${id}`, { method: "DELETE" });
  return res.json();
}

// ── Per-agent cron jobs ───────────────────────────────────────────────────

export async function listAgentCronJobs(
  agentId: string,
): Promise<AgentCronJob[]> {
  const res = await apiFetch(`/api/agents/${agentId}/cron`);
  if (!res.ok) return [];
  const data = await res.json();
  return data.jobs || [];
}

export async function deleteAgentCronJob(
  agentId: string,
  jobId: string,
): Promise<{ ok: boolean; error?: string }> {
  const res = await apiFetch(
    `/api/agents/${agentId}/cron/${encodeURIComponent(jobId)}`,
    { method: "DELETE" },
  );
  return res.json();
}

export async function toggleAgentCronJob(
  agentId: string,
  jobId: string,
  enabled: boolean,
): Promise<{ ok: boolean; job?: AgentCronJob; error?: string }> {
  const res = await apiFetch(
    `/api/agents/${agentId}/cron/${encodeURIComponent(jobId)}`,
    {
      method: "PUT",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ enabled }),
    },
  );
  return res.json();
}

// ── Tools configuration ───────────────────────────────────────────────────

export async function getTools(): Promise<ToolsConfig> {
  const res = await apiFetch("/api/tools");
  return res.json();
}

export async function saveTools(payload: {
  toolProviders: Record<string, ToolProviderSettings>;
  tools: Record<string, ToolCategorySettings>;
}): Promise<{ ok: boolean; error?: string }> {
  const res = await apiFetch("/api/tools", {
    method: "PUT",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(payload),
  });
  return res.json();
}

export async function createAgentCronJob(
  agentId: string,
  job: Partial<AgentCronJob>
): Promise<{ ok: boolean; job?: AgentCronJob; error?: string }> {
  const res = await apiFetch(`/api/agents/${agentId}/cron`, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(job),
  });
  return res.json();
}
