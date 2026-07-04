"use client";

/**
 * chat/utils.ts — Pure utility functions for the chat surface.
 * Extracted from chat-screen.tsx.
 */

import type { ChatHistoryMessage, ToolResultMetadata, WorkspaceFile } from "@/lib/api";
import type { ChatMessage, ProducedFile, FileScope, UserAttachment } from "@/types/chat";

export function applyTerminationMetadataToMessages(prev: ChatMessage[], meta: ToolResultMetadata, fallbackContent?: string): ChatMessage[] {
  const last = prev[prev.length - 1];
  if (last?.role === "agent") {
    const updated = [...prev];
    updated[updated.length - 1] = {
      ...last,
      content: last.content || fallbackContent || last.content,
      metadata: { ...last.metadata, ...meta },
    };
    return updated;
  }
  return [
    ...prev,
    {
      id: `term-${Date.now()}`,
      role: "agent",
      content: fallbackContent || meta.terminationMessage || "Turn terminated.",
      timestamp: Date.now(),
      metadata: meta,
    },
  ];
}

export function shouldKeepExistingContentOnTerminalContent(existingContent: string | undefined, meta: ToolResultMetadata | undefined): boolean {
  return meta?.terminationReason === "user_cancelled" && !!existingContent?.trim();
}

// Wire token the agent emits to request a multi-bubble reply — must
// match channels.SplitMessageMarker in internal/channels/base.go. On
// IM channels the dispatcher (manager.dispatchOutbound) splits the
// outbound text on this marker into separate platform messages; the
// web UI renders one bubble per split chunk so the experience matches.
export const SPLIT_MARKER = "<|split|>";

// splitOnMarker breaks `s` on SPLIT_MARKER, trims each chunk, and
// drops the empty ones. Used at render time so a streamed assistant
// reply containing the marker becomes multiple bubbles without any
// upstream content-event rewriting.
export function splitOnMarker(s: string): string[] {
  if (!s.includes(SPLIT_MARKER)) return [s];
  const parts = s.split(SPLIT_MARKER).map((p) => p.trim()).filter((p) => p.length > 0);
  return parts.length > 0 ? parts : [s];
}


// (not the workspace) — exclude from the "Your files" panel.
export const SYSTEM_FILES = new Set([
  "SOUL.md", "IDENTITY.md", "USER.md", "BOOTSTRAP.md",
  "MEMORY.md", "HEARTBEAT.md", "AGENTS.md", "TOOLS.md", "agent.json",
]);

export function isSystemFile(path: string): boolean {
  return !path.includes("/") && SYSTEM_FILES.has(path);
}

export function isTodoScratchFile(path: string): boolean {
  return /(^|\/)todo\.md$/i.test(path);
}

export function isInternalWorkspaceFile(path: string): boolean {
  const rel = stripWorkspaceScopePrefix(path);
  return rel === ".fastclaw-materialized-ready" || rel === ".session-marker";
}

export function shouldSurfaceWorkspaceFile(path: string): boolean {
  return !isSystemFile(path) && !isTodoScratchFile(path) && !isInternalWorkspaceFile(path);
}

export function stripWorkspaceScopePrefix(path: string): string {
  if (path.startsWith("sessions/")) {
    const rest = path.slice("sessions/".length);
    const slash = rest.indexOf("/");
    return slash >= 0 ? rest.slice(slash + 1) : "";
  }
  if (path.startsWith("projects/")) {
    const rest = path.slice("projects/".length);
    const firstSlash = rest.indexOf("/");
    if (firstSlash < 0) return "";
    let trimmed = rest.slice(firstSlash + 1);
    const secondSlash = trimmed.indexOf("/");
    if (secondSlash >= 0) {
      const maybeSession = trimmed.slice(0, secondSlash);
      if (maybeSession.startsWith("s-")) {
        trimmed = trimmed.slice(secondSlash + 1);
      }
    }
    return trimmed;
  }
  return path;
}

// Canonical dedupe key for a produced-file entry. Produced files arrive
// from two sources that spell the same file differently:
//   - write_file tool calls carry the model's relative path ("main.cpp").
//   - the post-turn workspace diff carries the store path
//     ("projects/<pid>/main.cpp" in a shared project, or
//     "projects/<pid>/s-…/main.cpp" in an isolated one).
// Keying on the scope-stripped logical path collapses both onto the same
// key so the same file isn't surfaced twice. (The earlier split into
// `session:`/`project-root:` buckets keyed the shared-project store path
// on its full path, which never matched the model's bare relative path —
// that mismatch was the duplicate-file bug.)
export function producedFileDedupeKey(path: string): string {
  const stripped = stripWorkspaceScopePrefix(path);
  if (!stripped) return "";
  return `file:${stripped}`;
}

export function hasWorkspaceScopePrefix(path: string): boolean {
  return path.startsWith("sessions/") || path.startsWith("projects/");
}

export function isValidProducedFile(file: ProducedFile): boolean {
  return !!(file.id || file.path);
}

