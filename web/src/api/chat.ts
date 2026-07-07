/**
 * api/chat.ts — Chat sessions, history, projects, send/steer, uploads,
 * and admin chat listing. Also re-exports the SSE streaming client.
 */
import { apiFetch, getAuthToken } from "./core";
import { apiURL } from "@/lib/base-path";

export interface ChatHistoryMessage {
  role: "user" | "assistant" | "tool" | "reset";
  content?: string;
  toolCalls?: { id: string; name: string; arguments: string }[];
  name?: string;
  toolCallId?: string;
  metadata?: ToolResultMetadata;
  imageUrls?: string[];
  attachments?: { name: string; path?: string; isImage?: boolean }[];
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

export interface ContextBudget {
  used: number;
  window: number;
  percent: number;
  threshold: number;
}

export interface ChatHistoryResult {
  history: ChatHistoryMessage[];
  latestEventSeq: number;
  contextBudget: ContextBudget | null;
}

export type ProjectWorkspaceMode = "isolated_sessions" | "shared";

export interface ProjectEntry {
  id: string;
  name: string;
  description?: string;
  workspaceMode?: ProjectWorkspaceMode;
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
  admissionCode?: string;
  admissionReason?: string;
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

export interface UploadProgress {
  loaded: number;
  total: number;
  percent: number;
  lengthComputable: boolean;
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
  if (!res.ok) return { history: [], latestEventSeq: -1, contextBudget: null };
  const data = await res.json();
  const history: ChatHistoryMessage[] = Array.isArray(data?.history)
    ? data.history
    : Array.isArray(data)
      ? data
      : [];
  const seqRaw = data?.latestEventSeq;
  const latestEventSeq = typeof seqRaw === "number" ? seqRaw : -1;
  const cb = data?.contextBudget;
  const contextBudget: ContextBudget | null =
    cb && typeof cb.window === "number"
      ? {
          used: typeof cb.used === "number" ? cb.used : 0,
          window: cb.window,
          percent: typeof cb.percent === "number" ? cb.percent : 0,
          threshold: typeof cb.threshold === "number" ? cb.threshold : 0,
        }
      : null;
  return { history, latestEventSeq, contextBudget };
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
  req: { name: string; description?: string; workspaceMode?: ProjectWorkspaceMode },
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
  let res: Response;
  try {
    res = await apiFetch("/api/chat/steer", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({
        agentId,
        sessionId,
        projectId: projectId || undefined,
        message,
      }),
    });
  } catch (err) {
    const status = typeof err === "object" && err !== null && "status" in err
      ? (err as { status?: unknown }).status
      : undefined;
    if (status === 409) return false;
    throw err;
  }
  const data = await res.json().catch(() => ({}));
  return data?.buffered === true;
}

export async function stopChat(
  agentId: string,
  sessionId: string,
  reason = "user_cancelled",
): Promise<{ ok?: boolean; turnId?: string; error?: string }> {
  const res = await apiFetch("/api/chat/stop", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ agentId, sessionId, reason }),
  });
  return res.json().catch(() => ({ ok: true }));
}

export async function uploadAgentFiles(
  agentId: string,
  sessionId: string,
  files: File[],
  onProgress?: (progress: UploadProgress) => void,
  projectId?: string,
  target?: "session" | "shared",
): Promise<UploadedFile[]> {
  const fd = new FormData();
  for (const f of files) fd.append("file", f, f.name);
  const params = new URLSearchParams();
  if (sessionId) params.set("sessionId", sessionId);
  if (projectId) params.set("projectId", projectId);
  // target=shared redirects an isolated-project session upload into the
  // project-shared root. No-op server-side outside a project or in shared
  // mode, so only send it when explicitly chosen.
  if (target === "shared") params.set("target", "shared");
  const qs = params.toString();
  let path = `/api/agents/${encodeURIComponent(agentId)}/files${qs ? "?" + qs : ""}`;
  if (typeof window !== "undefined") {
    const pageActAs = new URLSearchParams(window.location.search).get("actAs");
    if (pageActAs && !/[?&]actAs=/.test(path)) {
      path +=
        (path.includes("?") ? "&" : "?") +
        "actAs=" +
        encodeURIComponent(pageActAs);
    }
  }

  // fetch() still does not expose request upload progress in browsers.
  // Use XHR for this endpoint so the composer can show large/multi-file
  // upload progress before the chat turn starts.
  return await new Promise<UploadedFile[]>((resolve, reject) => {
    const xhr = new XMLHttpRequest();
    const fallbackTotal = files.reduce((sum, file) => sum + file.size, 0);
    xhr.open("POST", apiURL(path), true);
    xhr.withCredentials = true;
    const token = getAuthToken();
    if (token) xhr.setRequestHeader("Authorization", `Bearer ${token}`);

    xhr.upload.onprogress = (event) => {
      const lengthComputable = event.lengthComputable && event.total > 0;
      const total = lengthComputable ? event.total : fallbackTotal;
      const loaded = lengthComputable ? event.loaded : Math.min(event.loaded, total);
      const percent = total > 0 ? Math.min(100, Math.max(0, Math.round((loaded / total) * 100))) : 0;
      onProgress?.({ loaded, total, percent, lengthComputable });
    };

    xhr.onerror = () => reject(new Error("upload failed: network error"));
    xhr.onabort = () => reject(new DOMException("upload aborted", "AbortError"));
    xhr.onload = () => {
      let data: unknown = {};
      try {
        data = xhr.responseText ? JSON.parse(xhr.responseText) : {};
      } catch {
        data = {};
      }
      if (xhr.status < 200 || xhr.status >= 300) {
        const message =
          typeof data === "object" &&
          data !== null &&
          "error" in data &&
          typeof (data as { error?: unknown }).error === "string"
            ? (data as { error: string }).error
            : `upload failed: ${xhr.status}`;
        reject(new Error(message));
        return;
      }
      onProgress?.({ loaded: fallbackTotal, total: fallbackTotal, percent: 100, lengthComputable: fallbackTotal > 0 });
      const filesOut =
        typeof data === "object" &&
        data !== null &&
        Array.isArray((data as { files?: unknown }).files)
          ? (data as { files: UploadedFile[] }).files
          : [];
      resolve(filesOut);
    };
    xhr.send(fd);
  });
}
