"use client";

import { useEffect, useState } from "react";
import { FileText, File, Download, X, Code2, Eye } from "lucide-react";
import { ChatMarkdown } from "@/components/chat-markdown";
import type { ProducedFile, FileScope } from "@/types/chat";
import { fileKind, formatBytes, producedFileURL } from "./file-utils";

const TEXT_FETCH_LIMIT_BYTES = 512 * 1024;
const HTML_RENDER_LIMIT_BYTES = 2 * 1024 * 1024;
const RICH_MARKDOWN_LIMIT_BYTES = 160 * 1024;
const RICH_CODE_LIMIT_BYTES = 160 * 1024;

type TextPreviewState = {
  key: string;
  content: string;
  truncated: boolean;
};

type TextPreviewError = {
  key: string;
  message: string;
};

function escapeHTMLAttr(value: string): string {
  return value
    .replace(/&/g, "&amp;")
    .replace(/"/g, "&quot;")
    .replace(/</g, "&lt;");
}

function offlineHTMLPreviewDoc(html: string, baseHref: string): string {
  const origin = typeof window !== "undefined" ? window.location.origin : "";
  const originSource = origin ? ` ${origin}` : "";
  const csp = [
    "default-src 'none'",
    `img-src${originSource} data: blob:`,
    `media-src${originSource} data: blob:`,
    `style-src${originSource} 'unsafe-inline'`,
    `script-src${originSource} 'unsafe-inline'`,
    `font-src${originSource} data:`,
    "connect-src 'none'",
    "frame-src 'none'",
    "child-src 'none'",
    "worker-src 'none'",
    "object-src 'none'",
    "manifest-src 'none'",
    "prefetch-src 'none'",
    "form-action 'none'",
  ].join("; ");
  const guard = [
    `<base href="${escapeHTMLAttr(baseHref)}">`,
    `<meta http-equiv="Content-Security-Policy" content="${escapeHTMLAttr(csp)}">`,
  ].join("");

  if (/<head[\s>]/i.test(html)) {
    return html.replace(/<head([^>]*)>/i, `<head$1>${guard}`);
  }
  return `<!doctype html><html><head>${guard}</head><body>${html}</body></html>`;
}

function isAbortError(error: unknown): boolean {
  return error instanceof DOMException && error.name === "AbortError";
}

async function fetchTextPreview(
  src: string,
  maxBytes: number,
  signal: AbortSignal,
): Promise<Omit<TextPreviewState, "key">> {
  const response = await fetch(src, { signal });
  if (!response.ok) throw new Error(`HTTP ${response.status}`);

  if (!response.body) {
    const content = await response.text();
    return {
      content: content.length > maxBytes ? content.slice(0, maxBytes) : content,
      truncated: content.length > maxBytes,
    };
  }

  const reader = response.body.getReader();
  const decoder = new TextDecoder();
  let content = "";
  let received = 0;
  let truncated = false;

  try {
    while (true) {
      const { value, done } = await reader.read();
      if (done) break;
      if (!value) continue;

      const remaining = maxBytes - received;
      if (value.byteLength > remaining) {
        content += decoder.decode(value.slice(0, Math.max(remaining, 0)), { stream: true });
        truncated = true;
        await reader.cancel().catch(() => {});
        break;
      }

      content += decoder.decode(value, { stream: true });
      received += value.byteLength;

      if (received >= maxBytes) {
        truncated = true;
        await reader.cancel().catch(() => {});
        break;
      }
    }
  } finally {
    content += decoder.decode();
  }

  return { content, truncated };
}

export function FilePreview({ agentId, file, scope, onClose }: { agentId: string; file: ProducedFile; scope?: FileScope; onClose: () => void }) {
  const { preview, language } = fileKind(file.path);
  const src = producedFileURL(agentId, file, false, scope);
  const downloadUrl = producedFileURL(agentId, file, true, scope);
  const basename = file.path.split("/").pop() || file.path;
  const [text, setText] = useState<TextPreviewState | null>(null);
  const [htmlDoc, setHtmlDoc] = useState<TextPreviewState | null>(null);
  const [error, setError] = useState<TextPreviewError | null>(null);
  const [htmlView, setHtmlView] = useState<"rendered" | "source">("rendered");
  const textKey = `${src ?? ""}:${preview}${preview === "html" ? `:${htmlView}` : ""}`;
  const htmlDocKey = `${src ?? ""}:html-rendered-offline`;
  const activeText = text?.key === textKey ? text : null;
  const activeHtmlDoc = htmlDoc?.key === htmlDocKey ? htmlDoc : null;
  const activeError = error?.key === textKey ? error.message : null;
  const activeHtmlError = error?.key === htmlDocKey ? error.message : null;

  useEffect(() => {
    // HTML fetches its text lazily only when the user switches to source view.
    if (!src) return;
    if (preview !== "markdown" && preview !== "text" && preview !== "code") return;
    let cancelled = false;
    const controller = new AbortController();
    fetchTextPreview(src, TEXT_FETCH_LIMIT_BYTES, controller.signal)
      .then((result) => {
        if (cancelled) return;
        // Pretty-print JSON for readability.
        const canPrettyPrint =
          preview === "code" &&
          language === "json" &&
          !result.truncated &&
          (file.size === undefined || file.size <= RICH_CODE_LIMIT_BYTES);
        if (canPrettyPrint) {
          try {
            setText({ key: textKey, content: JSON.stringify(JSON.parse(result.content), null, 2), truncated: false });
            return;
          } catch { /* fall through to raw */ }
        }
        setText({ key: textKey, ...result });
      })
      .catch((e) => {
        if (!cancelled && !isAbortError(e)) setError({ key: textKey, message: String(e) });
      });
    return () => {
      cancelled = true;
      controller.abort();
    };
  }, [src, preview, language, file.size, textKey]);

  useEffect(() => {
    if (!src) return;
    if (preview !== "html" || htmlView !== "source" || activeText !== null) return;
    let cancelled = false;
    const controller = new AbortController();
    fetchTextPreview(src, TEXT_FETCH_LIMIT_BYTES, controller.signal)
      .then((result) => { if (!cancelled) setText({ key: textKey, ...result }); })
      .catch((e) => {
        if (!cancelled && !isAbortError(e)) setError({ key: textKey, message: String(e) });
      });
    return () => {
      cancelled = true;
      controller.abort();
    };
  }, [src, preview, htmlView, activeText, textKey]);

  useEffect(() => {
    if (!src) return;
    if (preview !== "html" || htmlView !== "rendered" || activeHtmlDoc !== null) return;
    let cancelled = false;
    const controller = new AbortController();
    fetchTextPreview(src, HTML_RENDER_LIMIT_BYTES, controller.signal)
      .then((result) => {
        if (cancelled) return;
        const baseHref = new URL(src, window.location.href).href;
        setHtmlDoc({
          key: htmlDocKey,
          content: offlineHTMLPreviewDoc(result.content, baseHref),
          truncated: result.truncated,
        });
      })
      .catch((e) => {
        if (!cancelled && !isAbortError(e)) setError({ key: htmlDocKey, message: String(e) });
      });
    return () => {
      cancelled = true;
      controller.abort();
    };
  }, [src, preview, htmlView, activeHtmlDoc, htmlDocKey]);

  if (!src || !downloadUrl) {
    return null;
  }

  const renderMarkdownRich =
    activeText !== null &&
    !activeText.truncated &&
    (file.size === undefined ? activeText.content.length <= RICH_MARKDOWN_LIMIT_BYTES : file.size <= RICH_MARKDOWN_LIMIT_BYTES);
  const renderCodeRich =
    activeText !== null &&
    !activeText.truncated &&
    (file.size === undefined ? activeText.content.length <= RICH_CODE_LIMIT_BYTES : file.size <= RICH_CODE_LIMIT_BYTES);
  const showTextLimitNotice =
    activeText !== null &&
    (activeText.truncated || ((preview === "markdown" && !renderMarkdownRich) || (preview === "code" && !renderCodeRich)));

  const textLimitNotice = activeText?.truncated
    ? `Showing the first ${formatBytes(TEXT_FETCH_LIMIT_BYTES)}${file.size !== undefined ? ` of ${formatBytes(file.size)}` : ""}. Download the file to view everything.`
    : "Large file shown as source to keep the preview responsive.";

  const sourceBlock = activeText === null ? null : (
    <pre className="text-xs font-mono whitespace-pre-wrap break-all bg-muted/30 rounded p-3">{activeText.content}</pre>
  );

  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center bg-background/95 p-4" onClick={onClose}>
      <div className="flex h-[85vh] w-full max-w-4xl flex-col rounded-xl border border-border bg-card shadow-2xl" onClick={(e) => e.stopPropagation()}>
        <div className="flex items-center justify-between border-b border-border px-4 py-3 shrink-0">
          <div className="flex items-center gap-2 min-w-0">
            <FileText className="h-4 w-4 text-muted-foreground shrink-0" />
            <span className="font-medium text-sm truncate">{basename}</span>
            {file.size !== undefined && (
              <span className="text-[11px] text-muted-foreground shrink-0">{formatBytes(file.size)}</span>
            )}
          </div>
          <div className="flex items-center gap-1 shrink-0">
            {preview === "html" && (
              <button
                onClick={() => setHtmlView(htmlView === "rendered" ? "source" : "rendered")}
                className="rounded-md p-1.5 text-muted-foreground hover:text-foreground hover:bg-muted/50"
                title={htmlView === "rendered" ? "View source" : "View rendered"}
              >
                {htmlView === "rendered" ? <Code2 className="h-4 w-4" /> : <Eye className="h-4 w-4" />}
              </button>
            )}
            <a
              href={downloadUrl}
              download={basename}
              className="rounded-md p-1.5 text-muted-foreground hover:text-foreground hover:bg-muted/50"
              title="Download"
            >
              <Download className="h-4 w-4" />
            </a>
            <button
              onClick={onClose}
              className="rounded-md p-1.5 text-muted-foreground hover:text-foreground hover:bg-muted/50"
              title="Close"
            >
              <X className="h-4 w-4" />
            </button>
          </div>
        </div>
        <div className="flex-1 overflow-auto p-4 min-h-0">
          {preview === "image" && (
            <img src={src} alt={basename} className="max-w-full max-h-full mx-auto object-contain" />
          )}
          {preview === "pdf" && (
            <iframe src={src} className="h-full w-full border-0" title={basename} />
          )}
          {preview === "markdown" && (
            activeError ? <p className="text-sm text-destructive">Failed to load: {activeError}</p>
            : activeText === null ? <p className="text-sm text-muted-foreground">Loading…</p>
            : renderMarkdownRich ? (
              <ChatMarkdown text={activeText.content} />
            ) : (
              <>
                {showTextLimitNotice && (
                  <p className="mb-3 rounded-md border border-border bg-muted/30 px-3 py-2 text-xs text-muted-foreground">
                    {textLimitNotice}
                  </p>
                )}
                {sourceBlock}
              </>
            )
          )}
          {preview === "code" && (
            activeError ? <p className="text-sm text-destructive">Failed to load: {activeError}</p>
            : activeText === null ? <p className="text-sm text-muted-foreground">Loading…</p>
            : renderCodeRich ? (
              <ChatMarkdown text={`\`\`\`${language ?? ""}\n${activeText.content}\n\`\`\``} />
            ) : (
              <>
                {showTextLimitNotice && (
                  <p className="mb-3 rounded-md border border-border bg-muted/30 px-3 py-2 text-xs text-muted-foreground">
                    {textLimitNotice}
                  </p>
                )}
                {sourceBlock}
              </>
            )
          )}
          {preview === "text" && (
            activeError ? <p className="text-sm text-destructive">Failed to load: {activeError}</p>
            : activeText === null ? <p className="text-sm text-muted-foreground">Loading…</p>
            : (
              <>
                {activeText.truncated && (
                  <p className="mb-3 rounded-md border border-border bg-muted/30 px-3 py-2 text-xs text-muted-foreground">
                    {textLimitNotice}
                  </p>
                )}
                {sourceBlock}
              </>
            )
          )}
          {preview === "html" && (
            htmlView === "rendered" ? (
              activeHtmlError ? <p className="text-sm text-destructive">Failed to load: {activeHtmlError}</p>
              : activeHtmlDoc === null ? <p className="text-sm text-muted-foreground">Loading…</p>
              : activeHtmlDoc.truncated ? (
                <div className="flex h-full flex-col items-center justify-center gap-3 text-center">
                  <File className="h-12 w-12 text-muted-foreground/50" />
                  <div>
                    <p className="text-sm font-medium text-foreground">HTML is too large for rendered preview.</p>
                    <p className="mt-1 text-xs text-muted-foreground">
                      Switch to source view or download the file to view everything.
                    </p>
                  </div>
                </div>
              ) : (
              // sandbox="allow-scripts" runs the page in a null origin: CSS,
              // animations, and same-origin local assets work, but scripts
              // can't reach parent cookies/storage/API. The injected CSP
              // blocks remote CDN/fonts/images/fetches for offline previews.
              <iframe
                srcDoc={activeHtmlDoc.content}
                sandbox="allow-scripts"
                className="h-full w-full border-0 rounded bg-white"
                title={basename}
              />
              )
            ) : activeError ? <p className="text-sm text-destructive">Failed to load: {activeError}</p>
            : activeText === null ? <p className="text-sm text-muted-foreground">Loading…</p>
            : (
              <>
                {activeText.truncated && (
                  <p className="mb-3 rounded-md border border-border bg-muted/30 px-3 py-2 text-xs text-muted-foreground">
                    {textLimitNotice}
                  </p>
                )}
                {sourceBlock}
              </>
            )
          )}
          {preview === "none" && (
            <div className="flex flex-col items-center justify-center h-full gap-3 text-center">
              <File className="h-12 w-12 text-muted-foreground/50" />
              <p className="text-sm text-muted-foreground">Preview not available for this file type.</p>
              <a href={downloadUrl} download={basename} className="inline-flex items-center gap-2 rounded-md bg-primary px-3 py-1.5 text-xs font-medium text-primary-foreground hover:bg-primary/90">
                <Download className="h-3.5 w-3.5" /> Download
              </a>
            </div>
          )}
        </div>
      </div>
    </div>
  );
}
