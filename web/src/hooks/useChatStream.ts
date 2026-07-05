"use client";

/**
 * hooks/useChatStream.ts — Session lifecycle, SSE subscription, history loading.
 * Extracted from chat-screen.tsx.
 */

import { useCallback, useEffect, useRef, useSyncExternalStore } from "react";
import type { RefObject } from "react";
import type { AppRouterInstance } from "next/dist/shared/lib/app-router-context.shared-runtime";
import { chatSessionStore } from "@/lib/chat-session-store";
import {
  getChatHistoryWithCursor, getChatTodo,
  renameChatSession,
  type ToolResultMetadata,
} from "@/lib/api";
import { invalidateChatSessions } from "@/hooks/useChatSessions";
import { apiURL, appPath } from "@/lib/base-path";
import { terminationMetadataFromEventData } from "@/lib/turn-termination";
import {
  buildChatMessages, generateSessionId, createResetMarkerMessage, applyTerminationMetadataToMessages,
  shouldKeepExistingContentOnTerminalContent,
} from "@/components/chat/utils";

export interface UseChatStreamOptions {
  selectedAgent: string;
  sessionId: string;
  setSessionId: (id: string) => void;
  urlSessionId: string;
  urlProjectId: string;
  router: AppRouterInstance;
  stickToBottomRef: RefObject<boolean>;
  /** Called after history loads so the virtual list can jump to the bottom instantly. */
  scrollToBottom: () => void;
  /** @deprecated kept for backward compat, not used */
  messagesEndRef?: RefObject<HTMLDivElement | null>;
}