export function dedupeProducedFiles(files: ProducedFile[]): ProducedFile[] {
  const byKey = new Map<string, ProducedFile>();
  for (const file of files) {
    if (!isValidProducedFile(file)) continue;
    const key = producedFileDedupeKey(file.path);
    if (!key) continue;
    const prev = byKey.get(key);
    if (!prev) {
      byKey.set(key, file);
      continue;
    }
    const preferCurrent =
      hasWorkspaceScopePrefix(file.path) && !hasWorkspaceScopePrefix(prev.path);
    if (preferCurrent) {
      byKey.set(key, {
        ...file,
        id: file.id || prev.id,
        size: file.size ?? prev.size,
      });
      continue;
    }
    if (!prev.id && file.id) {
      byKey.set(key, {
        ...prev,
        id: file.id,
      });
      continue;
    }
    if (prev.size === undefined && file.size !== undefined) {
      byKey.set(key, {
        ...prev,
        size: file.size,
      });
    }
  }
  return Array.from(byKey.values());
}

// Dedupe key for a WorkspaceFile, preferring the backend's mode-aware
// logicalPath over the raw store path. logicalPath already strips the
// scope prefix correctly for both shared and isolated projects (the
// server knows the mode), so it avoids the s-*-prefix heuristic in
// stripWorkspaceScopePrefix that can't tell a shared project's real
// "s-foo" folder from a session prefix.
export function workspaceFileDedupeKey(file: WorkspaceFile): string {
  if (file.logicalPath) {
    const stripped = file.logicalPath.replace(/^\/+/, "");
    if (stripped) return `file:${stripped}`;
  }
  return producedFileDedupeKey(file.path);
}

export function findWorkspaceFileByProducedPath(files: WorkspaceFile[], path: string): WorkspaceFile | undefined {
  const key = producedFileDedupeKey(path);
  if (!key) return undefined;
  return files.find((file) => workspaceFileDedupeKey(file) === key);
}

export function hydrateProducedFileIDs(files: ProducedFile[], workspaceFiles: WorkspaceFile[]): ProducedFile[] {
  return files.map((file) => {
    if (file.id) return file;
    const match = findWorkspaceFileByProducedPath(workspaceFiles, file.path);
    if (!match) return file;
    return {
      ...file,
      id: match.id,
      path: match.path,
      size: file.size ?? match.size,
    };
  });
}

export function parseWrittenSize(result: string): number | undefined {
  const m = result.match(/^Written (\d+) bytes/);
  return m ? parseInt(m[1], 10) : undefined;
}

export interface ChatSession {
  id: string;
  title?: string;
  preview: string;
  // channel/accountId/chatId travel with the listing so the chat
  // page can decide whether composing into this session is allowed
  // (only `web` is — IM channels have no reverse-send path).
  channel?: string;
  accountId?: string;
  chatId?: string;
}

export function generateSessionId() {
  return `s-${Date.now()}-${Math.random().toString(36).slice(2, 8)}`;
}

export function createResetMarkerMessage(timestamp = Date.now()): ChatMessage {
  return {
    id: `reset-${timestamp}-${Math.random().toString(36).slice(2, 7)}`,
    role: "reset-marker",
    content: "",
    timestamp,
  };
}

