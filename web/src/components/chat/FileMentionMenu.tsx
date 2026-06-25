"use client";

import { FileText } from "lucide-react";
import type { WorkspaceFile } from "@/lib/api";

export type FileMentionItem = {
  file: WorkspaceFile;
  label: string;
};

export function FileMentionMenu({
  items,
  activeIndex,
  loading,
  query,
  onHover,
  onSelect,
}: {
  items: FileMentionItem[];
  activeIndex: number;
  loading: boolean;
  query: string;
  onHover: (i: number) => void;
  onSelect: (item: FileMentionItem) => void;
}) {
  return (
    <div className="absolute bottom-full left-0 right-0 z-20 mb-2 overflow-hidden rounded-xl border border-border bg-popover shadow-lg">
      <div className="max-h-[320px] overflow-y-auto py-1">
        {items.length > 0 ? (
          items.map((item, i) => (
            <button
              key={item.file.id || item.file.path}
              type="button"
              onMouseDown={(e) => {
                e.preventDefault();
                onSelect(item);
              }}
              onMouseEnter={() => onHover(i)}
              className={`flex w-full items-start gap-3 px-3 py-2 text-left transition-colors ${
                i === activeIndex ? "bg-muted/60" : "hover:bg-muted/40"
              }`}
            >
              <FileText className="mt-0.5 h-4 w-4 shrink-0 text-muted-foreground" />
              <div className="min-w-0 flex-1">
                <div className="flex items-center gap-2">
                  <p className="truncate text-sm font-medium">@{item.label}</p>
                  <span className="text-[10px] uppercase tracking-wider text-muted-foreground/70">
                    file
                  </span>
                </div>
                {item.file.size > 0 && (
                  <p className="text-xs text-muted-foreground">
                    {formatFileSize(item.file.size)}
                  </p>
                )}
              </div>
            </button>
          ))
        ) : (
          <div className="px-3 py-3 text-sm text-muted-foreground">
            {loading ? "Loading files..." : query ? "No matching files" : "No workspace files"}
          </div>
        )}
      </div>
    </div>
  );
}

function formatFileSize(size: number): string {
  if (size < 1024) return `${size} B`;
  if (size < 1024 * 1024) return `${(size / 1024).toFixed(1)} KB`;
  return `${(size / 1024 / 1024).toFixed(1)} MB`;
}
