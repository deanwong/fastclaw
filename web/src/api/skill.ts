/**
 * api/skill.ts — Skills: global listing, per-agent listing, install,
 * upload, search, env-entry updates.
 */
import { apiFetch } from "./core";
import { apiURL } from "@/lib/base-path";

export interface SkillEnvSpec {
  name: string;
  description?: string;
  required?: boolean;
  secret?: boolean;
}

export interface SkillInfo {
  name: string;
  description: string;
  location: string;
  type: string;
  envSpec?: SkillEnvSpec[];
  /**
   * scope is set on the per-agent listing endpoint
   * (/api/agents/<id>/skills) to indicate which loader layer this skill
   * came from:
   *   - "agent":  agent-private (Layer 1), deletable from this dialog
   *   - "user":   per-user (Layer 1.3), shared across the caller's agents
   *   - "global": global (Layer 2/3), shared across all agents
   * The global /api/skills endpoint leaves it undefined.
   */
  scope?: "agent" | "user" | "global";
  effective?: boolean;
  installedScopes?: SkillInstallScope[];
  canConfigure?: boolean;
  canDelete?: boolean;
  actions?: Record<string, boolean>;
}

export interface SkillEntryCfg {
  enabled?: boolean;
  apiKey?: string;
  env?: Record<string, string>;
}

export interface SkillSearchResult {
  id: string;
  skillId: string;
  name: string;
  title?: string;
  installName?: string;
  source: string;
  registry?: "skillhub" | "internet" | string;
  channel?: string;
  installs: number;
  version?: string;
  description?: string;
  descriptionCn?: string;
  readme?: string;
  downloadCount?: number;
  latestVersion?: string;
  skillName?: string;
  skillNameCn?: string;
  displayName?: string;
  category?: string;
  secondCategory?: string;
  tags?: Record<string, string> | string[];
  owner?: string;
  ownerName?: string;
  businessOwnerId?: string;
  businessOwnerName?: string;
  author?: string;
  license?: string;
  dependencies?: unknown;
  envVars?: unknown;
  files?: unknown;
  checksum?: string;
  downloadUrl?: string;
  status?: string;
  permission?: SkillPermission;
  permissionApplicationStatus?: number;
  createdAt?: string;
  updatedAt?: string;
  lastUpdated?: string;
  publishedAt?: string;
  type?: unknown;
  versions?: unknown;
}

export interface SkillPermission {
  role?: "owner" | "user" | "viewer" | string;
  grantedAt?: string;
  grantedBy?: string;
  grantedByName?: string;
}

export type SkillInstallScope = "agent" | "user" | "global" | "pack";

export interface SkillPackInfo {
  id: string;
  title: string;
  description: string;
  skillCount: number;
  reserved: boolean;
}

export interface AgentSkillPacksResponse {
  ok: boolean;
  available: SkillPackInfo[];
  // selected lists only the EXTRA packs the agent chose. The reserved
  // "global" pack always loads and is never included here — it appears in
  // `available` with reserved=true so the UI can render it as a locked,
  // always-on row.
  selected: string[];
  error?: string;
}

export interface InstalledSkillsPermissions {
  canInstallAgent: boolean;
  canInstallUser: boolean;
  canInstallGlobal: boolean;
  canUploadAgent: boolean;
  canUploadUser: boolean;
  canUploadGlobal: boolean;
}

export interface InstalledSkillsResponse {
  skills: SkillInfo[];
  installedScopes: Record<string, SkillInstallScope[]>;
  targets: SkillInstallScope[];
  permissions: InstalledSkillsPermissions;
}

export interface InstallSkillRequest {
  name: string;
  source?: "skillhub" | "skillssh" | "skills.sh" | "clawhub" | "github" | "auto";
  skillId?: string;
  version?: string;
  repo?: string;
  scope?: SkillInstallScope;
  agent?: string; // required for agent scope; omitted for user/global
  pack?: string; // required for pack scope; the target pack id
}

export interface InstallSkillResponse {
  ok: boolean;
  source?: string;
  name?: string;
  version?: string;
  installedAt?: string;
  scope?: SkillInstallScope;
  files?: number;
  error?: string;
}

/**
 * updateSkillEntries persists skill env / apiKey patches. When agentId
 * is set the patch lands in cfg.Skills.AgentEntries[agentId] (per-agent
 * override), otherwise in cfg.Skills.Entries (global default).
 */
