/**
 * api/workspace.ts — Agent workspace file listing, reveal, and URL builder.
 */
import { apiURL } from "@/lib/base-path";
import { apiFetch } from "./core";

export interface WorkspaceFile {
  id: string;
  path: string;
  logicalPath?: string;
  displayName?: string;
  scopeKind?: string;
  contentType?: string;
  size: number;
  modTime: number;
}

export type WorkspaceUsageRange = "current";

export interface WorkspaceUsageTotals {
  hotSizeBytes: number;
  fileCount: number;
  dirCount: number;
  sessionCount: number;
  scannedAt?: string;
}

export interface WorkspaceUsageRank {
  key: string;
  hotSizeBytes: number;
  fileCount: number;
  dirCount: number;
  sessionCount: number;
  scannedAt?: string;
  hardLimitBytes?: number;
  enforcementMode?: string;
  quotaState?: string;
  lastEvaluatedBytes?: number;
  quotaStatus?: string;
}

export interface WorkspaceSessionUsage {
  userId: string;
  agentId: string;
  sessionId: string;
  projectId?: string;
  scanState: string;
  hotSizeBytes: number;
  fileCount: number;
  dirCount: number;
  scannedAt: string;
  lastSeenAt: string;
  errorMessage?: string;
  updatedAt: string;
  quotaStatus: string;
}

export interface WorkspaceUsageReport {
  totals: WorkspaceUsageTotals;
  topUsers: WorkspaceUsageRank[];
  topAgents: WorkspaceUsageRank[];
  topSessions: WorkspaceSessionUsage[];
}

export async function adminGetWorkspaceUsage(
  range: WorkspaceUsageRange = "current",
  limit = 20,
): Promise<WorkspaceUsageReport> {
  const res = await apiFetch(
    `/api/admin/workspace-usage?range=${range}&limit=${limit}`,
  );
  return res.json();
}

export interface WorkspaceUserQuota {
  userId: string;
  hardLimitBytes: number;
  enforcementMode: "off" | "monitor" | "block" | string;
  state: string;
  lastEvaluatedBytes: number;
  lastEvaluatedAt?: string;
  blockedAt?: string;
  blockedReason?: string;
  updatedAt: string;
  updatedBy: string;
}

export async function adminUpdateWorkspaceUserQuota(
  userId: string,
  req: {
    hardLimitBytes: number;
    enforcementMode: string;
  },
): Promise<{ ok: boolean; quota: WorkspaceUserQuota }> {
  const res = await apiFetch(
    `/api/admin/workspace-usage/users/${encodeURIComponent(userId)}/quota`,
    {
      method: "PUT",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(req),
    },
  );
  return res.json();
}

/**
 * revealAgentWorkspace opens the workspace folder in the operator's
 * native file browser (Finder/Explorer/xdg-open).
 * Self-hosted only — hosted deployments return 403.
 */
export async function revealAgentWorkspace(
  agentId: string,
  sessionId?: string,
  projectId?: string,
): Promise<{ ok: boolean; path?: string; error?: string }> {
  const params = new URLSearchParams();
  if (sessionId) params.set("sessionId", sessionId);
  if (projectId) params.set("projectId", projectId);
  const qs = params.toString();
  try {
    const res = await apiFetch(
      `/api/agents/${encodeURIComponent(agentId)}/workspace/reveal${qs ? "?" + qs : ""}`,
      { method: "POST" },
    );
    const data = await res.json().catch(() => ({}));
    return { ok: true, path: data.path as string };
  } catch (e) {
    const err = e as Error & { status?: number };
    return { ok: false, error: err.message || `HTTP ${err.status ?? "?"}` };
  }
}

export async function listAgentFiles(
  agentId: string,
  sessionId?: string,
  projectId?: string,
): Promise<WorkspaceFile[]> {
  const params = new URLSearchParams();
  if (sessionId) params.set("sessionId", sessionId);
  if (projectId) params.set("projectId", projectId);
  const qs = params.toString();
  const res = await apiFetch(
    `/api/agents/${encodeURIComponent(agentId)}/files${qs ? "?" + qs : ""}`,
  );
  if (!res.ok) return [];
  const data = await res.json();
  return (data.files || []) as WorkspaceFile[];
}

/**
 * fileUrl builds a same-origin URL to a workspace file.
 * Deliberately carries NO bearer token — the web UI is same-origin and
 * authenticates via session cookie, so embedding a token in the URL
 * would leak it via Referer and browser history.
 */
export function fileUrl(
  agentId: string,
  fileIdOrPath: string,
  download = false,
  opts?: { sessionId?: string; projectId?: string },
): string {
  const encoded = encodeURIComponent(fileIdOrPath);
  const params = new URLSearchParams();
  if (download) params.set("download", "1");
  if (opts?.sessionId) params.set("sessionId", opts.sessionId);
  if (opts?.projectId) params.set("projectId", opts.projectId);
  const qs = params.toString();
  return apiURL(`/api/agents/${agentId}/files/${encoded}${qs ? "?" + qs : ""}`);
}

export interface UserWorkspaceUsageReport {
  rank: WorkspaceUsageRank | null;
  sessions: WorkspaceSessionUsage[];
}

export async function getUserWorkspaceUsage(
  limit = 20,
  offset = 0,
): Promise<UserWorkspaceUsageReport> {
  const res = await apiFetch(
    `/api/me/workspace-usage?limit=${limit}&offset=${offset}`,
  );
  return res.json();
}
