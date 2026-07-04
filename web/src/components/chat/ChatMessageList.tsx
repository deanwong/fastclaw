"use client";

import { memo, useEffect, useLayoutEffect, useMemo, useCallback, useRef, useState, type RefObject } from "react";
import { Virtuoso, type VirtuosoHandle } from "react-virtuoso";
import { splitDataImages } from "@/components/chat/image-utils";
import { splitOnMarker, SPLIT_MARKER } from "@/components/chat/utils";
import { ToolCallGroup, ToolRoundsBundle } from "@/components/chat/ToolCallGroup";
import { FilesPanel } from "@/components/chat/FilesPanel";
import {
  ChatMessageBubble,
  type AttachedImage,
} from "@/components/chat/ChatMessageBubble";
import type { ChatMessage, FileScope } from "@/types/chat";
import { DotSpinner } from "@/components/ui/dot-spinner";

// ── Render-item types ─────────────────────────────────────────────────────

type BubbleItem = {
  kind: "bubble";
  key: string;
  msg: ChatMessage;
  attachedImages: AttachedImage[];
};

type ToolBundleItem = {
  kind: "tool-bundle";
  key: string;
  rounds: ChatMessage[];
};

type SplitBubbleItem = {
  kind: "split-bubble";
  key: string;
  /** Original message with content replaced by this part */
  msg: ChatMessage;
  content: string;
  isLast: boolean;
};

type ResetDividerItem = {
  kind: "reset-divider";
  key: string;
  timestamp: number;
};

type RenderItem = BubbleItem | ToolBundleItem | SplitBubbleItem | ResetDividerItem;

const INIT_STABLE_REVEAL_MS = 350;
const INIT_FALLBACK_REVEAL_MS = 1800;
const STREAM_IDLE_TYPING_DELAY_MS = 1200;

// ── Preprocessing ─────────────────────────────────────────────────────────

/**
 * computeRenderItems converts the flat messages array into a list of
 * virtual-scroll items. It:
 *  1. Bundles consecutive tool-group rounds into one ToolBundleItem.
 *  2. Splits agent messages containing SPLIT_MARKER into separate bubbles.
 *  3. Collects base64 images from tool-group results and associates them
 *     with the next agent bubble (attachedImages).
 *
 * Returns:
 *  - `items` — array ready for Virtuoso
 *  - `surfacedSrcs` — global Set of image srcs already shown via
 *    attachedImages; used by renderContentWithDataImages to suppress
 *    duplicate inline copies.
 *  - `attachedImagesMap` — per-message-id array of images floated up.
 */
function computeRenderItems(messages: ChatMessage[]): {
  items: RenderItem[];
  surfacedSrcs: Set<string>;
  attachedImagesMap: Map<string, AttachedImage[]>;
} {
  // Pass 1: build attachedImages + surfacedSrcs
  const attachedImagesMap = new Map<string, AttachedImage[]>();
  const surfacedSrcs = new Set<string>();
  let pendingImages: AttachedImage[] = [];

  for (const m of messages) {
    if (m.role === "reset-marker") {
      pendingImages = [];
      continue;
    }
    if (m.role === "tool-group" && m.toolCalls) {
      for (const tc of m.toolCalls) {
        if (!tc.result) continue;
        for (const p of splitDataImages(tc.result)) {
          if (p.type === "image") {
            pendingImages.push({ alt: p.alt, src: p.src });
          }
        }
      }
      continue;
    }
    if (m.role === "agent" && pendingImages.length > 0) {
      attachedImagesMap.set(m.id, pendingImages);
      for (const img of pendingImages) surfacedSrcs.add(img.src);
      pendingImages = [];
    }
  }

  // Pass 2: build render items
  const items: RenderItem[] = [];
  let i = 0;
  while (i < messages.length) {
    const msg = messages[i];

    if (msg.role === "reset-marker") {
      items.push({
        kind: "reset-divider",
        key: msg.id,
        timestamp: msg.timestamp,
      });
      i++;
      continue;
    }

    // Bundle consecutive tool-group rounds
    if (msg.role === "tool-group") {
      const start = i;
      while (
        i + 1 < messages.length &&
        messages[i + 1].role === "tool-group"
      ) {
        i++;
      }
      const rounds = messages.slice(start, i + 1);
      items.push({ kind: "tool-bundle", key: `bundle-${rounds[0].id}`, rounds });
      i++;
      continue;
    }

    // Split agent messages containing SPLIT_MARKER
    if (msg.role === "agent" && msg.content.includes(SPLIT_MARKER)) {
      const parts = splitOnMarker(msg.content);
      parts.forEach((part: string, idx: number) => {
        const isLast = idx === parts.length - 1;
        items.push({
          kind: "split-bubble",
          key: `${msg.id}-s${idx}`,
          msg,
          content: part,
          isLast,
        });
      });
      i++;
      continue;
    }

    // Regular bubble
    items.push({
      kind: "bubble",
      key: msg.id,
      msg,
      attachedImages: attachedImagesMap.get(msg.id) ?? [],
    });
    i++;
  }

  return { items, surfacedSrcs, attachedImagesMap };
}