export async function updateSkillEntries(
  entries: Record<string, SkillEntryCfg>,
  agentId?: string,
) {
  const body = agentId
    ? { skills: { agentEntries: { [agentId]: entries } } }
    : { skills: { entries } };
  const res = await apiFetch("/api/config", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(body),
  });
  return res.json();
}

export async function getSkills(): Promise<SkillInfo[]> {
  const res = await apiFetch("/api/skills");
  return res.json();
}

export async function getUserSkills(): Promise<SkillInfo[]> {
  const res = await apiFetch("/api/skills/user");
  return res.json();
}

export async function deleteSkill(name: string) {
  const res = await apiFetch(`/api/skills/${name}`, { method: "DELETE" });
  return res.json();
}

export async function deleteUserSkill(name: string) {
  const res = await apiFetch(`/api/skills/user/${encodeURIComponent(name)}`, {
    method: "DELETE",
  });
  return res.json();
}

export async function getAgentSkills(agentId: string): Promise<SkillInfo[]> {
  const res = await apiFetch(
    `/api/agents/${encodeURIComponent(agentId)}/skills`,
  );
  return res.json();
}

export async function getInstalledSkills(): Promise<InstalledSkillsResponse> {
  const res = await apiFetch("/api/skills/installed");
  return res.json();
}

export async function getAgentInstalledSkills(
  agentId: string,
): Promise<InstalledSkillsResponse> {
  const res = await apiFetch(
    `/api/agents/${encodeURIComponent(agentId)}/skills/installed`,
  );
  return res.json();
}

export async function deleteAgentSkill(agentId: string, name: string) {
  const res = await apiFetch(
    `/api/agents/${encodeURIComponent(agentId)}/skills/${encodeURIComponent(name)}`,
    { method: "DELETE" },
  );
  return res.json();
}

export function installedSkillDownloadUrl(
  skill: Pick<SkillInfo, "name" | "scope">,
  agentId?: string,
): string {
  const name = encodeURIComponent(skill.name);
  const params = new URLSearchParams();
  if (typeof window !== "undefined") {
    const actAs = new URLSearchParams(window.location.search).get("actAs");
    if (actAs) params.set("actAs", actAs);
  }
  if (skill.scope === "agent" && agentId) {
    const qs = params.toString();
    return apiURL(`/api/agents/${encodeURIComponent(agentId)}/skills/${name}/download${qs ? `?${qs}` : ""}`);
  }
  const scope = encodeURIComponent(skill.scope || "global");
  if (skill.scope === "agent" && agentId) params.set("agent", agentId);
  const qs = params.toString();
  return apiURL(`/api/skills/download/${scope}/${name}${qs ? `?${qs}` : ""}`);
}

export async function searchSkills(
  query: string,
): Promise<SkillSearchResult[]> {
  const res = await apiFetch(
    `/api/skills/search?source=auto&q=${encodeURIComponent(query.trim())}`,
  );
  if (!res.ok) return [];
  const data = await res.json();
  return (data.results || []) as SkillSearchResult[];
}

export async function getSkillPermissionApplyUrl(skill: {
  skillId?: string;
  name?: string;
}): Promise<string> {
  const params = new URLSearchParams();
  if (skill.skillId) params.set("skillId", skill.skillId);
  if (skill.name) params.set("name", skill.name);
  const res = await apiFetch(`/api/skills/permission/apply?${params.toString()}`);
  const data = await res.json();
  return String(data.url || "");
}

export async function getSkillDetail(
  skill: Partial<SkillSearchResult> & { repo?: string },
): Promise<SkillSearchResult> {
  const params = new URLSearchParams();
  if (skill.source) params.set("source", skill.source);
  if (skill.id) params.set("id", skill.id);
  if (skill.skillId) params.set("skillId", skill.skillId);
  if (skill.name) params.set("name", skill.name);
  if (skill.version) params.set("version", skill.version);
  if (skill.repo) params.set("repo", skill.repo);
  const res = await apiFetch(`/api/skills/detail?${params.toString()}`);
  const data = await res.json();
  return (data.skill || data) as SkillSearchResult;
}

export async function installSkill(
  req: InstallSkillRequest,
): Promise<InstallSkillResponse> {
  const res = await apiFetch("/api/skills/install", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(req),
  });
  return res.json();
}

