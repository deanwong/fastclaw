/**
 * lib/api.ts — Backward-compatible barrel re-exporter.
 *
 * All symbols are now defined in the `src/api/` domain modules.
 * This file re-exports everything so existing `@/lib/api` imports
 * continue to work without modification.
 *
 * New code should prefer importing directly from the domain modules:
 *   import { getAgent } from "@/api/agent";
 *   import { getChatSessions } from "@/api/chat";
 */

// ── Foundation ────────────────────────────────────────────────────────────
export { setAuthToken, getAuthToken, apiFetch } from "@/api/core";

// ── Domain modules ────────────────────────────────────────────────────────
export * from "@/api/auth";
export * from "@/api/user";
export * from "@/api/agent";
export * from "@/api/chat";
export * from "@/api/config";
export * from "@/api/skill";
export * from "@/api/plugin";
export * from "@/api/channel";
export * from "@/api/workspace";
export * from "@/api/usage";
export * from "@/api/platform-assistant";
