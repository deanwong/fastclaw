/**
 * api/chat.ts — Chat sessions, history, projects, send/steer, uploads,
 * and admin chat listing. Also re-exports the SSE streaming client.
 */
import { apiFetch } from "./core";

export interface ChatHistoryMessage {
  role: "user" | "assistant" | "tool";
  content?: string;
  toolCalls?: { id: string; name: string; arguments: string }[];
  name?: string;
  toolCallId?: string;
  metadata?: ToolResultMetadata;
  imageUrls?: string[];
  timestamp?: number;
  senderName?: string;
  senderAvatarUrl?: string;
  senderId?: string;
  senderChannel?: string;
}

export interface TodoItem {
  text: string;
  done: boolean;
}

export interface TodoState {
  items: TodoItem[];
  raw: string;
}

export interface ChatSessionEntry {
  id: string;
  channel?: string;
  accountId?: string;
  chatId?: string;
  projectId?: string;
  title?: string;
  preview: string;
  thumbnailUrl?: string;
  createdAt?: number;
  updatedAt?: number;
}

export interface ChatHistoryResult {
  history: ChatHistoryMessage[];
  latestEventSeq: number;
}

export interface ProjectEntry {
  id: string;
  name: string;
  description?: string;
  createdAt?: string;
  updatedAt?: string;
}

export interface AdminChatSessionEntry extends ChatSessionEntry {
  agentId: string;
  agentName?: string;
  userId: string;
  ownerExternalId?: string;
  ownerUsername?: string;
  ownerDisplayName?: string;
  ownerEmail?: string;
  chatterUserId?: string;
  chatterExternalId?: string;
  chatterDisplayName?: string;
}

export interface AdminListChatsParams {
  limit?: number;
  offset?: number;
}

export interface AdminListChatsPage {
  sessions: AdminChatSessionEntry[];
  total: number;
  limit: number;
  offset: number;
}

export interface ToolResultMetadata {
  sandbox?: boolean;
  turnTerminated?: boolean;
  terminationReason?: string;
  terminationMessage?: string;
  iterationCapReached?: boolean;
  iterationCapValue?: number;
  planMode?: boolean;
}

export interface UploadedFile {
  id: string;
  path: string;
  size: number;
}

// ── SSE streaming — re-exported from chat-stream for convenience ──────────

export type { ChatStreamEvent } from "@/lib/chat-stream";
export { sendChatStream } from "@/lib/chat-stream";

// ── Functions ─────────────────────────────────────────────────────────────

export async function getChatTodo(
  agentId: string,
  sessionId: string,
): Promise<TodoState> {
  if (!agentId || !sessionId) return { items: [], raw: "" };
  const res = await apiFetch(
    `/api/chat/todo?agentId=${encodeURIComponent(agentId)}&sessionId=${encodeURIComponent(sessionId)}`,
  );
  if (!res.ok) return { items: [], raw: "" };
  const data = await res.json().catch(() => ({}));
  return {
    items: Array.isArray(data?.items) ? data.items : [],
    raw: typeof data?.raw === "string" ? data.raw : "",
  };
}

export async function getChatHistory(
  agentId: string,
  sessionId: string,
): Promise<ChatHistoryMessage[]> {
  const res = await apiFetch(
    `/api/chat/history?agentId=${encodeURIComponent(agentId)}&sessionId=${encodeURIComponent(sessionId)}`,
  );
  if (!res.ok) return [];
  const data = await res.json();
  if (Array.isArray(data?.history)) return data.history;
  return Array.isArray(data) ? data : [];
}

export async function getChatHistoryWithCursor(
  agentId: string,
  sessionId: string,
): Promise<ChatHistoryResult> {
  const res = await apiFetch(
    `/api/chat/history?agentId=${encodeURIComponent(agentId)}&sessionId=${encodeURIComponent(sessionId)}`,
  );
  if (!res.ok) return { history: [], latestEventSeq: -1 };
  const data = await res.json();
  const history: ChatHistoryMessage[] = Array.isArray(data?.history)
    ? data.history
    : Array.isArray(data)
      ? data
      : [];
  const seqRaw = data?.latestEventSeq;
  const latestEventSeq = typeof seqRaw === "number" ? seqRaw : -1;
  return { history, latestEventSeq };
}

export async function getChatSessions(
  agentId: string,
): Promise<ChatSessionEntry[]> {
  const res = await apiFetch(
    `/api/chat/sessions?agentId=${encodeURIComponent(agentId)}`,
  );
  if (!res.ok) return [];
  const data = await res.json();
  if (Array.isArray(data?.sessions)) return data.sessions;
  return Array.isArray(data) ? data : [];
}

export async function renameChatSession(
  agentId: string,
  sessionId: string,
  title: string,
) {
  const res = await apiFetch(
    `/api/chat/sessions/${encodeURIComponent(sessionId)}`,
    {
      method: "PUT",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ agentId, title }),
    },
  );
  return res.json();
}