/**
 * uploadSkill installs a skill from a user-supplied .zip file.
 * `name` overrides the inferred folder name; leave undefined to let
 * the server pick from the zip's top-level dir name.
 */
export async function uploadSkill(
  file: File,
  agentId?: string,
  name?: string,
  scope?: SkillInstallScope,
  pack?: string,
): Promise<InstallSkillResponse> {
  const fd = new FormData();
  fd.append("file", file, file.name);
  if (name) fd.append("name", name);
  const params = new URLSearchParams();
  if (agentId) params.set("agent", agentId);
  if (scope) params.set("scope", scope);
  if (pack) params.set("pack", pack);
  const qs = params.toString() ? `?${params.toString()}` : "";
  const res = await apiFetch(`/api/skills/upload${qs}`, {
    method: "POST",
    body: fd,
  });
  return res.json();
}

// ── Skill Packs ─────────────────────────────────────────────────────────
// Packs are named, agent-selectable, agent-read-only skill collections.
// The reserved "global" pack is the default set every agent loads unless
// its selection says otherwise. Pack creation/curation is admin-only;
// agent owners only select packs (see getAgentSkillPacks/setAgentSkillPacks).

export async function getSkillPacks(): Promise<SkillPackInfo[]> {
  const res = await apiFetch("/api/skillpacks");
  const data = await res.json();
  return (data.packs || []) as SkillPackInfo[];
}

export async function createSkillPack(
  id: string,
  title: string,
  description: string,
): Promise<{ ok: boolean; id?: string; error?: string }> {
  const res = await apiFetch("/api/skillpacks", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ id, title, description }),
  });
  return res.json();
}

export async function updateSkillPack(
  id: string,
  title: string,
  description: string,
): Promise<{ ok: boolean; id?: string; error?: string }> {
  const res = await apiFetch(`/api/skillpacks/${encodeURIComponent(id)}`, {
    method: "PUT",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ title, description }),
  });
  return res.json();
}

export async function deleteSkillPack(
  id: string,
): Promise<{ ok: boolean; error?: string }> {
  const res = await apiFetch(`/api/skillpacks/${encodeURIComponent(id)}`, {
    method: "DELETE",
  });
  return res.json();
}

export async function getSkillPackSkills(id: string): Promise<SkillInfo[]> {
  const res = await apiFetch(
    `/api/skillpacks/${encodeURIComponent(id)}/skills`,
  );
  const data = await res.json();
  return (data.skills || []) as SkillInfo[];
}

export async function deleteSkillPackSkill(id: string, name: string) {
  const res = await apiFetch(
    `/api/skillpacks/${encodeURIComponent(id)}/skills/${encodeURIComponent(name)}`,
    { method: "DELETE" },
  );
  return res.json();
}

export function skillPackSkillDownloadUrl(id: string, name: string): string {
  const params = new URLSearchParams();
  if (typeof window !== "undefined") {
    const actAs = new URLSearchParams(window.location.search).get("actAs");
    if (actAs) params.set("actAs", actAs);
  }
  const qs = params.toString();
  return apiURL(
    `/api/skillpacks/${encodeURIComponent(id)}/skills/${encodeURIComponent(name)}/download${qs ? `?${qs}` : ""}`,
  );
}

export async function getAgentSkillPacks(
  agentId: string,
): Promise<AgentSkillPacksResponse> {
  const res = await apiFetch(
    `/api/agents/${encodeURIComponent(agentId)}/skillpacks`,
  );
  return res.json();
}

export async function setAgentSkillPacks(
  agentId: string,
  packs: string[],
): Promise<{ ok: boolean; selected?: string[]; error?: string }> {
  const res = await apiFetch(
    `/api/agents/${encodeURIComponent(agentId)}/skillpacks`,
    {
      method: "PUT",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ packs }),
    },
  );
  return res.json();
}

export interface SkillPackAgentRef {
  id: string;
  name: string;
  userId: string;
}

// getSkillPackAgents returns the agents that currently select a pack
// (admin-only). Used to gauge delete impact before removing a pack.
export async function getSkillPackAgents(
  id: string,
): Promise<SkillPackAgentRef[]> {
  const res = await apiFetch(
    `/api/skillpacks/${encodeURIComponent(id)}/agents`,
  );
  const data = await res.json();
  return (data.agents || []) as SkillPackAgentRef[];
}
