/**
 * chat.ts — Public chat domain types.
 *
 * These types are shared between:
 *   - chat-session-store.ts  (store layer)
 *   - chat-screen.tsx        (UI layer)
 *
 * They live here — NOT in chat-session-store.ts — to avoid a circular
 * dependency chain (store → api → store).
 *
 * `ToolResultMetadata` is imported from api.ts because it is already a
 * public API contract type and is not specific to the UI layer.
 */

import type { ToolResultMetadata } from "@/lib/api";

export interface ProducedFile {
  id: string;
  path: string; // path relative to workspace
  size?: number;
}

export interface FileScope {
  sessionId?: string;
  projectId?: string;
}

export interface UserAttachment {
  name: string;
  isImage: boolean;
  path?: string;
  // Local blob URL for instant in-bubble preview without a server round-trip.
  // Only set on the live-send turn; reloaded history won't carry it.
  previewUrl?: string;
}

export interface ChatMessage {
  id: string;
  role: "user" | "agent" | "tool-group" | "reset-marker";
  content: string;
  timestamp: number;
  toolCalls?: {
    id: string;
    name: string;
    arguments: string;
    result?: string;
    metadata?: ToolResultMetadata;
  }[];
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
