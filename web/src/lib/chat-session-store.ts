/**
 * chat-session-store.ts
 *
 * External per-session store for the chat UI.
 *
 * WHY THIS EXISTS
 * ──────────────
 * Previously ChatScreen kept all streaming state (messages, sending,
 * streamingMsgId, maxSeq, …) in a single set of React useState / useRef
 * values. Because React state setters always write to the currently-mounted
 * component instance, switching from session A to session B while A's
 * sendChatStream callback was still running caused:
 *   1. A's stream content to appear in B's message list ("bleed").
 *   2. B's composer to be disabled because `sending` was still true.
 *   3. Internal bookkeeping refs (maxSeqRef, streamingMsgIdRef…) to be
 *      reset for B while A's callback still read them.
 *
 * ARCHITECTURE
 * ────────────
 * This module exposes a singleton `chatSessionStore` whose state is a
 * Map<sessionId, SessionRenderState>. Components opt in via
 * useSyncExternalStore, subscribing only to the session(s) they care about:
 *
 *   • ChatScreen subscribes to `subscribeSession(activeId, notify)` so it
 *     re-renders only when the active session changes.
 *   • NavSessions subscribes to `subscribeAny(notify)` to show streaming
 *     status dots without triggering a full chat view re-render.
 *
 * Stream callbacks capture their sessionId at dispatch time and call
 * `chatSessionStore.updateMessages(capturedId, …)` — this always writes to
 * the correct session regardless of which session is currently displayed.
 *
 * Internal bookkeeping values (streamingMsgId, maxSeq, etc.) that are
 * never rendered live in a parallel internalMap so mutations there do not
 * cause spurious re-renders.
 */

import type { TodoItem } from "./api";
import type { ChatMessage } from "@/types/chat";

// ─── Public types ─────────────────────────────────────────────────────────────

export type SubagentProgressState = {
  iteration?: number;
  max?: number;
  phase?: "thinking" | "running" | "final-delivery" | "done";
  tools?: string[];
};

/** Current context-window budget for a session, fed by context_status
 *  events. Drives the header context meter ring. Null until the first
 *  event lands (fresh session / no response yet). */
export type ContextStatusState = {
  used: number;
  window: number;
  percent: number;
  threshold: number;
};

/** The slice of per-session state that drives React rendering. */
export interface SessionRenderState {
  messages: ChatMessage[];
  /** True while sendChatStream is in flight for this session. */
  sending: boolean;
  /**
   * Set to the sessionId after the history fetch resolves. The SSE
   * subscribe effect uses this as a gate so it never opens before the
   * cursor (subscribeSince) has been set correctly.
   */
  loadedSessionId: string | null;
  /** Non-null when loading persisted history for this session failed. */
  historyError: string | null;
  todoItems: TodoItem[];
  todoVisible: boolean;
  subagentProgress: SubagentProgressState | null;
  /** Current context-window budget, updated by context_status events and
   *  seeded from the persisted budget on history load. Null until known.
   *  Read by the top-of-column ContextBar. */
  contextStatus: ContextStatusState | null;
  /**
   * Mirrors SessionInternalState.streamingMsgId into the render slice so
   * chat bubbles can detect whether they are the live streaming target and
   * skip the heavy Streamdown/Shiki/KaTeX pipeline during token-by-token
   * streaming. Null when no stream is active.
   */
  streamingMsgId: string | null;
}

/** Non-rendered bookkeeping kept per-session to avoid ref sharing bugs. */
export interface SessionInternalState {
  /** Id of the assistant bubble currently accreting content_delta chunks. */
  streamingMsgId: string | null;
  /** Highest seq rendered for this session (dedup against SSE + POST). */
  maxSeq: number;
  /** Cursor passed to /api/chat/subscribe since= so replays start at the right event. */
  subscribeSince: number;
  /** Id of a transient bubble built from subscribe-replayed content during a reload. */
  transientBubbleId: string | null;
  /** AbortController for the in-flight sendChatStream request. */
  abort: AbortController | null;
  /** Monotonically-increasing counter; incremented on each new history fetch
   *  for this session so stale async results can detect they were superseded. */
  historyGen: number;
}

// ─── Defaults ─────────────────────────────────────────────────────────────────

function makeDefaultRender(): SessionRenderState {
  return {
    messages: [],
    sending: false,
    loadedSessionId: null,
    historyError: null,
    todoItems: [],
    todoVisible: false,
    subagentProgress: null,
    contextStatus: null,
    streamingMsgId: null,
  };
}

