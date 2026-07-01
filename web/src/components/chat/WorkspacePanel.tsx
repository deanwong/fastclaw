"use client";

import { useState, useEffect, useMemo, useCallback } from "react";
import { Download, X, RefreshCw, ChevronDown, ChevronRight, Folder } from "lucide-react";
import { fileUrl, listAgentFiles } from "@/lib/api";
import type { WorkspaceFile } from "@/lib/api";
import type { ProducedFile } from "@/types/chat";
import { shouldSurfaceWorkspaceFile } from "./utils";
import {
  fileKind, formatBytes, zipUrl, formatRelativeTime,
  buildFileTree, type FileTreeEntry,
  FILES_PANEL_MIN, FILES_PANEL_MAX, FILES_PANEL_DEFAULT, FILES_PANEL_KEY,
} from "./file-utils";
import { FilePreview } from "./FilePreview";

export function WorkspacePanel({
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
        const downloadUrl = zipUrl(agentId, sessionId, projectId, entry.displayPath);
        return (
          <div key={`dir:${entry.displayPath}`}>
            <div className="group grid grid-cols-[minmax(0,1fr)_72px_56px_28px] items-center gap-3 rounded-md pr-3 transition-colors hover:bg-muted/40">
              <button
                type="button"
                className="flex min-w-0 items-center gap-1.5 py-1.5 text-left"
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
                <span className="truncate text-sm font-medium text-foreground">{entry.name}</span>
              </button>
              <span aria-hidden="true" />
              <span aria-hidden="true" />
              <a
                href={downloadUrl}
                download={`${entry.name}.zip`}
                className="flex h-7 w-7 shrink-0 items-center justify-center rounded-full text-muted-foreground opacity-0 transition-opacity hover:bg-muted hover:text-foreground group-hover:opacity-100 focus:opacity-100"
                title="Download folder as zip"
                onClick={(event) => event.stopPropagation()}
              >
                <Download className="h-3.5 w-3.5" />
              </a>
            </div>
            {!collapsed && renderTreeEntries(entry.children, depth + 1)}
          </div>
        );
      }
      const f = entry.file;
      const { icon: Icon } = fileKind(f.path);
      const downloadUrl = fileUrl(agentId, f.id || f.path, true, { sessionId, projectId });
      return (
        <div
          key={f.path}
          className="group grid grid-cols-[minmax(0,1fr)_72px_56px_28px] items-center gap-3 rounded-md py-2 pr-3 transition-colors hover:bg-muted/40"
        >
          <button
            onClick={() => setPreviewing({ id: f.id || f.path, path: f.path, size: f.size })}
            className="flex items-center gap-2 min-w-0 text-left"
            style={{ paddingLeft: `${12 + depth * 16}px` }}
            title="Open preview"
          >
            <Icon className="h-4 w-4 text-muted-foreground shrink-0" />
            <span className="text-sm text-foreground truncate">{entry.name}</span>
          </button>
          <span className="text-right text-[11px] text-muted-foreground/70 whitespace-nowrap">
            {formatRelativeTime(f.modTime)}
          </span>
          <span className="text-right text-[11px] text-muted-foreground/70 whitespace-nowrap">
            {formatBytes(f.size)}
          </span>
          <a
            href={downloadUrl}
            download={entry.name}
            className="flex h-7 w-7 items-center justify-center rounded-full text-muted-foreground opacity-0 transition-opacity hover:bg-muted hover:text-foreground group-hover:opacity-100 focus:opacity-100"
            title="Download"
          >
            <Download className="h-3.5 w-3.5" />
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
              <div className="grid grid-cols-[minmax(0,1fr)_72px_56px_28px] gap-3 border-b px-3 py-2 text-[11px] font-medium uppercase tracking-wider text-muted-foreground/70">
                <span>Name</span>
                <span className="text-right">Modified</span>
                <span className="text-right">Size</span>
                <span className="sr-only">Download</span>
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
