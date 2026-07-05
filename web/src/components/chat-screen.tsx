"use client";

import { useEffect, useState, useRef, useCallback, useMemo, type ReactNode, type UIEvent } from "react";
import { chatSessionStore } from "@/lib/chat-session-store";
import { useRouter, usePathname, useSearchParams } from "next/navigation";
import { useAgentIdFromURL } from "@/hooks/use-agent-id";
import { Button } from "@/components/ui/button";
import {
  fileUrl, getChatTodo, listAgentFiles, listProjects,
  sendChatStream, steerChat, stopChat, uploadAgentFiles,
  type ChatStreamEvent, type ProjectWorkspaceMode, type SkillInfo, type ToolResultMetadata, type WorkspaceFile,
} from "@/lib/api";
import { apiURL, appPath, routePath } from "@/lib/base-path";
import { terminationMetadataFromEventData } from "@/lib/turn-termination";
import {
  Bot, ArrowUp, Copy, Check, X, Paperclip, Plus, Square, FolderOpen,
  RotateCcw,
} from "lucide-react";
import Link from "next/link";
import { copyText } from "@/lib/utils";
import { useLocale } from "@/i18n";
import type { ChatMessage, ProducedFile, FileScope, UserAttachment } from "@/types/chat";

import {
  parseAgentRoute, generateSessionId, isPendingPlanContent,
  createResetMarkerMessage,
  applyTerminationMetadataToMessages, SPLIT_MARKER,
  shouldKeepExistingContentOnTerminalContent,
  shouldSurfaceWorkspaceFile, dedupeProducedFiles, hydrateProducedFileIDs,
  parseWrittenSize, stripWorkspaceScopePrefix,
} from "@/components/chat/utils";
import { WorkspacePanel } from "@/components/chat/WorkspacePanel";
import { SlashMenu, BUILTIN_COMMANDS, type SlashItem } from "@/components/chat/SlashMenu";
import { FileMentionMenu, type FileMentionItem } from "@/components/chat/FileMentionMenu";
import { TodoPanel } from "@/components/chat/TodoPanel";
import { ChatHeaderTitle } from "@/components/chat/ChatHeaderTitle";
import { ContextBar } from "@/components/chat/ContextBar";
import { ChatMessageList } from "@/components/chat/ChatMessageList";
import {
  SkillComposerMenu,
  SelectedSkillChips,
  buildSelectedSkillParams,
  type ComposerSkill,
} from "@/components/chat/SkillComposerMenu";
import type { VirtuosoHandle } from "react-virtuoso";
import { useChatStream } from "@/hooks/useChatStream";
import { useChatSessions, invalidateChatSessions, addOptimisticChatSession } from "@/hooks/useChatSessions";
import { useAgent } from "@/hooks/useAgent";
import { useAgentSkills } from "@/hooks/useSkills";
import { usePageHeader } from "@/components/sidebar";
import { channelLabel } from "@/components/channel-icon";

const _timeCache = new Map<number, string>();
const _TIME_CACHE_MAX = 2000;
function formatTimeCached(locale: string, ts: number): string {
  let s = _timeCache.get(ts);
  if (!s) {
    if (_timeCache.size >= _TIME_CACHE_MAX) {
      const keys = Array.from(_timeCache.keys());
      for (let i = 0; i < keys.length / 2; i++) _timeCache.delete(keys[i]);
    }
    s = new Date(ts).toLocaleTimeString(locale as Intl.LocalesArgument, { hour: "2-digit", minute: "2-digit" });
    _timeCache.set(ts, s);
  }
  return s;
}

