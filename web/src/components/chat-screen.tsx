"use client";

import { useEffect, useState, useRef, useCallback, useMemo, useSyncExternalStore, memo } from "react";
import { chatSessionStore } from "@/lib/chat-session-store";
import { useRouter, usePathname, useSearchParams } from "next/navigation";
import { useAgentIdFromURL } from "@/hooks/use-agent-id";
import { Button } from "@/components/ui/button";
import { Badge } from "@/components/ui/badge";
import { fileUrl, getAgent, getChatHistoryWithCursor, getChatSessions, getChatTodo, getMe, listAgentFiles, listProjects, renameChatSession, revealAgentWorkspace, sendChatStream, steerChat, uploadAgentFiles, getSkills, type ChatHistoryMessage, type ChatStreamEvent, type SkillInfo, type TodoItem, type ToolResultMetadata, type WorkspaceFile } from "@/lib/api";
import { apiURL, appPath, routePath } from "@/lib/base-path";
import { terminationDescription, terminationMetadataFromEventData, terminationNoticeTone, terminationTitle } from "@/lib/turn-termination";
import { Bot, ArrowUp, Copy, Check, Pencil, Wrench, ChevronDown, ChevronRight, Download, X, File, FileText, Folder, FolderSearch, Image as ImageIcon, FileCode, Film, Music, Puzzle, SlidersHorizontal, ShieldCheck, Paperclip, Plus, Square, FolderOpen, RefreshCw, Eye, Code2, RotateCcw, ListChecks, Terminal } from "lucide-react";
import Link from "next/link";
import { ChatMarkdown } from "@/components/chat-markdown";
import { copyText } from "@/lib/utils";

// Module-level cache: timestamps are immutable once a message is created,
// so the formatted string never needs to be recomputed for the same value.
// Using a module-level Map avoids allocation per render and per useMemo run.
const _timeCache = new Map<number, string>();
function formatTime(ts: number): string {
  let s = _timeCache.get(ts);
  if (!s) {
    s = new Date(ts).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" });
    _timeCache.set(ts, s);
  }
  return s;
}

// Split a string on `![alt](data:image/...;base64,...)` markdown.
//
// Real-world content from models is messier than the grammar: base64
// payloads get wrapped with newlines/spaces, the closing `)` is
// sometimes cut off by truncation, and `]` and `(` may sit on separate
// lines. So we look for the header with a regex but consume the URL
// body with a hand-rolled scan that tolerates whitespace inside base64
// and a missing trailing `)`. Returns [...{type:"text"|"image", ...}].
function splitDataImages(s: string): Array<{ type: "text"; text: string } | { type: "image"; alt: string; src: string }> {
  // Fast path: avoid regex setup when there are no inline data images.
  if (!s.includes("data:image/")) return [{ type: "text", text: s }];
  const out: Array<{ type: "text"; text: string } | { type: "image"; alt: string; src: string }> = [];
  const headerRe = /!\[([^\]]*?)\]\s*\(\s*<?\s*(data:image\/[a-z0-9.+-]+;base64,)/gi;
  let lastIdx = 0;
  let m: RegExpExecArray | null;
  while ((m = headerRe.exec(s)) !== null) {
    const alt = m[1];
    const dataPrefix = m[2];
    // Consume base64 body: A–Z a–z 0–9 + / = and any whitespace.
    let cursor = m.index + m[0].length;
    while (cursor < s.length && /[A-Za-z0-9+/=\s]/.test(s[cursor])) cursor++;
    const rawBody = s.slice(m.index + m[0].length, cursor);
    const body = rawBody.replace(/\s+/g, "");
    if (!body) continue;
    const src = dataPrefix + body;
    // Step past optional `>` and `)` closers (or accept truncation).
    let after = cursor;
    while (after < s.length && /[\s>]/.test(s[after])) after++;
    if (s[after] === ")") after++;

    if (m.index > lastIdx) out.push({ type: "text", text: s.slice(lastIdx, m.index) });
    out.push({ type: "image", alt, src });
    lastIdx = after;
    headerRe.lastIndex = after;
  }
  if (lastIdx < s.length) out.push({ type: "text", text: s.slice(lastIdx) });
  return out;
}

// Models sometimes emit markdown images with a line break between `]` and
// `(`, or with very long base64 destinations that some commonmark parsers
// give up on. Rather than fight the markdown parser, extract
// `![alt](data:image/...)` (tolerating whitespace/newlines between `]`
// and `(`) and render those as native <img>, letting ChatMarkdown
// handle everything else. Returns null if no data-URL images are present
// so the caller can fall through to a plain ChatMarkdown render.
// When `suppressAllInlineImages` is true, every data-URL image inside
// the content is dropped (used when the bubble has tool-output images
// already attached at the top — the model often re-embeds an image in
// its reply, and because LLMs can't reproduce base64 verbatim the
// re-embedded bytes are either a duplicate we already showed or a
// hallucination that renders as a different picture). `surfacedSrcs`
// provides a narrower exact-src match for cases where nothing is
// attached to this bubble but a prior bubble showed the same bytes.
function renderContentWithDataImages(
  content: string,
  surfacedSrcs?: ReadonlySet<string>,
  suppressAllInlineImages?: boolean,
  agentId?: string,
  sessionId?: string,
): React.ReactNode | null {
  const parts = splitDataImages(content);
  if (!parts.some((p) => p.type === "image")) return null;
  return (
    <>
      {parts.map((p, i) => {
        if (p.type === "image") {
          if (suppressAllInlineImages || surfacedSrcs?.has(p.src)) return null;
          return (
            // eslint-disable-next-line @next/next/no-img-element
            <img key={i} src={p.src} alt={p.alt} className="rounded-lg max-w-full h-auto my-2" />
          );
        }
        return <ChatMarkdown key={i} text={p.text} agentId={agentId} sessionId={sessionId} />;
      })}
    </>
  );
}

import { usePageHeader } from "@/components/sidebar";
import { channelLabel } from "@/components/channel-icon";

interface ProducedFile {
  id: string;
  path: string; // path relative to workspace
  size?: number;
}

interface FileScope {
  sessionId?: string;
  projectId?: string;
}

interface UserAttachment {
  name: string;
  isImage: boolean;
  // Local blob URL for instant in-bubble preview without a server round-trip.
  // Only set on the live-send turn; reloaded history won't carry it.
  previewUrl?: string;
}

// Built-in slash commands surfaced in the composer's `/` menu alongside
// skills. Mirror of the dispatch table in internal/agent/slash.go — keep
// in sync when commands are added/removed/renamed there.
type SlashCommand = { name: string; description: string };
const BUILTIN_COMMANDS: SlashCommand[] = [
  { name: "new", description: "Clear session history" },
  { name: "reset", description: "Clear session history" },
  { name: "retry", description: "Re-run last message" },
  { name: "undo", description: "Undo last turn" },
  { name: "compact", description: "Compress context window" },
  { name: "status", description: "Agent status & memory info" },
  { name: "usage", description: "Session token/turn stats" },
  { name: "insights", description: "Activity insights (last N days)" },
  { name: "personality", description: "List or switch personality" },
  { name: "model", description: "Show or switch LLM model" },
  { name: "goal", description: "Persistent multi-turn objective" },
  { name: "help", description: "Show command help" },
  { name: "version", description: "Show version" },
];
type SlashItem =
  | ({ kind: "command" } & SlashCommand)
  | ({ kind: "skill" } & SkillInfo);

interface ChatMessage {
  id: string;
  role: "user" | "agent" | "tool-group";
  content: string;
  timestamp: number;
  toolCalls?: { id: string; name: string; arguments: string; result?: string; metadata?: ToolResultMetadata }[];
  files?: ProducedFile[];
  attachments?: UserAttachment[];
  // Optimistically-rendered steer bubble awaiting the server's persisted
  // "steer" echo. Used only to dedup against that echo (cleared on
  // match) — not rendered differently.
  pendingSteer?: boolean;
  // Assistant-side metadata (e.g. iteration-cap badge). Stamped from
  // either the live content event's `metadata` payload or the
  // ChatHistoryMessage.metadata on a refresh.
  metadata?: ToolResultMetadata;
  // IM-bridge sender identity, surfaced from session_messages metadata
  // (set by the agent loop for Discord/Telegram/... routed turns).
  // Present means: render an avatar + nickname header instead of an
  // anonymous "you" bubble — the message came from a third party
  // talking to the bot, not from the agent owner themselves.
  sender?: {
    name: string;
    avatarUrl?: string;
    id?: string;
    channel?: string;
  };
}

