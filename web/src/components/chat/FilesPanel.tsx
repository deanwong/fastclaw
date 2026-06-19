"use client";

import { memo, useState, useMemo } from "react";
import { Download } from "lucide-react";
import { fileUrl } from "@/lib/api";
import type { ProducedFile, FileScope } from "@/types/chat";
import { dedupeProducedFiles, shouldSurfaceWorkspaceFile } from "./utils";
import { fileKind, formatBytes, producedFileURL } from "./file-utils";
import { FilePreview } from "./FilePreview";

export const FilesPanel = memo(function FilesPanel({ agentId, files, scope }: { agentId: string; files: ProducedFile[]; scope?: FileScope }) {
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

