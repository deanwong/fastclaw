/**
 * chat-stream.ts — SSE streaming client for the chat API.
 *
 * Extracted from api.ts to isolate the SSE protocol implementation and
 * keep api.ts focused on REST request/response pairs. All callers that
 * previously imported `sendChatStream` and `ChatStreamEvent` from
 * "@/lib/api" can now import from "@/lib/chat-stream" (api.ts re-exports
 * them for backward compatibility during the migration period).
 */

import { apiFetch } from "./api";
import type { ToolResultMetadata } from "./api";

export interface ChatStreamEvent {
  type:
    | "content"
    | "content_delta"
    | "tool_call"
    | "tool_result"
    | "turn_terminated"
    | "steer"
    | "error"
    | "done"
    | "queued"
    | "queue_update"
    | "queue_admitted"
    | "subagent_progress"
    | "context_status";
  // Per-session monotonic sequence assigned by chat_events. Lets the
  // chat page dedupe events arriving on both the active POST stream
  // and the parallel /api/chat/subscribe SSE connection. -1 means
  // "not assigned" (legacy / pre-persist code path).
  //
  // content_delta is intentionally NOT persisted (would generate 100+
  // rows per turn for no replay value — the trailing `content` event
  // carries the full final text). So content_delta always arrives
  // with seq=-1; the panel must accept it without dedup.
  seq?: number;
  data?: {
    content?: string;
    // delta is the incremental text appended to the in-flight
    // assistant bubble for content_delta events.
    delta?: string;
    id?: string;
    name?: string;
    arguments?: string;
    result?: string;
    message?: string;
    code?: string;
    reason?: string;
    position?: number;
    estimatedWaitSeconds?: number;
    waitMs?: number;
    maxIterations?: number;
    metadata?: ToolResultMetadata;
    // ephemeral: true when the content was emitted by a slash command and is
    // NOT stored in session_messages. The subscribe handler uses this flag to
    // skip the transientBubbleId path (which would otherwise trigger a history
    // reload on `done` that erases the slash reply from the UI).
    ephemeral?: boolean;
    // subagent_progress payload — only populated when type === "subagent_progress".
    iteration?: number;
    max?: number;
    phase?: "thinking" | "running" | "final-delivery" | "done";
    tools?: string[];
    // context_status payload — current context-window budget. Drives the
    // header context meter ring. compacted=true marks the event emitted
    // right after an auto-compaction (with messagesBefore/After counts).
    used?: number;
    window?: number;
    percent?: number;
    threshold?: number;
    compacted?: boolean;
    messagesBefore?: number;
    messagesAfter?: number;
  };
}

export interface SendChatStreamOptions {
  signal?: AbortSignal;
  imageUrls?: string[];
  // projectId, when set, is the "this chat belongs to project X" hint
  // the URL carries (`?project=<pid>`) before any session row exists.
  // Server stamps it on the first SaveSession; subsequent turns ignore
  // it (the row is authoritative).
  projectId?: string;
  // params is a free-form blob the backend forwards as
  // bus.InboundMessage.Params. The agent loop reads recognized keys
  // (planMode etc.) directly; unrecognized keys land in a "Client
  // Parameters" system message via renderClientParams.
  params?: Record<string, unknown>;
  // 新增：透传浏览器 IANA 时区，供后端在首次聊天时初始化用户时区偏好。
  // timezone is the browser's IANA timezone. It seeds the chatter's
  // preference on the server if they haven't set one explicitly, so
  // cron jobs and the prompt date line use the user's local wall clock.
  timezone?: string;
}

export async function sendChatStream(
  agentId: string,
  sessionId: string,
  message: string,
  onEvent: (evt: ChatStreamEvent) => void,
  options: SendChatStreamOptions = {},
): Promise<void> {
  const { signal, imageUrls, projectId, params, timezone } = options;
  // apiFetch throws on non-2xx; the stream endpoint returns 4xx on bad
  // requests (e.g. unknown agent) before the SSE body opens.
  const res = await apiFetch("/api/chat/stream", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({
      agentId,
      sessionId,
      projectId: projectId || undefined,
      message,
      imageUrls: imageUrls ?? [],
      // 新增：将时区字段加入聊天请求体。
      timezone,
      params: params && Object.keys(params).length > 0 ? params : undefined,
    }),
    signal,
  });
  if (!res.body) throw new Error("stream failed: no body");

  const reader = res.body.getReader();
  const decoder = new TextDecoder();
  let buffer = "";

  // Reader loop exits on either an explicit {type:"done"} event from the
  // server or a clean stream end (done flag from getReader). We tear down
  // early on "done" so any trailing bytes that may have been queued behind
  // the final flush don't get re-parsed and surfaced as spurious errors.
  let finished = false;
  while (!finished) {
    const { done, value } = await reader.read();
    if (done) break;
    buffer += decoder.decode(value, { stream: true });

    const lines = buffer.split("\n");
    buffer = lines.pop() || "";

    for (const line of lines) {
      if (!line.startsWith("data: ")) continue;
      try {
        const evt = JSON.parse(line.slice(6)) as ChatStreamEvent;
        onEvent(evt);
        if (evt.type === "done") {
          finished = true;
        }
      } catch { /* skip malformed frames */ }
    }
  }
  try { await reader.cancel(); } catch { /* ignore */ }
}
