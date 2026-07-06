import type { AgentACLItem, AgentDetail } from "./agent";
import { apiFetch } from "./core";

type Visibility = "private" | "restricted" | "public";

export interface PlatformAssistantState {
  agent: AgentDetail | null;
  initialized: boolean;
}

export interface PlatformAssistantEnsureResponse {
  agent: AgentDetail;
  created: boolean;
}

export interface PlatformAssistantPatchPayload {
  name?: string;
  description?: string;
  visibility?: Visibility;
  acl?: Array<{
    principalType: "user" | "group";
    principalId: string;
    permission?: "chat";
  }>;
}

export interface PlatformAssistantPatchResponse {
  agent: AgentDetail;
  acl: AgentACLItem[];
}

export async function getPlatformAssistant(): Promise<PlatformAssistantState> {
  const res = await apiFetch("/api/admin/agents/platform-assistant");
  const data = await res.json().catch(() => ({}));
  if (!res.ok) {
    throw new Error(data?.error || `getPlatformAssistant failed: ${res.status}`);
  }
  return {
    agent: (data?.agent as AgentDetail) || null,
    initialized: !!data?.initialized,
  };
}

export async function ensurePlatformAssistant(
  visibility: Visibility = "private",
): Promise<PlatformAssistantEnsureResponse> {
  const res = await apiFetch("/api/admin/agents/platform-assistant/ensure", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ visibility }),
  });
  const data = await res.json().catch(() => ({}));
  if (!res.ok) {
    throw new Error(data?.error || `ensurePlatformAssistant failed: ${res.status}`);
  }
  return data as PlatformAssistantEnsureResponse;
}

export async function patchPlatformAssistant(
  payload: PlatformAssistantPatchPayload,
): Promise<PlatformAssistantPatchResponse> {
  const res = await apiFetch("/api/admin/agents/platform-assistant", {
    method: "PATCH",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(payload),
  });
  const data = await res.json().catch(() => ({}));
  if (!res.ok) {
    throw new Error(data?.error || `patchPlatformAssistant failed: ${res.status}`);
  }
  return data as PlatformAssistantPatchResponse;
}
