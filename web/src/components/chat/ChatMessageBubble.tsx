"use client";

import { memo } from "react";
import { Button } from "@/components/ui/button";
import {
  ArrowUp,
  Check,
  Copy,
  FolderOpen,
  ListChecks,
  Paperclip,
  RotateCcw,
  X,
} from "lucide-react";
import { ChatMarkdown } from "@/components/chat-markdown";
import { renderContentWithDataImages } from "@/components/chat/image-utils";
import { FilesPanel } from "@/components/chat/FilesPanel";
import type { ChatMessage, FileScope } from "@/types/chat";

export interface AttachedImage {
  alt: string;
  src: string;
}

export interface ChatMessageBubbleProps {
  msg: ChatMessage;
  agentId: string;
  sessionId: string;
  streamingMsgId: string | null;
  pendingPlanId: string | null;
  copiedId: string | null;
  sending: boolean;
  /** Images from preceding tool-group rounds that "float up" to this bubble */
  attachedImages: AttachedImage[];
  /**
   * Global set of image srcs already rendered as attachedImages elsewhere.
   * Used to suppress duplicates in the inline markdown pass.
   */
  surfacedSrcs: Set<string>;
  fileScope: FileScope;
  formatTime: (ts: number) => string;
  onCopy: (msg: ChatMessage) => void;
  onRetry: (msg: ChatMessage) => void;
  /** Called with "go" when the user clicks "Run plan" */
  onSend: (text: string) => void;
  onLightbox: (src: string) => void;
  onOpenFiles: () => void;
  onEditInput: () => void;
}