export async function deleteChatSession(
  agentId: string,
  sessionId: string,
) {
  const res = await apiFetch(
    `/api/chat/sessions/${encodeURIComponent(sessionId)}?agentId=${encodeURIComponent(agentId)}`,
    { method: "DELETE" },
  );
  return res.json();
}

export async function moveChatSessionToProject(
  agentId: string,
  sessionId: string,
  projectId: string,
): Promise<{ ok?: boolean; error?: string; code?: string }> {
  const res = await apiFetch(
    `/api/chat/sessions/${encodeURIComponent(sessionId)}/project`,
    {
      method: "PATCH",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ agentId, projectId }),
    },
  );
  return res.json();
}

export async function listProjects(
  agentId: string,
): Promise<ProjectEntry[]> {
  const res = await apiFetch(
    `/api/agents/${encodeURIComponent(agentId)}/projects`,
  );
  if (!res.ok) return [];
  const data = await res.json();
  return Array.isArray(data?.projects) ? data.projects : [];
}

export async function createProject(
  agentId: string,
  req: { name: string; description?: string },
): Promise<ProjectEntry | { error: string }> {
  const res = await apiFetch(
    `/api/agents/${encodeURIComponent(agentId)}/projects`,
    {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(req),
    },
  );
  return res.json();
}

export async function updateProject(
  agentId: string,
  projectId: string,
  req: { name?: string; description?: string },
): Promise<ProjectEntry | { error: string }> {
  const res = await apiFetch(
    `/api/agents/${encodeURIComponent(agentId)}/projects/${encodeURIComponent(projectId)}`,
    {
      method: "PATCH",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(req),
    },
  );
  return res.json();
}

export async function deleteProject(
  agentId: string,
  projectId: string,
): Promise<{ ok?: boolean; error?: string; sessionCount?: number }> {
  const res = await apiFetch(
    `/api/agents/${encodeURIComponent(agentId)}/projects/${encodeURIComponent(projectId)}`,
    { method: "DELETE" },
  );
  return res.json();
}

export function adminListChats(): Promise<AdminChatSessionEntry[]>;
export function adminListChats(params: AdminListChatsParams): Promise<AdminListChatsPage>;
export async function adminListChats(
  params?: AdminListChatsParams,
): Promise<AdminChatSessionEntry[] | AdminListChatsPage> {
  const qs = new URLSearchParams();
  if (params?.limit !== undefined) qs.set("limit", String(params.limit));
  if (params?.offset !== undefined) qs.set("offset", String(params.offset));
  const suffix = qs.toString();
  const res = await apiFetch(`/api/admin/chats${suffix ? `?${suffix}` : ""}`);
  if (!res.ok) {
    if (params) {
      return { sessions: [], total: 0, limit: params.limit ?? 0, offset: params.offset ?? 0 };
    }
    return [];
  }
  const data = await res.json();
  const sessions = Array.isArray(data?.sessions) ? data.sessions : [];
  if (!params) return sessions;
  return {
    sessions,
    total: typeof data?.total === "number" ? data.total : sessions.length,
    limit: typeof data?.limit === "number" ? data.limit : (params.limit ?? 0),
    offset: typeof data?.offset === "number" ? data.offset : (params.offset ?? 0),
  };
}

// 修改：非流式聊天请求增加 timezone 参数并透传给 /api/chat，
// 让后端在首次聊天时自动初始化用户时区偏好，保证后续 cron job 按本地时间解析。
export async function sendChat(
  agentId: string,
  sessionId: string,
  message: string,
  timezone?: string,
): Promise<{ response: string }> {
  const res = await apiFetch("/api/chat", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ agentId, sessionId, message, timezone }),
  });
  return res.json();
}

/**
 * steerChat buffers a message into an in-flight turn for the session.
 * Resolves true when the server folded it in (200), false when no turn
 * is active (409). Throws only on unexpected/transport errors.
 */
export async function steerChat(
  agentId: string,
  sessionId: string,
  message: string,
  projectId?: string,
): Promise<boolean> {
  const res = await apiFetch("/api/chat/steer", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({
      agentId,
      sessionId,
      projectId: projectId || undefined,
      message,
    }),
  });
  if (res.status === 409) return false;
  if (!res.ok) throw new Error(`steer failed: ${res.status}`);
  const data = await res.json().catch(() => ({}));
  return data?.buffered === true;
}

export async function uploadAgentFiles(
  agentId: string,
  sessionId: string,
  files: File[],
): Promise<UploadedFile[]> {
  const fd = new FormData();
  for (const f of files) fd.append("file", f, f.name);
  const qs = sessionId
    ? `?sessionId=${encodeURIComponent(sessionId)}`
    : "";
  const res = await apiFetch(
    `/api/agents/${encodeURIComponent(agentId)}/files${qs}`,
    { method: "POST", body: fd },
  );
  if (!res.ok) throw new Error(`upload failed: ${res.status}`);
  const data = await res.json();
  return (data.files || []) as UploadedFile[];
}