// ── Props ─────────────────────────────────────────────────────────────────

export interface ChatMessageListProps {
  messages: ChatMessage[];
  subagentProgress: Record<string, unknown>;
  agentId: string;
  sessionId: string;
  projectId?: string;
  pendingPlanId: string | null;
  copiedId: string | null;
  sending: boolean;
  streamingMsgId: string | null;
  fileScope: FileScope;
  formatTime: (ts: number) => string;
  heroTitle: string;
  /** Whether to show the empty-state hero (no messages yet) */
  isEmpty: boolean;
  /** Existing session history is loading; do not show the new-chat empty state. */
  isLoading?: boolean;
  /** Existing session history failed to load. */
  error?: string | null;
  stickToBottomRef: RefObject<boolean>;
  onCopy: (msg: ChatMessage) => void;
  onRetry: (msg: ChatMessage) => void;
  onSend: (text: string) => void;
  onLightbox: (src: string) => void;
  onOpenFiles: () => void;
  onEditInput: () => void;
  onNewChat?: () => void;
  onScrollRef?: (handle: VirtuosoHandle | null) => void;
}

// ── Component ─────────────────────────────────────────────────────────────

export const ChatMessageList = memo(function ChatMessageList({
  messages,
  subagentProgress,
  agentId,
  sessionId,
  projectId,
  pendingPlanId,
  copiedId,
  sending,
  streamingMsgId,
  fileScope,
  formatTime,
  heroTitle,
  isEmpty,
  isLoading = false,
  error = null,
  stickToBottomRef,
  onCopy,
  onRetry,
  onSend,
  onLightbox,
  onOpenFiles,
  onEditInput,
  onNewChat,
  onScrollRef,
}: ChatMessageListProps) {
  const virtuosoRef = useRef<VirtuosoHandle>(null);
  const lastSessionIdRef = useRef(sessionId);
  const pendingScrollCleanupRef = useRef<(() => void) | null>(null);

  // ── Initialization visibility ─────────────────────────────────────────
  // When an existing session's history loads (multiple messages), Virtuoso
  // needs a render pass to measure item heights before it can jump to the
  // bottom.  That pass is briefly visible as a "top → bottom" flash.
  // Fix: render Virtuoso with visibility:hidden until atBottomStateChange
  // reports true, then reveal atomically.  While hidden a spinner is shown.
  //
  // Single-message new chats and active streams are revealed immediately
  // (no flash risk there).  A fallback ensures the list always
  // appears even if atBottomStateChange never fires (e.g. short histories
  // that don't overflow the viewport may not scroll at all).
  const [listVisible, setListVisible] = useState(false);
  const [visibleSessionId, setVisibleSessionId] = useState<string | null>(null);
  const initSessionRef = useRef<string | null>(null);
  const initPendingRef = useRef(false);
  const initTimeoutRef = useRef<ReturnType<typeof setTimeout> | null>(null);
  const initStableTimeoutRef = useRef<ReturnType<typeof setTimeout> | null>(null);



  // Expose the Virtuoso handle to the parent so it can scroll-to-bottom
  // imperatively (e.g. on new-chat, keyboard shortcut).
  const handleRef = useCallback(
    (handle: VirtuosoHandle | null) => {
      // eslint-disable-next-line @typescript-eslint/no-explicit-any
      (virtuosoRef as any).current = handle;
      onScrollRef?.(handle);
    },
    [onScrollRef],
  );

  // Preprocess messages into virtual-list render items. Only re-runs when
  // the messages reference changes (i.e. after a store write), not on
  // unrelated state changes like copiedId / input.
  const { items, surfacedSrcs } = useMemo(
    () => computeRenderItems(messages),
    [messages],
  );

  // Sending indicator appended after the last real item
  const allItems = useMemo<RenderItem[]>(() => items, [items]);
  const activeStreamingContentLength = useMemo(() => {
    if (!streamingMsgId) return null;
    const active = messages.find((msg) => msg.id === streamingMsgId);
    return active?.content.length ?? null;
  }, [messages, streamingMsgId]);
  const activeStreamingKey =
    streamingMsgId && activeStreamingContentLength !== null
      ? `${streamingMsgId}:${activeStreamingContentLength}`
      : null;
  const [idleStreamingKey, setIdleStreamingKey] = useState<string | null>(null);
  // `streamingMsgId` only means "a visible assistant bubble exists". Hide
  // dots while it is actively receiving deltas, then reveal them if the turn
  // stays silent long enough to look like model/tool-call preparation.
  useEffect(() => {
    if (!sending || !activeStreamingKey) return;

    const timer = setTimeout(() => {
      setIdleStreamingKey(activeStreamingKey);
    }, STREAM_IDLE_TYPING_DELAY_MS);
    return () => clearTimeout(timer);
  }, [activeStreamingKey, sending]);
  const showTypingIndicator =
    sending && (!streamingMsgId || idleStreamingKey === activeStreamingKey);
  const effectiveListVisible = listVisible && visibleSessionId === sessionId;

  const scrollToBottomNow = useCallback(() => {
    virtuosoRef.current?.scrollToIndex({
      index: "LAST",
      align: "end",
      behavior: "auto",
    });
  }, []);

  const revealListForSession = useCallback(
    (targetSessionId: string) => {
      if (initSessionRef.current !== targetSessionId) return;
      scrollToBottomNow();

      requestAnimationFrame(() => {
        if (initSessionRef.current !== targetSessionId) return;

        scrollToBottomNow();
        initPendingRef.current = false;
        if (initTimeoutRef.current) {
          clearTimeout(initTimeoutRef.current);
          initTimeoutRef.current = null;
        }
        if (initStableTimeoutRef.current) {
          clearTimeout(initStableTimeoutRef.current);
          initStableTimeoutRef.current = null;
        }
        setVisibleSessionId(targetSessionId);
        setListVisible(true);
      });
    },
    [scrollToBottomNow],
  );

  const scheduleStableReveal = useCallback(() => {
    if (!initPendingRef.current || !initSessionRef.current) return;
    const targetSessionId = initSessionRef.current;

    scrollToBottomNow();
    if (initStableTimeoutRef.current) {
      clearTimeout(initStableTimeoutRef.current);
    }
    initStableTimeoutRef.current = setTimeout(() => {
      initStableTimeoutRef.current = null;
      revealListForSession(targetSessionId);
    }, INIT_STABLE_REVEAL_MS);
  }, [revealListForSession, scrollToBottomNow]);

  const scheduleScrollToBottom = useCallback(
    (force: boolean) => {
      if (!force && !stickToBottomRef.current) return () => {};
      pendingScrollCleanupRef.current?.();

      const frame = requestAnimationFrame(scrollToBottomNow);
      // History/session changes need a few retries while Virtuoso measures
      // item heights. Streaming text growth is much more frequent, so keep it
      // to one frame; repeated delayed corrections feel like visible jumps.
      const timers = force
        ? [
            setTimeout(scrollToBottomNow, 0),
            setTimeout(scrollToBottomNow, 50),
            setTimeout(scrollToBottomNow, 150),
            setTimeout(scrollToBottomNow, 300),
          ]
        : [];

      const cleanup = () => {
        cancelAnimationFrame(frame);
        timers.forEach(clearTimeout);
        if (pendingScrollCleanupRef.current === cleanup) {
          pendingScrollCleanupRef.current = null;
        }
      };
      pendingScrollCleanupRef.current = cleanup;
      return cleanup;
    },
    [scrollToBottomNow, stickToBottomRef],
  );

  useLayoutEffect(() => {
    return () => {
      if (initTimeoutRef.current) clearTimeout(initTimeoutRef.current);
      if (initStableTimeoutRef.current) clearTimeout(initStableTimeoutRef.current);
      pendingScrollCleanupRef.current?.();
    };
  }, []);

  // Gate the list on initial scroll-to-bottom for history loads.
  /* eslint-disable react-hooks/set-state-in-effect */
  useLayoutEffect(() => {
    // Already initialised for this session — nothing to do.
    if (initSessionRef.current === sessionId) return;
    // Not ready to decide yet.
    if (isLoading || error || isEmpty || allItems.length === 0) return;

    initSessionRef.current = sessionId;

    if (allItems.length === 1 || sending) {
      // New single-message chat or actively streaming: reveal immediately.
      initPendingRef.current = false;
      if (initStableTimeoutRef.current) {
        clearTimeout(initStableTimeoutRef.current);
        initStableTimeoutRef.current = null;
      }
      if (initTimeoutRef.current) {
        clearTimeout(initTimeoutRef.current);
        initTimeoutRef.current = null;
      }
      setVisibleSessionId(sessionId);
      setListVisible(true);
      return;
    }

    // Multi-message history load: hide until Virtuoso reaches the bottom.
    initPendingRef.current = true;
    setListVisible(false);
    scheduleScrollToBottom(true);
    scheduleStableReveal();

    if (initTimeoutRef.current) clearTimeout(initTimeoutRef.current);
    initTimeoutRef.current = setTimeout(() => {
      revealListForSession(sessionId);
    }, INIT_FALLBACK_REVEAL_MS);
  }, [
    sessionId,
    allItems.length,
    isLoading,
    error,
    isEmpty,
    sending,
    revealListForSession,
    scheduleScrollToBottom,
    scheduleStableReveal,
  ]);
  /* eslint-enable react-hooks/set-state-in-effect */

  useEffect(() => {
    if (isLoading || error || isEmpty || allItems.length === 0) return;
    const sessionChanged = lastSessionIdRef.current !== sessionId;
    lastSessionIdRef.current = sessionId;
    return scheduleScrollToBottom(sessionChanged || stickToBottomRef.current);
  }, [
    // Use `allItems` (not `allItems.length`) so this effect fires on every
    // content change during streaming, not just when items are added/removed.
    // Without this, streaming content_delta events grow an existing bubble's
    // height but never trigger a scroll, leaving the viewport stuck.
    allItems,
    error,
    isEmpty,
    isLoading,
    scheduleScrollToBottom,
    sessionId,
    stickToBottomRef,
  ]);

  const itemContent = useCallback(
    (index: number) => {
      const item = allItems[index];
      if (!item) return null;

      if (item.kind === "reset-divider") {
        const label = item.timestamp > 0
          ? `Session reset at ${formatTime(item.timestamp)}`
          : "Session reset";
        return (
          <div className="flex w-full items-center gap-3 px-4 py-4" aria-label={label}>
            <div className="h-px min-w-8 flex-1 bg-border" />
            <div className="shrink-0 rounded-full border border-border bg-background px-3 py-1 text-xs font-medium text-muted-foreground">
              {label}
            </div>
            <div className="h-px min-w-8 flex-1 bg-border" />
          </div>
        );
      }

      if (item.kind === "tool-bundle") {
        const { rounds } = item;
        const filePanels = rounds
          .filter((r) => r.files && r.files.length > 0)
          .map((r) => (
            <FilesPanel
              key={`files-${r.id}`}
              agentId={agentId}
              files={r.files!}
              scope={{ sessionId, projectId }}
            />
          ));
        return (
          <div className="flex w-full justify-center px-4 py-2.5 min-w-0">
            <div className="w-full max-w-3xl min-w-0">
              {rounds.length === 1 ? (
                <ToolCallGroup
                  msg={rounds[0]}
                  agentId={agentId}
                  sessionId={sessionId}
                  subagentProgress={subagentProgress}
                />
              ) : (
                <ToolRoundsBundle
                  rounds={rounds}
                  agentId={agentId}
                  sessionId={sessionId}
                  subagentProgress={subagentProgress}
                />
              )}
              {filePanels}
            </div>
          </div>
        );
      }

      if (item.kind === "split-bubble") {
        const { msg, content, isLast } = item;
        const syntheticMsg: ChatMessage = {
          ...msg,
          id: item.key,
          content,
          files: isLast ? msg.files : undefined,
          metadata: isLast ? msg.metadata : undefined,
        };
        return (
          <div className="py-0">
            <ChatMessageBubble
              msg={syntheticMsg}
              agentId={agentId}
              sessionId={sessionId}
              pendingPlanId={pendingPlanId}
              copiedId={copiedId}
              sending={sending}
              streamingMsgId={streamingMsgId}
              attachedImages={[]}
              surfacedSrcs={surfacedSrcs}
              fileScope={fileScope}
              formatTime={formatTime}
              onCopy={onCopy}
              onRetry={onRetry}
              onSend={onSend}
              onLightbox={onLightbox}
              onOpenFiles={onOpenFiles}
              onEditInput={onEditInput}
              onNewChat={onNewChat}
            />
          </div>
        );
      }

      // Regular bubble
      return (
        <div className="py-0">
          <ChatMessageBubble
            msg={item.msg}
            agentId={agentId}
            sessionId={sessionId}
            pendingPlanId={pendingPlanId}
            copiedId={copiedId}
            sending={sending}
            streamingMsgId={streamingMsgId}
            attachedImages={item.attachedImages}
            surfacedSrcs={surfacedSrcs}
            fileScope={fileScope}
            formatTime={formatTime}
            onCopy={onCopy}
            onRetry={onRetry}
            onSend={onSend}
            onLightbox={onLightbox}
            onOpenFiles={onOpenFiles}
            onEditInput={onEditInput}
            onNewChat={onNewChat}
          />
        </div>
      );
    },
    [
      allItems,
      agentId,
      sessionId,
      subagentProgress,
      pendingPlanId,
      copiedId,
      sending,
      streamingMsgId,
      surfacedSrcs,
      fileScope,
      formatTime,
      onCopy,
      onRetry,
      onSend,
      onLightbox,
      onOpenFiles,
      onEditInput,
      onNewChat,
      projectId,
    ],
  );

  if (isLoading) {
    return (
      <div className="flex h-full items-center justify-center px-4">
        <DotSpinner className="h-10 w-10 text-muted-foreground/50" />
        <span className="sr-only">Loading chat history</span>
      </div>
    );
  }

  if (error) {
    return (
      <div className="flex h-full items-center justify-center px-4">
        <div className="max-w-md rounded-lg border border-destructive/30 bg-destructive/10 px-4 py-3 text-sm text-destructive">
          {error}
        </div>
      </div>
    );
  }

  if (isEmpty) {
    // Empty state: show centered hero title, no list.
    return (
      <div className="flex items-center justify-center py-16">
        <h1 className="text-3xl font-bold tracking-tight text-foreground/80">
          {heroTitle}
        </h1>
      </div>
    );
  }

  return (
    <div className="relative h-full">
      {/* Spinner shown while Virtuoso positions itself at the bottom */}
      {!effectiveListVisible && (
        <div className="pointer-events-none absolute inset-0 z-10 flex items-center justify-center">
          <DotSpinner className="h-10 w-10 text-muted-foreground/50" />
        </div>
      )}
      <div style={{ height: "100%", opacity: effectiveListVisible ? 1 : 0, pointerEvents: effectiveListVisible ? "auto" : "none", transition: "opacity 0.15s ease-out" }}>
    <Virtuoso
      ref={handleRef}
      data={allItems}
      computeItemKey={(index, item) => item.key}
      itemContent={itemContent}
      /**
       * followOutput: keep the list pinned to the bottom while new items
       * stream in, but only when the user is already at the bottom.
       * Reads stickToBottomRef (set by handleSend or atBottomStateChange)
       * but does NOT write it — atBottomStateChange is the sole writer so
       * that an explicit "send" (which sets stickToBottomRef=true) is not
       * immediately overridden by followOutput seeing isAtBottom=false.
       */
      followOutput={() => {
        return stickToBottomRef.current ? "auto" : false;
      }}
      // Give a generous threshold so minor content-height growth during
      // streaming does not falsely report "not at bottom" and unpin auto-scroll.
      atBottomThreshold={300}
      atBottomStateChange={(atBottom) => {
        stickToBottomRef.current = atBottom;
        // First time at the bottom after a history load: wait briefly for
        // Virtuoso's measured height to settle before revealing the list.
        if (atBottom && initPendingRef.current) {
          scheduleStableReveal();
        }
      }}
      totalListHeightChanged={() => {
        if (initPendingRef.current) {
          scheduleStableReveal();
        }
      }}
      /**
       * Header: indicate the top of the conversation.
       * Footer: typing indicator shown while a turn is in-flight.
       */
      components={{
        Header: () => (
          <div className="flex h-20 w-full items-center justify-center px-4 min-w-0">
            <div className="w-full max-w-3xl min-w-0 text-center">
              <span className="text-xs text-muted-foreground/60 bg-muted/30 px-3 py-1.5 rounded-full">
                — Start of conversation —
              </span>
            </div>
          </div>
        ),
        Footer: () => (
          <div className="flex w-full justify-center px-4 pb-10 pt-2 min-w-0">
            <div className="relative h-10 w-full max-w-3xl min-w-0">
              {showTypingIndicator && (
                <div className="absolute left-0 top-0 flex h-8 w-full justify-start">
                  <div
                    className="flex h-8 items-center gap-1.5"
                    aria-label="Assistant is responding"
                  >
                    <span
                      className="typing-dot inline-block h-2 w-2 rounded-full bg-foreground/45"
                      style={{ animationDelay: "0ms" }}
                    />
                    <span
                      className="typing-dot inline-block h-2 w-2 rounded-full bg-foreground/45"
                      style={{ animationDelay: "200ms" }}
                    />
                    <span
                      className="typing-dot inline-block h-2 w-2 rounded-full bg-foreground/45"
                      style={{ animationDelay: "400ms" }}
                    />
                  </div>
                </div>
              )}
            </div>
          </div>
        ),
      }}
      style={{ height: "100%" }}
      // Padding is handled inside each bubble (px-4).
      increaseViewportBy={{ top: 800, bottom: 800 }}
      defaultItemHeight={80}
      // Start at bottom on initial mount (history already loaded).
      initialTopMostItemIndex={{ index: "LAST", align: "end" }}
    />
      </div>
    </div>
  );
});