export function useChatStream({
  selectedAgent,
  sessionId,
  setSessionId,
  urlSessionId,
  urlProjectId,
  router,
  stickToBottomRef,
  scrollToBottom,
}: UseChatStreamOptions) {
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
    historyError,
    todoItems,
    todoVisible,
    subagentProgress,
    contextStatus,
    streamingMsgId,
  } = useSyncExternalStore(subscribeActiveSession, getActiveSnapshot);

  // sessions, sessionTitle, currentChannel are now managed via
  // useChatSessions SWR hook in the consuming component (ChatScreen).
  // This hook only fires invalidation signals after mutations.

  // Live + replay subscription. Two jobs:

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
    // overrideText lets caller post a message that didn't come from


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

    const sessionState = chatSessionStore.getSession(sid);

    // Snapshot whether this session has an active stream RIGHT NOW.
    // If so we must not clobber the live bubbles or clear progress state —
    // handleSend is still writing into the store for this session.
    const activelyStreaming = sessionState.sending;
    const hasLoadedCache =
      !activelyStreaming &&
      sessionState.loadedSessionId === sid &&
      sessionState.messages.length > 0;

    // Reset internal bookkeeping for this session (seq dedup, SSE cursor,
    // transient bubble). These live in the store's internal map so they
    // are session-scoped and won't bleed across sessions.
    const internal = chatSessionStore.getInternal(sid);
    // Increment the history generation counter so any in-flight fetch for
    // this same session (e.g. from a rapid A → B → A switch) self-aborts.
    const gen = ++internal.historyGen;
    if (!hasLoadedCache) {
      internal.maxSeq = -1;
      internal.subscribeSince = -1;
    }
    internal.transientBubbleId = null;

    // Close the SSE gate (will reopen once the history fetch sets the
    // correct subscribeSince cursor). For an active stream we still close
    // and reopen so the SSE reconnects with the right since= value, but
    // we intentionally leave the progress state intact.
    if (!hasLoadedCache) {
      chatSessionStore.patchSession(sid, {
        loadedSessionId: null,
        historyError: null,
        // Only wipe progress state when nothing is actively running.
        // If the user switches away and back mid-stream we must keep the
        // todo panel, subagent indicator, and streamed messages visible.
        ...(!activelyStreaming && {
          todoItems: [],
          todoVisible: false,
          subagentProgress: null,
        }),
      });
    } else {
      chatSessionStore.patchSession(sid, { historyError: null });
    }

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
      .then(async ({ history, latestEventSeq, contextBudget }) => {
        // Superseded by a newer fetch for the same session.
        if (chatSessionStore.getInternal(sid).historyGen !== gen) return;
        const internal2 = chatSessionStore.getInternal(sid);
        if (latestEventSeq > internal2.maxSeq) internal2.maxSeq = latestEventSeq;
        internal2.subscribeSince = latestEventSeq;

        // Seed the context meter from the persisted budget so it survives a
        // refresh. Skip while a live stream owns this session — meterTokens
        // will push a fresher context_status. Only seed when the server
        // actually reported usage (used>0); a zero-usage fresh session keeps
        // the meter empty rather than showing a misleading 0%.
        if (
          contextBudget &&
          contextBudget.used > 0 &&
          !chatSessionStore.getSession(sid).sending
        ) {
          chatSessionStore.patchSession(sid, {
            contextStatus: {
              used: contextBudget.used,
              window: contextBudget.window,
              percent: contextBudget.percent,
              threshold: contextBudget.threshold,
            },
          });
        }

        // CRITICAL: if the session is actively streaming, do NOT replace
        // the messages array with stale DB history. The handleSend callback
        // is still writing live deltas to the store via captured bubble IDs;
        // overwriting messages here destroys those IDs so all subsequent
        // updateMessages calls become silent no-ops, leaving the user
        // staring at old history (possibly with a previous "(stopped)" entry).
        // Just open the SSE gate so it reconnects with the correct cursor.
        if (chatSessionStore.getSession(sid).sending) {
          chatSessionStore.patchSession(sid, { loadedSessionId: sid, historyError: null });
          return;
        }

        if (!history || history.length === 0) {
          chatSessionStore.patchSession(sid, {
            messages: [],
            loadedSessionId: sid,
            historyError: null,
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
          historyError: null,
        });
        stickToBottomRef.current = true;
        setTimeout(() => scrollToBottom(), 0);
      })
      .catch(() => {
        if (chatSessionStore.getInternal(sid).historyGen !== gen) return;
        if (hasLoadedCache) {
          chatSessionStore.patchSession(sid, { loadedSessionId: sid, historyError: null });
          return;
        }
        if (chatSessionStore.getSession(sid).sending) {
          // Stream is still live — just open the SSE gate without touching messages.
          chatSessionStore.getInternal(sid).subscribeSince = 0;
          chatSessionStore.patchSession(sid, { loadedSessionId: sid });
          return;
        }
        chatSessionStore.patchSession(sid, {
          messages: [],
          loadedSessionId: sid,
          historyError: "Failed to load this chat history. Refresh the page or try again.",
        });
        // History fetch failed — open the SSE anyway so live events
        // still flow, but use seq=0 instead of -1 so we don't trigger a
        // full server-side replay as a side effect.
        chatSessionStore.getInternal(sid).subscribeSince = 0;
      });
  }, [selectedAgent, sessionId]);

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
          // context_status fields
          used?: number;
          window?: number;
          percent?: number;
          threshold?: number;
          compacted?: boolean;
          messagesBefore?: number;
          messagesAfter?: number;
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
            if (content === "__RESET_SESSION__") {
              claim();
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
              // POST stream is actively rendering this turn via content_delta
              // into the streaming bubble. Just claim the seq so the POST
              // stream's trailing `content` event dedupes — leave the bubble
              // and streamingMsgId alone. Replacing the bubble with the full
              // text here while in-flight deltas are still arriving causes a
              // "flash" (partial → full text in one frame) and can produce
              // duplicate bubbles from any remaining deltas that run after
              // streamingMsgId was cleared.
              claim();
              break;
            }
            claim();
            chatSessionStore.updateMessages(sid, (prev) => {
              if (sInternal.transientBubbleId) {
                const idx = prev.findIndex((m) => m.id === sInternal.transientBubbleId);
                if (idx >= 0) {
                  const updated = [...prev];
                  const existingContent = updated[idx].content;
                  updated[idx] = {
                    ...updated[idx],
                    content: shouldKeepExistingContentOnTerminalContent(existingContent, meta)
                      ? existingContent
                      : (existingContent || "") + content,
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
              const last = prev[prev.length - 1];
              if (meta && last?.role === "agent" && shouldKeepExistingContentOnTerminalContent(last.content, meta)) {
                const updated = [...prev];
                updated[updated.length - 1] = {
                  ...last,
                  metadata: { ...last.metadata, ...meta },
                };
                return updated;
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
          case "context_status": {
            claim();
            if (typeof data.data?.window === "number") {
              chatSessionStore.patchSession(sid, {
                contextStatus: {
                  used: data.data?.used ?? 0,
                  window: data.data.window,
                  percent: data.data?.percent ?? 0,
                  threshold: data.data?.threshold ?? 0,
                },
              });
            }
            if (data.data?.compacted && typeof window !== "undefined") {
              window.dispatchEvent(
                new CustomEvent("fastclaw:context-compacted", {
                  detail: {
                    sessionId: sid,
                    before: data.data?.messagesBefore,
                    after: data.data?.messagesAfter,
                  },
                }),
              );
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
            // Refresh the session list (new title after the turn).
            invalidateChatSessions(selectedAgent);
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
  const ignoreStaleUrlOnceRef = useRef<string | null>(null);
  useEffect(() => {
    if (urlSessionId) {
      prevHadSessionRef.current = true;
      if (urlSessionId !== sessionId) {
        if (ignoreStaleUrlOnceRef.current === sessionId) {
          ignoreStaleUrlOnceRef.current = null;
          return;
        }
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

  // currentChannel and isReadOnlyChannel are derived in ChatScreen from
  // the useChatSessions SWR data. Removed from this hook.

  const handleRenameTitle = useCallback(
    async (next: string) => {
      const trimmed = next.trim();
      if (!trimmed || !selectedAgent) return;
      try {
        await renameChatSession(selectedAgent, sessionId, trimmed);
      } finally {
        // Invalidate SWR cache so all subscribers see the new title.
        invalidateChatSessions(selectedAgent);
        if (typeof window !== "undefined") {
          window.dispatchEvent(
            new CustomEvent("fastclaw:sessions-changed", {
              detail: { agentId: selectedAgent },
            }),
          );
        }
      }
    },
    [selectedAgent, sessionId],
  );

  // Render the editable title + the workspace-panel toggle into the
  const handleNewChat = () => {
    const newId = generateSessionId();
    setSessionId(newId);
    chatSessionStore.resetSession(newId);
    router.replace(`/agents/${selectedAgent}/chat/`);
  };

  const handleSelectSession = (sid: string) => {
    ignoreStaleUrlOnceRef.current = sid;
    setSessionId(sid);
    window.history.replaceState(null, "", appPath(`/agents/${selectedAgent}/chat/${sid}/`));
  };

  return {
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
  };
}