export const ChatMessageBubble = memo(function ChatMessageBubble({
  msg,
  agentId,
  sessionId,
  streamingMsgId,
  pendingPlanId,
  copiedId,
  sending,
  attachedImages,
  surfacedSrcs,
  fileScope,
  formatTime,
  onCopy,
  onRetry,
  onSend,
  onLightbox,
  onOpenFiles,
  onEditInput,
}: ChatMessageBubbleProps) {
  const isStreaming = msg.id === streamingMsgId;
  const isPlan = msg.id === pendingPlanId;

  return (
    <div className="flex w-full justify-center px-4 py-1.5">
      {/* max-w-3xl centers content on wide screens */}
      <div className="w-full max-w-3xl">
        <div
          className={`flex w-full ${msg.role === "user" ? "justify-end" : "justify-start"}`}
        >
          {/* Outer: user → max-width pill, agent → full-width clean text */}
          <div
            className={`group relative ${
              msg.role === "user" ? "max-w-[72%]" : "w-full"
            }`}
          >
        {/* Sender attribution for IM-bridged user bubbles */}
        {msg.role === "user" && msg.sender && (
          <div className="mb-1 flex items-center justify-end gap-2 text-[11px] text-muted-foreground">
            <span className="font-medium text-foreground/70">
              {msg.sender.name}
            </span>
            {msg.sender.avatarUrl ? (
              // eslint-disable-next-line @next/next/no-img-element
              <img
                src={msg.sender.avatarUrl}
                alt={msg.sender.name}
                className="h-5 w-5 rounded-full object-cover"
              />
            ) : (
              <span className="flex h-5 w-5 items-center justify-center rounded-full bg-primary/20 text-[10px] font-semibold uppercase">
                {msg.sender.name.slice(0, 1)}
              </span>
            )}
          </div>
        )}

        {/* Bubble body */}
        <div
          className={`break-words ${
            msg.role === "user"
              // User: compact rounded pill, neutral muted bg
              ? "rounded-2xl rounded-br-sm bg-muted px-3.5 py-2 text-sm text-foreground"
              // Agent: no background — clean full-width text
              : "w-full text-sm text-foreground"
          }`}
        >
          {/* Attached images floated up from tool-group results */}
          {attachedImages.length > 0 && (
            <div className="space-y-2 mb-3">
              {attachedImages.map((img, i) => (
                // eslint-disable-next-line @next/next/no-img-element
                <img
                  key={i}
                  src={img.src}
                  alt={img.alt}
                  className="rounded-lg max-w-full h-auto"
                />
              ))}
            </div>
          )}

          {/* User attachment chips / thumbnails */}
          {msg.role === "user" &&
            msg.attachments &&
            msg.attachments.length > 0 && (
              <div className="flex flex-wrap gap-1.5 mb-2 justify-end">
                {msg.attachments.map((att, i) =>
                  att.isImage && att.previewUrl ? (
                    <button
                      key={i}
                      type="button"
                      onClick={() => onLightbox(att.previewUrl!)}
                      className="block cursor-zoom-in"
                      aria-label={`Preview ${att.name}`}
                    >
                      {/* eslint-disable-next-line @next/next/no-img-element */}
                      <img
                        src={att.previewUrl}
                        alt={att.name}
                        className="rounded-lg max-h-40 max-w-[10rem] w-auto h-auto object-cover"
                      />
                    </button>
                  ) : (
                    <div
                      key={i}
                      className="flex items-center gap-1.5 rounded-md bg-background/60 px-2 py-1 text-xs text-muted-foreground"
                    >
                      <Paperclip className="h-3 w-3 opacity-60" />
                      <span className="truncate">{att.name}</span>
                    </div>
                  ),
                )}
              </div>
            )}

          {/* Content: streaming = raw <pre>, settled = full ChatMarkdown */}
          {msg.content && (
            isStreaming ? (
              <pre className="whitespace-pre-wrap break-words text-sm leading-relaxed font-sans m-0">
                {msg.content}
              </pre>
            ) : (
              renderContentWithDataImages(
                msg.content,
                surfacedSrcs,
                attachedImages.length > 0,
                agentId,
                sessionId,
              ) ?? (
                <ChatMarkdown
                  text={msg.content}
                  agentId={agentId}
                  sessionId={sessionId}
                />
              )
            )
          )}

          {/* Iteration cap badge */}
          {msg.role === "agent" && msg.metadata?.iterationCapReached && (
            <div className="mt-2 flex items-start gap-1.5 rounded-md border border-amber-500/40 bg-amber-500/10 px-2.5 py-1.5 text-xs text-amber-700 dark:text-amber-300">
              <span className="font-medium">Iteration limit reached.</span>
              <span className="opacity-80">
                Agent hit the {msg.metadata.iterationCapValue ?? ""} tool-call
                budget. Continue the conversation to push further.
              </span>
            </div>
          )}

          {/* Plan mode badge */}
          {msg.role === "agent" && msg.metadata?.planMode && (
            <div className="mt-2 flex items-start gap-1.5 rounded-md border border-amber-500/40 bg-amber-500/10 px-2.5 py-1.5 text-xs text-amber-700 dark:text-amber-300">
              <ListChecks className="mt-0.5 h-3.5 w-3.5 shrink-0" />
              <span className="font-medium">Plan only — review before executing.</span>
              <span className="opacity-80">
                Tools were disabled for this turn. Reply with &quot;go&quot; (or edits) to run it.
              </span>
            </div>
          )}

          {/* Pending plan approve / edit buttons */}
          {isPlan && (
            <div className="mt-3 flex flex-wrap items-center gap-2">
              <Button
                size="sm"
                onClick={() => onSend("go")}
                disabled={sending}
                className="h-7 gap-1.5 text-xs"
              >
                <Check className="h-3 w-3" />
                Run plan
              </Button>
              <Button
                size="sm"
                variant="outline"
                onClick={onEditInput}
                disabled={sending}
                className="h-7 gap-1.5 text-xs"
              >
                <X className="h-3 w-3" />
                Edit
              </Button>
              <span className="text-xs text-muted-foreground">
                Run to authorize end-to-end, or Edit to revise.
              </span>
            </div>
          )}
        </div>

        {/* Files produced by this message */}
        {msg.files && msg.files.length > 0 && (
          <div className="mt-2">
            <FilesPanel agentId={agentId} files={msg.files} scope={fileScope} />
          </div>
        )}

        {/* Timestamp + action buttons (show on hover) */}
        <div
          className={`flex items-center gap-1 mt-0.5 ${
            msg.role === "user" ? "justify-end" : "justify-start"
          }`}
        >
          {msg.role === "user" ? (
            <>
              {msg.timestamp > 0 && (
                <span className="opacity-0 group-hover:opacity-100 text-[10px] text-muted-foreground/50 transition-opacity">
                  {formatTime(msg.timestamp)}
                </span>
              )}
              <button
                onClick={() => onCopy(msg)}
                className="opacity-0 group-hover:opacity-100 p-0.5 rounded text-muted-foreground/50 hover:text-muted-foreground transition-opacity"
                title="Copy"
              >
                {copiedId === msg.id ? (
                  <Check className="h-3 w-3 text-emerald-500" />
                ) : (
                  <Copy className="h-3 w-3" />
                )}
              </button>
              <button
                onClick={() => onRetry(msg)}
                className="opacity-0 group-hover:opacity-100 p-0.5 rounded text-muted-foreground/50 hover:text-muted-foreground transition-opacity"
                title="Retry"
              >
                <RotateCcw className="h-3 w-3" />
              </button>
            </>
          ) : (
            <>
              {msg.timestamp > 0 && (
                <span className="opacity-0 group-hover:opacity-100 text-[10px] text-muted-foreground/40 transition-opacity">
                  {formatTime(msg.timestamp)}
                </span>
              )}
              <button
                onClick={() => onCopy(msg)}
                className="opacity-0 group-hover:opacity-100 p-0.5 rounded text-muted-foreground/40 hover:text-muted-foreground transition-opacity"
                title="Copy"
              >
                {copiedId === msg.id ? (
                  <Check className="h-3 w-3 text-emerald-500" />
                ) : (
                  <Copy className="h-3 w-3" />
                )}
              </button>
              <button
                onClick={onOpenFiles}
                className="opacity-0 group-hover:opacity-100 inline-flex items-center gap-1 px-1 py-0.5 rounded text-[10px] text-muted-foreground/40 hover:text-muted-foreground transition-opacity"
                title="View task files"
              >
                <FolderOpen className="h-3 w-3" />
                <span>Files</span>
              </button>
            </>
          )}
        </div>
          </div>
        </div>
      </div>
    </div>
  );
});