const COMPOSER_FILE_MENTION_RE = /(@(?:\/workspace\/|workspace\/)[^\s<>{}\[\]()"']+)/g;

type UploadState = {
  status: "uploading" | "error";
  loaded: number;
  total: number;
  percent: number;
  fileCount: number;
  error?: string;
};

function formatUploadBytes(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes <= 0) return "0 B";
  const units = ["B", "KB", "MB", "GB"];
  let value = bytes;
  let unit = 0;
  while (value >= 1024 && unit < units.length - 1) {
    value /= 1024;
    unit++;
  }
  return `${value >= 10 || unit === 0 ? value.toFixed(0) : value.toFixed(1)} ${units[unit]}`;
}

function renderComposerMentionText(value: string): ReactNode[] {
  if (!value) return [];
  const nodes: ReactNode[] = [];
  let lastIndex = 0;
  for (const match of value.matchAll(COMPOSER_FILE_MENTION_RE)) {
    const index = match.index ?? 0;
    if (index > lastIndex) {
      nodes.push(value.slice(lastIndex, index));
    }
    nodes.push(
      <span
        key={`mention-${index}`}
        className="rounded-sm bg-sky-500/15 text-sky-700 dark:text-sky-300"
      >
        {match[0]}
      </span>,
    );
    lastIndex = index + match[0].length;
  }
  if (lastIndex < value.length) {
    nodes.push(value.slice(lastIndex));
  }
  if (value.endsWith("\n")) {
    nodes.push(<br key="trailing-line" />);
  }
  return nodes;
}

export function ChatScreen() {
  const router = useRouter();
  const pathname = usePathname();
  const searchParams = useSearchParams();
  const { locale, t } = useLocale();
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

  // ── SWR-backed data (cached, auto-revalidated) ────────────────────────
  // agent name — replace manual useEffect + getAgent
  const { data: agentData } = useAgent(selectedAgent || null);
  const agentName = agentData?.name || agentData?.id || selectedAgent || "";
  // skills available to this agent — includes global, user-wide, and
  // agent-private skills so the composer mirrors the runtime loader.
  const { data: skills = [] } = useAgentSkills(selectedAgent || null);
  // session list for sidebar + title + channel derivation
  const { data: sessions = [] } = useChatSessions(selectedAgent || null);
  // ─────────────────────────────────────────────────────────────────────
  // Resolved metadata for `urlProjectId`, surfaced as the
  // empty-state info card on /agents/<aid>/project/<pid>. Null until
  // the fetch lands; the card hides while loading rather than
  // flashing a placeholder.
  const [projectInfo, setProjectInfo] = useState<{
    id: string;
    name: string;
    description?: string;
    workspaceMode?: ProjectWorkspaceMode;
    updatedAt?: string;
    createdAt?: string;
  } | null>(null);
  const [sessionId, setSessionId] = useState<string>(
    () => urlSessionId || generateSessionId(),
  );
  const [input, setInput] = useState("");

  // Refs declared before useChatStream since they're passed as arguments.
  const stickToBottomRef = useRef(true);
  const virtuosoHandleRef = useRef<VirtuosoHandle | null>(null);
  const textareaRef = useRef<HTMLTextAreaElement>(null);
  // Set right before a history-navigation setInput() so the next
  // auto-resize effect run skips resizing the composer for that update.
  const suppressAutoResizeRef = useRef(false);
  const composerMentionMirrorRef = useRef<HTMLDivElement>(null);
  const fileInputRef = useRef<HTMLInputElement>(null);
  const skillMenuRef = useRef<HTMLDivElement>(null);
  const skillMenuTriggerRef = useRef<HTMLButtonElement>(null);
  const stopInFlightRef = useRef(new Set<string>());
  const [stoppingSessionId, setStoppingSessionId] = useState<string | null>(null);
  const scrollToBottom = useCallback(
    () => virtuosoHandleRef.current?.scrollToIndex({ index: "LAST", align: "end", behavior: "auto" }),
    [],
  );

  const {
    messages,
    sending,
    loadedSessionId,
    historyError,
    todoItems,
    todoVisible,
    subagentProgress,
    contextStatus,
    streamingMsgId,
    handleRenameTitle,
    applySteerEvent,
    handleNewChat,
    handleSelectSession,
  } = useChatStream({
    selectedAgent,
    sessionId,
    setSessionId,
    urlSessionId,
    urlProjectId,
    router,
    stickToBottomRef,
    scrollToBottom,
  });

  // Derive session-level data from the SWR sessions list.
  const sessionTitle = useMemo(() => {
    const s = sessions.find((x) => x.id === sessionId);
    return s?.title || s?.preview || "";
  }, [sessions, sessionId]);
  const currentChannel = useMemo(() => {
    const s = sessions.find((x) => x.id === sessionId);
    return s?.channel || "web";
  }, [sessions, sessionId]);
  const isReadOnlyChannel = currentChannel !== "web";
  const isReadOnlyView = isReadOnlyChannel || isActAsView;
  const isHydratingExistingSession =
    !!urlSessionId &&
    loadedSessionId !== sessionId &&
    messages.length === 0 &&
    !sending;
  const stopping = stoppingSessionId === sessionId;
  const composerDisabled = !selectedAgent || isReadOnlyView || !!historyError;
  const [uploadState, setUploadState] = useState<UploadState | null>(null);
  const uploadInProgress = uploadState?.status === "uploading";
  const composerActionDisabled = composerDisabled || isHydratingExistingSession || sending || stopping || uploadInProgress;

  const [copiedId, setCopiedId] = useState<string | null>(null);
  const [filesSheetOpen, setFilesSheetOpen] = useState(false);
  const [attachments, setAttachments] = useState<File[]>([]);
  // Where an attached file lands on upload. Only surfaced (and only
  // meaningful) in an isolated-mode project session; "shared" targets the
  // project-shared root, "session" this chat's private area.
  const [uploadTarget, setUploadTarget] = useState<"session" | "shared">("session");
  const uploadInFlightRef = useRef(false);
  const [isDragOver, setIsDragOver] = useState(false);
  const dragCounterRef = useRef(0);
  const [skillMenuOpen, setSkillMenuOpen] = useState(false);
  const [skillQuery, setSkillQuery] = useState("");
  const [selectedSkills, setSelectedSkills] = useState<ComposerSkill[]>([]);
  // Lightbox for clicking either an attachment thumbnail (compose box)
  // or an inline image in a sent message bubble. `null` = closed.
  const [lightboxSrc, setLightboxSrc] = useState<string | null>(null);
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

  const [slashOpen, setSlashOpen] = useState(false);
  const [slashQuery, setSlashQuery] = useState("");
  const [slashIndex, setSlashIndex] = useState(0);
  const [fileMentionOpen, setFileMentionOpen] = useState(false);
  const [fileMentionQuery, setFileMentionQuery] = useState("");
  const [fileMentionIndex, setFileMentionIndex] = useState(0);
  const [fileMentionFiles, setFileMentionFiles] = useState<WorkspaceFile[]>([]);
  const [fileMentionLoading, setFileMentionLoading] = useState(false);
  const [historyIndex, setHistoryIndex] = useState(-1);
  const [historyDraft, setHistoryDraft] = useState("");

  const syncComposerMentionMirror = useCallback((e: UIEvent<HTMLTextAreaElement>) => {
    if (!composerMentionMirrorRef.current) return;
    composerMentionMirrorRef.current.scrollTop = e.currentTarget.scrollTop;
    composerMentionMirrorRef.current.scrollLeft = e.currentTarget.scrollLeft;
  }, []);

  const closeFileMention = useCallback(() => {
    setFileMentionOpen(false);
    setFileMentionQuery("");
    setFileMentionIndex(0);
  }, []);

  const closeSkillMenu = useCallback(() => {
    setSkillMenuOpen(false);
    setSkillQuery("");
  }, []);

  const toggleSkillMenu = useCallback(() => {
    setSlashOpen(false);
    closeFileMention();
    if (skillMenuOpen) {
      closeSkillMenu();
      return;
    }
    setSkillQuery("");
    setSkillMenuOpen(true);
  }, [closeFileMention, closeSkillMenu, skillMenuOpen]);

  useEffect(() => {
    if (!skillMenuOpen) return;

    const handlePointerDown = (event: PointerEvent) => {
      const target = event.target;
      if (!(target instanceof Node)) return;
      if (skillMenuRef.current?.contains(target)) return;
      if (skillMenuTriggerRef.current?.contains(target)) return;
      closeSkillMenu();
    };

    document.addEventListener("pointerdown", handlePointerDown, true);
    return () => {
      document.removeEventListener("pointerdown", handlePointerDown, true);
    };
  }, [closeSkillMenu, skillMenuOpen]);

  const lastAgentRef = useRef(selectedAgent);
  useEffect(() => {
    if (lastAgentRef.current === selectedAgent) return;
    lastAgentRef.current = selectedAgent;
    chatSessionStore.resetSession(sessionId);
    setAttachments([]);
    setUploadState(null);
    uploadInFlightRef.current = false;
    setSelectedSkills([]);
    closeSkillMenu();
    closeFileMention();
  }, [selectedAgent, sessionId, closeFileMention, closeSkillMenu]);

  const lastSessionRef = useRef(sessionId);
  useEffect(() => {
    if (lastSessionRef.current === sessionId) return;
    lastSessionRef.current = sessionId;
    // Unsent draft text belongs to the session it was typed in — don't
    // leak it into the next session the user switches to.
    setInput("");
    setHistoryIndex(-1);
    setHistoryDraft("");
    setSelectedSkills([]);
    setUploadState(null);
    uploadInFlightRef.current = false;
    closeSkillMenu();
    closeFileMention();
  }, [sessionId, closeFileMention, closeSkillMenu]);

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

  const fileMentionContext = (value: string, caret: number): { start: number; query: string } | null => {
    const before = value.slice(0, caret);
    const match = /(^|\s)@([^\s@]*)$/.exec(before);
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

  const filteredFileMentionItems = useMemo((): FileMentionItem[] => {
    if (!fileMentionOpen) return [];
    const q = fileMentionQuery.toLowerCase().replace(/^\/?workspace\//, "").replace(/^\//, "");
    return fileMentionFiles
      .map((file) => {
        const label = file.logicalPath ?? stripWorkspaceScopePrefix(file.path);
        const name = label.split("/").pop() || label;
        const labelLower = label.toLowerCase();
        const nameLower = name.toLowerCase();
        let score = 0;
        if (q) {
          if (nameLower.startsWith(q)) score = 1;
          else if (labelLower.startsWith(q)) score = 2;
          else if (nameLower.includes(q)) score = 3;
          else if (labelLower.includes(q)) score = 4;
          else return null;
        }
        return { item: { file, label }, score };
      })
      .filter((entry): entry is { item: FileMentionItem; score: number } => !!entry)
      .sort((a, b) => a.score - b.score || a.item.label.localeCompare(b.item.label))
      .slice(0, 8)
      .map((entry) => entry.item);
  }, [fileMentionFiles, fileMentionOpen, fileMentionQuery]);

  useEffect(() => {
    if (!fileMentionOpen || !selectedAgent || (!sessionId && !urlProjectId)) return;
    let cancelled = false;
    setFileMentionLoading(true);
    const promise = !urlSessionId && urlProjectId
      ? listAgentFiles(selectedAgent, undefined, urlProjectId)
      : listAgentFiles(selectedAgent, sessionId);
    promise
      .then((list) => {
        if (cancelled) return;
        const cleaned = list
          .filter((f) => {
            const rel = f.logicalPath ?? stripWorkspaceScopePrefix(f.path);
            return !!rel && shouldSurfaceWorkspaceFile(f.path);
          })
          .sort((a, b) => (b.modTime || 0) - (a.modTime || 0));
        setFileMentionFiles(cleaned);
      })
      .catch(() => {
        if (!cancelled) setFileMentionFiles([]);
      })
      .finally(() => {
        if (!cancelled) setFileMentionLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [fileMentionOpen, selectedAgent, sessionId, urlProjectId, urlSessionId]);

  useEffect(() => {
    setFileMentionIndex((i) => Math.min(i, Math.max(filteredFileMentionItems.length - 1, 0)));
  }, [filteredFileMentionItems.length]);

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
      closeFileMention();
      closeSkillMenu();
      requestAnimationFrame(() => {
        const pos = before.length + insert.length;
        el.focus();
        el.setSelectionRange(pos, pos);
      });
    },
    [input, closeFileMention, closeSkillMenu],
  );

  const selectFileMention = useCallback(
    (item: FileMentionItem) => {
      const el = textareaRef.current;
      if (!el) return;
      const caret = el.selectionStart ?? input.length;
      const ctx = fileMentionContext(input, caret);
      if (!ctx) return;
      const before = input.slice(0, ctx.start);
      const after = input.slice(caret);
      const insert = `@/workspace/${item.label} `;
      const next = before + insert + after;
      setInput(next);
      closeFileMention();
      requestAnimationFrame(() => {
        const pos = before.length + insert.length;
        el.focus();
        el.setSelectionRange(pos, pos);
      });
    },
    [closeFileMention, input],
  );

  const toggleSelectedSkill = useCallback((skill: SkillInfo) => {
    setSelectedSkills((prev) => {
      if (prev.some((item) => item.name === skill.name)) {
        return prev.filter((item) => item.name !== skill.name);
      }
      return [
        ...prev,
        {
          name: skill.name,
          description: skill.description,
          type: skill.type,
          scope: skill.scope,
        },
      ];
    });
  }, []);

  const removeSelectedSkill = useCallback((name: string) => {
    setSelectedSkills((prev) => prev.filter((skill) => skill.name !== name));
  }, []);

  const openFilePicker = useCallback(() => {
    if (composerActionDisabled) return;
    fileInputRef.current?.click();
  }, [composerActionDisabled]);

  const handleDragEnter = useCallback((e: React.DragEvent) => {
    e.preventDefault();
    if (composerActionDisabled) return;
    // Only react to file drags.
    if (!Array.from(e.dataTransfer.types).includes("Files")) return;
    dragCounterRef.current += 1;
    if (dragCounterRef.current === 1) setIsDragOver(true);
  }, [composerActionDisabled]);

  const handleDragLeave = useCallback((e: React.DragEvent) => {
    e.preventDefault();
    dragCounterRef.current -= 1;
    if (dragCounterRef.current === 0) setIsDragOver(false);
  }, []);

  const handleDragOver = useCallback((e: React.DragEvent) => {
    e.preventDefault();
    e.dataTransfer.dropEffect = "copy";
  }, []);

  const handleDrop = useCallback((e: React.DragEvent) => {
    e.preventDefault();
    dragCounterRef.current = 0;
    setIsDragOver(false);
    if (composerActionDisabled) return;
    const droppedFiles = Array.from(e.dataTransfer.files);
    if (droppedFiles.length > 0) {
      setUploadState(null);
      setAttachments((prev) => [...prev, ...droppedFiles]);
      textareaRef.current?.focus();
    }
  }, [composerActionDisabled]);

  const openSkillSettings = useCallback(() => {
    closeSkillMenu();
    closeFileMention();
    setSlashOpen(false);
    setSlashQuery("");
    setSlashIndex(0);
    const href = selectedAgent
      ? `/agents/${encodeURIComponent(selectedAgent)}/skills/`
      : "/skills/";
    router.push(appPath(href));
  }, [closeFileMention, closeSkillMenu, router, selectedAgent]);

  // handleSend is declared further down (useCallback); the header's
  // "Compact now" action needs to reach it without adding it to the memo
  // deps (which would recreate the header every render). Ref indirection
  // keeps handleCompactNow stable and avoids the TDZ from referencing
  // handleSend before its declaration.
  const handleSendRef = useRef<
    ((overrideText?: string, force?: boolean) => void) | null
  >(null);
  const handleCompactNow = useCallback(() => {
    handleSendRef.current?.("/compact", true);
  }, []);

  const headerSlot = useMemo(
    () => (
      <div className="flex flex-1 items-center justify-between gap-2 min-w-0">
        <ChatHeaderTitle
          title={sessionTitle}
          fallback={`Chat with ${agentName || selectedAgent}`}
          onSave={handleRenameTitle}
        />
        <div className="flex shrink-0 items-center gap-1">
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
      </div>
    ),
    [
      sessionTitle,
      agentName,
      selectedAgent,
      handleRenameTitle,
      filesSheetOpen,
    ],
  );
  usePageHeader(headerSlot, [headerSlot]);

  // Textarea auto-resize: grow with content up to maxHeight. Skipped for
  // history-navigation updates (see suppressAutoResizeRef) so cycling
  // through prior messages of varying length doesn't make the composer
  // jump around — recalled entries scroll inside the current box instead.
  useEffect(() => {
    const el = textareaRef.current;
    if (!el) return;
    if (suppressAutoResizeRef.current) {
      suppressAutoResizeRef.current = false;
      return;
    }
    el.style.height = "auto";
    el.style.height = Math.min(el.scrollHeight, 200) + "px";
  }, [input]);

  // Scroll effects (messagesEndRef + stickToBottomRef scroll listener)
  // have been removed — react-virtuoso handles both via its
  // followOutput prop and atBottomStateChange callback.

  // applySteerEvent renders a server "steer" echo as a user bubble,
  // reconciling against the optimistic pendingSteer bubble (if any) so
  // the message isn't duplicated. seq-dedup is already applied upstream
  // by both event consumers.
  // Takes an explicit `sid` so the SSE handler and sendChatStream callback
  // both target the correct session rather than the currently-active one.

  const handleSend = useCallback(async (overrideText?: string, force?: boolean) => {
    // overrideText lets caller post a message that didn't come from
    // the composer (e.g. the plan-approval button clicking "go"). When
    // present it bypasses the input field entirely — composer state
    // stays as the user left it. force bypasses the in-flight guard;
    // used by the steer 409 fallback (server confirmed no active turn).
    const composerText = (overrideText ?? input).trim();
    const text = composerText;
    const turnSelectedSkills = overrideText === undefined ? selectedSkills : [];
    if (
      (!text && attachments.length === 0) ||
      !selectedAgent ||
      isReadOnlyView ||
      isHydratingExistingSession ||
      !!historyError ||
      uploadInFlightRef.current ||
      (sending && !force)
    ) return;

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
    // /workspace. After the upload is confirmed, we also (a) build
    // user-bubble preview metadata so images render inline in the user's
    // bubble without waiting on the server round-trip, and (b) read
    // images as data URLs so vision-capable models receive them as
    // image_url content parts.
    const filesToUpload = attachments;
    setUploadState(null);

    let userBubbleAttachments: UserAttachment[] = [];
    let imageDataUrls: string[] = [];

    if (filesToUpload.length > 0) {
      try {
        const totalBytes = filesToUpload.reduce((sum, file) => sum + file.size, 0);
        uploadInFlightRef.current = true;
        setUploadState({
          status: "uploading",
          loaded: 0,
          total: totalBytes,
          percent: 0,
          fileCount: filesToUpload.length,
        });
        const uploaded = await uploadAgentFiles(selectedAgent, sid, filesToUpload, (progress) => {
          setUploadState({
            status: "uploading",
            loaded: progress.loaded,
            total: progress.total || totalBytes,
            percent: progress.percent,
            fileCount: filesToUpload.length,
          });
        }, projectIdHint || undefined, uploadTarget === "shared" ? "shared" : undefined);
        if (uploaded.length !== filesToUpload.length) {
          throw new Error(`uploaded ${uploaded.length} of ${filesToUpload.length} files`);
        }
        setUploadState(null);
        setAttachments([]);
        setUploadTarget("session");
        userBubbleAttachments = filesToUpload.map((f) => ({
          name: f.name,
          isImage: f.type.startsWith("image/"),
          previewUrl: f.type.startsWith("image/") ? URL.createObjectURL(f) : undefined,
        }));
      } catch (err) {
        const message = err instanceof Error ? err.message : "unknown error";
        setUploadState({
          status: "error",
          loaded: 0,
          total: filesToUpload.reduce((sum, file) => sum + file.size, 0),
          percent: 0,
          fileCount: filesToUpload.length,
          error: `File upload failed: ${message}`,
        });
        return;
      } finally {
        uploadInFlightRef.current = false;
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
      setSelectedSkills([]);
      closeSkillMenu();
      closeFileMention();
    }
    chatSessionStore.patchSession(sid, { todoVisible: false });
    // Sending always means "I want to see what happens next" — re-pin
    // to bottom even if the user had scrolled up to read earlier in the
    // conversation.
    stickToBottomRef.current = true;

    if (messages.length === 0) {
      let optimisticTitle = text.slice(0, 30);
      if (!optimisticTitle) {
        const firstNonImage = filesToUpload.find((f) => !f.type.startsWith("image/"));
        if (firstNonImage) {
          optimisticTitle = firstNonImage.name + " [file]";
        } else if (filesToUpload.some((f) => f.type.startsWith("image/"))) {
          optimisticTitle = "[image]";
        } else {
          optimisticTitle = "New chat";
        }
      }
      const optimisticSession = {
        id: sid,
        title: optimisticTitle,
        channel: "web",
        projectId: projectIdHint || undefined,
        created_at: new Date().toISOString(),
        updated_at: new Date().toISOString()
      };
      // eslint-disable-next-line @typescript-eslint/no-explicit-any
      addOptimisticChatSession(selectedAgent, optimisticSession as any);
      if (typeof window !== "undefined") {
        window.dispatchEvent(
          new CustomEvent("fastclaw:sessions-changed", {
            detail: {
              agentId: selectedAgent,
              appendSession: optimisticSession,
            },
          }),
        );
      }
    }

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
    let resetHandled = false;

    try {
      const turnParams =
        turnSelectedSkills.length > 0
          ? { selectedSkills: buildSelectedSkillParams(turnSelectedSkills) }
          : undefined;
      // 新增：获取浏览器本地 IANA 时区并随流式聊天请求上报。
      const browserTimezone = Intl.DateTimeFormat().resolvedOptions().timeZone;
      await sendChatStream(selectedAgent, sid, fullText, (evt: ChatStreamEvent) => {
        // __NEW_SESSION__ is a navigation control signal that MUST be
        // handled by this POST stream callback. Check it before the
        // seq-dedup gate — subscribe's `done` handler claims a higher
        // seq (done_seq > content_seq), which would cause dedup to skip
        // this event and leave handleNewChat() never called.
        if (evt.type === "content" && evt.data?.content === "__NEW_SESSION__") {
          handleNewChat();
          invalidateChatSessions(selectedAgent);
          return;
        }
        if (evt.type === "content" && evt.data?.content === "__RESET_SESSION__") {
          resetHandled = true;
          if (typeof evt.seq === "number" && evt.seq >= 0 && evt.seq > sInternal.maxSeq) {
            sInternal.maxSeq = evt.seq;
          }
          sInternal.transientBubbleId = null;
          chatSessionStore.setStreamingMsgId(sid, null);
          chatSessionStore.updateSession(sid, (prev) => ({
            ...prev,
            messages: [createResetMarkerMessage()],
            sending: false,
            loadedSessionId: sid,
            historyError: null,
            todoItems: [],
            todoVisible: false,
            subagentProgress: null,
            streamingMsgId: null,
          }));
          invalidateChatSessions(selectedAgent);
          if (typeof window !== "undefined") {
            window.dispatchEvent(
              new CustomEvent("fastclaw:sessions-changed", {
                detail: { agentId: selectedAgent },
              }),
            );
          }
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
                  const existingContent = updated[idx].content;
                  updated[idx] = {
                    ...updated[idx],
                    content: shouldKeepExistingContentOnTerminalContent(existingContent, meta)
                      ? existingContent
                      : content || existingContent,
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
            if (meta) {
              let handledTerminalContent = false;
              chatSessionStore.updateMessages(sid, (prev) => {
                const last = prev[prev.length - 1];
                if (!last || last.role !== "agent" || !shouldKeepExistingContentOnTerminalContent(last.content, meta)) {
                  return prev;
                }
                const updated = [...prev];
                updated[updated.length - 1] = {
                  ...last,
                  metadata: { ...last.metadata, ...meta },
                };
                handledTerminalContent = true;
                return updated;
              });
              if (handledTerminalContent) {
                curContent = "";
                break;
              }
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
      }, {
        signal: ac.signal,
        imageUrls: imageDataUrls,
        projectId: projectIdHint,
        params: turnParams,
        // 新增：把浏览器时区传入聊天请求，供后端初始化用户时区偏好。
        timezone: browserTimezone,
      });
      if (resetHandled) {
        return;
      }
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
      invalidateChatSessions(selectedAgent);
      // invalidateChatSessions already fires an SWR revalidation —
      // also dispatch the legacy event so the sidebar can update.
      if (typeof window !== "undefined") {
        window.dispatchEvent(
          new CustomEvent("fastclaw:sessions-changed", {
            detail: { agentId: selectedAgent },
          }),
        );
      }
    } catch (err) {
      // AbortError now means local fallback abort or transport teardown.
      // Normal Stop is server-authoritative and should arrive as
      // turn_terminated/done instead of a locally-forged message.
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
      setStoppingSessionId((cur) => cur === sid ? null : cur);
      chatSessionStore.patchSession(sid, {
        sending: false,
        todoVisible: false,
        subagentProgress: null,
        streamingMsgId: null,
      });

      // If this was the first turn, always re-sync the session list at the end.
      // If the request failed completely and wasn't saved, this re-fetch will
      // sweep away the optimistic session we inserted, fixing the "ghost chat" bug.
      if (messages.length === 0) {
        invalidateChatSessions(selectedAgent);
        if (typeof window !== "undefined") {
          window.dispatchEvent(
            new CustomEvent("fastclaw:sessions-changed", {
              detail: { agentId: selectedAgent },
            }),
          );
        }
      }

      // Only focus the textarea if this session is currently active.
      if (sid === sessionId) {
        textareaRef.current?.focus();
      }
    }
  }, [input, attachments, selectedAgent, sessionId, sending, pathname, urlProjectId, applySteerEvent, selectedSkills, isReadOnlyView, isHydratingExistingSession, historyError, closeFileMention, closeSkillMenu]);

  // Keep the ref current so the header's Compact-now action always calls
  // the latest handleSend closure.
  handleSendRef.current = handleSend;

  const handleStop = useCallback(() => {
    if (!selectedAgent || !sessionId || stopInFlightRef.current.has(sessionId)) return;
    stopInFlightRef.current.add(sessionId);
    setStoppingSessionId(sessionId);
    void (async () => {
      try {
        if (typeof console !== "undefined") {
          console.info("[chat] requesting server stop", { agentId: selectedAgent, sessionId });
        }
        await stopChat(selectedAgent, sessionId);
      } catch (err) {
        const status = typeof err === "object" && err !== null && "status" in err
          ? (err as { status?: unknown }).status
          : undefined;
        if (status === 409) {
          setStoppingSessionId((cur) => cur === sessionId ? null : cur);
          return;
        }
        if (typeof console !== "undefined") {
          console.error("[chat] server stop failed; falling back to stream abort", err);
        }
        chatSessionStore.getInternal(sessionId).abort?.abort();
        setStoppingSessionId((cur) => cur === sessionId ? null : cur);
      } finally {
        stopInFlightRef.current.delete(sessionId);
      }
    })();
  }, [selectedAgent, sessionId]);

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
    setHistoryIndex(-1);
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
    setUploadState(null);
    setAttachments((prev) => [...prev, ...newFiles]);
  }, []);

  const removeAttachment = useCallback((idx: number) => {
    if (uploadInFlightRef.current) return;
    setUploadState(null);
    setAttachments((prev) => prev.filter((_, i) => i !== idx));
  }, []);

  const handlePaste = useCallback((e: React.ClipboardEvent<HTMLTextAreaElement>) => {
    if (composerActionDisabled) return;
    const items = e.clipboardData?.items;
    if (!items) return;
    const imageFiles: File[] = [];
    for (let i = 0; i < items.length; i++) {
      const item = items[i];
      if (item.kind === "file" && item.type.startsWith("image/")) {
        const file = item.getAsFile();
        if (file) {
          const ext = item.type.split("/")[1]?.split("+")[0] || "png";
          const namedFile = new File(
            [file],
            `pasted-image-${Date.now()}-${i}.${ext}`,
            { type: item.type },
          );
          imageFiles.push(namedFile);
        }
      }
    }
    if (imageFiles.length > 0) {
      e.preventDefault();
      setUploadState(null);
      setAttachments((prev) => [...prev, ...imageFiles]);
    }
  }, [composerActionDisabled]);

  const handleKeyDown = (e: React.KeyboardEvent<HTMLTextAreaElement>) => {
    // Don't submit while an IME composition is active — Enter in that state
    // is the user confirming the IME candidate (e.g. pinyin → 好), not
    // sending the message. keyCode 229 also signals "composing" on some
    // browsers where isComposing isn't set.
    if (e.nativeEvent.isComposing || e.keyCode === 229) return;

    // Slash menu keyboard handling takes precedence when open: arrows move
    // the selection, Enter confirms, Escape closes without sending.
    if (fileMentionOpen) {
      if (e.key === "ArrowDown" && filteredFileMentionItems.length > 0) {
        e.preventDefault();
        setFileMentionIndex((i) => (i + 1) % filteredFileMentionItems.length);
        return;
      }
      if (e.key === "ArrowUp" && filteredFileMentionItems.length > 0) {
        e.preventDefault();
        setFileMentionIndex((i) => (i - 1 + filteredFileMentionItems.length) % filteredFileMentionItems.length);
        return;
      }
      if ((e.key === "Enter" || e.key === "Tab") && filteredFileMentionItems.length > 0) {
        e.preventDefault();
        selectFileMention(filteredFileMentionItems[fileMentionIndex]);
        return;
      }
      if (e.key === "Escape") {
        e.preventDefault();
        closeFileMention();
        return;
      }
    }

    // History navigation logic
    if (e.key === "ArrowUp" || e.key === "ArrowDown") {
      const userMsgs = messages.filter(m => m.role === "user");
      // If we are navigating history (input was empty or we are already in history mode)
      if (userMsgs.length > 0 && (input === "" || historyIndex >= 0)) {
        e.preventDefault();

        if (e.key === "ArrowUp") {
          const nextIndex = historyIndex + 1;
          if (nextIndex < userMsgs.length) {
            if (historyIndex === -1) setHistoryDraft(input);
            setHistoryIndex(nextIndex);
            // Recalled entries can be multi-line and much longer than the
            // current draft — don't let the composer grow/shrink to fit
            // them (jarring while flicking through history) and land the
            // caret at the top of the entry rather than its bottom line,
            // so the box shows the start of the message instead of
            // scrolling straight to the end.
            suppressAutoResizeRef.current = true;
            setInput((userMsgs[userMsgs.length - 1 - nextIndex].content as string) || "");
            requestAnimationFrame(() => {
              const el = textareaRef.current;
              if (!el) return;
              el.setSelectionRange(0, 0);
              el.scrollTop = 0;
            });
          }
        } else if (e.key === "ArrowDown") {
          const nextIndex = historyIndex - 1;
          if (nextIndex === -1) {
            setHistoryIndex(-1);
            setInput(historyDraft);
          } else if (nextIndex >= 0) {
            setHistoryIndex(nextIndex);
            suppressAutoResizeRef.current = true;
            setInput((userMsgs[userMsgs.length - 1 - nextIndex].content as string) || "");
            requestAnimationFrame(() => {
              const el = textareaRef.current;
              if (!el) return;
              el.setSelectionRange(0, 0);
              el.scrollTop = 0;
            });
          }
        }
        return;
      }
    }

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
    // Any manual edit exits history-browsing mode so the up/down keys go
    // back to being plain cursor movement instead of clobbering what the
    // user just typed with a history entry.
    if (historyIndex !== -1) setHistoryIndex(-1);
    const caret = e.target.selectionStart ?? next.length;
    const ctx = slashContext(next, caret);
    if (ctx) {
      closeSkillMenu();
      closeFileMention();
      setSlashOpen(true);
      setSlashQuery(ctx.query);
      setSlashIndex(0);
      return;
    }
    const fileCtx = fileMentionContext(next, caret);
    if (fileCtx) {
      closeSkillMenu();
      setSlashOpen(false);
      setFileMentionOpen(true);
      setFileMentionQuery(fileCtx.query);
      setFileMentionIndex(0);
    } else {
      setSlashOpen(false);
      closeFileMention();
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

  const formatTimeFormatted = (ts: number) => formatTimeCached(locale, ts);

  // Stable file scope object for FilesPanel — avoids a new object reference
  // on every messageElements useMemo run, allowing FilesPanel (memo-wrapped)
  // to skip re-renders when session/project haven't changed.
  const fileScope = useMemo(
    () => ({ sessionId, projectId: urlProjectId }),
    [sessionId, urlProjectId],
  );

  // Empty new-chat state only applies after the current session is known
  // to be loaded. Existing sessions briefly have messages=[] while history
  // hydrates; treating that as a new chat causes the empty composer flash.
  const isEmpty = !isHydratingExistingSession && !historyError && messages.length === 0;
  const hasUserMessages = messages.some((m) => m.role === "user");
  const canShowHistoryHint = hasUserMessages || isHydratingExistingSession;
  // Suppressed while another anchored popover (slash menu, @-mention menu,
  // skill menu) is open — they share the same anchor point above the
  // composer and shouldn't visually stack.
  const showHistoryHint =
    (input === "" || historyIndex >= 0) &&
    canShowHistoryHint &&
    !slashOpen &&
    !fileMentionOpen &&
    !skillMenuOpen;
  // Compute the id of the latest agent bubble that's a pending plan
  // (numbered plan + "Reply `go` to execute" footer), only when no
  // user message has followed it. This is the single bubble that gets
  // the inline approve/cancel buttons; older plans further up the
  // history never get buttons re-rendered on them.

  // Hero title — same on the bare agent home and a project landing page.
  const heroTitle = t("chat.heroTitle");
  // pendingPlanId is computed inside ChatMessageList/computeRenderItems.
  const pendingPlanId: string | null = useMemo(() => {
    if (sending) return null;
    for (let i = messages.length - 1; i >= 0; i--) {
      const m = messages[i];
      if (m.role === "user") return null;
      if (m.role === "agent" && isPendingPlanContent(m.content)) return m.id;
    }
    return null;
  }, [messages, sending]);

  return (
    <div className="flex h-[calc(100vh-3rem)] flex-row">
      <div
        className={
          "relative flex flex-1 min-w-0 flex-col" +
          (isEmpty ? " justify-center pb-12" : "")
        }
        onDragEnter={handleDragEnter}
        onDragLeave={handleDragLeave}
        onDragOver={handleDragOver}
        onDrop={handleDrop}
      >
        {isDragOver && (
          <div className="pointer-events-none absolute inset-0 z-50 flex flex-col items-center justify-center gap-3 rounded-lg border-2 border-dashed border-primary bg-primary/10 backdrop-blur-[2px]">
            <Paperclip className="h-10 w-10 text-primary" />
            <p className="text-sm font-medium text-primary">松开以添加附件</p>
          </div>
        )}
        {/* Messages — react-virtuoso virtual list */}
        <div className={"min-h-0 overflow-hidden " + (isEmpty ? "shrink-0" : "flex-1")}>
          <ChatMessageList
            key={sessionId}
            messages={messages}
            subagentProgress={subagentProgress ?? {}}
            agentId={selectedAgent}
            sessionId={sessionId}
            projectId={urlProjectId}
            pendingPlanId={pendingPlanId}
            copiedId={copiedId}
            sending={sending}
            streamingMsgId={streamingMsgId}
            fileScope={fileScope}
            formatTime={formatTimeFormatted}
            heroTitle={heroTitle}
            isEmpty={isEmpty}
            isLoading={isHydratingExistingSession}
            error={historyError}
            stickToBottomRef={stickToBottomRef}
            onCopy={handleCopy}
            onRetry={handleRetry}
            onSend={handleSend}
            onLightbox={setLightboxSrc}
            onOpenFiles={() => setFilesSheetOpen(true)}
            onEditInput={() => { setInput(""); textareaRef.current?.focus(); }}
            onNewChat={handleNewChat}
            onScrollRef={(h) => { virtuosoHandleRef.current = h; }}
          />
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
        <div className="shrink-0 px-4 pb-6 pt-4">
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
              <div className="mb-2 rounded-lg border border-blue-500/30 bg-blue-500/10 px-3 py-2 text-xs text-blue-700 dark:text-blue-300">
                Read-only — you&apos;re viewing another user&apos;s chat.
                Sending messages here is disabled.
              </div>
            )}
            <input
              ref={fileInputRef}
              type="file"
              multiple
              className="sr-only"
              onChange={handleFilePick}
              disabled={composerActionDisabled}
            />
            {skillMenuOpen && (
              <div ref={skillMenuRef}>
                <SkillComposerMenu
                  skills={skills}
                  selectedSkills={selectedSkills}
                  query={skillQuery}
                  onQueryChange={setSkillQuery}
                  onToggleSkill={toggleSelectedSkill}
                  onAttachFiles={openFilePicker}
                  onClose={closeSkillMenu}
	                  disabled={composerActionDisabled}
	                  addHref={
	                    selectedAgent ? `/agents/${selectedAgent}/skills/?tab=skillhub` : "/skills/?tab=skillhub"
	                  }
                  manageHref={
                    selectedAgent ? `/agents/${selectedAgent}/skills/` : "/skills/"
                  }
                  onManageSkills={selectedAgent ? openSkillSettings : undefined}
                />
              </div>
            )}
            {slashOpen && !skillMenuOpen && filteredItems.length > 0 && (
              <SlashMenu
                items={filteredItems}
                activeIndex={slashIndex}
                onHover={setSlashIndex}
                onSelect={selectItem}
                manageHref={
                  selectedAgent ? `/agents/${selectedAgent}/skills/` : "/skills/"
                }
                onManageSkills={selectedAgent ? openSkillSettings : undefined}
              />
            )}
            {fileMentionOpen && !skillMenuOpen && (
              <FileMentionMenu
                items={filteredFileMentionItems}
                activeIndex={fileMentionIndex}
                loading={fileMentionLoading}
                query={fileMentionQuery}
                onHover={setFileMentionIndex}
                onSelect={selectFileMention}
              />
            )}
            {/* Always mounted (not conditionally rendered) and absolutely
                positioned above the composer so toggling it never affects
                the composer's own height — visibility is driven purely by
                opacity/transform, the same pattern used for the slash and
                file-mention popovers above. */}
            <div
              aria-hidden={!showHistoryHint}
              className={
                "pointer-events-none absolute inset-x-0 bottom-full z-10 mb-2 flex justify-center transition-all duration-150 ease-out " +
                (showHistoryHint ? "translate-y-0 opacity-100" : "translate-y-1 opacity-0")
              }
            >
              <span className="rounded-full border border-border/60 bg-popover/95 px-3 py-1 text-[11px] text-muted-foreground shadow-sm backdrop-blur-sm">
                {t("chat.historyHint") || "Press ↑ or ↓ to navigate your message history"}
              </span>
            </div>
            {/* Context window meter — a vertical "water level" pill floating
                just to the right of the composer (absolute so it never shifts
                the centered max-w-4xl box). Fills bottom→top and shades
                green→red as the window fills. Hidden in the empty state and
                self-hides until the first budget lands; seeded from the
                persisted budget on load so it survives a refresh. */}
            <div
              className={
                "relative border border-[#dadce0] bg-background shadow-[0_2px_12px_rgba(60,64,67,0.14)] focus-within:border-[#c7d2fe] focus-within:shadow-[0_3px_18px_rgba(60,64,67,0.18)] transition-[border-color,box-shadow] dark:border-border dark:bg-card " +
                (isEmpty ? "rounded-[28px] px-5 pt-4 pb-3" : "rounded-[28px] px-4 py-3")
              }
            >
              {/* Context window meter — a vertical "water level" pill pinned to
                  the right of the input box, exactly matching its height
                  (inset-y-0) and rounding. Fills bottom→top and shades
                  green→red as the window fills. Hidden in the empty state and
                  self-hides until the first budget lands; seeded from the
                  persisted budget on load so it survives a refresh. */}
              {!isEmpty && (
                <div className="pointer-events-none absolute inset-y-0 left-full z-10 hidden pl-2 lg:block">
                  <ContextBar
                    className="pointer-events-auto"
                    status={contextStatus}
                    onCompact={handleCompactNow}
                    t={t}
                  />
                </div>
              )}
              {attachments.length > 0 && (
                <div className="mb-2 border-b border-border/60 pb-2">
                  <div className="flex flex-wrap gap-2">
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
                              disabled={uploadInProgress}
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
                              disabled={uploadInProgress}
                              className="absolute right-0.5 top-0.5 flex h-4 w-4 items-center justify-center rounded-full bg-background/80 text-muted-foreground opacity-0 transition group-hover:opacity-100 hover:text-foreground disabled:cursor-not-allowed disabled:opacity-40"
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
                          className="flex items-center gap-1.5 rounded-md bg-muted/60 py-1 pl-2 pr-1 text-xs"
                        >
                          <Paperclip className="h-3 w-3 text-muted-foreground" />
                          <span className="max-w-[160px] truncate">{f.name}</span>
                          <button
                            type="button"
                            onClick={() => removeAttachment(i)}
                            disabled={uploadInProgress}
                            className="rounded p-0.5 text-muted-foreground hover:bg-muted-foreground/15 hover:text-foreground disabled:cursor-not-allowed disabled:opacity-40"
                            aria-label="Remove attachment"
                          >
                            <X className="h-3 w-3" />
                          </button>
                        </div>
                      );
                    })}
                  </div>
                  {urlProjectId &&
                    projectInfo?.workspaceMode === "isolated_sessions" && (
                      <div className="mt-2 flex items-center gap-2 text-xs">
                        <span className="text-muted-foreground">{t("chat.uploadTarget.label")}</span>
                        <div className="inline-flex overflow-hidden rounded-md border border-border">
                          {(
                            [
                              ["session", t("chat.uploadTarget.session")],
                              ["shared", t("chat.uploadTarget.shared")],
                            ] as const
                          ).map(([value, label]) => (
                            <button
                              key={value}
                              type="button"
                              onClick={() => setUploadTarget(value)}
                              disabled={uploadInProgress}
                              aria-pressed={uploadTarget === value}
                              className={
                                "px-2.5 py-1 transition disabled:cursor-not-allowed disabled:opacity-40 " +
                                (uploadTarget === value
                                  ? "bg-[#1a73e8] text-white"
                                  : "bg-transparent text-muted-foreground hover:bg-muted-foreground/10")
                              }
                            >
                              {label}
                            </button>
                          ))}
                        </div>
                      </div>
                    )}
                  {uploadState && (
                    <div className="mt-2 rounded-md border border-border/70 bg-muted/35 px-3 py-2">
                      <div className="flex items-center justify-between gap-3 text-xs">
                        <span className={uploadState.status === "error" ? "text-destructive" : "text-muted-foreground"}>
                          {uploadState.status === "error"
                            ? uploadState.error || "File upload failed"
                            : `Uploading ${uploadState.fileCount} file${uploadState.fileCount === 1 ? "" : "s"}... ${uploadState.percent}%`}
                        </span>
                        {uploadState.status === "uploading" && (
                          <span className="shrink-0 tabular-nums text-muted-foreground">
                            {formatUploadBytes(uploadState.loaded)} / {formatUploadBytes(uploadState.total)}
                          </span>
                        )}
                      </div>
                      <div className="mt-2 h-1.5 overflow-hidden rounded-full bg-background">
                        <div
                          className={
                            "h-full rounded-full transition-[width] duration-150 " +
                            (uploadState.status === "error" ? "bg-destructive" : "bg-[#1a73e8]")
                          }
                          style={{ width: `${uploadState.status === "error" ? 100 : uploadState.percent}%` }}
                        />
                      </div>
                    </div>
                  )}
                </div>
              )}
              <SelectedSkillChips
                skills={selectedSkills}
                onRemove={removeSelectedSkill}
              />
              {/* Empty-state composer: Manus-style — textarea fills the
                  top, action row sits below it. Once messages exist we
                  swing back to the compact single-row layout so the
                  composer doesn't dominate the chat. */}
              {isEmpty ? (
                <>
                  <div className="relative w-full">
                    <div
                      ref={composerMentionMirrorRef}
                      aria-hidden="true"
                      className="pointer-events-none absolute inset-0 overflow-hidden whitespace-pre-wrap break-words text-base leading-6 text-foreground"
                    >
                      {renderComposerMentionText(input)}
                    </div>
                    <textarea
                      ref={textareaRef}
                      value={input}
                      onChange={handleInputChange}
                      onKeyDown={handleKeyDown}
                      onPaste={handlePaste}
                      onScroll={syncComposerMentionMirror}
                      onBlur={() => setTimeout(() => {
                        setSlashOpen(false);
                        closeFileMention();
                      }, 120)}
                      placeholder={
                        isActAsView
                          ? "Read-only — viewing another user's chat"
                          : isReadOnlyChannel
                            ? `Read-only — reply from ${channelLabel(currentChannel)}`
                            : selectedAgent
                              ? t("chat.composerPlaceholder", { agent: agentName || selectedAgent })
                              : "Select an agent first"
                      }
                      disabled={composerDisabled || uploadInProgress}
                      rows={3}
                      className="relative block w-full resize-none bg-transparent text-base leading-6 text-transparent caret-foreground placeholder:text-muted-foreground/50 outline-none selection:bg-primary/20 disabled:opacity-50"
                      style={{ maxHeight: 240, minHeight: 72 }}
                    />
                  </div>
                  <div className="mt-2 flex items-center justify-between">
                    <div className="flex items-center gap-2 min-w-0">
                      <button
                        ref={skillMenuTriggerRef}
                        type="button"
                        onClick={toggleSkillMenu}
                        className={`flex h-10 w-10 shrink-0 items-center justify-center rounded-full bg-[#f1f3f4] text-[#202124] transition-colors dark:bg-muted dark:text-foreground ${
                          composerActionDisabled
                            ? "opacity-50 cursor-not-allowed"
                            : "hover:bg-[#e8eaed] cursor-pointer dark:hover:bg-muted/80"
                        }`}
                        aria-label={t("chat.skillComposer.addFilesOrSkills")}
                        aria-expanded={skillMenuOpen}
                        disabled={composerActionDisabled}
                      >
                        <Plus className="h-5 w-5" />
                      </button>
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
                        disabled={stopping}
                        size="icon"
                        className="h-11 w-11 shrink-0 rounded-full bg-[#1a73e8] text-white hover:bg-[#1557b0] disabled:opacity-70"
                        aria-label={t("chat.stopGenerating")}
                      >
                        <Square className="h-3.5 w-3.5 fill-current" />
                      </Button>
                    ) : (
                      <Button
                        onClick={() => handleSend()}
                        disabled={composerActionDisabled || (!input.trim() && attachments.length === 0)}
                        size="icon"
                        className="h-11 w-11 shrink-0 rounded-full bg-[#1a73e8] text-white hover:bg-[#1557b0] disabled:bg-[#d2e3fc] disabled:text-white disabled:opacity-100 dark:disabled:bg-muted"
                        aria-label={t("chat.sendMessage")}
                      >
                        <ArrowUp className="h-5 w-5" />
                      </Button>
                    )}
                  </div>
                </>
              ) : (
                <div className="flex items-center gap-2">
                  <button
                    ref={skillMenuTriggerRef}
                    type="button"
                    onClick={toggleSkillMenu}
                    className={`flex h-10 w-10 shrink-0 items-center justify-center rounded-full bg-[#f1f3f4] text-[#202124] transition-colors dark:bg-muted dark:text-foreground ${
                      composerActionDisabled
                        ? "opacity-50 cursor-not-allowed"
                        : "hover:bg-[#e8eaed] cursor-pointer dark:hover:bg-muted/80"
                    }`}
                    aria-label={t("chat.skillComposer.addFilesOrSkills")}
                    aria-expanded={skillMenuOpen}
                    disabled={composerActionDisabled}
                  >
                    <Plus className="h-5 w-5" />
                  </button>
                  <div className="relative min-w-0 flex-1">
                    <div
                      ref={composerMentionMirrorRef}
                      aria-hidden="true"
                      className="pointer-events-none absolute inset-0 overflow-hidden whitespace-pre-wrap break-words py-2 text-base leading-6 text-foreground"
                    >
                      {renderComposerMentionText(input)}
                    </div>
                    <textarea
                      ref={textareaRef}
                      value={input}
                      onChange={handleInputChange}
                      onKeyDown={handleKeyDown}
                      onPaste={handlePaste}
                      onScroll={syncComposerMentionMirror}
                      onBlur={() => setTimeout(() => {
                        setSlashOpen(false);
                        closeFileMention();
                      }, 120)}
                      placeholder={
                        isActAsView
                          ? "Read-only — viewing another user's chat"
                          : isReadOnlyChannel
                            ? `Read-only — reply from ${channelLabel(currentChannel)}`
                            : selectedAgent
                              ? t("chat.composerPlaceholder", { agent: agentName || selectedAgent })
                              : "Select an agent first"
                      }
                      disabled={composerDisabled || uploadInProgress}
                      rows={1}
                      className="relative w-full resize-none bg-transparent py-2 text-base leading-6 text-transparent caret-foreground placeholder:text-muted-foreground/50 outline-none selection:bg-primary/20 disabled:opacity-50"
                      style={{ maxHeight: 200, minHeight: 40 }}
                    />
                  </div>
                  {sending ? (
                    <Button
                      onClick={handleStop}
                      disabled={stopping}
                      size="icon"
                      className="h-11 w-11 shrink-0 rounded-full bg-[#1a73e8] text-white hover:bg-[#1557b0] disabled:opacity-70"
                      aria-label={t("chat.stopGenerating")}
                    >
                      <Square className="h-3.5 w-3.5 fill-current" />
                    </Button>
                  ) : (
                    <Button
                      onClick={() => handleSend()}
                      disabled={composerActionDisabled || (!input.trim() && attachments.length === 0)}
                      size="icon"
                      className="h-11 w-11 shrink-0 rounded-full bg-[#1a73e8] text-white hover:bg-[#1557b0] disabled:bg-[#d2e3fc] disabled:text-white disabled:opacity-100 dark:disabled:bg-muted"
                      aria-label={t("chat.sendMessage")}
                    >
                      <ArrowUp className="h-5 w-5" />
                    </Button>
                  )}
                </div>
              )}
              {!composerDisabled && (
                <div className="mt-2 flex flex-col items-center gap-0.5 text-[11px] leading-4 text-muted-foreground/60">
                  <p>{t("chat.composerHint")}</p>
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
