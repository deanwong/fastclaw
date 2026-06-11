"use client";

import {
  useMemo,
  type ComponentProps,
  type MouseEvent as ReactMouseEvent,
  type WheelEvent as ReactWheelEvent,
} from "react";
import { Streamdown, defaultUrlTransform, type Components, type UrlTransform } from "streamdown";
import { createCodePlugin } from "@streamdown/code";
import { mermaid } from "@streamdown/mermaid";
import { math } from "@streamdown/math";
import { cjk } from "@streamdown/cjk";
import remarkBreaks from "remark-breaks";
import { fileUrl } from "@/lib/api";
import { ExternalAnchor } from "@/components/markdown-link";

// Streamdown 2.x splits rendering features into opt-in plugins. Without these,
// fenced code lands as an unstyled <pre> (no highlight), ```mermaid stays as
// text, $math$ doesn't resolve, and long CJK runs break awkwardly. Shiki theme
// stays on github-light / github-dark; the surrounding `dark:` context picks
// the side. Ported from fleet's MarkdownText.
const code = createCodePlugin({ themes: ["github-light", "github-dark"] });

// remark-breaks turns a single newline into <br>, which chat messages rely on
// (IM-style line breaks). It MUST run AFTER remarkGfm: run it before and it
// rewrites the newlines between table rows into <br>, so remarkGfm never sees a
// table and every table silently degrades to plain text. Streamdown runs the
// top-level `remarkPlugins` prop BEFORE gfm, so we inject it into the cjk
// plugin's `remarkPluginsAfter` slot, which runs post-gfm. (Verified end-to-end:
// via the prop → no <table>; via remarkPluginsAfter → <table> + <br> both render.)
const cjkWithBreaks = { ...cjk, remarkPluginsAfter: [...cjk.remarkPluginsAfter, remarkBreaks] };
const streamdownPlugins = { code, mermaid, math, cjk: cjkWithBreaks };

// Strip the `node` prop Streamdown injects into custom components before it
// reaches the DOM <a> (React warns on the unknown attribute), then defer to
// ExternalAnchor for the cross-origin target="_blank" behavior.
const components: Components = {
  a: ({ node, ...props }: ComponentProps<"a"> & { node?: unknown }) => {
    void node;
    return <ExternalAnchor {...props} />;
  },
};

// Prose typography tuned for chat density (heading sizes, tight spacing),
// mirroring the former CHAT_PROSE_CLASS. The bulky overrides that flatten
// Streamdown's card chrome live in globals.css under the `.chat-md` class.
const PROSE_CLASS =
  "chat-md text-[15px] leading-relaxed prose prose-sm max-w-none dark:prose-invert min-w-0 wrap-anywhere " +
  "prose-p:my-1 prose-ul:my-1 prose-ol:my-1 " +
  "prose-headings:font-semibold prose-headings:mt-3 prose-headings:mb-1 " +
  "prose-h1:text-[16px] prose-h2:text-[15.5px] prose-h3:text-[15px] prose-h4:text-[15px] prose-h5:text-[15px] prose-h6:text-[15px] " +
  "prose-blockquote:border-l-primary/60 prose-blockquote:bg-muted/20 prose-blockquote:px-3 prose-blockquote:not-italic " +
  "prose-a:text-primary prose-a:underline-offset-2 hover:prose-a:opacity-80 " +
  "prose-table:my-2 prose-table:text-[14px] prose-th:bg-muted/40 prose-th:font-medium prose-th:border-border prose-td:border-border " +
  "prose-th:py-1 prose-th:px-2 prose-td:py-1 prose-td:px-2 prose-td:leading-snug " +
  "prose-hr:my-3";

/**
 * ChatMarkdown is the single markdown rendering primitive for chat bubbles and
 * file previews. It wraps Streamdown (a streaming-aware superset of
 * react-markdown) so chat content gains Shiki code highlighting, KaTeX math,
 * Mermaid diagrams, and CJK-aware line breaking.
 *
 * Pass `agentId` (+ `sessionId`) for agent chat bubbles so the sandbox
 * `/workspace/<name>` paths the model emits resolve to the authenticated file
 * API; omit them for file previews / the standalone chat page where there's no
 * workspace to map.
 */
export function ChatMarkdown({
  text,
  agentId,
  sessionId,
}: {
  text: string;
  agentId?: string;
  sessionId?: string;
}) {
  // Build the URL transform once per agent/session. A stable identity keeps
  // Streamdown (a memo component) from re-rendering on every streamed keystroke,
  // which a fresh inline function each render would defeat.
  const urlTransform = useMemo<UrlTransform>(() => {
    return (url, key, node) => {
      // Inline base64 images pass through (the default transform strips data:).
      if (key === "src" && url.startsWith("data:image/")) return url;
      // Remap sandbox workspace refs for both markdown images and links.
      // Some model output (or markdown normalization) drops the leading slash
      // and emits `workspace/foo.zip`, so accept both forms.
      if (agentId && (key === "src" || key === "href")) {
        let rel: string | null = null;
        if (url.startsWith("/workspace/")) rel = url.slice("/workspace/".length);
        else if (url.startsWith("workspace/")) rel = url.slice("workspace/".length);
        if (rel !== null) {
          const scoped = sessionId ? `sessions/${sessionId}/${rel}` : rel;
          return fileUrl(agentId, scoped, key === "href");
        }
      }
      return defaultUrlTransform(url, key, node);
    };
  }, [agentId, sessionId]);

  // Click anywhere on a mermaid diagram → fullscreen. Streamdown renders a
  // hidden fullscreen toggle inside the block; we delegate the click to it.
  function onMermaidClick(e: ReactMouseEvent<HTMLDivElement>) {
    const target = e.target as HTMLElement;
    if (target.closest("button, a")) return;
    target
      .closest<HTMLElement>("[data-streamdown=mermaid-block]")
      ?.querySelector<HTMLButtonElement>('button[title*="ull" i], button[aria-label*="ull" i]')
      ?.click();
  }

  // mermaid.js attaches a {passive:false} wheel listener that preventDefaults
  // and would swallow chat scrolling. Catch the wheel in CAPTURE phase and
  // stopPropagation so mermaid's handler never sees it.
  function onWheelCapture(e: ReactWheelEvent<HTMLDivElement>) {
    if ((e.target as HTMLElement).closest("[data-streamdown=mermaid-block]")) {
      e.stopPropagation();
    }
  }

  return (
    <div className={PROSE_CLASS} onClick={onMermaidClick} onWheelCapture={onWheelCapture}>
      <Streamdown
        parseIncompleteMarkdown
        plugins={streamdownPlugins}
        urlTransform={urlTransform}
        components={components}
        controls={{
          table: true,
          code: true,
          // Minimal inline mermaid: no pan/zoom (intercepts wheel, blocks chat
          // scroll), no copy/download clutter. Keep fullscreen — clicking the
          // block triggers it (onMermaidClick); the modal re-enables pan/zoom.
          mermaid: { panZoom: false, copy: false, download: false, fullscreen: true },
        }}
      >
        {text}
      </Streamdown>
    </div>
  );
}