function makeDefaultInternal(): SessionInternalState {
  return {
    streamingMsgId: null,
    maxSeq: -1,
    subscribeSince: -1,
    transientBubbleId: null,
    abort: null,
    historyGen: 0,
  };
}

// ─── Store class ──────────────────────────────────────────────────────────────

class ChatSessionStoreClass {
  private renderMap = new Map<string, SessionRenderState>();
  private internalMap = new Map<string, SessionInternalState>();

  /**
   * Per-session subscriber sets. Only notified when that specific session
   * is mutated — background session updates never cause the active chat
   * view to re-render.
   */
  private sessionListeners = new Map<string, Set<() => void>>();
  /** Notified on any session change (used by sidebar status dots). */
  private anyListeners = new Set<() => void>();

  // ─── Read ────────────────────────────────────────────────────────────────

  /** Returns the renderable state for sessionId (defaults if unseen). */
  getSession = (sessionId: string): SessionRenderState => {
    return this.renderMap.get(sessionId) ?? makeDefaultRender();
  };

  /**
   * Returns the mutable internal state object for sessionId.
   * Callers may mutate fields directly; mutations do NOT trigger re-renders
   * (use updateSession / patchSession for rendered state changes).
   */
  getInternal = (sessionId: string): SessionInternalState => {
    let state = this.internalMap.get(sessionId);
    if (!state) {
      state = makeDefaultInternal();
      this.internalMap.set(sessionId, state);
    }
    return state;
  };

  /**
   * Snapshot of per-session `sending` flags for sidebar status indicators.
   * The map reference is replaced only when a `sending` value changes so
   * useSyncExternalStore can use reference equality for change detection.
   */
  private _statusSnapshot: ReadonlyMap<string, boolean> = new Map();
  getStatusSnapshot = (): ReadonlyMap<string, boolean> => {
    return this._statusSnapshot;
  };

  // ─── Subscribe ──────────────────────────────────────────────────────────

  /**
   * Subscribe to a specific session's renderable state changes.
   * Use with useSyncExternalStore in ChatScreen:
   *   subscribeSession = useCallback(
   *     (notify) => chatSessionStore.subscribeSession(sessionId, notify),
   *     [sessionId]
   *   );
   */
  subscribeSession = (sessionId: string, notify: () => void): (() => void) => {
    let set = this.sessionListeners.get(sessionId);
    if (!set) {
      set = new Set();
      this.sessionListeners.set(sessionId, set);
    }
    set.add(notify);
    return () => set!.delete(notify);
  };

  /**
   * Subscribe to any session change — fires whenever any session is mutated.
   * Use with useSyncExternalStore in NavSessions to show streaming indicators:
   *   useSyncExternalStore(chatSessionStore.subscribeAny, chatSessionStore.getStatusSnapshot)
   */
  subscribeAny = (notify: () => void): (() => void) => {
    this.anyListeners.add(notify);
    return () => this.anyListeners.delete(notify);
  };

  // ─── Write ───────────────────────────────────────────────────────────────

  /**
   * Full state updater. Creates a new state object and notifies subscribers.
   * Background sessions (not subscribed by the active ChatScreen) do not
   * cause ChatScreen to re-render.
   */
  updateSession(
    sessionId: string,
    updater: (prev: SessionRenderState) => SessionRenderState,
  ): void {
    const prev = this.renderMap.get(sessionId) ?? makeDefaultRender();
    const next = updater(prev);
    if (next === prev) return;
    this.renderMap.set(sessionId, next);

    // Keep status snapshot in sync for the sidebar.
    if (prev.sending !== next.sending) {
      const m = new Map(this._statusSnapshot);
      if (next.sending) {
        m.set(sessionId, true);
      } else {
        m.delete(sessionId);
      }
      this._statusSnapshot = m;
    }

    // Notify session-specific listeners first.
    const sessionSet = this.sessionListeners.get(sessionId);
    if (sessionSet) for (const fn of sessionSet) fn();
    // Always notify global listeners (for sidebar).
    for (const fn of this.anyListeners) fn();
  }

  /** Shallow-merge a partial update into the renderable state. */
  patchSession(sessionId: string, partial: Partial<SessionRenderState>): void {
    this.updateSession(sessionId, (prev) => ({ ...prev, ...partial }));
  }

  /** Targeted messages updater — avoids spreading the whole state object when only messages change. */
  updateMessages(
    sessionId: string,
    // eslint-disable-next-line @typescript-eslint/no-explicit-any
    updater: (prev: any[]) => any[],
  ): void {
    this.updateSession(sessionId, (prev) => {
      const next = updater(prev.messages);
      if (next === prev.messages) return prev;
      return { ...prev, messages: next };
    });
  }

