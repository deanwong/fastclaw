"use client";

import { memo } from "react";
import { Button } from "@/components/ui/button";
import {
  Check,
  Copy,
  FolderOpen,
  ListChecks,
  Paperclip,
  RotateCcw,
  X,
} from "lucide-react";
import { ChatMarkdown } from "@/components/chat-markdown";
import { FilesPanel } from "@/components/chat/FilesPanel";
import {
  shouldShowTerminationNotice,
  terminationDescription,
  terminationNoticeTone,
  terminationTitle,
} from "@/lib/turn-termination";
import { useLocale } from "@/i18n";
import type { ChatMessage, FileScope } from "@/types/chat";

export interface AttachedImage {
  alt: string;
  src: string;
}

export interface ChatMessageBubbleProps {
  msg: ChatMessage;
  agentId: string;
  sessionId: string;
  pendingPlanId: string | null;
  copiedId: string | null;
  sending: boolean;
  streamingMsgId: string | null;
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
  /** Called when the user clicks "New conversation" from an error notice */
  onNewChat?: () => void;
}

export const ChatMessageBubble = memo(function ChatMessageBubble({
  msg,
  agentId,
  sessionId,
  pendingPlanId,
  copiedId,
  sending,
  streamingMsgId,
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
  onNewChat,
}: ChatMessageBubbleProps) {
  const { t } = useLocale();
  const isPlan = msg.id === pendingPlanId;
  const isStreaming = !!streamingMsgId && (msg.id === streamingMsgId || msg.id.startsWith(`${streamingMsgId}-split-`));
  const isAdmissionNotice = isAdmissionErrorCode(msg.metadata?.admissionCode);

  return (
    <div className="flex w-full justify-center px-4 py-2.5 min-w-0">
      {/* max-w-3xl centers content on wide screens */}
      <div className="w-full max-w-3xl min-w-0">
        <div
          className={`flex w-full min-w-0 ${msg.role === "user" ? "justify-end" : "justify-start"}`}
        >
          {/* Outer: user → max-width pill, agent → full-width clean text */}
          <div
            className={`group relative min-w-0 ${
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
          className={`break-words min-w-0 ${
            msg.role === "user"
              // User: compact rounded pill, neutral muted bg
              ? "rounded-2xl rounded-br-sm bg-muted px-4 py-3 text-base font-medium leading-7 text-foreground"
              // Agent: no background — clean full-width text
              : "w-full text-base font-medium leading-7 text-foreground"
          }`}
        >
          {/* Attached images floated up from tool-group results */}
          {attachedImages.length > 0 && (
            <div className="mb-4 space-y-3">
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
                      className="flex min-w-0 max-w-full items-center gap-1.5 overflow-hidden rounded-md bg-background/60 px-2 py-1 text-[13px] text-muted-foreground"
                    >
                      <Paperclip className="h-3 w-3 shrink-0 opacity-60" />
                      <span className="truncate min-w-0">{att.name}</span>
                    </div>
                  ),
                )}
              </div>
            )}

          {/* Content: ChatMarkdown handles data-URL images inline via the
              remarkDataImage AST plugin + custom img component.  The
              surfacedSrcs / suppressAllInlineImages props drive suppression
              of images already shown as attachedImages at the bubble top. */}
          {msg.content && isAdmissionNotice && (
            <div className="inline-flex max-w-full items-start gap-2 rounded-md border border-border bg-muted/40 px-3 py-2 text-[13px] font-normal leading-5 text-muted-foreground shadow-sm">
              <span className="mt-1 h-1.5 w-1.5 shrink-0 rounded-full bg-amber-500" />
              <div className="min-w-0">
                <div className="font-medium text-foreground">
                  {admissionNoticeTitle(msg.metadata?.admissionCode, t)}
                </div>
                <div className="mt-0.5 break-words">
                  {msg.content}
                </div>
              </div>
            </div>
          )}
          {msg.content && !isAdmissionNotice && (
            <ChatMarkdown
              text={msg.content}
              agentId={agentId}
              sessionId={sessionId}
              surfacedSrcs={surfacedSrcs}
              suppressAllInlineImages={attachedImages.length > 0}
            />
          )}

          {/* Iteration cap badge */}
          {msg.role === "agent" && msg.metadata?.iterationCapReached && (
            <div className="mt-3 flex items-start gap-1.5 rounded-md border border-blue-500/40 bg-blue-500/10 px-3 py-2 text-[13px] leading-5 text-blue-700 dark:text-blue-300">
              <span className="font-medium">Iteration limit reached.</span>
              <span className="opacity-80">
                Agent hit the {msg.metadata.iterationCapValue ?? ""} tool-call
                budget. Continue the conversation to push further.
              </span>
            </div>
          )}

          {/* Termination notice — shown for all terminated-turn states except
              iteration_cap (rendered separately above) and plan-mode (not an error).
              Provides a structured title + guidance the user can act on. */}
          {msg.role === "agent" &&
            shouldShowTerminationNotice(msg.metadata) &&
            !msg.metadata?.iterationCapReached &&
            !msg.metadata?.planMode && (
              <div
                className={`mt-3 rounded-md border px-3 py-2 text-[13px] leading-5 ${terminationNoticeTone(msg.metadata)}`}
              >
                <div className="flex flex-wrap items-center gap-x-1.5 gap-y-1">
                  <span className="font-medium">
                    {terminationTitle(msg.metadata, t)}.
                  </span>
                  {terminationDescription(msg.metadata, t) && (
                    <span className="opacity-75">
                      {terminationDescription(msg.metadata, t)}
                    </span>
                  )}
                </div>
                {onNewChat && (
                  <div className="mt-1.5">
                    <button
                      type="button"
                      onClick={onNewChat}
                      className="underline underline-offset-2 opacity-80 hover:opacity-100 transition-opacity"
                    >
                      {t("chat.termination.startNewConversation")}
                    </button>
                    <span className="opacity-60">
                      {" "}{t("chat.termination.startNewConversationSuffix")}
                    </span>
                  </div>
                )}
              </div>
            )}

          {/* Plan mode badge */}
          {msg.role === "agent" && msg.metadata?.planMode && (
            <div className="mt-3 flex items-start gap-1.5 rounded-md border border-blue-500/40 bg-blue-500/10 px-3 py-2 text-[13px] leading-5 text-blue-700 dark:text-blue-300">
              <ListChecks className="mt-0.5 h-3.5 w-3.5 shrink-0" />
              <span className="font-medium">{t("chat.planOnly")}</span>
              <span className="opacity-80">
                {t("chat.planOnlyDesc")}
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
        {!isStreaming && (
          <div
            className={`mt-1 flex min-h-5 items-center gap-1 ${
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
        )}
          </div>
        </div>
      </div>
    </div>
  );
});

function isAdmissionErrorCode(code?: string): boolean {
  return code === "web_chat_queue_full" ||
    code === "web_chat_queue_timeout" ||
    code === "web_chat_admission_busy";
}

function admissionNoticeTitle(code: string | undefined, t: (key: string) => string): string {
  if (code === "web_chat_queue_timeout") {
    return t("chat.admissionTimeoutTitle");
  }
  return t("chat.admissionBusyTitle");
}