function applyTerminationMetadataToMessages(prev: ChatMessage[], meta: ToolResultMetadata, fallbackContent?: string): ChatMessage[] {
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

// Wire token the agent emits to request a multi-bubble reply — must
// match channels.SplitMessageMarker in internal/channels/base.go. On
// IM channels the dispatcher (manager.dispatchOutbound) splits the
// outbound text on this marker into separate platform messages; the
// web UI renders one bubble per split chunk so the experience matches.
const SPLIT_MARKER = "<|split|>";

// splitOnMarker breaks `s` on SPLIT_MARKER, trims each chunk, and
// drops the empty ones. Used at render time so a streamed assistant
// reply containing the marker becomes multiple bubbles without any
// upstream content-event rewriting.
function splitOnMarker(s: string): string[] {
  if (!s.includes(SPLIT_MARKER)) return [s];
  const parts = s.split(SPLIT_MARKER).map((p) => p.trim()).filter((p) => p.length > 0);
  return parts.length > 0 ? parts : [s];
}

// Single-segment identity filenames that route to the agent's home dir
// (not the workspace) — exclude from the "Your files" panel.
const SYSTEM_FILES = new Set([
  "SOUL.md", "IDENTITY.md", "USER.md", "BOOTSTRAP.md",
  "MEMORY.md", "HEARTBEAT.md", "AGENTS.md", "TOOLS.md", "agent.json",
]);

function isSystemFile(path: string): boolean {
  return !path.includes("/") && SYSTEM_FILES.has(path);
}

function isTodoScratchFile(path: string): boolean {
  return /(^|\/)todo\.md$/i.test(path);
}

function isInternalWorkspaceFile(path: string): boolean {
  const rel = stripWorkspaceScopePrefix(path);
  return rel === ".fastclaw-materialized-ready" || rel === ".session-marker";
}

function shouldSurfaceWorkspaceFile(path: string): boolean {
  return !isSystemFile(path) && !isTodoScratchFile(path) && !isInternalWorkspaceFile(path);
}

function stripWorkspaceScopePrefix(path: string): string {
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

function producedFileDedupeKey(path: string): string {
  const stripped = stripWorkspaceScopePrefix(path);
  if (!stripped) return "";
  if (path.startsWith("projects/")) {
    const rest = path.slice("projects/".length);
    const firstSlash = rest.indexOf("/");
    if (firstSlash < 0) return "";
    const afterProject = rest.slice(firstSlash + 1);
    const secondSlash = afterProject.indexOf("/");
    if (secondSlash >= 0 && afterProject.slice(0, secondSlash).startsWith("s-")) {
      return `session:${stripped}`;
    }
    return `project-root:${path}`;
  }
  return `session:${stripped}`;
}

function hasWorkspaceScopePrefix(path: string): boolean {
  return path.startsWith("sessions/") || path.startsWith("projects/");
}

function isValidProducedFile(file: ProducedFile): boolean {
  return !!(file.id || file.path);
}

function dedupeProducedFiles(files: ProducedFile[]): ProducedFile[] {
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

function findWorkspaceFileByProducedPath(files: WorkspaceFile[], path: string): WorkspaceFile | undefined {
  const key = producedFileDedupeKey(path);
  if (!key) return undefined;
  return files.find((file) => producedFileDedupeKey(file.path) === key);
}

function hydrateProducedFileIDs(files: ProducedFile[], workspaceFiles: WorkspaceFile[]): ProducedFile[] {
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

function parseWrittenSize(result: string): number | undefined {
  const m = result.match(/^Written (\d+) bytes/);
  return m ? parseInt(m[1], 10) : undefined;
}

interface ChatSession {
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

function generateSessionId() {
  return `s-${Date.now()}-${Math.random().toString(36).slice(2, 8)}`;
}

/** Convert raw history messages into UI ChatMessages, grouping tool calls with results. */
function buildChatMessages(history: ChatHistoryMessage[]): ChatMessage[] {
  const msgs: ChatMessage[] = [];
  let i = 0;
  while (i < history.length) {
    const h = history[i];
    if (h.role === "user") {
      // Surface image attachments on history-loaded user bubbles. The
      // server emits `imageUrls` on user turns whose ContentParts had
      // image_url blocks; map them into UserAttachment entries so the
      // existing bubble renderer (live-send path) handles them with no
      // additional branching.
      const attachments: UserAttachment[] | undefined =
        h.imageUrls && h.imageUrls.length > 0
          ? h.imageUrls.map((url, idx) => ({
              name: `image-${idx + 1}`,
              isImage: true,
              previewUrl: url,
            }))
          : undefined;
      const sender = h.senderName
        ? {
            name: h.senderName,
            avatarUrl: h.senderAvatarUrl,
            id: h.senderId,
            channel: h.senderChannel,
          }
        : undefined;
      msgs.push({ id: `h-${i}`, role: "user", content: h.content || "", timestamp: 0, attachments, sender });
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
        msgs.push({ id: `h-pre-${i}`, role: "agent", content: h.content, timestamp: 0, metadata: h.metadata });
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
        msgs.push({ id: `h-${i}`, role: "agent", content: history[i].content || "", timestamp: 0, metadata: history[i].metadata });
        i++;
      }
    } else if (h.role === "assistant") {
      msgs.push({ id: `h-${i}`, role: "agent", content: h.content || "", timestamp: 0, metadata: h.metadata });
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
function isPendingPlanContent(content: string): boolean {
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
//   /agents/<aid>/chat/                    — fresh loose chat
//   /agents/<aid>/chat/<session>           — open existing chat by id
//   /agents/<aid>/project/<pid>            — fresh chat in a project
//
// Reading from `usePathname()` (instead of accepting props from the
// TodoPanel renders the per-session todo.md the agent maintains as a
// live progress checklist above the conversation. "Current step" is
// the first unchecked item — we surface it as a single line with a
// "<n>/<total>" counter, and the full list expands on click. Hidden
// entirely when no items exist (caller's responsibility — keeps this
// dumb-component pure).
function TodoPanel({ items, active }: { items: TodoItem[]; active: boolean }) {
  const [open, setOpen] = useState(true);
  const total = items.length;
  const doneCount = items.filter((i) => i.done).length;
  const allDone = doneCount === total;
  // First unchecked item is the live "in progress" step. When the
  // checklist is fully checked, fall through to the last item so the
  // collapsed header still says something concrete.
  const currentIdx = allDone ? total - 1 : items.findIndex((i) => !i.done);
  const current = currentIdx >= 0 ? items[currentIdx] : null;
  return (
    // Wrapper keeps the panel aligned with the composer's chat column.
    // Only the inner div carries border/background, so the
    // surrounding chat area stays clean — no full-width strip across
    // the page.
    <div className="shrink-0 px-4 pt-2">
      <div className="mx-auto max-w-4xl">
        <div className="rounded-lg border border-border bg-muted/40 px-3 py-2 shadow-sm">
          <button
            type="button"
            onClick={() => setOpen((v) => !v)}
            className="flex w-full items-center gap-2 text-left text-sm"
            aria-expanded={open}
          >
            {allDone ? (
              <Check className="size-4 shrink-0 text-emerald-600" />
            ) : active ? (
              <div className="size-4 shrink-0 rounded-full border-2 border-amber-500 border-t-transparent animate-spin" />
            ) : (
              // Paused: agent isn't streaming. Show a static amber ring
              // so the "where we are" cue is visible without implying
              // ongoing work.
              <div className="size-4 shrink-0 rounded-full border-2 border-amber-500/70" />
            )}
            <span className="font-medium tabular-nums text-muted-foreground">
              {doneCount}/{total}
            </span>
            <span className="truncate flex-1">
              {current ? current.text : "Plan checklist"}
            </span>
            {open ? (
              <ChevronDown className="size-4 shrink-0 text-muted-foreground" />
            ) : (
              <ChevronRight className="size-4 shrink-0 text-muted-foreground" />
            )}
          </button>
          {open && (
            <ol className="mt-2 space-y-1 border-t border-border/60 pt-2 text-sm">
              {items.map((it, i) => {
                const isCurrent = i === currentIdx && !it.done;
                return (
                  <li
                    key={i}
                    className={
                      "flex items-start gap-2 rounded px-1.5 py-0.5 " +
                      (isCurrent ? "bg-amber-500/10" : "")
                    }
                  >
                    {it.done ? (
                      <Check className="mt-0.5 size-3.5 shrink-0 text-emerald-600" />
                    ) : isCurrent ? (
                      active ? (
                        <div className="mt-0.5 size-3.5 shrink-0 rounded-full border-2 border-amber-500 border-t-transparent animate-spin" />
                      ) : (
                        <div className="mt-0.5 size-3.5 shrink-0 rounded-full border-2 border-amber-500/70" />
                      )
                    ) : (
                      <div className="mt-1 size-2.5 shrink-0 rounded-full border border-muted-foreground/40" />
                    )}
                    <span
                      className={
                        (it.done ? "line-through text-muted-foreground/70 " : "") +
                        (isCurrent ? "font-medium" : "")
                      }
                    >
                      {it.text}
                    </span>
                  </li>
                );
              })}
            </ol>
          )}
        </div>
      </div>
    </div>
  );
}

// page tree) is what lets the component instance survive sidebar
// navigations — sessionId / projectId become reactive values that
// update in place rather than gating a remount.
function parseAgentRoute(pathname: string): {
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

export function ChatScreen() {
  const router = useRouter();
  const pathname = usePathname();
  const searchParams = useSearchParams();
  // When `?actAs=<uid>` is in the URL, this chat is being opened by a
  // super_admin viewing another user's session (read-only by middleware).
  // Forces the composer into a disabled state and surfaces a banner so
  // the admin can't try to type and get a silent 403.
  const actAsUserId = searchParams?.get("actAs") || "";
  const isActAsView = !!actAsUserId;
  const { sessionId: urlSessionId, projectId: urlProjectId } = useMemo(
    () => parseAgentRoute(routePath(pathname)),
    [pathname],
  );
  // Reactive: re-derives from pathname so switching agents (sidebar
  // dropdown, browser back/forward) immediately updates downstream
  // fetches. The previous useState(() => ...) flavor froze the id at
  // mount, so background loads kept hitting the old agent and the
  // panel showed stale history under the new URL.
  const selectedAgent = useAgentIdFromURL();
  const [agentName, setAgentName] = useState<string>("");
  // Resolved metadata for `urlProjectId`, surfaced as the
  // empty-state info card on /agents/<aid>/project/<pid>. Null until
  // the fetch lands; the card hides while loading rather than
  // flashing a placeholder.
  const [projectInfo, setProjectInfo] = useState<{
    id: string;
    name: string;
    description?: string;
    updatedAt?: string;
    createdAt?: string;
  } | null>(null);
  const [sessionId, setSessionId] = useState<string>(
    () => urlSessionId || generateSessionId(),
  );
  const [sessions, setSessions] = useState<ChatSession[]>([]);
  const [input, setInput] = useState("");

  // ── Per-session state via external store ──────────────────────────────────
  // All stream callbacks (sendChatStream, SSE) capture their sessionId at
  // call time and write to the store with that id. This means background
  // sessions continue accumulating their own state while a different session
  // is displayed — no more bleed between sessions.
  const subscribeActiveSession = useCallback(
    (notify: () => void) => chatSessionStore.subscribeSession(sessionId, notify),
    [sessionId],
  );
  const getActiveSnapshot = useCallback(
    () => chatSessionStore.getSession(sessionId),
    [sessionId],
  );
  const {
    messages,
    sending,
    loadedSessionId,
    todoItems,
    todoVisible,
    subagentProgress,
    streamingMsgId,
  } = useSyncExternalStore(subscribeActiveSession, getActiveSnapshot);
  const [copiedId, setCopiedId] = useState<string | null>(null);
  const [filesSheetOpen, setFilesSheetOpen] = useState(false);
  const [sessionTitle, setSessionTitle] = useState<string>("");
  const [attachments, setAttachments] = useState<File[]>([]);
  // Lightbox for clicking either an attachment thumbnail (compose box)
  // or an inline image in a sent message bubble. `null` = closed.
  const [lightboxSrc, setLightboxSrc] = useState<string | null>(null);
  // Object URLs for image attachments in the compose box. Keyed by file
  // index so we can revoke on remove without re-computing for every
  // chip on every keystroke. Re-derived whenever `attachments` changes.
  const attachmentPreviews = useMemo(
    () =>
      attachments.map((f) =>
        f.type.startsWith("image/") ? URL.createObjectURL(f) : null,
      ),
    [attachments],
  );
  useEffect(() => {
    return () => {
      for (const url of attachmentPreviews) if (url) URL.revokeObjectURL(url);
    };
  }, [attachmentPreviews]);
  const messagesEndRef = useRef<HTMLDivElement>(null);
  const messagesScrollRef = useRef<HTMLDivElement>(null);
  // Auto-scroll only when the user is already pinned to the bottom.
  // Toggled false the moment they scroll up so streaming agent output
  // can't yank them back down mid-read, then flipped back to true once
  // they return to the bottom (or hit the "scroll to latest" button).
  const stickToBottomRef = useRef(true);
  const textareaRef = useRef<HTMLTextAreaElement>(null);
  const fileInputRef = useRef<HTMLInputElement>(null);

  // NOTE: maxSeqRef, subscribeSinceRef, transientBubbleIdRef,
  // streamingMsgIdRef, and abortRef have been moved to the per-session
  // internal state in chatSessionStore (accessed via
  // chatSessionStore.getInternal(sessionId)). This ensures that two
  // concurrently-streaming sessions never share bookkeeping state.

  // Slash-command menu state. The menu opens when the textarea holds a
  // token beginning with `/` at the caret; selecting a skill swaps that
  // token for `/<skill-name> `, leaving the cursor after the space so the
  // user can keep typing their prompt.
  const [skills, setSkills] = useState<SkillInfo[]>([]);
  const [slashOpen, setSlashOpen] = useState(false);
  const [slashQuery, setSlashQuery] = useState("");
  const [slashIndex, setSlashIndex] = useState(0);

  useEffect(() => {
    getSkills().then(setSkills).catch(() => setSkills([]));
  }, []);

  // Reset chat-pane state when the active agent changes. Without
  // this, switching agents from the sidebar would briefly render the
  // previous agent's history / sessions / title under the new URL
  // until the load effects below replaced them. Clearing eagerly is
  // cheaper than threading a "loading" flag through every render.
  // We deliberately keep `input` so a half-typed message survives an
  // accidental agent switch.
  const lastAgentRef = useRef(selectedAgent);
  useEffect(() => {
    if (lastAgentRef.current === selectedAgent) return;
    lastAgentRef.current = selectedAgent;
    // Reset visible chat state for the current session — the new agent
    // will have different history. Use the store so the reset is
    // session-scoped and any in-flight background stream for the previous
    // agent's session is not affected.
    chatSessionStore.resetSession(sessionId);
    setSessions([]);
    setSessionTitle("");
    setAgentName("");
    setAttachments([]);
  }, [selectedAgent, sessionId]);

  // Resolve the agent's display name once. The chat title and any
  // future header bits should show "Chat with My Helper", not the
  // opaque agt_xxx id. Uses /api/agents/{id} (owner or super_admin) so
  // an admin viewing another user's agent still gets the real name —
  // /api/agents (list) is owner-scoped and would miss it.
  useEffect(() => {
    if (!selectedAgent) return;
    let aborted = false;
    getAgent(selectedAgent)
      .then((a) => {
        if (aborted) return;
        setAgentName(a?.name || a?.id || selectedAgent);
      })
      .catch(() => {
        if (!aborted) setAgentName(selectedAgent);
      });
    return () => {
      aborted = true;
    };
  }, [selectedAgent]);

  // Resolve project name for the hero title when the URL points at a
  // project's empty new-chat state. Cheap enough to do via listProjects
  // — projects per (user, agent) is small and the sidebar has already
  // warmed the network cache.
  useEffect(() => {
    if (!selectedAgent || !urlProjectId) {
      setProjectInfo(null);
      return;
    }
    let aborted = false;
    listProjects(selectedAgent)
      .then((list) => {
        if (aborted) return;
        const p = list.find((x) => x.id === urlProjectId);
        setProjectInfo(p ?? null);
      })
      .catch(() => {
        if (!aborted) setProjectInfo(null);
      });
    return () => {
      aborted = true;
    };
  }, [selectedAgent, urlProjectId]);

  // Detect whether the caret is inside a /token and, if so, what's been
  // typed after the slash. Cheap enough to run every keystroke.
  const slashContext = (value: string, caret: number): { start: number; query: string } | null => {
    const before = value.slice(0, caret);
    // Require the slash to be at start-of-message or preceded by whitespace
    // so paths / URLs with slashes don't trigger the menu.
    const match = /(^|\s)\/([\w-]*)$/.exec(before);
    if (!match) return null;
    return { start: caret - match[2].length - 1, query: match[2] };
  };

  // Merged command + skill list for the slash menu. Commands first so
  // built-ins are easy to find; query matches both name and description.
  // Cap at 8 to keep the popover from outgrowing the composer.
  const filteredItems = useMemo((): SlashItem[] => {
    if (!slashOpen) return [];
    const q = slashQuery.toLowerCase();
    const match = (name: string, desc: string) =>
      !q || name.toLowerCase().includes(q) || desc.toLowerCase().includes(q);
    const cmds: SlashItem[] = BUILTIN_COMMANDS
      .filter((c) => match(c.name, c.description))
      .map((c) => ({ kind: "command" as const, ...c }));
    const sks: SlashItem[] = skills
      .filter((s) => match(s.name, s.description || ""))
      .map((s) => ({ kind: "skill" as const, ...s }));
    return [...cmds, ...sks].slice(0, 8);
  }, [slashOpen, slashQuery, skills]);

  const selectItem = useCallback(
    (item: SlashItem) => {
      const el = textareaRef.current;
      if (!el) return;
      const caret = el.selectionStart ?? input.length;
      const ctx = slashContext(input, caret);
      if (!ctx) return;
      const before = input.slice(0, ctx.start);
      const after = input.slice(caret);
      const insert = `/${item.name} `;
      const next = before + insert + after;
      setInput(next);
      setSlashOpen(false);
      setSlashQuery("");
      setSlashIndex(0);
      requestAnimationFrame(() => {
        const pos = before.length + insert.length;
        el.focus();
        el.setSelectionRange(pos, pos);
      });
    },
    [input],
  );

  // Load sessions when agent changes
  const loadSessions = useCallback((agentId: string) => {
    getChatSessions(agentId)
      .then((list) => {
        const safeList = list || [];
        setSessions(safeList);
        // Piggyback fresh data on the sessions-changed event so AppSidebar
        // can update its list without issuing a duplicate API request.
        if (typeof window !== "undefined") {
          window.dispatchEvent(
            new CustomEvent("fastclaw:sessions-changed", {
              // eslint-disable-next-line @typescript-eslint/no-explicit-any
              detail: { agentId, sessions: safeList as any[] },
            }),
          );
        }
      })
      .catch(() => setSessions([]));
  }, []);

  useEffect(() => {
    if (!selectedAgent) return;
    loadSessions(selectedAgent);
  }, [selectedAgent, loadSessions]);

  // Live + replay subscription. Two jobs:
  //
  //   1. Cron-fired (and other async) plain text messages routed
  //      through the server's WebChannel — these arrive with shape
  //      { text } and get appended as a new agent bubble.
  //
  //   2. Resume-on-reload of a turn that was in flight when the user
  //      refreshed. The server replays chat_events with seq > since
  //      and then keeps the connection live for new events. These
  //      arrive with ChatStreamEvent shape ({ seq, type, data }).
  //
  // Dedupe across this connection AND the parallel POST sendChatStream
  // (both subscribe to the same hub server-side) by skipping events
  // whose seq is <= the session's maxSeq in the store.
  //
  // NOTE: `loadedSessionId` comes from the active session's store state
  // (via useSyncExternalStore). Changing from null → sessionId causes
  // React to re-render and re-evaluate this effect's deps, which gates
  // the EventSource open until after the history cursor is set.
  useEffect(() => {
    if (!selectedAgent || !sessionId) return;
    // Wait for the history fetch to land for THIS sessionId before
    // opening the SSE — see the loadedSessionId gate comment.
    if (loadedSessionId !== sessionId) return;

    // Capture the session id at effect-creation time. All store writes
    // use this captured `sid` so this handler correctly targets its own
    // session even if the user switches away while an event is in flight.
    const sid = sessionId;
    const since = chatSessionStore.getInternal(sid).subscribeSince;
    const url = apiURL(`/api/chat/subscribe?agentId=${encodeURIComponent(selectedAgent)}&sessionId=${encodeURIComponent(sid)}&since=${since}`);
    const es = new EventSource(url, { withCredentials: true });
    es.onmessage = (ev) => {
      let data: {
        seq?: number;
        type?: string;
        text?: string;
        data?: {
          content?: string;
          message?: string;
            reason?: string;
            maxIterations?: number;
          metadata?: ToolResultMetadata;
          // ephemeral:true marks slash-command replies that are NOT written to
          // session_messages; subscribe handler skips transientBubbleId for them.
          ephemeral?: boolean;
          // subagent_progress fields
          iteration?: number;
          max?: number;
          phase?: "thinking" | "running" | "final-delivery" | "done";
          tools?: string[];
        };
      };
      try {
        data = JSON.parse(ev.data);
      } catch {
        return;
      }
      // Shape A: ChatStreamEvent (in-flight turn deltas).
      if (typeof data.type === "string") {
        const seq = typeof data.seq === "number" ? data.seq : -1;
        const sInternal = chatSessionStore.getInternal(sid);
        if (seq >= 0 && seq <= sInternal.maxSeq) return; // already rendered via POST stream
        // CAREFUL: do NOT bump maxSeq before the switch. This handler
        // intentionally drops tool_call / tool_result during catch-up
        // (the post-`done` history reload renders them properly) — but
        // a pre-switch bump would mark those seqs as "rendered" and the
        // parallel POST sendChatStream callback would dedup-skip the
        // very same events when it tries to actually render them. Bump
        // only inside cases that really took ownership of this seq.
        const claim = () => {
          if (seq >= 0) chatSessionStore.getInternal(sid).maxSeq = seq;
        };
        switch (data.type) {
          case "content": {
            const content = data.data?.content || "";
            const meta = data.data?.metadata;
            if (!content && !meta) break;
            // __NEW_SESSION__ is a control signal handled entirely by
            // the POST stream callback (handleNewChat + navigation).
            // Subscribe must never render it as a visible bubble, and
            // must NOT claim the seq — claiming would mark it as seen
            // and cause the POST stream dedup to skip handleNewChat().
            if (content === "__NEW_SESSION__") {
              break;
            }
            // The active POST sendChatStream is rendering this turn
            // via content_delta into streamingMsgId. Both
            // subscriptions sit on the same hub, so the `content`
            // event reaches both handlers; if subscribe wins the
            // race it would create a duplicate transient bubble
            // before the POST callback can dedup. Bail when the
            // POST handler is mid-stream — it will seal the bubble
            // itself when it processes the event.
            //
            // Metadata-only events (no content) still go through so
            // a forced-final-delivery retro-stamp lands.
            if (sInternal.streamingMsgId && content) {
              const id = sInternal.streamingMsgId;
              chatSessionStore.setStreamingMsgId(sid, null);
              claim();
              chatSessionStore.updateMessages(sid, (prev) => {
                const idx = prev.findIndex((m) => m.id === id);
                if (idx < 0) return prev;
                const updated = [...prev];
                updated[idx] = {
                  ...updated[idx],
                  content,
                  metadata: meta ? { ...updated[idx].metadata, ...meta } : updated[idx].metadata,
                };
                return updated;
              });
              break;
            }
            claim();
            chatSessionStore.updateMessages(sid, (prev) => {
              if (sInternal.transientBubbleId) {
                const idx = prev.findIndex((m) => m.id === sInternal.transientBubbleId);
                if (idx >= 0) {
                  const updated = [...prev];
                  updated[idx] = {
                    ...updated[idx],
                    content: (updated[idx].content || "") + content,
                    metadata: meta ? { ...updated[idx].metadata, ...meta } : updated[idx].metadata,
                  };
                  return updated;
                }
              }
              // Metadata-only retro-stamp event with no transient
              // bubble: attach to the most recent agent bubble so the
              // badge sticks across an active subscribe session.
              if (!content && meta) {
                for (let i = prev.length - 1; i >= 0; i--) {
                  if (prev[i].role === "agent") {
                    const updated = [...prev];
                    updated[i] = { ...updated[i], metadata: { ...updated[i].metadata, ...meta } };
                    return updated;
                  }
                }
                return prev;
              }
              const id = `resume-${Date.now()}-${Math.random().toString(36).slice(2, 7)}`;
              // Slash command replies carry ephemeral:true because they are NOT
              // written to session_messages. Marking such a bubble as transient
              // would cause the `done` history-reload to silently erase it from
              // the UI. For ephemeral content, create the bubble but leave
              // transientBubbleId null so the reload is never triggered.
              if (!data.data?.ephemeral) {
                sInternal.transientBubbleId = id;
              }
              return [...prev, { id, role: "agent", content, timestamp: Date.now(), metadata: meta }];
            });
            break;
          }
          case "error": {
            claim();
            const msg = data.data?.message || "Unknown error";
            chatSessionStore.updateMessages(sid, (prev) => [
              ...prev,
              { id: `e-${Date.now()}`, role: "agent", content: `Error: ${msg}`, timestamp: Date.now() },
            ]);
            break;
          }
          case "turn_terminated": {
            claim();
            const meta = terminationMetadataFromEventData(data.data);
            if (!meta) break;
            chatSessionStore.updateMessages(sid, (prev) =>
              applyTerminationMetadataToMessages(prev, meta, data.data?.message),
            );
            break;
          }
          case "subagent_progress": {
            claim();
            if (data.data?.phase === "done") {
              chatSessionStore.patchSession(sid, { subagentProgress: null });
            } else {
              chatSessionStore.patchSession(sid, {
                subagentProgress: {
                  iteration: data.data?.iteration,
                  max: data.data?.max,
                  phase: data.data?.phase,
                  tools: data.data?.tools,
                },
              });
            }
            break;
          }
          case "steer": {
            claim();
            applySteerEvent(sid, data.data?.content || "");
            break;
          }
          case "done": {
            claim();
            // Defensive clear — content events should already have
            // sealed the streaming bubble, but a turn that errors out
            // before the trailing `content` event lands would leave
            // the id dangling and cause the next turn's first
            // content_delta to write into the stale id.
            chatSessionStore.setStreamingMsgId(sid, null);
            // Only reload history when we actually built a transient
            // bubble from subscribe-replayed content events (i.e. the
            // user reloaded mid-turn and we need to swap the
            // placeholder for the canonical message saved in
            // session_messages). When the active POST stream rendered
            // the turn directly, transient bubble is null — a reload
            // here would clobber any rendered error bubbles too,
            // because LLM-error turns never write an assistant
            // message to session_messages.
            if (sInternal.transientBubbleId) {
              sInternal.transientBubbleId = null;
              getChatHistoryWithCursor(selectedAgent, sid)
                .then(({ history, latestEventSeq }) => {
                  const si = chatSessionStore.getInternal(sid);
                  if (latestEventSeq > si.maxSeq) si.maxSeq = latestEventSeq;
                  si.subscribeSince = latestEventSeq;
                  chatSessionStore.patchSession(sid, {
                    messages: buildChatMessages(history),
                  });
                })
                .catch(() => {});
            }
            // Tell the sidebar to refresh — the new turn may have
            // produced an updated session title.
            if (typeof window !== "undefined") {
              window.dispatchEvent(
                new CustomEvent("fastclaw:sessions-changed", {
                  detail: { agentId: selectedAgent },
                }),
              );
            }
            break;
          }
          // tool_call / tool_result during catch-up are skipped here —
          // the next history reload (on `done`) will render them
          // properly via buildChatMessages.
        }
        return;
      }
      // Shape B: legacy WebChannel { text } — cron-fired async messages.
      const text = data.text || "";
      if (!text) return;
      chatSessionStore.updateMessages(sid, (prev) => [
        ...prev,
        {
          id: `async-${Date.now()}-${Math.random().toString(36).slice(2, 7)}`,
          role: "agent",
          content: text,
          timestamp: Date.now(),
        },
      ]);
    };
    es.onerror = () => {
      // EventSource auto-reconnects on transient errors; only close on
      // unmount. A persistent 404 (session removed, agent gone) will
      // keep flapping but is harmless.
    };
    return () => {
      es.close();
    };
  }, [selectedAgent, sessionId, loadedSessionId]);

  // Reactively swap sessionId when the URL changes underneath us.
  // Three URL transitions matter, all handled by the same branch logic:
  //   - /chat/A → /chat/B               : adopt the new session id
  //   - /chat/A → /chat/ or /project/P  : mint a fresh id, clear messages
  //   - /chat/  → /chat/A               : adopt the session id
  // `prevHadSessionRef` keeps the initial mount from re-minting on top
  // of the id useState() already picked, AND keeps two consecutive
  // no-session URLs (e.g. /chat/ → /project/P/) from churning the id.
  // Messages are cleared on any id change so the in-place swap doesn't
  // briefly show the previous chat's content while the new history
  // fetch is in flight.
  const prevHadSessionRef = useRef(false);
  useEffect(() => {
    if (urlSessionId) {
      prevHadSessionRef.current = true;
      if (urlSessionId !== sessionId) {
        setSessionId(urlSessionId);
        // Messages for the new session will be loaded by the history
        // effect. No need to clear here — the store holds per-session
        // state so switching just changes which session we subscribe to.
      }
      return;
    }
    if (prevHadSessionRef.current) {
      prevHadSessionRef.current = false;
      const newId = generateSessionId();
      setSessionId(newId);
      chatSessionStore.resetSession(newId);
    }
  }, [urlSessionId, sessionId]);

  // Keep the local sessionTitle in sync with the session list. Unknown
  // sessions (brand-new, not saved yet) fall back to empty so the header
  // can render "New chat".
  useEffect(() => {
    const s = sessions.find((x) => x.id === sessionId);
    setSessionTitle(s?.title || s?.preview || "");
  }, [sessionId, sessions]);

  // Channel of the currently-open session, derived from the sessions
  // list. Brand-new web chats don't have a row yet — the fallback to
  // "web" keeps composing enabled for them. IM sessions get a banner +
  // disabled input because composing here would write to the agent's
  // session but never reach the upstream messenger.
  const currentChannel = useMemo<string>(() => {
    const s = sessions.find((x) => x.id === sessionId);
    return s?.channel || "web";
  }, [sessions, sessionId]);
  // isReadOnlyChannel locks the composer for IM-bound sessions (replies
  // must come from the upstream channel). isActAsView locks it when a
  // super_admin opened this URL to inspect another user's chat. Both
  // collapse to the same disabled state on the textarea / send button;
  // the banners differ so the user knows *why*.
  const isReadOnlyChannel = currentChannel !== "web";
  const isReadOnlyView = isReadOnlyChannel || isActAsView;

  const handleRenameTitle = useCallback(
    async (next: string) => {
      const trimmed = next.trim();
      if (!trimmed || !selectedAgent || trimmed === sessionTitle) return;
      setSessionTitle(trimmed);
      try {
        await renameChatSession(selectedAgent, sessionId, trimmed);
      } finally {
        loadSessions(selectedAgent);
        // loadSessions already dispatches fastclaw:sessions-changed with
        // the fresh data — no separate dispatch needed here.
      }
    },
    [selectedAgent, sessionId, sessionTitle, loadSessions],
  );

  // Render the editable title + the workspace-panel toggle into the
  // global sticky header (the chat container injects whatever JSX it
  // wants here, next to the sidebar toggle). The toggle stays wired
  // even when the panel is open so users can collapse it from the
  // same control they used to expand it.
  const headerSlot = useMemo(
    () => (
      <div className="flex flex-1 items-center justify-between gap-2 min-w-0">
        <ChatHeaderTitle
          title={sessionTitle}
          fallback={`Chat with ${agentName || selectedAgent}`}
          onSave={handleRenameTitle}
        />
        <button
          type="button"
          onClick={() => setFilesSheetOpen((v) => !v)}
          className="shrink-0 inline-flex h-8 w-8 items-center justify-center rounded-md transition-colors text-muted-foreground hover:bg-muted/50 hover:text-foreground"
          title={filesSheetOpen ? "Hide workspace" : "Show workspace"}
          aria-pressed={filesSheetOpen}
        >
          {filesSheetOpen ? (
            <X className="h-4 w-4" />
          ) : (
            <FolderOpen className="h-4 w-4" />
          )}
          <span className="sr-only">Toggle workspace</span>
        </button>
      </div>
    ),
    [sessionTitle, agentName, selectedAgent, handleRenameTitle, filesSheetOpen],
  );
  usePageHeader(headerSlot, [headerSlot]);

  // Load history when session changes. After rebuilding messages from
  // server history we also re-attach this session's workspace files to
  // the trailing assistant bubble so the "Your files" panel survives a
  // refresh — server history doesn't carry per-turn file diffs, so we
  // approximate by listing everything under sessions/<sid>/ once and
  // hanging it off the last agent message.
  useEffect(() => {
    if (!selectedAgent || !sessionId) return;

    // Capture the session ID at effect creation time. All store writes in
    // this effect use this captured value so they always target the correct
    // session even if the user switches sessions while the fetch is
    // in-flight.
    const sid = sessionId;

    // Snapshot whether this session has an active stream RIGHT NOW.
    // If so we must not clobber the live bubbles or clear progress state —
    // handleSend is still writing into the store for this session.
    const activelyStreaming = chatSessionStore.getSession(sid).sending;

    // Reset internal bookkeeping for this session (seq dedup, SSE cursor,
    // transient bubble). These live in the store's internal map so they
    // are session-scoped and won't bleed across sessions.
    const internal = chatSessionStore.getInternal(sid);
    // Increment the history generation counter so any in-flight fetch for
    // this same session (e.g. from a rapid A → B → A switch) self-aborts.
    const gen = ++internal.historyGen;
    internal.maxSeq = -1;
    internal.subscribeSince = -1;
    internal.transientBubbleId = null;

    // Close the SSE gate (will reopen once the history fetch sets the
    // correct subscribeSince cursor). For an active stream we still close
    // and reopen so the SSE reconnects with the right since= value, but
    // we intentionally leave the progress state intact.
    chatSessionStore.patchSession(sid, {
      loadedSessionId: null,
      // Only wipe progress state when nothing is actively running.
      // If the user switches away and back mid-stream we must keep the
      // todo panel, subagent indicator, and streamed messages visible.
      ...(!activelyStreaming && {
        todoItems: [],
        todoVisible: false,
        subagentProgress: null,
      }),
    });

    // Refresh todo.md alongside the history fetch — but never overwrite
    // a live todo state mid-stream.
    getChatTodo(selectedAgent, sid)
      .then((todo) => {
        if (chatSessionStore.getInternal(sid).historyGen !== gen) return;
        if (chatSessionStore.getSession(sid).sending) return; // stream owns todo state
        chatSessionStore.patchSession(sid, { todoItems: todo.items });
      })
      .catch(() => {});

    getChatHistoryWithCursor(selectedAgent, sid)
      .then(async ({ history, latestEventSeq }) => {
        // Superseded by a newer fetch for the same session.
        if (chatSessionStore.getInternal(sid).historyGen !== gen) return;
        const internal2 = chatSessionStore.getInternal(sid);
        if (latestEventSeq > internal2.maxSeq) internal2.maxSeq = latestEventSeq;
        internal2.subscribeSince = latestEventSeq;

        // CRITICAL: if the session is actively streaming, do NOT replace
        // the messages array with stale DB history. The handleSend callback
        // is still writing live deltas to the store via captured bubble IDs;
        // overwriting messages here destroys those IDs so all subsequent
        // updateMessages calls become silent no-ops, leaving the user
        // staring at old history (possibly with a previous "(stopped)" entry).
        // Just open the SSE gate so it reconnects with the correct cursor.
        if (chatSessionStore.getSession(sid).sending) {
          chatSessionStore.patchSession(sid, { loadedSessionId: sid });
          return;
        }

        if (!history || history.length === 0) {
          chatSessionStore.patchSession(sid, {
            messages: [],
            loadedSessionId: sid,
          });
          return;
        }
        const built = buildChatMessages(history);
        // NOTE: we intentionally do NOT attach workspace files to history messages
        // on session reload. Calling listAgentFiles here returns ALL session files
        // (including user-uploaded inputs), which causes two bugs:
        //   1. Files from other turns appear under the wrong agent bubble.
        //   2. User-uploaded inputs appear as agent-produced output in "YOUR FILES".
        // The inline "YOUR FILES" panel is only populated on the live-send path
        // where a pre/post-turn diff correctly isolates agent-produced files.
        // The WorkspacePanel sidebar already shows all session files accurately.
        chatSessionStore.patchSession(sid, {
          messages: built,
          loadedSessionId: sid,
        });
        stickToBottomRef.current = true;
        setTimeout(() => {
          messagesEndRef.current?.scrollIntoView({ behavior: "auto" });
        }, 0);
      })
      .catch(() => {
        if (chatSessionStore.getInternal(sid).historyGen !== gen) return;
        if (chatSessionStore.getSession(sid).sending) {
          // Stream is still live — just open the SSE gate without touching messages.
          chatSessionStore.getInternal(sid).subscribeSince = 0;
          chatSessionStore.patchSession(sid, { loadedSessionId: sid });
          return;
        }
        chatSessionStore.patchSession(sid, {
          messages: [],
          loadedSessionId: sid,
        });
        // History fetch failed — open the SSE anyway so live events
        // still flow, but use seq=0 instead of -1 so we don't trigger a
        // full server-side replay as a side effect.
        chatSessionStore.getInternal(sid).subscribeSince = 0;
      });
  }, [selectedAgent, sessionId]);

  useEffect(() => {
    if (!stickToBottomRef.current) return;
    messagesEndRef.current?.scrollIntoView({ behavior: "auto" });
  }, [messages]);

  // Watch the scroll container so we know whether to keep auto-scrolling
  // as new content arrives. 64px slack absorbs streaming jitter — without
  // it, a single token append can push the bottom past the viewport and
  // flip us off "sticky" for one tick before the next auto-scroll fires.
  useEffect(() => {
    const el = messagesScrollRef.current;
    if (!el) return;
    const onScroll = () => {
      const distance = el.scrollHeight - el.scrollTop - el.clientHeight;
      stickToBottomRef.current = distance <= 64;
    };
    el.addEventListener("scroll", onScroll, { passive: true });
    return () => el.removeEventListener("scroll", onScroll);
  }, []);

  useEffect(() => {
    const el = textareaRef.current;
    if (el) {
      el.style.height = "auto";
      el.style.height = Math.min(el.scrollHeight, 200) + "px";
    }
  }, [input]);

  // applySteerEvent renders a server "steer" echo as a user bubble,
  // reconciling against the optimistic pendingSteer bubble (if any) so
  // the message isn't duplicated. seq-dedup is already applied upstream
  // by both event consumers.
  // Takes an explicit `sid` so the SSE handler and sendChatStream callback
  // both target the correct session rather than the currently-active one.
  const applySteerEvent = useCallback((sid: string, content: string) => {
    if (!content) return;
    chatSessionStore.updateMessages(sid, (prev) => {
      const idx = prev.findIndex(
        (m) => m.role === "user" && m.pendingSteer && m.content === content,
      );
      if (idx >= 0) {
        const updated = [...prev];
        updated[idx] = { ...updated[idx], pendingSteer: undefined };
        return updated;
      }
      return [
        ...prev,
        { id: `s-${Date.now()}-${Math.random().toString(36).slice(2, 6)}`, role: "user", content, timestamp: Date.now() },
      ];
    });
  }, []);

  const handleSend = useCallback(async (overrideText?: string, force?: boolean) => {
    // overrideText lets caller post a message that didn't come from
    // the composer (e.g. the plan-approval button clicking "go"). When
    // present it bypasses the input field entirely — composer state
    // stays as the user left it. force bypasses the in-flight guard;
    // used by the steer 409 fallback (server confirmed no active turn).
    const composerText = (overrideText ?? input).trim();
    const text = composerText;
    // Allow sending with attachments only (no text), but require at least one.
    if ((!text && attachments.length === 0) || !selectedAgent || (sending && !force)) return;

    // Capture the sessionId at dispatch time. All store writes below use
    // this `sid` so the callback always targets THIS session even if the
    // user switches sessions while the request is in-flight.
    const sid = sessionId;

    // `/project/<pid>` is the lazy-create marker the sidebar dropped
    // us at. Captured here so it can ride the first chat request body;
    // once the session row exists, project_id is on the row and the URL
    // drops back to the bare chat form.
    const projectIdHint = urlProjectId;

    // Pin the sessionId into the URL on the first send so a refresh
    // keeps the user in the same conversation. We use the native
    // History API instead of `router.replace` because output:'export'
    // only pre-renders the `_` placeholder for /chat/[session]; a
    // router.replace to the real sid triggers an RSC fetch that the
    // SPA fallback can't satisfy, and Next falls back to a hard
    // window.location navigation — which kills the in-flight stream
    // we're about to start. Next 16's app-router patches
    // history.replaceState to dispatch ACTION_RESTORE, so usePathname /
    // useSearchParams (and the sidebar's navigateOnce dedupe that
    // derives from them) still see the new URL.
    const target = `/agents/${selectedAgent}/chat/${sid}/`;
    if (routePath(pathname) !== target) {
      window.history.replaceState(null, "", appPath(target));
    }

    // Upload attachments first so the agent can read them by name on its
    // first turn. Files land at sessions/<sid>/<basename> in the workspace
    // store, which is the same dir the docker sandbox bind-mounts as
    // /workspace. We also (a) build user-bubble preview metadata so images
    // render inline in the user's bubble without waiting on the server
    // round-trip, and (b) read images as data URLs so vision-capable
    // models receive them as image_url content parts.
    const filesToUpload = attachments;
    setAttachments([]);

    let userBubbleAttachments: UserAttachment[] = [];
    let imageDataUrls: string[] = [];

    if (filesToUpload.length > 0) {
      userBubbleAttachments = filesToUpload.map((f) => ({
        name: f.name,
        isImage: f.type.startsWith("image/"),
        previewUrl: f.type.startsWith("image/") ? URL.createObjectURL(f) : undefined,
      }));

      try {
        await uploadAgentFiles(selectedAgent, sid, filesToUpload);
      } catch (err) {
        chatSessionStore.updateMessages(sid, (prev) => [
          ...prev,
          { id: `e-${Date.now()}`, role: "agent", content: `File upload failed: ${err instanceof Error ? err.message : "unknown error"}`, timestamp: Date.now() },
        ]);
        return;
      }

      // Read each image as a base64 data URL. We do this AFTER upload —
      // upload only needs the File object; data URL conversion is for the
      // provider call. Done in parallel for snappy UX on multi-attach.
      imageDataUrls = (
        await Promise.all(
          filesToUpload.map(async (f) => {
            if (!f.type.startsWith("image/")) return null;
            return await new Promise<string | null>((resolve) => {
              const reader = new FileReader();
              reader.onload = () => resolve(typeof reader.result === "string" ? reader.result : null);
              reader.onerror = () => resolve(null);
              reader.readAsDataURL(f);
            });
          }),
        )
      ).filter((s): s is string => !!s);
    }
    // Build the prompt actually sent to the model. Images travel as
    // `imageUrls` for vision, but the model also needs the on-disk path
    // for skills like image-tool that take `input: "/workspace/<file>"`.
    // We prepend `[Attached: /workspace/<name>]` lines for that — the
    // server's StripAttachedPrefix removes them on history read so user
    // bubbles, page titles, and sidebar previews stay clean.
    const attachedPaths = filesToUpload.map((f) => `/workspace/${f.name}`);
    const breadcrumb = attachedPaths
      .map((p) => `[Attached: ${p}]`)
      .join("\n");
    const fullText = breadcrumb
      ? (text ? `${breadcrumb}\n${text}` : breadcrumb)
      : text;

    // Only clear the composer when the send came from it. Override
    // sends (plan-approval button etc.) leave whatever the user was
    // typing alone.
    if (overrideText === undefined) {
      setInput("");
    }
    chatSessionStore.patchSession(sid, { todoVisible: false });
    // Sending always means "I want to see what happens next" — re-pin
    // to bottom even if the user had scrolled up to read earlier in the
    // conversation.
    stickToBottomRef.current = true;
    chatSessionStore.updateMessages(sid, (prev) => [
      ...prev,
      {
        id: `u-${Date.now()}`,
        role: "user",
        content: text, // bubble shows text only; attachments rendered separately above
        timestamp: Date.now(),
        attachments: userBubbleAttachments.length > 0 ? userBubbleAttachments : undefined,
      },
    ]);
    chatSessionStore.patchSession(sid, { sending: true });
    const ac = new AbortController();
    chatSessionStore.getInternal(sid).abort = ac;

    // Snapshot the workspace before the turn so `done` can attach files
    // newly created by exec. Existing files are intentionally not attached
    // from this diff: delete/sync churn can refresh catalog timestamps for
    // unrelated survivors, which would make old files appear as this turn's
    // output. Explicit file tools are still tracked separately in turnFiles.
    const preTurnFilesPromise = listAgentFiles(selectedAgent, sid, projectIdHint)
      .then((items) => {
        return new Set(items.map((f) => f.path));
      })
      .catch(() => new Set<string>());

    let curGroupId = "";
    let curCalls: { id: string; name: string; arguments: string; result?: string; metadata?: ToolResultMetadata }[] = [];
    let curContent = "";
    // sInternal is the session's mutable bookkeeping object. Captured once
    // here so the callback closure always accesses the same object even if
    // the user switches sessions and the store re-creates the snapshot for
    // a different session.
    const sInternal = chatSessionStore.getInternal(sid);

    const startNewGroup = () => {
      curGroupId = `tg-${Date.now()}-${Math.random().toString(36).slice(2, 6)}`;
      curCalls = [];
      curContent = "";
      chatSessionStore.setStreamingMsgId(sid, null);
    };
    startNewGroup();

    const turnFiles: ProducedFile[] = [];
    const seenPaths = new Set<string>();

    try {
      await sendChatStream(selectedAgent, sid, fullText, (evt: ChatStreamEvent) => {
        // __NEW_SESSION__ is a navigation control signal that MUST be
        // handled by this POST stream callback. Check it before the
        // seq-dedup gate — subscribe's `done` handler claims a higher
        // seq (done_seq > content_seq), which would cause dedup to skip
        // this event and leave handleNewChat() never called.
        if (evt.type === "content" && evt.data?.content === "__NEW_SESSION__") {
          handleNewChat();
          loadSessions(selectedAgent);
          return;
        }
        // Dedup against /api/chat/subscribe SSE, which subscribes to
        // the same chat-events hub server-side. Whichever path arrives
        // first renders; the other skips. seq < 0 means persistence
        // failed for this event — fall through and accept the
        // possibility of a double-render rather than dropping the
        // event entirely.
        if (typeof evt.seq === "number" && evt.seq >= 0) {
          if (evt.seq <= sInternal.maxSeq) return;
          sInternal.maxSeq = evt.seq;
        }
        switch (evt.type) {
          case "content_delta": {
            // Incremental token chunk from the provider. Append to the
            // in-flight assistant bubble — create one on the first
            // delta of a round (and after a tool-group split). The
            // final `content` event still arrives with the full text
            // when the turn completes so refresh / replay paths stay
            // intact even though deltas aren't persisted.
            const delta = evt.data?.delta || "";
            if (!delta) break;
            if (curCalls.length > 0 && !sInternal.streamingMsgId) {
              // Content after tool calls = new round; reset state so
              // the new bubble is its own message, not appended onto
              // the previous tool-group's thinking text.
              startNewGroup();
            }
            curContent += delta;
            if (!sInternal.streamingMsgId) {
              const id = `a-${Date.now()}-${Math.random().toString(36).slice(2, 6)}`;
              chatSessionStore.setStreamingMsgId(sid, id);
              chatSessionStore.appendMessage(sid, { id, role: "agent", content: delta, timestamp: Date.now() });
            } else {
              const id = sInternal.streamingMsgId;
              chatSessionStore.updateMessageAt(sid, -1, (m) =>
                m.id === id ? { ...m, content: (m.content || "") + delta } : m
              );
            }
            break;
          }
          case "content": {
            const content = evt.data?.content || "";
            const meta = evt.data?.metadata;
            // If the bubble was already streamed in via content_delta,
            // the final `content` carries the same text — just seal
            // the in-flight ID, optionally attach metadata, and skip
            // creating a duplicate bubble.
            if (sInternal.streamingMsgId) {
              const id = sInternal.streamingMsgId;
              chatSessionStore.setStreamingMsgId(sid, null);
              if (content || meta) {
                chatSessionStore.updateMessages(sid, (prev) => {
                  const idx = prev.findIndex((m) => m.id === id);
                  if (idx < 0) return prev;
                  const updated = [...prev];
                  updated[idx] = {
                    ...updated[idx],
                    content: content || updated[idx].content,
                    metadata: meta ? { ...updated[idx].metadata, ...meta } : updated[idx].metadata,
                  };
                  return updated;
                });
              }
              curContent = content;
              break;
            }
            // Metadata-only event with empty content: the backend uses
            // this to retro-stamp the previous bubble (e.g. for the
            // streaming forced-final-delivery path where chunks flow
            // through a separate channel and the metadata follows after).
            // Apply to the last agent message instead of creating an
            // empty new bubble.
            if (!content && meta) {
              chatSessionStore.updateMessages(sid, (prev) => {
                for (let i = prev.length - 1; i >= 0; i--) {
                  if (prev[i].role === "agent") {
                    const updated = [...prev];
                    updated[i] = { ...updated[i], metadata: { ...updated[i].metadata, ...meta } };
                    return updated;
                  }
                }
                return prev;
              });
              break;
            }
            if (curCalls.length > 0) {
              // Content after tool calls = new round. Finalize current group, start fresh.
              startNewGroup();
            }
            // Store as thinking content (may become part of next tool-group, or stay as final answer)
            curContent = content;
            chatSessionStore.updateMessages(sid, (prev) => [
              ...prev,
              { id: `a-${Date.now()}`, role: "agent", content, timestamp: Date.now(), metadata: meta },
            ]);
            break;
          }
          case "tool_call": {
            // The in-flight streamed bubble (if any) is about to be
            // converted into a tool-group by the existing "replace
            // last agent message" logic below. Clear the streaming
            // ID so a subsequent content_delta on the next round
            // spawns a fresh bubble instead of writing into the
            // now-defunct ID.
            chatSessionStore.setStreamingMsgId(sid, null);
            // New round starts if every tool in the current group has
            // already resolved. Without this, two assistant turns that
            // happen back-to-back with no intervening content event get
            // merged into one visual group live — inconsistent with the
            // refresh path (buildChatMessages) which correctly splits
            // per assistant message.
            if (curCalls.length > 0 && curCalls.every((c) => c.result !== undefined)) {
              startNewGroup();
            }
            curCalls.push({
              id: evt.data?.id || "",
              name: evt.data?.name || "",
              arguments: evt.data?.arguments || "{}",
            });
            const groupId = curGroupId;
            const calls = [...curCalls];
            chatSessionStore.updateMessages(sid, (prev) => {
              // Update existing tool-group for this round (additional
              // tool_call within the same assistant turn).
              const idx = prev.findIndex((m) => m.id === groupId);
              if (idx >= 0) {
                const updated = [...prev];
                updated[idx] = { ...updated[idx], toolCalls: calls };
                return updated;
              }
              // Leave any streamed agent bubble in place — don't fold
              // its text into the tool-group. Mirrors the split applied
              // in buildChatMessages on history reload, so live and
              // reloaded views stay consistent.
              return [
                ...prev,
                { id: groupId, role: "tool-group" as const, content: "", timestamp: Date.now(), toolCalls: calls },
              ];
            });
            break;
          }
          case "tool_result": {
            const tc = curCalls.find((c) => c.id === (evt.data?.id || ""));
            const resultText = evt.data?.result || "";
            if (tc) {
              tc.result = resultText;
              if (evt.data?.metadata) tc.metadata = evt.data.metadata;
            }
            // Track successful write_file calls that landed in the workspace
            // (i.e. a relative path that isn't a system identity file).
            if (tc && tc.name === "write_file" && /^Written \d+ bytes/.test(resultText)) {
              try {
                const args = JSON.parse(tc.arguments);
                const p: string = typeof args?.path === "string" ? args.path : "";
                if (p && !p.startsWith("/") && shouldSurfaceWorkspaceFile(p) && !seenPaths.has(p)) {
                  seenPaths.add(p);
                  turnFiles.push({ id: "", path: p, size: parseWrittenSize(resultText) });
                }
              } catch { /* ignore bad args */ }
            }
            // Refresh the todo panel whenever a file-mutation tool just
            // touched todo.md. We inspect arguments rather than poll on
            // every tool_result so the network cost stays proportional
            // to actual updates (a long run with 50 web_search calls
            // doesn't trigger 50 refetches).
            if (tc && (tc.name === "write_file" || tc.name === "edit_file" || tc.name === "apply_patch")) {
              try {
                const args = JSON.parse(tc.arguments);
                const path: string =
                  (typeof args?.path === "string" ? args.path : "") ||
                  (typeof args?.file_path === "string" ? args.file_path : "");
                if (path && /(^|\/)todo\.md$/i.test(path)) {
                  chatSessionStore.patchSession(sid, { todoVisible: true });
                  getChatTodo(selectedAgent, sid)
                    .then((todo) => chatSessionStore.patchSession(sid, { todoItems: todo.items }))
                    .catch(() => {});
                }
              } catch { /* ignore bad args */ }
            }
            const groupId2 = curGroupId;
            const calls2 = [...curCalls];
            chatSessionStore.updateMessages(sid, (prev) => {
              const idx = prev.findIndex((m) => m.id === groupId2);
              if (idx < 0) return prev;
              const updated = [...prev];
              updated[idx] = { ...updated[idx], toolCalls: calls2 };
              return updated;
            });
            break;
          }
          case "subagent_progress": {
            // Subagent emitted a heartbeat. Stored as a single
            // "current run state" since delegate_task is registered
            // serial — only one subagent in flight at any time.
            // phase="done" clears the indicator.
            if (evt.data?.phase === "done") {
              chatSessionStore.patchSession(sid, { subagentProgress: null });
            } else {
              chatSessionStore.patchSession(sid, {
                subagentProgress: {
                  iteration: evt.data?.iteration,
                  max: evt.data?.max,
                  phase: evt.data?.phase,
                  tools: evt.data?.tools,
                },
              });
            }
            break;
          }
          case "steer": {
            // A message the user injected mid-turn was folded into the
            // running turn server-side. Render it as a user bubble
            // (reconciled against the optimistic pendingSteer bubble).
            applySteerEvent(sid, evt.data?.content || "");
            break;
          }
          case "error": {
            // Surface backend errors as a chat bubble. Without this the
            // turn just hangs — the model failed (provider 4xx/5xx,
            // serialization mismatch, etc.) and the only signal was a
            // gateway log line the user can't see.
            const msg = evt.data?.message || "Unknown error";
            chatSessionStore.updateMessages(sid, (prev) => [
              ...prev,
              { id: `e-${Date.now()}`, role: "agent", content: `Error: ${msg}`, timestamp: Date.now() },
            ]);
            break;
          }
          case "turn_terminated": {
            const meta = terminationMetadataFromEventData(evt.data);
            if (!meta) break;
            chatSessionStore.updateMessages(sid, (prev) =>
              applyTerminationMetadataToMessages(prev, meta, evt.data?.message),
            );
            break;
          }
        }
      }, ac.signal, imageDataUrls, projectIdHint);
      // Diff the workspace against the pre-turn snapshot so files
      // produced by *exec* (e.g. a Python script that saves PDFs) get
      // surfaced too — `turnFiles` only catches write_file tool calls
      // with relative, non-identity paths, which misses most real-
      // world flows. Union both sources by path.
      const postTurnFiles = await listAgentFiles(selectedAgent, sid, projectIdHint).catch(() => []);
      const preSnap = await preTurnFilesPromise;
      const diffFiles: ProducedFile[] = [];
      for (const f of postTurnFiles) {
        if (!shouldSurfaceWorkspaceFile(f.path)) continue;
        if (preSnap.has(f.path)) continue;
        diffFiles.push({ id: f.id, path: f.path, size: f.size });
      }
      const allFiles = dedupeProducedFiles(hydrateProducedFileIDs([...turnFiles, ...diffFiles], postTurnFiles));
      // Diagnostic: when sandbox-exec produces a file but the Files
      // panel doesn't show, we need to know whether the API returned
      // the file at all and where the diff dropped it. Cheap to keep.
      if (typeof console !== "undefined") {
        console.log("[chat] post-turn files diff", {
          agent: selectedAgent,
          sessionId: sid,
          preSnapSize: preSnap.size,
          postTurnCount: postTurnFiles.length,
          postTurnPaths: postTurnFiles.map((f) => f.path),
          turnFiles,
          diffFiles,
          attached: allFiles.length,
        });
      }
      if (allFiles.length > 0) {
        chatSessionStore.updateMessages(sid, (prev) => {
          if (prev.length === 0) return prev;
          const updated = [...prev];
          const last = updated[updated.length - 1];
          updated[updated.length - 1] = { ...last, files: allFiles };
          if (typeof console !== "undefined") {
            console.log("[chat] attached files to last message", {
              lastId: last.id,
              lastRole: last.role,
              files: allFiles,
            });
          }
          return updated;
        });
      }
      loadSessions(selectedAgent);
      // loadSessions already dispatches fastclaw:sessions-changed with the
      // fresh sessions list — sidebar will pick it up without a duplicate fetch.
    } catch (err) {
      // AbortError from the user clicking Stop is expected — surface a
      // brief "Stopped" line so they see the cancellation took effect,
      // not a generic failure message.
      const isAbort = err instanceof DOMException && err.name === "AbortError";
      // Surface the underlying error in DevTools so future "Failed to
      // get a response" reports come with a concrete cause (network,
      // parse, post-turn fetch, …) rather than the generic message.
      if (typeof console !== "undefined") {
        console.error("[chat] handleSend error", err);
      }
      // Keyboard-stack abort + post-stream tear-down can both throw an
      // AbortError after a successful turn (the SSE reader is
      // released on `done`, then a stray reader.cancel() races with a
      // late server EOF and surfaces as one). Both look identical to
      // user-pressed-Stop here, so we additionally suppress the
      // toast when at least one agent reply already landed for this
      // turn — the user just got their answer; we shouldn't tack on
      // a confusing failure bubble.
      if (isAbort) {
        // Resolve any in-flight tools in the current tool-group so they
        // stop spinning. Server-side padOrphanToolResults will write a
        // matching record on its end; this just keeps the UI consistent
        // until the next history fetch overwrites it.
        chatSessionStore.updateMessages(sid, (prev) =>
          prev.map((m) =>
            m.role === "tool-group" && m.toolCalls
              ? {
                  ...m,
                  toolCalls: m.toolCalls.map((tc: { result?: string; [key: string]: unknown }) =>
                    tc.result === undefined ? { ...tc, result: "(stopped)" } : tc,
                  ),
                }
              : m,
          ),
        );
        chatSessionStore.updateMessages(sid, (prev) => [
          ...prev,
          { id: `e-${Date.now()}`, role: "agent", content: "(Stopped)", timestamp: Date.now() },
        ]);
      } else {
        chatSessionStore.updateMessages(sid, (prev) => {
          const lastUser = [...prev].reverse().findIndex((m) => m.role === "user");
          if (lastUser >= 0) {
            const replyAfter = prev
              .slice(prev.length - lastUser)
              .some((m) => m.role === "agent" || m.role === "tool-group");
            if (replyAfter) return prev; // turn already produced output
          }
          const errMsg = err instanceof Error && err.message
            ? err.message
            : "Failed to get a response. Is the gateway running?";
          return [
            ...prev,
            {
              id: `e-${Date.now()}`,
              role: "agent",
              content: errMsg,
              timestamp: Date.now(),
            },
          ];
        });
      }
    } finally {
      chatSessionStore.getInternal(sid).abort = null;
      chatSessionStore.patchSession(sid, {
        sending: false,
        todoVisible: false,
        subagentProgress: null,
        streamingMsgId: null,
      });
      // Only focus the textarea if this session is currently active.
      if (sid === sessionId) {
        textareaRef.current?.focus();
      }
    }
  }, [input, attachments, selectedAgent, sessionId, sending, loadSessions, pathname, urlProjectId, applySteerEvent]);

  const handleStop = useCallback(() => {
    chatSessionStore.getInternal(sessionId).abort?.abort();
  }, [sessionId]);

  // handleSteer fires while a turn is streaming: it buffers the message
  // into the running turn (the agent folds it in between tool rounds and
  // streams a "steer" echo on the existing SSE). On 409 (no active turn
  // — the turn just ended) it falls back to a normal send so nothing is
  // lost.
  const handleSteer = useCallback(async () => {
    const text = input.trim();
    // Only ever called from handleKeyDown's `if (sending)` branch;
    // within one render React state is snapshot-consistent, so `sending`
    // is necessarily true here.
    if (!text || !selectedAgent || !sending) return;
    setInput("");
    const sid = sessionId;
    const optimisticId = `s-${Date.now()}-${Math.random().toString(36).slice(2, 6)}`;
    chatSessionStore.updateMessages(sid, (prev) => [
      ...prev,
      { id: optimisticId, role: "user", content: text, timestamp: Date.now(), pendingSteer: true },
    ]);
    let ok = false;
    try {
      ok = await steerChat(selectedAgent, sid, text, urlProjectId);
    } catch (err) {
      chatSessionStore.updateMessages(sid, (prev) => [
        ...prev.filter((m) => m.id !== optimisticId),
        { id: `e-${Date.now()}`, role: "agent", content: `Steer failed: ${err instanceof Error ? err.message : "unknown error"}`, timestamp: Date.now() },
      ]);
      return;
    }
    if (!ok) {
      chatSessionStore.updateMessages(sid, (prev) => prev.filter((m) => m.id !== optimisticId));
      await handleSend(text, true);
    }
  }, [input, selectedAgent, sending, sessionId, urlProjectId, handleSend]);

  const handleFilePick = useCallback((e: React.ChangeEvent<HTMLInputElement>) => {
    const picked = e.target.files;
    if (!picked || picked.length === 0) return;
    // Snapshot the FileList into a stable File[] BEFORE we reset the
    // input. FileList is tied to the input element — setting value=""
    // empties it. Under StrictMode React invokes the setState updater
    // twice for purity checks; if the closure references the live
    // FileList, the second invocation sees an empty list and the state
    // ends up empty even though the user picked a file.
    const newFiles = Array.from(picked);
    e.target.value = "";
    setAttachments((prev) => [...prev, ...newFiles]);
  }, []);

  const removeAttachment = useCallback((idx: number) => {
    setAttachments((prev) => prev.filter((_, i) => i !== idx));
  }, []);

  const handleKeyDown = (e: React.KeyboardEvent<HTMLTextAreaElement>) => {
    // Don't submit while an IME composition is active — Enter in that state
    // is the user confirming the IME candidate (e.g. pinyin → 好), not
    // sending the message. keyCode 229 also signals "composing" on some
    // browsers where isComposing isn't set.
    if (e.nativeEvent.isComposing || e.keyCode === 229) return;

    // Slash menu keyboard handling takes precedence when open: arrows move
    // the selection, Enter confirms, Escape closes without sending.
    if (slashOpen && filteredItems.length > 0) {
      if (e.key === "ArrowDown") {
        e.preventDefault();
        setSlashIndex((i) => (i + 1) % filteredItems.length);
        return;
      }
      if (e.key === "ArrowUp") {
        e.preventDefault();
        setSlashIndex((i) => (i - 1 + filteredItems.length) % filteredItems.length);
        return;
      }
      if (e.key === "Enter" || e.key === "Tab") {
        e.preventDefault();
        selectItem(filteredItems[slashIndex]);
        return;
      }
      if (e.key === "Escape") {
        e.preventDefault();
        setSlashOpen(false);
        return;
      }
    }

    if (e.key === "Enter" && !e.shiftKey) {
      e.preventDefault();
      // While a turn is streaming, Enter steers the running turn instead
      // of being blocked; otherwise it's a normal send.
      if (sending) {
        handleSteer();
      } else {
        handleSend();
      }
    }
  };

  // onChange wrapper: update input + slash menu visibility in one pass.
  const handleInputChange = (e: React.ChangeEvent<HTMLTextAreaElement>) => {
    const next = e.target.value;
    setInput(next);
    const caret = e.target.selectionStart ?? next.length;
    const ctx = slashContext(next, caret);
    if (ctx) {
      setSlashOpen(true);
      setSlashQuery(ctx.query);
      setSlashIndex(0);
    } else {
      setSlashOpen(false);
    }
  };

  const handleCopy = async (msg: ChatMessage) => {
    if (!(await copyText(msg.content))) return;
    setCopiedId(msg.id);
    setTimeout(() => setCopiedId(null), 1500);
  };

  // handleRetry refills the composer with this message's content so the
  // user can verify/edit before resending. Deliberately not auto-sending —
  // a one-click resend that quietly discards the existing agent reply is
  // too easy to fire by accident.
  const handleRetry = (msg: ChatMessage) => {
    setInput(msg.content);
    setTimeout(() => {
      const el = textareaRef.current;
      if (el) {
        el.focus();
        const end = el.value.length;
        el.setSelectionRange(end, end);
      }
    }, 0);
  };

  const handleNewChat = () => {
    const newId = generateSessionId();
    setSessionId(newId);
    chatSessionStore.resetSession(newId);
    router.replace(`/agents/${selectedAgent}/chat/`);
  };

  const handleSelectSession = (sid: string) => {
    setSessionId(sid);
    // history.replaceState (not router.replace) for the same reason as
    // handleSend: /chat/[session] is only pre-rendered for the `_`
    // placeholder under output:'export', so router-driven navigation to
    // a real sid hard-reloads. See the longer note in handleSend.
    window.history.replaceState(null, "", appPath(`/agents/${selectedAgent}/chat/${sid}/`));
  };

  const formatTimeFormatted = formatTime; // module-level cached version

  // Stable file scope object for FilesPanel — avoids a new object reference
  // on every messageElements useMemo run, allowing FilesPanel (memo-wrapped)
  // to skip re-renders when session/project haven't changed.
  const fileScope = useMemo(
    () => ({ sessionId, projectId: urlProjectId }),
    [sessionId, urlProjectId],
  );

  // Empty new-chat state: collapse the messages scroll out of the
  // flex-1 lane and center title + composer vertically, Manus-style.
  // Once any message exists the layout swings back to the standard
  // "scroll above, sticky composer at bottom" shape.
  const isEmpty = messages.length === 0;
  // Compute the id of the latest agent bubble that's a pending plan
  // (numbered plan + "Reply `go` to execute" footer), only when no
  // user message has followed it. This is the single bubble that gets
  // the inline approve/cancel buttons; older plans further up the
  // history never get buttons re-rendered on them.
  const pendingPlanId: string | null = useMemo(() => {
    if (sending) return null;
    for (let i = messages.length - 1; i >= 0; i--) {
      const m = messages[i];
      if (m.role === "user") return null; // user already replied → plan is no longer pending
      if (m.role === "agent" && isPendingPlanContent(m.content)) return m.id;
    }
    return null;
  }, [messages, sending]);

  // Pre-compute the attachedImages map and the final rendered elements
  // array. Using useMemo means this O(n·content) pass only re-runs when
  // the messages array reference changes (i.e. after a store write), NOT
  // on every React render triggered by unrelated state (copiedId, input,
  // etc.). During token streaming the only dependency that changes is
  // `messages` itself (one new element or one updated element per delta),
  // so this is equivalent to a pure per-message-update recalc.
  const messageElements = useMemo(() => {
    // Tool-group artefacts (e.g. an image rendered to base64 by a Python
    // script inside the sandbox) are attached to the *next* agent reply
    // bubble. `surfacedSrcs` tracks every image src we've surfaced so
    // bubbles can suppress duplicate inline copies.
    const attachedImages = new Map<string, Array<{ alt: string; src: string }>>();
    const surfacedSrcs = new Set<string>();
    let pending: Array<{ alt: string; src: string }> = [];
    for (const m of messages) {
      if (m.role === "tool-group" && m.toolCalls) {
        for (const tc of m.toolCalls) {
          if (!tc.result) continue;
          for (const p of splitDataImages(tc.result)) {
            if (p.type === "image") {
              pending.push({ alt: p.alt, src: p.src });
            }
          }
        }
        continue;
      }
      if (m.role === "agent" && pending.length > 0) {
        attachedImages.set(m.id, pending);
        for (const img of pending) surfacedSrcs.add(img.src);
        pending = [];
      }
    }
    // Walk messages once to bundle consecutive tool-group rounds.
    const elements: React.ReactNode[] = [];
    for (let i = 0; i < messages.length; i++) {
      const msg = messages[i];
      if (msg.role === "tool-group") {
        const start = i;
        while (
          i + 1 < messages.length &&
          messages[i + 1].role === "tool-group"
        ) {
          i++;
        }
        const rounds = messages.slice(start, i + 1);
        const filePanels = rounds
          .filter((r: ChatMessage) => r.files && r.files.length > 0)
          .map((r: ChatMessage) => (
            <FilesPanel
              key={`files-${r.id}`}
              agentId={selectedAgent}
              files={r.files!}
              scope={{ sessionId, projectId: urlProjectId }}
            />
          ));
        if (rounds.length === 1) {
          elements.push(
            <div key={rounds[0].id}>
              <ToolCallGroup
                msg={rounds[0]}
                agentId={selectedAgent}
                sessionId={sessionId}
                subagentProgress={subagentProgress}
              />
              {filePanels}
            </div>,
          );
        } else {
          elements.push(
            <div key={`bundle-${rounds[0].id}`}>
              <ToolRoundsBundle
                rounds={rounds}
                agentId={selectedAgent}
                sessionId={sessionId}
                subagentProgress={subagentProgress}
              />
              {filePanels}
            </div>,
          );
        }
        continue;
      }
      if (msg.role === "agent" && msg.content.includes(SPLIT_MARKER)) {
        const parts = splitOnMarker(msg.content);
        parts.forEach((part: string, idx: number) => {
          const isLast = idx === parts.length - 1;
          elements.push(
            renderRegularBubble({
              ...msg,
              id: `${msg.id}-s${idx}`,
              content: part,
              files: isLast ? msg.files : undefined,
              metadata: isLast ? msg.metadata : undefined,
            }),
          );
        });
        continue;
      }
      elements.push(renderRegularBubble(msg));
    }
    return elements;

    function renderRegularBubble(msg: ChatMessage) {
      // During token streaming, the actively-receiving bubble skips the
      // full Streamdown/Shiki/KaTeX pipeline (which would reparse the
      // whole incomplete markdown on every token) and uses a lightweight
      // <pre> instead. Once `done` clears streamingMsgId the bubble
      // re-renders via the normal ChatMarkdown path.
      const isStreaming = msg.id === streamingMsgId;
      return (
      <div
        key={msg.id}
        className={`flex w-full ${msg.role === "user" ? "justify-end" : "justify-start"}`}
      >
        <div
          className={`group relative ${
            msg.role === "user" ? "order-1 max-w-[78%]" : "w-full max-w-none"
          }`}
        >
          {msg.role === "user" && msg.sender && (
            <div className="mb-1 flex items-center justify-end gap-2 text-xs text-muted-foreground">
              <span className="font-medium text-foreground/80">{msg.sender.name}</span>
              {msg.sender.avatarUrl ? (
                // eslint-disable-next-line @next/next/no-img-element
                <img
                  src={msg.sender.avatarUrl}
                  alt={msg.sender.name}
                  className="h-5 w-5 rounded-full object-cover ring-1 ring-border"
                />
              ) : (
                <span className="flex h-5 w-5 items-center justify-center rounded-full bg-primary/20 text-[10px] font-semibold uppercase text-foreground">
                  {msg.sender.name.slice(0, 1)}
                </span>
              )}
            </div>
          )}
          <div
            className={`break-words ${
              msg.role === "user"
                ? "rounded-[22px] rounded-br-md bg-[#e3f2fd] px-4 py-2.5 text-[#041e49] dark:bg-blue-900 dark:text-blue-100"
                : "w-full rounded-[22px] rounded-bl-md bg-[#f1f3f4] px-4 py-3 text-foreground ring-1 ring-border/50 dark:bg-muted"
            }`}
          >
            {(() => {
              const attached = attachedImages.get(msg.id);
              return attached && attached.length > 0 ? (
                <div className="space-y-2 mb-2">
                  {attached.map((img, i) => (
                    // eslint-disable-next-line @next/next/no-img-element
                    <img
                      key={i}
                      src={img.src}
                      alt={img.alt}
                      className="rounded-lg max-w-full h-auto"
                    />
                  ))}
                </div>
              ) : null;
            })()}
            {msg.role === "user" && msg.attachments && msg.attachments.length > 0 && (
              <div className="flex flex-wrap gap-2 mb-2 justify-end">
                {msg.attachments.map((att, i) =>
                  att.isImage && att.previewUrl ? (
                    <button
                      key={i}
                      type="button"
                      onClick={() => setLightboxSrc(att.previewUrl!)}
                      className="block cursor-zoom-in"
                      aria-label={`Preview ${att.name}`}
                    >
                      {/* eslint-disable-next-line @next/next/no-img-element */}
                      <img
                        src={att.previewUrl}
                        alt={att.name}
                        className="rounded-lg max-h-48 max-w-[12rem] w-auto h-auto object-cover"
                      />
                    </button>
                  ) : (
                    <div
                      key={i}
                      className="flex items-center gap-2 rounded-md bg-sidebar-foreground/10 px-2 py-1.5 text-xs"
                    >
                      <Paperclip className="h-3 w-3 opacity-70" />
                      <span className="truncate">{att.name}</span>
                    </div>
                  ),
                )}
              </div>
            )}
            {msg.content && (
              isStreaming ? (
                // Lightweight rendering during streaming: skip the
                // Streamdown remark/rehype/Shiki pipeline which would
                // reparse the entire (incomplete) markdown on every
                // incoming token. Switch to ChatMarkdown once the turn
                // ends and streamingMsgId is cleared.
                <pre className="whitespace-pre-wrap break-words text-[15px] leading-relaxed font-sans m-0">{msg.content}</pre>
              ) : (
                renderContentWithDataImages(
                  msg.content,
                  surfacedSrcs,
                  (attachedImages.get(msg.id)?.length ?? 0) > 0,
                  selectedAgent,
                  sessionId,
                ) ?? (
                  <ChatMarkdown text={msg.content} agentId={selectedAgent} sessionId={sessionId} />
                )
              )
            )}
            {msg.role === "agent" && msg.metadata?.iterationCapReached && (
              <div className="mt-2 flex items-start gap-1.5 rounded-md border border-amber-500/40 bg-amber-500/10 px-2.5 py-1.5 text-xs text-amber-900 dark:text-amber-200">
                <span className="font-medium">Iteration limit reached</span>
                <span className="opacity-80">
                  Agent hit the {msg.metadata.iterationCapValue ?? ""} tool-call budget before finishing. The answer above was synthesized from partial results — fields may be marked unknown / partial. Continue the conversation to push further.
                </span>
              </div>
            )}
            {msg.role === "agent" && msg.metadata?.planMode && (
              <div className="mt-2 flex items-start gap-1.5 rounded-md border border-amber-500/40 bg-amber-500/10 px-2.5 py-1.5 text-xs text-amber-900 dark:text-amber-200">
                <ListChecks className="mt-0.5 h-3.5 w-3.5 shrink-0" />
                <span className="font-medium">Plan only — review before executing.</span>
                <span className="opacity-80">
                  Tools were disabled for this turn. Reply with &quot;go&quot; (or edits) to run it.
                </span>
              </div>
            )}
            {msg.role === "agent" && msg.id === pendingPlanId && (
              <div className="mt-3 flex flex-wrap items-center gap-2">
                <Button
                  size="sm"
                  onClick={() => handleSend("go")}
                  disabled={sending}
                  className="h-8 gap-1.5"
                >
                  <Check className="h-3.5 w-3.5" />
                  Run plan
                </Button>
                <Button
                  size="sm"
                  variant="outline"
                  onClick={() => {
                    setInput("");
                    textareaRef.current?.focus();
                  }}
                  disabled={sending}
                  className="h-8 gap-1.5"
                >
                  <X className="h-3.5 w-3.5" />
                  Edit
                </Button>
                <span className="text-xs text-muted-foreground">
                  Run plan to authorize the agent end-to-end, or Edit to revise below.
                </span>
              </div>
            )}
          </div>
          {msg.files && msg.files.length > 0 && (
            <FilesPanel agentId={selectedAgent} files={msg.files} scope={fileScope} />
          )}
          <div
            className={`flex items-center gap-1.5 mt-1 ${
              msg.role === "user" ? "justify-end" : "justify-start"
            }`}
          >
            {msg.role === "user" ? (
              <>
                {msg.timestamp > 0 && (
                  <span className="opacity-0 group-hover:opacity-100 text-[10px] text-muted-foreground/60 transition-[opacity]">
                    {formatTimeFormatted(msg.timestamp)}
                  </span>
                )}
                <button
                  onClick={() => handleCopy(msg)}
                  className="opacity-0 group-hover:opacity-100 p-0.5 rounded hover:bg-muted text-muted-foreground/60 hover:text-muted-foreground transition-[opacity,background-color,color]"
                  title="Copy"
                >
                  {copiedId === msg.id ? (
                    <Check className="h-3 w-3 text-emerald-500" />
                  ) : (
                    <Copy className="h-3 w-3" />
                  )}
                </button>
                <button
                  onClick={() => handleRetry(msg)}
                  className="opacity-0 group-hover:opacity-100 p-0.5 rounded hover:bg-muted text-muted-foreground/60 hover:text-muted-foreground transition-[opacity,background-color,color]"
                >
                  <RotateCcw className="h-3 w-3" />
                </button>
              </>
            ) : (
              <>
                {msg.timestamp > 0 && (
                  <span className="text-[10px] text-muted-foreground/60">
                    {formatTimeFormatted(msg.timestamp)}
                  </span>
                )}
                <button
                  onClick={() => handleCopy(msg)}
                  className="opacity-0 group-hover:opacity-100 p-0.5 rounded hover:bg-muted text-muted-foreground/60 hover:text-muted-foreground transition-[opacity,background-color,color]"
                  title="Copy"
                >
                  {copiedId === msg.id ? (
                    <Check className="h-3 w-3 text-emerald-500" />
                  ) : (
                    <Copy className="h-3 w-3" />
                  )}
                </button>
                <button
                  onClick={() => setFilesSheetOpen(true)}
                  className="opacity-0 group-hover:opacity-100 inline-flex items-center gap-1 px-1.5 py-0.5 rounded hover:bg-muted text-[10px] text-muted-foreground/60 hover:text-muted-foreground transition-[opacity,background-color,color]"
                  title="View task files"
                >
                  <FolderOpen className="h-3 w-3" />
                  <span>Files</span>
                </button>
              </>
            )}
          </div>
        </div>
      </div>
      );
    }
  }, [messages, subagentProgress, selectedAgent, sessionId, urlProjectId,
      pendingPlanId, copiedId, sending, streamingMsgId, fileScope,
      handleCopy, handleRetry, handleSend, setLightboxSrc, setFilesSheetOpen, setInput]);

  // Hero title — same on the bare agent home and a project landing page.
  const heroTitle = "What can I do for you?";

  return (
    <div className="flex h-[calc(100vh-3rem)] flex-row">
      <div
        className={
          "flex flex-1 min-w-0 flex-col" +
          (isEmpty ? " justify-center pb-12" : "")
        }
      >
      {/* Messages */}
        <div
          ref={messagesScrollRef}
          className={
            "min-h-0 px-4 " +
            (isEmpty ? "shrink-0" : "flex-1 overflow-y-auto py-4")
          }
        >
          <div className="mx-auto max-w-4xl space-y-5">
            {isEmpty && (
              <div className="py-8 text-center">
                <h1 className="text-3xl md:text-4xl font-semibold tracking-tight">
                  {heroTitle}
                </h1>
              </div>
            )}

            {messageElements}

            {sending && (
              <div className="flex justify-start px-2 py-4">
                <div className="flex items-center gap-1.5">
                  <span className="typing-dot inline-block h-2 w-2 rounded-full bg-foreground/30 dark:bg-foreground/50" style={{ animationDelay: "0ms" }} />
                  <span className="typing-dot inline-block h-2 w-2 rounded-full bg-foreground/30 dark:bg-foreground/50" style={{ animationDelay: "200ms" }} />
                  <span className="typing-dot inline-block h-2 w-2 rounded-full bg-foreground/30 dark:bg-foreground/50" style={{ animationDelay: "400ms" }} />
                </div>
              </div>
            )}

            <div ref={messagesEndRef} />
          </div>
        </div>

        {/* Live progress panel: agent maintains a per-session `todo.md`
            checklist and we render it here right above the composer so
            the user's eye is on the next step they're about to authorize,
            not buried at the top behind a long scroll history. Auto-
            hides when the file doesn't exist or has no checkbox items. */}
        {!isEmpty && todoVisible && todoItems.length > 0 && (
          <TodoPanel items={todoItems} active={sending} />
        )}

        {/* Input */}
        <div className="shrink-0 px-4 pb-6 pt-2">
          <div className="mx-auto max-w-4xl relative">
            {isReadOnlyChannel && (
              // The web compose path can't deliver into upstream IM
              // platforms (no reverse channel adapter, no outbound
              // routing), so writing here would silently corrupt the
              // session: the agent would process the turn, the IM
              // user would never see it, and on refresh the original
              // session's history wins because the orphan write
              // landed under a triple lookup that didn't match.
              // Block the input outright and tell the user where to
              // reply.
              <div className="mb-2 rounded-lg border border-border bg-muted/40 px-3 py-2 text-xs text-muted-foreground">
                This conversation lives on{" "}
                <span className="font-medium text-foreground">
                  {channelLabel(currentChannel)}
                </span>
                . Reply from there — messages typed here won&apos;t reach the user on
                the other side.
              </div>
            )}
            {isActAsView && !isReadOnlyChannel && (
              // Super_admin viewing another user's chat via the admin
              // Chats page (?actAs=<uid>). The middleware gates this as
              // read-only for the whole request, so any send would 403
              // — disable the composer and surface why.
              <div className="mb-2 rounded-lg border border-amber-500/30 bg-amber-500/10 px-3 py-2 text-xs text-amber-700 dark:text-amber-300">
                Read-only — you&apos;re viewing another user&apos;s chat.
                Sending messages here is disabled.
              </div>
            )}
            {slashOpen && filteredItems.length > 0 && (
              <SlashMenu
                items={filteredItems}
                activeIndex={slashIndex}
                onHover={setSlashIndex}
                onSelect={selectItem}
              />
            )}
            <div
              className={
                "border border-[#dadce0] bg-background shadow-[0_2px_12px_rgba(60,64,67,0.14)] focus-within:border-[#c7d2fe] focus-within:shadow-[0_3px_18px_rgba(60,64,67,0.18)] transition-[border-color,box-shadow] dark:border-border dark:bg-card " +
                (isEmpty ? "rounded-[28px] px-5 pt-4 pb-3" : "rounded-[28px] px-4 py-3")
              }
            >
              {attachments.length > 0 && (
                <div className="flex flex-wrap gap-2 mb-2 pb-2 border-b border-border/60">
                  {attachments.map((f, i) => {
                    const preview = attachmentPreviews[i];
                    if (preview) {
                      return (
                        <div
                          key={`${f.name}-${i}`}
                          className="group relative h-14 w-14 overflow-hidden rounded-md border border-border bg-muted"
                        >
                          <button
                            type="button"
                            onClick={() => setLightboxSrc(preview)}
                            className="block h-full w-full cursor-zoom-in"
                            aria-label={`Preview ${f.name}`}
                          >
                            {/* eslint-disable-next-line @next/next/no-img-element */}
                            <img
                              src={preview}
                              alt={f.name}
                              className="h-full w-full object-cover"
                            />
                          </button>
                          <button
                            type="button"
                            onClick={() => removeAttachment(i)}
                            className="absolute right-0.5 top-0.5 flex h-4 w-4 items-center justify-center rounded-full bg-background/80 text-muted-foreground opacity-0 transition group-hover:opacity-100 hover:text-foreground"
                            aria-label="Remove attachment"
                          >
                            <X className="h-3 w-3" />
                          </button>
                        </div>
                      );
                    }
                    return (
                      <div
                        key={`${f.name}-${i}`}
                        className="flex items-center gap-1.5 rounded-md bg-muted/60 pl-2 pr-1 py-1 text-xs"
                      >
                        <Paperclip className="h-3 w-3 text-muted-foreground" />
                        <span className="max-w-[160px] truncate">{f.name}</span>
                        <button
                          type="button"
                          onClick={() => removeAttachment(i)}
                          className="p-0.5 rounded hover:bg-muted-foreground/15 text-muted-foreground hover:text-foreground"
                          aria-label="Remove attachment"
                        >
                          <X className="h-3 w-3" />
                        </button>
                      </div>
                    );
                  })}
                </div>
              )}
              {/* Empty-state composer: Manus-style — textarea fills the
                  top, action row sits below it. Once messages exist we
                  swing back to the compact single-row layout so the
                  composer doesn't dominate the chat. */}
              {isEmpty ? (
                <>
                  <textarea
                    ref={textareaRef}
                    value={input}
                    onChange={handleInputChange}
                    onKeyDown={handleKeyDown}
                    onBlur={() => setTimeout(() => setSlashOpen(false), 120)}
                    placeholder={
                      isActAsView
                        ? "Read-only — viewing another user's chat"
                        : isReadOnlyChannel
                          ? `Read-only — reply from ${channelLabel(currentChannel)}`
                          : selectedAgent
                            ? `Message ${agentName || selectedAgent}... ("/" to pick a skill)`
                            : "Select an agent first"
                    }
                    disabled={!selectedAgent || isReadOnlyView}
                    rows={3}
                    className="block w-full resize-none bg-transparent text-[15px] placeholder:text-muted-foreground/50 outline-none disabled:opacity-50"
                    style={{ maxHeight: 240, minHeight: 72 }}
                  />
                  <div className="mt-2 flex items-center justify-between">
                    <div className="flex items-center gap-2 min-w-0">
                      <label
                        className={`flex h-10 w-10 shrink-0 items-center justify-center rounded-full bg-[#f1f3f4] text-[#202124] transition-colors dark:bg-muted dark:text-foreground ${
                          !selectedAgent || sending || isReadOnlyView
                            ? "opacity-50 cursor-not-allowed"
                            : "hover:bg-[#e8eaed] cursor-pointer dark:hover:bg-muted/80"
                        }`}
                        aria-label="Attach files"
                      >
                        <Plus className="h-5 w-5" />
                        <input
                          ref={fileInputRef}
                          type="file"
                          multiple
                          className="sr-only"
                          onChange={handleFilePick}
                          disabled={!selectedAgent || sending || isReadOnlyView}
                        />
                      </label>
                      {urlProjectId && projectInfo && (
                        <div
                          className="flex h-9 min-w-0 items-center gap-1.5 rounded-full border border-border px-3 text-xs text-muted-foreground"
                          title={projectInfo.name}
                        >
                          <FolderOpen className="size-3.5 shrink-0" />
                          <span className="truncate max-w-[20ch]">
                            {projectInfo.name}
                          </span>
                        </div>
                      )}
                    </div>
                    {sending ? (
                      <Button
                        onClick={handleStop}
                        size="icon"
                        className="h-11 w-11 shrink-0 rounded-full bg-[#1a73e8] text-white hover:bg-[#1557b0]"
                        aria-label="Stop generating"
                      >
                        <Square className="h-3.5 w-3.5 fill-current" />
                      </Button>
                    ) : (
                      <Button
                        onClick={() => handleSend()}
                        disabled={(!input.trim() && attachments.length === 0) || !selectedAgent || isReadOnlyView}
                        size="icon"
                        className="h-11 w-11 shrink-0 rounded-full bg-[#1a73e8] text-white hover:bg-[#1557b0] disabled:bg-[#d2e3fc] disabled:text-white disabled:opacity-100 dark:disabled:bg-muted"
                        aria-label="Send message"
                      >
                        <ArrowUp className="h-5 w-5" />
                      </Button>
                    )}
                  </div>
                </>
              ) : (
                <div className="flex items-center gap-2">
                  <label
                    className={`flex h-10 w-10 shrink-0 items-center justify-center rounded-full bg-[#f1f3f4] text-[#202124] transition-colors dark:bg-muted dark:text-foreground ${
                      !selectedAgent || sending || isReadOnlyView
                        ? "opacity-50 cursor-not-allowed"
                        : "hover:bg-[#e8eaed] cursor-pointer dark:hover:bg-muted/80"
                    }`}
                    aria-label="Attach files"
                  >
                    <Plus className="h-5 w-5" />
                    <input
                      ref={fileInputRef}
                      type="file"
                      multiple
                      className="sr-only"
                      onChange={handleFilePick}
                      disabled={!selectedAgent || sending || isReadOnlyView}
                    />
                  </label>
                  <textarea
                    ref={textareaRef}
                    value={input}
                    onChange={handleInputChange}
                    onKeyDown={handleKeyDown}
                    onBlur={() => setTimeout(() => setSlashOpen(false), 120)}
                    placeholder={
                      isActAsView
                        ? "Read-only — viewing another user's chat"
                        : isReadOnlyChannel
                          ? `Read-only — reply from ${channelLabel(currentChannel)}`
                          : selectedAgent
                            ? `Message ${agentName || selectedAgent}... ("/" to pick a skill)`
                            : "Select an agent first"
                    }
                    disabled={!selectedAgent || isReadOnlyView}
                    rows={1}
                    className="flex-1 resize-none bg-transparent text-[15px] leading-10 placeholder:text-muted-foreground/50 outline-none disabled:opacity-50"
                    style={{ maxHeight: 200, minHeight: 40 }}
                  />
                  {sending ? (
                    <Button
                      onClick={handleStop}
                      size="icon"
                      className="h-11 w-11 shrink-0 rounded-full bg-[#1a73e8] text-white hover:bg-[#1557b0]"
                      aria-label="Stop generating"
                    >
                      <Square className="h-3.5 w-3.5 fill-current" />
                    </Button>
                  ) : (
                    <Button
                      onClick={() => handleSend()}
                      disabled={(!input.trim() && attachments.length === 0) || !selectedAgent || isReadOnlyView}
                      size="icon"
                      className="h-11 w-11 shrink-0 rounded-full bg-[#1a73e8] text-white hover:bg-[#1557b0] disabled:bg-[#d2e3fc] disabled:text-white disabled:opacity-100 dark:disabled:bg-muted"
                      aria-label="Send message"
                    >
                      <ArrowUp className="h-5 w-5" />
                    </Button>
                  )}
                </div>
              )}
            </div>
          </div>
        </div>
        {lightboxSrc && (
          <div
            className="fixed inset-0 z-50 flex items-center justify-center bg-black/80 p-6 cursor-zoom-out"
            onClick={() => setLightboxSrc(null)}
            role="dialog"
            aria-modal="true"
            aria-label="Image preview"
          >
            {/* eslint-disable-next-line @next/next/no-img-element */}
            <img
              src={lightboxSrc}
              alt="Preview"
              className="max-h-full max-w-full rounded-lg shadow-2xl"
              onClick={(e) => e.stopPropagation()}
            />
            <button
              type="button"
              onClick={() => setLightboxSrc(null)}
              className="absolute right-4 top-4 flex h-9 w-9 items-center justify-center rounded-full bg-background/80 text-foreground hover:bg-background"
              aria-label="Close preview"
            >
              <X className="h-5 w-5" />
            </button>
          </div>
        )}
      </div>
      {filesSheetOpen && selectedAgent && (sessionId || urlProjectId) && (
        <WorkspacePanel
          agentId={selectedAgent}
          // On a project landing (no urlSessionId), sessionId here is the
          // synthetic id chat-screen mints for the upcoming "New chat" —
          // it doesn't correspond to anything on disk, so we suppress it
          // and let projectId drive the scope. Inside an actual chat,
          // urlSessionId is set and we pass the real sessionId.
          sessionId={urlSessionId ? sessionId : ""}
          projectId={!urlSessionId && urlProjectId ? urlProjectId : undefined}
          onClose={() => setFilesSheetOpen(false)}
        />
      )}
    </div>
  );
}

interface ChatHeaderTitleProps {
  title: string;
  fallback: string;
  onSave: (next: string) => void | Promise<void>;
}

/** Editable chat title rendered into the global sticky header via
 *  usePageHeader. Click / focus to edit; Enter or blur commits. */
function ChatHeaderTitle({ title, fallback, onSave }: ChatHeaderTitleProps) {
  const [editing, setEditing] = useState(false);
  const [draft, setDraft] = useState(title);
  const inputRef = useRef<HTMLInputElement>(null);

  useEffect(() => {
    if (editing) inputRef.current?.select();
  }, [editing]);

  const commit = () => {
    setEditing(false);
    const next = draft.trim();
    if (!next || next === title) return;
    onSave(next);
  };

  if (editing) {
    // field-sizing: content grows the input to match its text; min width
    // keeps it reasonable right after entering edit mode even if the
    // current title is very short.
    return (
      <input
        ref={inputRef}
        value={draft}
        onChange={(e) => setDraft(e.target.value)}
        onKeyDown={(e) => {
          // Ignore Enter while the user is mid-composition (CJK IME). Both
          // conditions matter: isComposing is the modern signal, keyCode 229
          // is the legacy flag some browsers (and macOS Pinyin in particular)
          // still emit without isComposing set.
          if (e.nativeEvent.isComposing || e.keyCode === 229) return;
          if (e.key === "Enter") {
            e.preventDefault();
            commit();
          } else if (e.key === "Escape") {
            setDraft(title);
            setEditing(false);
          }
        }}
        onBlur={commit}
        style={{ fieldSizing: "content" } as React.CSSProperties}
        className="h-7 min-w-[8ch] max-w-[40ch] rounded-md bg-transparent px-2 text-sm outline-none ring-1 ring-border focus:ring-primary/40"
      />
    );
  }

  return (
    <button
      onClick={() => {
        setDraft(title);
        setEditing(true);
      }}
      // Cap the title width responsively so a long auto-summary doesn't
      // push the whole header off-screen on small viewports. The
      // arbitrary `min(...)` keeps narrow widths on phones (60vw) while
      // capping at ~32rem on desktop; sm:/md: bumps give intermediate
      // breakpoints a deterministic width too.
      className="group flex min-w-0 max-w-[min(60vw,18rem)] sm:max-w-[24rem] md:max-w-[28rem] lg:max-w-[32rem] items-center gap-1.5 rounded-md px-2 py-1 text-sm text-foreground hover:bg-muted/50"
      title={title || fallback}
    >
      <span className="truncate">{title || fallback}</span>
      <Pencil className="h-3 w-3 shrink-0 text-muted-foreground/50 opacity-0 transition-opacity group-hover:opacity-100" />
    </button>
  );
}

/** Renders a group of tool calls as a collapsible summary. When
 *  `nested`, the outer flex/max-width wrappers are dropped so a parent
 *  container (ToolRoundsBundle) can stack rounds without each one
 *  re-imposing its own bubble alignment. */
const ToolCallGroup = memo(function ToolCallGroup({ msg, agentId, sessionId, nested = false, roundIndex, subagentProgress }: { msg: ChatMessage; agentId: string; sessionId: string; nested?: boolean; roundIndex?: number; subagentProgress?: { iteration?: number; max?: number; phase?: "thinking" | "running" | "final-delivery" | "done"; tools?: string[] } | null }) {
  const [groupOpen, setGroupOpen] = useState(false);
  const [expandedTool, setExpandedTool] = useState<Record<string, boolean>>({});

  const tools = msg.toolCalls || [];
  const doneCount = tools.filter((tc) => tc.result != null).length;
  const allDone = doneCount === tools.length;

  // delegate_task is registered serial, so only the FIRST not-yet-
  // returned delegate_task in this round corresponds to the active
  // subagentProgress event stream. Older ones already finished;
  // later ones are queued on the mutex and have no progress yet.
  const activeDelegateId = (() => {
    for (const tc of tools) {
      if (tc.name === "delegate_task" && tc.result == null) {
        return tc.id;
      }
    }
    return null;
  })();

  const toggleTool = (id: string) =>
    setExpandedTool((prev) => ({ ...prev, [id]: !prev[id] }));

  const inner = (
    <>
      {/* Content before tools */}
      {msg.content && (
        <div className="w-full rounded-[22px] rounded-bl-md bg-[#f1f3f4] px-4 py-3 ring-1 ring-border/50 dark:bg-muted">
          {renderContentWithDataImages(msg.content, undefined, false, agentId, sessionId) ?? (
            <ChatMarkdown text={msg.content} agentId={agentId} sessionId={sessionId} />
          )}
        </div>
      )}
      {/* Collapsed tool group summary */}
      <div className="rounded-lg border border-border bg-card/50 overflow-hidden">
          <button
            onClick={() => setGroupOpen(!groupOpen)}
            className="flex w-full items-center gap-2 px-3 py-2 text-xs hover:bg-muted/50 transition-colors"
          >
            {!allDone ? (
              <div className="h-5 w-5 shrink-0 rounded-full border-2 border-amber-500 border-t-transparent animate-spin" />
            ) : roundIndex !== undefined ? (
              // When this group is a round inside a bundle, the leading
              // glyph carries the round number — gives the bundle's
              // expanded view a built-in step indicator without an
              // extra "ROUND N" label row above each card.
              <span className="h-5 w-5 shrink-0 inline-flex items-center justify-center rounded-full bg-amber-500/10 text-[11px] font-semibold text-amber-600 dark:text-amber-400">
                {roundIndex}
              </span>
            ) : (
              <Wrench className="h-3.5 w-3.5 text-amber-500 shrink-0" />
            )}
            <span className="font-medium text-foreground">
              {allDone
                ? `Executed ${tools.length} tool${tools.length > 1 ? "s" : ""}`
                : `Running tools (${doneCount}/${tools.length})...`}
            </span>
            <span className="text-muted-foreground/60 text-[11px] flex-1 text-left truncate">
              {tools.map((tc) => tc.name).join(", ")}
            </span>
            {groupOpen ? (
              <ChevronDown className="h-3.5 w-3.5 text-muted-foreground shrink-0" />
            ) : (
              <ChevronRight className="h-3.5 w-3.5 text-muted-foreground shrink-0" />
            )}
          </button>

          {groupOpen && (
            <div className="border-t border-border">
              {tools.map((tc) => (
                <div key={tc.id} className="border-b border-border last:border-b-0">
                  <button
                    onClick={() => toggleTool(tc.id)}
                    className="flex w-full items-center gap-2 px-3 py-1.5 text-xs hover:bg-muted/30 transition-colors"
                  >
                    {tc.result === undefined ? (
                      <div className="h-3 w-3 shrink-0 rounded-full border-2 border-amber-500/60 border-t-transparent animate-spin" />
                    ) : (
                      <Check className="h-3 w-3 text-emerald-500 shrink-0" />
                    )}
                    <span className="font-medium text-foreground">{tc.name}</span>
                    {tc.metadata?.sandbox && (
                      <span
                        className="flex items-center gap-0.5 rounded bg-emerald-500/10 px-1 py-0.5 text-[10px] font-medium text-emerald-600 dark:text-emerald-400"
                        title="Executed inside a sandboxed container"
                      >
                        <ShieldCheck className="h-2.5 w-2.5" />
                        sandbox
                      </span>
                    )}
                    <span className="text-muted-foreground/50 font-mono truncate flex-1 text-left text-[11px]">
                      {(() => {
                        try {
                          const args = JSON.parse(tc.arguments);
                          // delegate_task's `task` arg always opens with
                          // the same boilerplate ("You are a B2B lead
                          // researcher…"); the differentiating part is a
                          // markdown heading further down ("## Target:
                          // <industry>"). Surface that line instead of
                          // the head so a fan-out of N delegates doesn't
                          // look like N copies of the same call.
                          if (tc.name === "delegate_task" && typeof args.task === "string") {
                            const m = args.task.match(/^#+\s*Target:\s*(.+)$/m) ||
                                      args.task.match(/^#+\s+(.+)$/m);
                            if (m) return m[1].trim();
                            return args.task.replace(/\s+/g, " ").slice(0, 120);
                          }
                          return Object.values(args).join(", ");
                        } catch {
                          return tc.arguments;
                        }
                      })()}
                    </span>
                    {expandedTool[tc.id] ? (
                      <ChevronDown className="h-3 w-3 text-muted-foreground/50 shrink-0" />
                    ) : (
                      <ChevronRight className="h-3 w-3 text-muted-foreground/50 shrink-0" />
                    )}
                  </button>
                  {expandedTool[tc.id] && (
                    <div className="px-3 py-2 space-y-2 bg-muted/20">
                      <div>
                        <p className="text-[10px] font-medium text-muted-foreground uppercase mb-1">Input</p>
                        <pre className="text-xs font-mono bg-muted/50 rounded p-2 overflow-x-auto whitespace-pre-wrap break-all max-h-40">
                          {(() => {
                            try { return JSON.stringify(JSON.parse(tc.arguments), null, 2); }
                            catch { return tc.arguments; }
                          })()}
                        </pre>
                      </div>
                      {tc.result != null ? (
                        <div>
                          <p className="text-[10px] font-medium text-muted-foreground uppercase mb-1">Output</p>
                          <pre className="text-xs font-mono bg-muted/50 rounded p-2 overflow-x-auto whitespace-pre-wrap break-all max-h-60">
                            {tc.result.length > 2000 ? tc.result.slice(0, 2000) + "..." : tc.result}
                          </pre>
                        </div>
                      ) : tc.name === "delegate_task" && tc.id === activeDelegateId && subagentProgress ? (
                        <div className="text-xs text-muted-foreground/80 italic">
                          {(() => {
                            const it = subagentProgress.iteration;
                            const mx = subagentProgress.max;
                            const phase = subagentProgress.phase;
                            const tools = subagentProgress.tools;
                            const counter = it && mx ? `Iteration ${it}/${mx}` : "Sub-agent running";
                            let detail = "";
                            if (phase === "thinking") detail = "thinking";
                            else if (phase === "running" && tools?.length) detail = `running ${tools.join(", ")}`;
                            else if (phase === "final-delivery") detail = "synthesizing final answer";
                            return detail ? `${counter} · ${detail}` : counter;
                          })()}
                        </div>
                      ) : tc.name === "delegate_task" && tc.result == null && tc.id !== activeDelegateId ? (
                        <p className="text-xs text-muted-foreground/60 italic">Queued (waiting on prior sub-agent)…</p>
                      ) : (
                        <p className="text-xs text-muted-foreground/60 italic">Executing...</p>
                      )}
                    </div>
                  )}
                </div>
              ))}
            </div>
          )}
        </div>
      </>
    );
  if (nested) {
    return <div className="space-y-2">{inner}</div>;
  }
  return (
    <div className="flex justify-start">
      <div className="w-full max-w-none space-y-2">{inner}</div>
    </div>
  );
});

/** ToolRoundsBundle wraps consecutive tool-group rounds (the agent
 *  ran tools, got results, then ran more tools, …) in a single
 *  collapsible header so a long ReAct turn doesn't take over the chat
 *  with seven independent "Executed N tools" boxes. The aggregate
 *  badge shows total rounds + total tools; expanding reveals each
 *  round as a regular ToolCallGroup, which itself stays collapsible
 *  per the existing per-round UX. Single-round bundles aren't built
 *  here — those still render as a flat ToolCallGroup so the extra
 *  layer doesn't show up unless it earns its keep. */
const ToolRoundsBundle = memo(function ToolRoundsBundle({
  rounds,
  agentId,
  sessionId,
  subagentProgress,
}: {
  rounds: ChatMessage[];
  agentId: string;
  sessionId: string;
  subagentProgress?: { iteration?: number; max?: number; phase?: "thinking" | "running" | "final-delivery" | "done"; tools?: string[] } | null;
}) {
  const [open, setOpen] = useState(false);
  const allTools = rounds.flatMap((r) => r.toolCalls || []);
  const totalTools = allTools.length;
  const doneCount = allTools.filter((tc) => tc.result != null).length;
  const allDone = doneCount === totalTools;
  return (
    <div className="flex justify-start">
      <div className="w-full max-w-none">
        <div className="rounded-lg border border-border bg-card/50 overflow-hidden">
          <button
            onClick={() => setOpen(!open)}
            className="flex w-full items-center gap-2 px-3 py-2 text-xs hover:bg-muted/50 transition-colors"
          >
            {!allDone ? (
              <div className="h-3.5 w-3.5 shrink-0 rounded-full border-2 border-amber-500 border-t-transparent animate-spin" />
            ) : (
              <Wrench className="h-3.5 w-3.5 text-amber-500 shrink-0" />
            )}
            <span className="font-medium text-foreground">
              {allDone
                ? `Used ${totalTools} tool${totalTools === 1 ? "" : "s"} across ${rounds.length} round${rounds.length === 1 ? "" : "s"}`
                : `Running tools… (${doneCount}/${totalTools} across ${rounds.length} rounds)`}
            </span>
            <span className="ml-auto" />
            {open ? (
              <ChevronDown className="h-3.5 w-3.5 text-muted-foreground shrink-0" />
            ) : (
              <ChevronRight className="h-3.5 w-3.5 text-muted-foreground shrink-0" />
            )}
          </button>
          {open && (
            <div className="border-t border-border p-2 space-y-1.5 bg-background/30">
              {rounds.map((round, idx) => (
                <ToolCallGroup
                  key={round.id || idx}
                  msg={round}
                  agentId={agentId}
                  sessionId={sessionId}
                  nested
                  roundIndex={idx + 1}
                  subagentProgress={subagentProgress}
                />
              ))}
            </div>
          )}
        </div>
      </div>
    </div>
  );
// Custom comparator: `rounds` is a new array slice on every render but the
// message objects inside are stable references (messages array only appends).
// Element-wise identity check lets memo skip re-renders for unchanged bundles.
}, (prev, next) => {
  if (prev.rounds.length !== next.rounds.length) return false;
  for (let i = 0; i < prev.rounds.length; i++) {
    if (prev.rounds[i] !== next.rounds[i]) return false;
  }
  return (
    prev.agentId === next.agentId &&
    prev.sessionId === next.sessionId &&
    prev.subagentProgress === next.subagentProgress
  );
});

/** File extension → icon + preview kind. */
// Maps file extension → Shiki language id for syntax-highlighted code preview.
const LANG_MAP: Record<string, string> = {
  js: "javascript", jsx: "javascript",
  ts: "typescript", tsx: "typescript",
  py: "python",
  go: "go",
  rs: "rust",
  java: "java",
  c: "c", cpp: "cpp", cc: "cpp", cxx: "cpp", h: "c", hpp: "cpp",
  rb: "ruby",
  sh: "bash", bash: "bash",
  json: "json",
  yaml: "yaml", yml: "yaml",
  toml: "toml",
  xml: "xml",
  css: "css",
  sql: "sql",
};

function fileKind(path: string): { icon: typeof File; preview: "image" | "pdf" | "markdown" | "html" | "code" | "text" | "none"; language?: string } {
  const ext = path.toLowerCase().split(".").pop() || "";
  if (["png", "jpg", "jpeg", "gif", "svg", "webp", "bmp", "ico"].includes(ext)) return { icon: ImageIcon, preview: "image" };
  if (ext === "pdf") return { icon: FileText, preview: "pdf" };
  if (ext === "md" || ext === "markdown") return { icon: FileText, preview: "markdown" };
  if (ext === "html" || ext === "htm") return { icon: FileCode, preview: "html" };
  if (["mp4", "webm", "mov", "mkv"].includes(ext)) return { icon: Film, preview: "none" };
  if (["mp3", "wav", "ogg", "flac", "m4a"].includes(ext)) return { icon: Music, preview: "none" };
  if (ext in LANG_MAP) return { icon: FileCode, preview: "code", language: LANG_MAP[ext] };
  if (["txt", "csv", "log"].includes(ext)) return { icon: FileText, preview: "text" };
  return { icon: File, preview: "none" };
}

function formatBytes(n?: number): string {
  if (n === undefined) return "";
  if (n < 1024) return `${n} B`;
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)} KB`;
  return `${(n / 1024 / 1024).toFixed(1)} MB`;
}

// zipUrl carries NO bearer token — same cookie-auth rationale as fileUrl
// (see lib/api): a token in the URL leaks a full API credential via Referer,
// history, and proxy logs.
function zipUrl(agentId: string, sessionId: string, projectId?: string): string {
  const params = new URLSearchParams();
  // projectId wins when both are present — same precedence as the
  // backend's fileScopeForRequest, which treats projectId-without-
  // session as "whole project zip".
  if (projectId) params.set("projectId", projectId);
  else if (sessionId) params.set("sessionId", sessionId);
  const qs = params.toString();
  return apiURL(`/api/agents/${agentId}/files.zip${qs ? "?" + qs : ""}`);
}

function producedFileURL(agentId: string, file: ProducedFile, download: boolean, scope?: FileScope): string | null {
  if (file.id) return fileUrl(agentId, file.id, download);
  if (file.path) return fileUrl(agentId, file.path, download, scope);
  return null;
}

const FilesPanel = memo(function FilesPanel({ agentId, files, scope }: { agentId: string; files: ProducedFile[]; scope?: FileScope }) {
  const [previewing, setPreviewing] = useState<ProducedFile | null>(null);
  const uniqueFiles = useMemo(
    () => dedupeProducedFiles(files).filter((f) => f.path && shouldSurfaceWorkspaceFile(f.path)),
    [files],
  );
  if (uniqueFiles.length === 0) return null;
  return (
    <>
      <div className="mt-2 space-y-1.5 max-w-none">
        <p className="text-[11px] font-medium uppercase tracking-wider text-muted-foreground/70">
          Your files
        </p>
        <div className="flex flex-col gap-1.5">
          {uniqueFiles.map((f) => {
            const { icon: Icon } = fileKind(f.path);
            const basename = f.path.split("/").pop() || f.path;
            const downloadUrl = producedFileURL(agentId, f, true, scope);
            return (
              <div
                key={f.path}
                className="group flex items-center gap-2.5 rounded-lg border border-border bg-card/50 px-3 py-2 hover:bg-card/80 transition-colors"
              >
                <Icon className="h-4 w-4 text-muted-foreground shrink-0" />
                <button
                  onClick={() => setPreviewing(f)}
                  className="flex-1 min-w-0 text-left"
                  title="Open preview"
                >
                  <div className="text-sm font-medium text-foreground truncate">{basename}</div>
                  {f.size !== undefined && (
                    <div className="text-[11px] text-muted-foreground/70">{formatBytes(f.size)}</div>
                  )}
                </button>
                {downloadUrl && (
                  <a
                    href={downloadUrl}
                    download={basename}
                    className="p-1.5 rounded-md text-muted-foreground hover:text-foreground hover:bg-muted/50 transition-colors"
                    title="Download"
                  >
                    <Download className="h-4 w-4" />
                  </a>
                )}
              </div>
            );
          })}
        </div>
      </div>
      {previewing && (
        <FilePreview
          agentId={agentId}
          file={previewing}
          scope={scope}
          onClose={() => setPreviewing(null)}
        />
      )}
    </>
  );
});

// Hierarchical tree model for the WorkspacePanel file list.
type FileTreeEntry =
  | { kind: "file"; name: string; file: WorkspaceFile }
  | { kind: "dir"; name: string; displayPath: string; children: FileTreeEntry[] };

// Build a nested tree from a flat, scope-prefixed file list.
// stripWorkspaceScopePrefix converts "sessions/<sid>/my-docs/file.txt" → "my-docs/file.txt".
function buildFileTree(files: WorkspaceFile[]): FileTreeEntry[] {
  const root: FileTreeEntry[] = [];
  for (const f of files) {
    const rel = stripWorkspaceScopePrefix(f.path);
    if (!rel) continue;
    const parts = rel.split("/").filter(Boolean);
    if (parts.length === 0) continue;
    let level = root;
    for (let i = 0; i < parts.length - 1; i++) {
      const existing = level.find(
        (n): n is Extract<FileTreeEntry, { kind: "dir" }> =>
          n.kind === "dir" && n.name === parts[i],
      );
      if (existing) {
        level = existing.children;
      } else {
        const dir: Extract<FileTreeEntry, { kind: "dir" }> = {
          kind: "dir",
          name: parts[i],
          displayPath: parts.slice(0, i + 1).join("/"),
          children: [],
        };
        level.push(dir);
        level = dir.children;
      }
    }
    level.push({ kind: "file", name: parts[parts.length - 1], file: f });
  }
  return root;
}

const FILES_PANEL_MIN = 300;
const FILES_PANEL_MAX = 640;
const FILES_PANEL_DEFAULT = 320;
const FILES_PANEL_KEY = "chat:filesPanelWidth";

// WorkspacePanel renders the files in the active scope:
//   - chat scope (sessionId set): files produced in this conversation.
//     Project chats also see root-level project files so shared notes
//     are visible alongside the chat's own outputs.
//   - project scope (projectId set, no session): every file under the
//     project — root-level + every chat's subtree. Used on the
//     /agents/<aid>/project/<pid> landing where no specific chat is
//     selected, so the user can still see what's accumulated in the
//     project.
// The agent's shared files (SKILL.md / main.py / templates) are
// excluded by the backend's scope filter so they can't leak into
// either view and confuse "what did this conversation produce".
function WorkspacePanel({
  agentId,
  sessionId,
  projectId,
  onClose,
}: {
  agentId: string;
  sessionId: string;
  projectId?: string;
  onClose: () => void;
}) {
  const [files, setFiles] = useState<WorkspaceFile[]>([]);
  const [loading, setLoading] = useState(false);
  const [previewing, setPreviewing] = useState<ProducedFile | null>(null);
  const [collapsedDirs, setCollapsedDirs] = useState<Set<string>>(new Set());
  // Self-hosted-only "open in Finder" affordance. We learn the deploy
  // mode from /api/me on mount; it doesn't change at runtime, so one
  // fetch per panel instance is enough. Hosted deployments leave this
  // null and the button never renders.
  const [deployMode, setDeployMode] = useState<"self-hosted" | "hosted" | null>(null);
  const [revealing, setRevealing] = useState(false);
  useEffect(() => {
    let cancelled = false;
    getMe()
      .then((m) => {
        if (cancelled) return;
        if (m.deployMode === "self-hosted" || m.deployMode === "hosted") {
          setDeployMode(m.deployMode);
        }
      })
      .catch(() => {});
    return () => {
      cancelled = true;
    };
  }, []);
  const [width, setWidth] = useState<number>(() => {
    if (typeof window === "undefined") return FILES_PANEL_DEFAULT;
    const stored = Number(window.localStorage.getItem(FILES_PANEL_KEY));
    if (Number.isFinite(stored) && stored >= FILES_PANEL_MIN && stored <= FILES_PANEL_MAX) {
      return stored;
    }
    return FILES_PANEL_DEFAULT;
  });
  const [resizing, setResizing] = useState(false);

  useEffect(() => {
    if (!resizing) return;
    const handleMove = (e: MouseEvent) => {
      const next = Math.min(
        FILES_PANEL_MAX,
        Math.max(FILES_PANEL_MIN, window.innerWidth - e.clientX),
      );
      setWidth(next);
    };
    const handleUp = () => {
      setResizing(false);
      try {
        window.localStorage.setItem(FILES_PANEL_KEY, String(width));
      } catch { /* ignore quota errors */ }
    };
    window.addEventListener("mousemove", handleMove);
    window.addEventListener("mouseup", handleUp);
    document.body.style.cursor = "col-resize";
    document.body.style.userSelect = "none";
    return () => {
      window.removeEventListener("mousemove", handleMove);
      window.removeEventListener("mouseup", handleUp);
      document.body.style.cursor = "";
      document.body.style.userSelect = "";
    };
  }, [resizing, width]);

  const handleReveal = useCallback(async () => {
    if (!agentId || (!sessionId && !projectId)) return;
    setRevealing(true);
    try {
      const res = await revealAgentWorkspace(agentId, sessionId || undefined, projectId);
      if (!res.ok) {
        // Best-effort UX — surface the error inline rather than a
        // toast lib we don't have. The message comes from the
        // backend (e.g. "S3-backed store, no host path").
        // eslint-disable-next-line no-alert
        alert(res.error || "Could not open workspace folder");
      }
    } finally {
      setRevealing(false);
    }
  }, [agentId, sessionId, projectId]);

  const refresh = useCallback(async () => {
    // Project scope (no session) is handled via projectId; chat scope
    // requires sessionId. With neither, there's nothing to fetch.
    if (!agentId || (!sessionId && !projectId)) return;
    setLoading(true);
    try {
      // When projectId is set we skip sessionId — backend scope filter
      // expects exactly one of them to drive the prefix match. Mixing
      // them would fall into the chat-scope branch and miss other
      // chats' files.
      const list = projectId
        ? await listAgentFiles(agentId, undefined, projectId)
        : await listAgentFiles(agentId, sessionId);
      const cleaned = list
        .filter((f) => shouldSurfaceWorkspaceFile(f.path))
        .sort((a, b) => (b.modTime || 0) - (a.modTime || 0));
      setFiles(cleaned);
    } finally {
      setLoading(false);
    }
  }, [agentId, sessionId, projectId]);

  useEffect(() => {
    setFiles([]);
    setCollapsedDirs(new Set());
    refresh();
  }, [refresh]);

  // Auto-refresh every 5 s so new files appear without a manual click.
  // Runs silently (no loading spinner) to avoid visual noise while the
  // agent is writing files in the background.
  useEffect(() => {
    if (!agentId || (!sessionId && !projectId)) return;
    const id = setInterval(async () => {
      try {
        const list = projectId
          ? await listAgentFiles(agentId, undefined, projectId)
          : await listAgentFiles(agentId, sessionId);
        const cleaned = list
          .filter((f) => shouldSurfaceWorkspaceFile(f.path))
          .sort((a, b) => (b.modTime || 0) - (a.modTime || 0));
        setFiles((prev) => {
          // Skip re-render when nothing changed.
          if (
            prev.length === cleaned.length &&
            prev.every((f, i) => f.path === cleaned[i].path && f.modTime === cleaned[i].modTime && f.size === cleaned[i].size)
          ) {
            return prev;
          }
          return cleaned;
        });
      } catch { /* silent — panel stays stale until next tick */ }
    }, 5000);
    return () => clearInterval(id);
  }, [agentId, sessionId, projectId]);

  const fileTree = useMemo(() => buildFileTree(files), [files]);

  // Initialize collapsed state: collapse all folders by default on first
  // load so the workspace renders as a closed tree. We only set this
  // when the tree first becomes available to avoid stomping user toggles.
  useEffect(() => {
    if (!fileTree || fileTree.length === 0) return;
    setCollapsedDirs((prev) => {
      if (prev.size > 0) return prev;
      const dirs = new Set<string>();
      const collect = (entries: FileTreeEntry[]) => {
        for (const e of entries) {
          if (e.kind === "dir") {
            dirs.add(e.displayPath);
            collect(e.children);
          }
        }
      };
      collect(fileTree);
      return dirs;
    });
  }, [fileTree]);

  // Recursive tree renderer — defined inside WorkspacePanel so it closes over
  // agentId, collapsedDirs, setCollapsedDirs, setPreviewing (panel state).
  function renderTreeEntries(entries: FileTreeEntry[], depth: number) {
    return entries.map((entry) => {
      if (entry.kind === "dir") {
        const collapsed = collapsedDirs.has(entry.displayPath);
        return (
          <div key={`dir:${entry.displayPath}`}>
            <button
              type="button"
              className="w-full flex items-center gap-1.5 rounded-md hover:bg-muted/40 transition-colors py-1.5 pr-3 text-left"
              style={{ paddingLeft: `${12 + depth * 16}px` }}
              onClick={() =>
                setCollapsedDirs((prev) => {
                  const next = new Set(prev);
                  if (next.has(entry.displayPath)) next.delete(entry.displayPath);
                  else next.add(entry.displayPath);
                  return next;
                })
              }
            >
              {collapsed ? (
                <ChevronRight className="h-3.5 w-3.5 text-muted-foreground shrink-0" />
              ) : (
                <ChevronDown className="h-3.5 w-3.5 text-muted-foreground shrink-0" />
              )}
              <Folder className="h-4 w-4 text-muted-foreground/80 shrink-0" />
              <span className="text-sm text-foreground font-medium">{entry.name}</span>
            </button>
            {!collapsed && renderTreeEntries(entry.children, depth + 1)}
          </div>
        );
      }
      const f = entry.file;
      const { icon: Icon } = fileKind(f.path);
      const downloadUrl = fileUrl(agentId, f.id, true);
      return (
        <div
          key={f.path}
          className="group grid grid-cols-[1fr_auto_auto] items-center gap-3 py-2 pr-3 hover:bg-muted/40 rounded-md transition-colors"
          style={{ paddingLeft: `${12 + depth * 16}px` }}
        >
          <button
            onClick={() => setPreviewing({ id: f.id, path: f.path, size: f.size })}
            className="flex items-center gap-2 min-w-0 text-left"
            title="Open preview"
          >
            <Icon className="h-4 w-4 text-muted-foreground shrink-0" />
            <span className="text-sm text-foreground truncate">{entry.name}</span>
          </button>
          <span className="text-[11px] text-muted-foreground/70 whitespace-nowrap">
            {formatRelativeTime(f.modTime)}
          </span>
          <a
            href={downloadUrl}
            download={entry.name}
            className="text-[11px] text-muted-foreground/70 whitespace-nowrap hover:text-foreground"
            title="Download"
          >
            {formatBytes(f.size)}
          </a>
        </div>
      );
    });
  }

  return (
    <>
      <aside
        style={{ width }}
        className="relative z-30 hidden h-[calc(100vh)] -mt-12 shrink-0 flex-col border-l border-border bg-background md:flex"
      >
        <div
          onMouseDown={(e) => { e.preventDefault(); setResizing(true); }}
          className={`absolute -left-1 top-0 bottom-0 w-2 cursor-col-resize z-10 group ${resizing ? "" : ""}`}
          title="Drag to resize"
        >
          <div
            className={`absolute inset-y-0 left-1/2 w-px -translate-x-1/2 transition-colors ${
              resizing ? "bg-primary" : "bg-transparent group-hover:bg-primary/40"
            }`}
          />
        </div>
        <div className="absolute top-0 right-0 left-0 flex h-12 items-center justify-between gap-3 border-b border-border px-4 bg-background z-20">
          <div className="flex min-w-0 items-center gap-2 text-[15px] font-bold">
            <span className="truncate">Workspace</span>
          </div>
          <div className="flex shrink-0 items-center gap-1">
            <a
              href={
                files.length > 0
                  ? zipUrl(agentId, sessionId, projectId)
                  : undefined
              }
              aria-disabled={files.length === 0}
              className={`flex h-8 w-8 items-center justify-center rounded-full transition-colors ${
                files.length === 0
                  ? "text-muted-foreground/40 pointer-events-none"
                  : "text-muted-foreground hover:text-foreground hover:bg-muted/50"
              }`}
              title="Download all as zip"
            >
              <Download className="h-4 w-4" />
            </a>
            {/* Open the workspace folder in the operator's native file
                browser. Self-hosted only — hosted deployments don't
                expose a meaningful "local folder" so the button is
                hidden entirely (we learned the mode from /api/me at
                mount). */}
            {deployMode === "self-hosted" && (
              <button
                onClick={handleReveal}
                disabled={revealing || (!sessionId && !projectId)}
                className="flex h-8 w-8 items-center justify-center rounded-full text-muted-foreground transition-colors hover:bg-muted/50 hover:text-foreground disabled:opacity-50"
                title="Open folder in Finder"
              >
                <FolderSearch className="h-4 w-4" />
              </button>
            )}
            <button
              onClick={refresh}
              disabled={loading}
              className="flex h-8 w-8 items-center justify-center rounded-full text-muted-foreground transition-colors hover:bg-muted/50 hover:text-foreground disabled:opacity-50"
              title="Refresh"
            >
              <RefreshCw className={`h-4 w-4 ${loading ? "animate-spin" : ""}`} />
            </button>
            <button
              onClick={onClose}
              className="flex h-8 w-8 items-center justify-center rounded-full text-muted-foreground transition-colors hover:bg-muted/50 hover:text-foreground"
              title="Close"
              aria-label="Close workspace"
            >
              <X className="h-4 w-4" />
            </button>
          </div>
        </div>
        <div className="flex-1 overflow-y-auto p-2 pt-[3.25rem]">
          {!loading && files.length === 0 ? (
            <p className="px-3 py-8 text-center text-sm text-muted-foreground">
              {projectId
                ? "No files in this project yet."
                : "No files in this session yet."}
            </p>
          ) : (
            <div className="flex flex-col">
              <div className="grid grid-cols-[1fr_auto_auto] gap-3 px-3 py-2 text-[11px] font-medium uppercase tracking-wider text-muted-foreground/70 border-b">
                <span>Name</span>
                <span>Modified</span>
                <span>Size</span>
              </div>
              {renderTreeEntries(fileTree, 0)}
            </div>
          )}
        </div>
      </aside>
      {previewing && (
        <FilePreview
          agentId={agentId}
          file={previewing}
          scope={{ sessionId, projectId }}
          onClose={() => setPreviewing(null)}
        />
      )}
    </>
  );
}

function formatRelativeTime(ts?: number): string {
  if (!ts) return "—";
  const d = new Date(ts * 1000);
  const now = Date.now();
  const diff = now - d.getTime();
  if (diff < 60_000) return "just now";
  if (diff < 3600_000) return `${Math.floor(diff / 60_000)}m ago`;
  if (diff < 86400_000) return `${Math.floor(diff / 3600_000)}h ago`;
  if (diff < 7 * 86400_000) return `${Math.floor(diff / 86400_000)}d ago`;
  return d.toLocaleDateString(undefined, { month: "short", day: "numeric" });
}

function FilePreview({ agentId, file, scope, onClose }: { agentId: string; file: ProducedFile; scope?: FileScope; onClose: () => void }) {
  const { preview, language } = fileKind(file.path);
  const src = producedFileURL(agentId, file, false, scope);
  const downloadUrl = producedFileURL(agentId, file, true, scope);
  const basename = file.path.split("/").pop() || file.path;
  const [text, setText] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [htmlView, setHtmlView] = useState<"rendered" | "source">("rendered");

  useEffect(() => {
    // HTML fetches its text lazily only when the user switches to source view.
    if (!src) return;
    if (preview !== "markdown" && preview !== "text" && preview !== "code") return;
    let cancelled = false;
    fetch(src)
      .then((r) => { if (!r.ok) throw new Error(`HTTP ${r.status}`); return r.text(); })
      .then((t) => {
        if (cancelled) return;
        // Pretty-print JSON for readability.
        if (preview === "code" && language === "json") {
          try { setText(JSON.stringify(JSON.parse(t), null, 2)); return; } catch { /* fall through to raw */ }
        }
        setText(t);
      })
      .catch((e) => { if (!cancelled) setError(String(e)); });
    return () => { cancelled = true; };
  }, [src, preview]);

  useEffect(() => {
    if (!src) return;
    if (preview !== "html" || htmlView !== "source" || text !== null) return;
    let cancelled = false;
    fetch(src)
      .then((r) => { if (!r.ok) throw new Error(`HTTP ${r.status}`); return r.text(); })
      .then((t) => { if (!cancelled) setText(t); })
      .catch((e) => { if (!cancelled) setError(String(e)); });
    return () => { cancelled = true; };
  }, [src, preview, htmlView, text]);

  if (!src || !downloadUrl) {
    return null;
  }

  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center bg-background/95 p-4" onClick={onClose}>
      <div className="flex h-[85vh] w-full max-w-4xl flex-col rounded-xl border border-border bg-card shadow-2xl" onClick={(e) => e.stopPropagation()}>
        <div className="flex items-center justify-between border-b border-border px-4 py-3 shrink-0">
          <div className="flex items-center gap-2 min-w-0">
            <FileText className="h-4 w-4 text-muted-foreground shrink-0" />
            <span className="font-medium text-sm truncate">{basename}</span>
            {file.size !== undefined && (
              <span className="text-[11px] text-muted-foreground shrink-0">{formatBytes(file.size)}</span>
            )}
          </div>
          <div className="flex items-center gap-1 shrink-0">
            {preview === "html" && (
              <button
                onClick={() => setHtmlView(htmlView === "rendered" ? "source" : "rendered")}
                className="rounded-md p-1.5 text-muted-foreground hover:text-foreground hover:bg-muted/50"
                title={htmlView === "rendered" ? "View source" : "View rendered"}
              >
                {htmlView === "rendered" ? <Code2 className="h-4 w-4" /> : <Eye className="h-4 w-4" />}
              </button>
            )}
            <a
              href={downloadUrl}
              download={basename}
              className="rounded-md p-1.5 text-muted-foreground hover:text-foreground hover:bg-muted/50"
              title="Download"
            >
              <Download className="h-4 w-4" />
            </a>
            <button
              onClick={onClose}
              className="rounded-md p-1.5 text-muted-foreground hover:text-foreground hover:bg-muted/50"
              title="Close"
            >
              <X className="h-4 w-4" />
            </button>
          </div>
        </div>
        <div className="flex-1 overflow-auto p-4 min-h-0">
          {preview === "image" && (
            <img src={src} alt={basename} className="max-w-full max-h-full mx-auto object-contain" />
          )}
          {preview === "pdf" && (
            <iframe src={src} className="h-full w-full border-0" title={basename} />
          )}
          {preview === "markdown" && (
            error ? <p className="text-sm text-destructive">Failed to load: {error}</p>
            : text === null ? <p className="text-sm text-muted-foreground">Loading…</p>
            : (
              <ChatMarkdown text={text} />
            )
          )}
          {preview === "code" && (
            error ? <p className="text-sm text-destructive">Failed to load: {error}</p>
            : text === null ? <p className="text-sm text-muted-foreground">Loading…</p>
            : (
              <ChatMarkdown text={`\`\`\`${language ?? ""}\n${text}\n\`\`\``} />
            )
          )}
          {preview === "text" && (
            error ? <p className="text-sm text-destructive">Failed to load: {error}</p>
            : text === null ? <p className="text-sm text-muted-foreground">Loading…</p>
            : (
              <pre className="text-xs font-mono whitespace-pre-wrap break-all bg-muted/30 rounded p-3">{text}</pre>
            )
          )}
          {preview === "html" && (
            htmlView === "rendered" ? (
              // sandbox="allow-scripts" runs the page in a null origin: CSS,
              // animations, charts work, but scripts can't reach parent
              // cookies/storage/API — safe for untrusted agent output.
              <iframe
                src={src}
                sandbox="allow-scripts"
                className="h-full w-full border-0 rounded bg-white"
                title={basename}
              />
            ) : error ? <p className="text-sm text-destructive">Failed to load: {error}</p>
            : text === null ? <p className="text-sm text-muted-foreground">Loading…</p>
            : (
              <pre className="text-xs font-mono whitespace-pre-wrap break-all bg-muted/30 rounded p-3">{text}</pre>
            )
          )}
          {preview === "none" && (
            <div className="flex flex-col items-center justify-center h-full gap-3 text-center">
              <File className="h-12 w-12 text-muted-foreground/50" />
              <p className="text-sm text-muted-foreground">Preview not available for this file type.</p>
              <a href={downloadUrl} download={basename} className="inline-flex items-center gap-2 rounded-md bg-primary px-3 py-1.5 text-xs font-medium text-primary-foreground hover:bg-primary/90">
                <Download className="h-3.5 w-3.5" /> Download
              </a>
            </div>
          )}
        </div>
      </div>
    </div>
  );
}

function SlashMenu({
  items,
  activeIndex,
  onHover,
  onSelect,
}: {
  items: SlashItem[];
  activeIndex: number;
  onHover: (i: number) => void;
  onSelect: (s: SlashItem) => void;
}) {
  return (
    <div className="absolute bottom-full left-0 right-0 mb-2 rounded-xl border border-border bg-popover shadow-lg overflow-hidden z-20">
      <div className="max-h-[320px] overflow-y-auto py-1">
        {items.map((it, i) => {
          const isCmd = it.kind === "command";
          const Icon = isCmd ? Terminal : Puzzle;
          const badge = isCmd ? "command" : (it.type || "skill");
          const label = isCmd ? `/${it.name}` : it.name;
          return (
            <button
              key={`${it.kind}-${it.name}`}
              // onMouseDown fires before the textarea's onBlur so the click
              // isn't swallowed by the blur-driven menu close.
              onMouseDown={(e) => {
                e.preventDefault();
                onSelect(it);
              }}
              onMouseEnter={() => onHover(i)}
              className={`w-full flex items-start gap-3 px-3 py-2 text-left transition-colors ${
                i === activeIndex ? "bg-muted/60" : "hover:bg-muted/40"
              }`}
            >
              <Icon className="h-4 w-4 mt-0.5 shrink-0 text-muted-foreground" />
              <div className="flex-1 min-w-0">
                <div className="flex items-center gap-2">
                  <p className="text-sm font-medium truncate">{label}</p>
                  <span className="text-[10px] uppercase tracking-wider text-muted-foreground/70">
                    {badge}
                  </span>
                </div>
                {it.description && (
                  <p className="text-xs text-muted-foreground line-clamp-1">
                    {it.description}
                  </p>
                )}
              </div>
            </button>
          );
        })}
      </div>
      <Link
        href="/skills/"
        className="flex items-center gap-2 border-t border-border px-3 py-2 text-xs text-muted-foreground hover:text-foreground hover:bg-muted/30 transition-colors"
      >
        <SlidersHorizontal className="h-3.5 w-3.5" />
        Manage Skills
      </Link>
    </div>
  );
}
