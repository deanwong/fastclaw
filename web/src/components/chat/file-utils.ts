"use client";

/**
 * chat/file-utils.ts — File type/icon/URL utilities.
 * Extracted from chat-screen.tsx.
 */

import { File, FileText, FileCode, Film, Music, Image as ImageIcon } from "lucide-react";
import { fileUrl } from "@/lib/api";
import { apiURL } from "@/lib/base-path";
import type { ProducedFile, FileScope } from "@/types/chat";
import type { WorkspaceFile } from "@/lib/api";
import { stripWorkspaceScopePrefix } from "./utils";

/** File extension → icon + preview kind. */
// Maps file extension → Shiki language id for syntax-highlighted code preview.
export const LANG_MAP: Record<string, string> = {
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

export function fileKind(path: string): { icon: typeof File; preview: "image" | "pdf" | "markdown" | "html" | "code" | "text" | "none"; language?: string } {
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

export function formatBytes(n?: number): string {
  if (n === undefined) return "";
  if (n < 1024) return `${n} B`;
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)} KB`;
  return `${(n / 1024 / 1024).toFixed(1)} MB`;
}

// zipUrl carries NO bearer token — same cookie-auth rationale as fileUrl
// (see lib/api): a token in the URL leaks a full API credential via Referer,
// history, and proxy logs.
export function zipUrl(
  agentId: string,
  sessionId: string,
  projectId?: string,
  path?: string,
): string {
  const params = new URLSearchParams();
  // projectId wins when both are present — same precedence as the
  // backend's fileScopeForRequest, which treats projectId-without-
  // session as "whole project zip".
  if (projectId) params.set("projectId", projectId);
  else if (sessionId) params.set("sessionId", sessionId);
  if (path) params.set("path", path);
  const qs = params.toString();
  return apiURL(`/api/agents/${agentId}/files.zip${qs ? "?" + qs : ""}`);
}

export function producedFileURL(agentId: string, file: ProducedFile, download: boolean, scope?: FileScope): string | null {
  if (file.id) return fileUrl(agentId, file.id, download, scope);
  if (file.path) return fileUrl(agentId, file.path, download, scope);
  return null;
}


export const FILES_PANEL_MIN = 300;
export const FILES_PANEL_MAX = 640;
export const FILES_PANEL_DEFAULT = 320;
export const FILES_PANEL_KEY = "chat:filesPanelWidth";

export type FileTreeEntry =
  | { kind: "file"; name: string; file: WorkspaceFile }
  | { kind: "dir"; name: string; displayPath: string; children: FileTreeEntry[] };

// Build a nested tree from a flat file list. Prefers the backend's
// mode-aware `logicalPath` (which already accounts for shared vs. isolated
// projects) and only falls back to the s-*-prefix heuristic in
// stripWorkspaceScopePrefix when the server didn't send one. Using
// logicalPath keeps a shared project's folder named like "s-foo" intact
// instead of mistaking it for a session prefix.
export function buildFileTree(files: WorkspaceFile[]): FileTreeEntry[] {
  const root: FileTreeEntry[] = [];
  for (const f of files) {
    const rel = f.logicalPath ?? stripWorkspaceScopePrefix(f.path);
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

export function formatRelativeTime(ts?: number): string {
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