export function buildChatMessages(history: ChatHistoryMessage[]): ChatMessage[] {
  const msgs: ChatMessage[] = [];
  let i = 0;
  while (i < history.length) {
    const h = history[i];
    if (h.role === "reset") {
      msgs.push({
        id: `h-reset-${i}`,
        role: "reset-marker",
        content: "",
        timestamp: h.timestamp ?? 0,
      });
      i++;
    } else if (h.role === "user") {
      // Surface image attachments on history-loaded user bubbles. The
      // server emits `imageUrls` on user turns whose ContentParts had
      // image_url blocks; map them into UserAttachment entries so the
      // existing bubble renderer (live-send path) handles them with no
      // additional branching.
      const imageUrls = h.imageUrls ?? [];
      let imageIdx = 0;
      const attachmentsFromHistory: UserAttachment[] =
        h.attachments?.map((att, idx) => {
          const isImage = !!att.isImage;
          const previewUrl = isImage ? imageUrls[imageIdx++] : undefined;
          return {
            name: att.name || `file-${idx + 1}`,
            path: att.path,
            isImage,
            previewUrl,
          };
        }) ?? [];
      const remainingImageAttachments: UserAttachment[] = imageUrls
        .slice(imageIdx)
        .map((url, idx) => ({
          name: `image-${idx + imageIdx + 1}`,
          isImage: true,
          previewUrl: url,
        }));
      const attachments: UserAttachment[] | undefined =
        attachmentsFromHistory.length > 0 || remainingImageAttachments.length > 0
          ? [...attachmentsFromHistory, ...remainingImageAttachments]
          : undefined;
      const sender = h.senderName
        ? {
            name: h.senderName,
            avatarUrl: h.senderAvatarUrl,
            id: h.senderId,
            channel: h.senderChannel,
          }
        : undefined;
      msgs.push({ id: `h-${i}`, role: "user", content: h.content || "", timestamp: h.timestamp ?? 0, attachments, sender });
      i++;
    } else if (h.role === "assistant" && h.toolCalls && h.toolCalls.length > 0) {
      // Group: assistant tool_calls + following tool results + final assistant content
      const calls = h.toolCalls.map((tc) => ({
        ...tc,
        result: undefined as string | undefined,
        metadata: undefined as ToolResultMetadata | undefined,
      }));
      i++;
      // Collect tool results
      while (i < history.length && history[i].role === "tool") {
        const toolMsg = history[i];
        const call = calls.find((c) => c.id === toolMsg.toolCallId);
        if (call) {
          call.result = toolMsg.content;
          if (toolMsg.metadata) call.metadata = toolMsg.metadata;
        }
        i++;
      }
      // Defensive: any tool_use that still has no result by the time
      // we leave the tool-result run got orphaned (client aborted, server
      // crashed mid-turn, persistence path raced). Mark them stopped so
      // the UI shows a terminal state instead of spinning forever.
      // Newer turns will have these padded server-side via
      // padOrphanToolResults; this catches sessions that pre-date the fix.
      for (const c of calls) {
        if (c.result === undefined) {
          c.result = "(stopped)";
        }
      }
      // If this assistant turn produced text alongside its tool calls
      // (common with "final answer + closing tool" patterns like text +
      // update_goal), surface that text as its own agent bubble BEFORE
      // the tool-group instead of folding it into the tool-group's
      // content. Folded, the body reads as preamble to a collapsed tool
      // block; split, the model's actual answer stands as a first-class
      // reply.
      if (h.content) {
        msgs.push({ id: `h-pre-${i}`, role: "agent", content: h.content, timestamp: h.timestamp ?? 0, metadata: h.metadata });
      }
      msgs.push({
        id: `h-tool-${i}`,
        role: "tool-group",
        content: "",
        timestamp: 0,
        toolCalls: calls,
      });
      // If next is assistant with ONLY content and no tool calls (final
      // answer), add it. Must skip when the next assistant also has tool
      // calls — in a multi-turn conversation that's the *start of the next
      // tool-group*, not a final answer, and consuming it here would drop
      // its tool calls on the floor and leave subsequent tool-result
      // messages orphaned.
      if (
        i < history.length &&
        history[i].role === "assistant" &&
        history[i].content &&
        !(history[i].toolCalls && history[i].toolCalls!.length > 0)
      ) {
        msgs.push({ id: `h-${i}`, role: "agent", content: history[i].content || "", timestamp: history[i].timestamp ?? 0, metadata: history[i].metadata });
        i++;
      }
    } else if (h.role === "assistant") {
      msgs.push({ id: `h-${i}`, role: "agent", content: h.content || "", timestamp: h.timestamp ?? 0, metadata: h.metadata });
      i++;
    } else {
      i++; // skip unexpected
    }
  }
  return msgs;
}

// isPendingPlanContent recognises the closing line we instructed the
// model to emit on plan-first turns ("Reply `go` to execute, or tell
// me what to change." or its Chinese rendering). Used to decide
// whether to show the inline approve / cancel buttons under an
// assistant bubble. Loose match — model wording drifts but the
// signal is always "go" near "execute / 执行" in the last few lines.
export function isPendingPlanContent(content: string): boolean {
  if (!content) return false;
  // Tail-only check so a long plan with the word "go" in step 3 doesn't
  // false-positive — the model only ever closes with the cue line, never
  // opens with it.
  const lines = content.split("\n");
  const tail = lines.slice(Math.max(0, lines.length - 4)).join(" ");
  // English: "Reply `go` to execute" / "Reply 'go' to run"
  if (/reply[^.]*?\bgo\b[^.]*?(execute|run)/i.test(tail)) return true;
  // Chinese: "请回复 go 开始执行" / "回复 go 执行"
  if (/回复[^。]*?go[^。]*?(执行|开始)/.test(tail)) return true;
  // Generic safety net: closing imperative with `go` + execute keyword
  // very close together. Tighter than just "go" appearing anywhere.
  if (/[`'"]go[`'"][^\n]{0,40}(execute|执行)/i.test(tail)) return true;
  return false;
}

// Parse the per-route ids out of the pathname. ChatScreen is mounted
// once at the agent layout level and stays alive across these routes:
//
//   /agents/<aid>/                         — fresh loose chat

export function parseAgentRoute(pathname: string): {
  sessionId: string;
  projectId: string;
} {
  const sessMatch = pathname.match(/^\/agents\/[^/]+\/chat\/([^/]+)/);
  if (sessMatch) {
    const sid = sessMatch[1];
    // "_" is the build-time placeholder Next emits under output:'export'
    // for the dynamic [session] segment. Treat it as "no session".
    return { sessionId: sid === "_" ? "" : sid, projectId: "" };
  }
  const projMatch = pathname.match(/^\/agents\/[^/]+\/project\/([^/]+)/);
  if (projMatch) {
    const pid = projMatch[1];
    return { sessionId: "", projectId: pid === "_" ? "" : pid };
  }
  return { sessionId: "", projectId: "" };
}