  /**
   * Append a single new message without spreading the entire array.
   * Faster than updateMessages for the common "add one bubble" path
   * because it avoids the updater closure allocation and the spread
   * inside updateMessages' callback.
   */
  // eslint-disable-next-line @typescript-eslint/no-explicit-any
  appendMessage(sessionId: string, msg: any): void {
    this.updateSession(sessionId, (prev) => ({
      ...prev,
      messages: prev.messages.concat(msg),
    }));
  }

  /**
   * Update the message at `index` in-place (non-destructive: returns a new
   * array with only that slot replaced). When `index` is -1 the last
   * message is targeted — convenient for the streaming delta path that
   * always writes to the trailing bubble.
   */
  // eslint-disable-next-line @typescript-eslint/no-explicit-any
  updateMessageAt(sessionId: string, index: number, updater: (msg: any) => any): void {
    this.updateSession(sessionId, (prev) => {
      const msgs = prev.messages;
      const i = index < 0 ? msgs.length + index : index;
      if (i < 0 || i >= msgs.length) return prev;
      const updated = msgs.slice();
      updated[i] = updater(updated[i]);
      return { ...prev, messages: updated };
    });
  }

  /**
   * Expose the current streaming bubble id into the render slice so
   * ChatScreen can skip Streamdown for the actively-streaming bubble.
   * Call with null when streaming ends.
   */
  setStreamingMsgId(sessionId: string, id: string | null): void {
    // Mirror into internal for dedup logic (existing callers still read
    // sInternal.streamingMsgId directly — keep both in sync).
    const internal = this.internalMap.get(sessionId);
    if (internal) internal.streamingMsgId = id;
    this.patchSession(sessionId, { streamingMsgId: id });
  }

  /**
   * Wipe both render and internal state for a session.
   * Call when starting a brand-new chat or resetting a session.
   *
   * IMPORTANT: internal state is reset IN-PLACE (Object.assign rather than
   * replacing the map entry). `handleSend` captures `sInternal =
   * chatSessionStore.getInternal(sid)` at call time; replacing the entry
   * would orphan that reference so future `getInternal` lookups from the
   * SSE handler would return the new empty object while `handleSend` still
   * writes `streamingMsgId` etc. into the old one — breaking SSE dedup and
   * potentially producing duplicate bubbles. In-place reset keeps all
   * captured references valid.
   *
   * Any in-flight HTTP request is aborted before the reset so it doesn't
   * keep writing into the (now-logically-gone) session.
   */
  resetSession(sessionId: string): void {
    // Abort any in-flight sendChatStream for this session FIRST so its
    // finally block runs against freshly-reset state.
    const existingInternal = this.internalMap.get(sessionId);
    if (existingInternal) {
      existingInternal.abort?.abort();
      // Reset in-place so any captured `sInternal` references still point
      // at the live object.
      Object.assign(existingInternal, makeDefaultInternal());
    }
    // Render state is replaced (no external code captures a reference to it;
    // all reads go through renderMap.get which returns the new object).
    this.renderMap.set(sessionId, makeDefaultRender());

    if ((this._statusSnapshot as Map<string, boolean>).has(sessionId)) {
      const m = new Map(this._statusSnapshot);
      m.delete(sessionId);
      this._statusSnapshot = m;
    }

    const sessionSet = this.sessionListeners.get(sessionId);
    if (sessionSet) for (const fn of sessionSet) fn();
    for (const fn of this.anyListeners) fn();
  }

  private _notify(sessionId: string): void {
    const sessionSet = this.sessionListeners.get(sessionId);
    if (sessionSet) for (const fn of sessionSet) fn();
    for (const fn of this.anyListeners) fn();
  }
}

// ─── Singleton export ─────────────────────────────────────────────────────────

/**
 * App-wide singleton. Import this directly in ChatScreen and NavSessions.
 * Do NOT wrap in a React context — the whole point is that it lives outside
 * the React component tree so background stream callbacks can write to it
 * without needing a component reference.
 */
export const chatSessionStore = new ChatSessionStoreClass();

if (typeof window !== "undefined") {
  window.addEventListener("beforeunload", (e) => {
    const statuses = chatSessionStore.getStatusSnapshot();
    for (const isSending of statuses.values()) {
      if (isSending) {
        e.preventDefault();
        e.returnValue = "You have active tasks running. Are you sure you want to leave?";
        return e.returnValue;
      }
    }
  });
}
