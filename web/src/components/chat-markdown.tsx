"use client";

/**
 * chat-markdown.tsx
 *
 * The single Markdown rendering primitive for all chat bubbles and file
 * previews. It wraps Streamdown (a streaming-aware superset of react-markdown)
 * and adds:
 *
 *  • Shiki syntax highlighting  (@streamdown/code)
 *  • Mermaid diagrams           (@streamdown/mermaid)
 *  • KaTeX math                 (@streamdown/math)
 *  • CJK line-breaking + IM newlines  (@streamdown/cjk + remark-breaks)
 *  • Inline data-URL image handling   (remarkDataImage AST plugin)
 *
 * LAZY-LOADING STRATEGY (Phase 4 bundle optimisation)
 * ────────────────────────────────────────────────────
 * Shiki (~900 KB unpacked), Mermaid (~1.2 MB), and KaTeX (~650 KB) are heavy
 * and not needed on the initial page load — they only matter after the user
 * opens a chat and the agent has produced a response.  We therefore split them
 * into a separate async chunk:
 *
 *   • cjk + remark-breaks + remarkDataImage  →  always sync (lightweight)
 *   • code + mermaid + math                  →  loaded once, asynchronously,
 *                                               via a module-level singleton
 *
 * The singleton (`_heavyPlugins`) means the dynamic import fires exactly once
 * per browser session and the result is shared across every ChatMarkdown
 * instance.  Loading begins eagerly via `requestIdleCallback` / `setTimeout`
 * at module evaluation time, so the chunk is typically cached before the first
 * agent response arrives.
 *
 * Visual behaviour: initial render uses basic typography (CJK-aware, correct
 * line breaks).  Within ~100 ms the heavy chunk arrives and Streamdown upgrades
 * to full syntax-highlighted code, rendered mermaid, and typeset math — a
 * transition invisible in practice because API latency dwarfs chunk load time.
 */

import {
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
  type ComponentProps,
  type MouseEvent as ReactMouseEvent,
  type WheelEvent as ReactWheelEvent,
} from "react";
import { Streamdown, defaultUrlTransform, type Components, type UrlTransform } from "streamdown";
import { cjk } from "@streamdown/cjk";
import remarkBreaks from "remark-breaks";
import { remarkDataImage, DATA_IMAGE_ATTR, DATA_IMAGE_VALUE } from "@/components/chat/remark-data-image";
import { fileUrl } from "@/lib/api";
import { ExternalAnchor } from "@/components/markdown-link";

// ── Lightweight plugins (always sync) ────────────────────────────────────────
//
// remark-breaks MUST run AFTER remark-gfm (to avoid mangling table rows into
// <br>); remarkDataImage goes in the same post-gfm slot so it sees the fully-
// parsed AST.  Streamdown evaluates `remarkPluginsAfter` post-gfm exactly for
// this purpose.
const cjkWithExtras = {
  ...cjk,
  remarkPluginsAfter: [
    ...cjk.remarkPluginsAfter,
    remarkBreaks,
    remarkDataImage,
  ],
};

// eslint-disable-next-line @typescript-eslint/no-explicit-any
const BASE_PLUGINS: Record<string, any> = { cjk: cjkWithExtras };

// ── Heavy plugins (async, module-level singleton) ─────────────────────────────

// eslint-disable-next-line @typescript-eslint/no-explicit-any
type HeavyPluginSet = Record<string, any>;
let _heavyPlugins: HeavyPluginSet | null = null;
let _heavyLoading = false;
const _heavyListeners: Set<() => void> = new Set();

function _notifyHeavyReady() {
  for (const cb of _heavyListeners) cb();
  _heavyListeners.clear();
}

function _startHeavyLoad() {
  if (_heavyLoading || _heavyPlugins) return;
  _heavyLoading = true;
  // Dynamic imports — each becomes its own webpack split chunk so the browser
  // downloads them in parallel and they are absent from the initial JS bundle.
  Promise.all([
    import("@streamdown/code"),
    import("@streamdown/mermaid"),
    import("@streamdown/math"),
  ])
    .then(([codeModule, mermaidModule, mathModule]) => {
      _heavyPlugins = {
        code: codeModule.createCodePlugin({ themes: ["github-light", "github-dark"] }),
        mermaid: mermaidModule.mermaid,
        math: mathModule.math,
      };
      _notifyHeavyReady();
    })
    .catch(() => {
      _heavyLoading = false; // Allow retry on next mount
    });
}

// Begin loading eagerly — deferred to after first paint.
if (typeof window !== "undefined") {
  if (typeof requestIdleCallback !== "undefined") {
    requestIdleCallback(_startHeavyLoad);
  } else {
    setTimeout(_startHeavyLoad, 0);
  }
}

// ── Prose class ───────────────────────────────────────────────────────────────

// Typography tuned for chat density. The bulky overrides that flatten
// Streamdown's card chrome live in globals.css under the `.chat-md` class.
const PROSE_CLASS =
  "chat-md flow-root text-base font-medium leading-7 prose prose-sm max-w-none dark:prose-invert min-w-0 break-words " +
  "prose-p:my-1 prose-ul:my-1.5 prose-ol:my-1.5 prose-li:my-1 " +
  "prose-headings:font-semibold prose-headings:mt-2 prose-headings:mb-1 " +
  "prose-h1:text-lg prose-h2:text-base prose-h3:text-[15px] prose-h4:text-[15px] prose-h5:text-[15px] prose-h6:text-[15px] " +
  "prose-blockquote:border-l-primary/60 prose-blockquote:bg-muted/20 prose-blockquote:px-3 prose-blockquote:not-italic " +
  "prose-a:text-primary prose-a:underline-offset-2 hover:prose-a:opacity-80 " +
  "prose-table:my-2 prose-table:text-sm prose-th:bg-muted/40 prose-th:font-semibold prose-th:border-border prose-td:border-border " +
  "prose-th:py-1 prose-th:px-2 prose-td:py-1 prose-td:px-2 prose-td:leading-snug " +
  "prose-hr:my-3";

function decodeWorkspaceURLPath(path: string): string {
  try {
    return decodeURIComponent(path);
  } catch {
    return path;
  }
}

// ── Component ─────────────────────────────────────────────────────────────────

/**
 * ChatMarkdown renders Markdown with full plugin support.
 *
 * Optional data-image suppression props:
 *  - `suppressAllInlineImages = true`  drop every inline data-URL image
 *    (used when the bubble already shows it as an `attachedImage` header).
 *  - `surfacedSrcs`  drop only the exact src strings already shown elsewhere.
 */
export function ChatMarkdown({
  text,
  agentId,
  sessionId,
  surfacedSrcs,
  suppressAllInlineImages,
}: {
  text: string;
  agentId?: string;
  sessionId?: string;
  surfacedSrcs?: ReadonlySet<string>;
  suppressAllInlineImages?: boolean;
}) {
  // ── Heavy plugin loading ───────────────────────────────────────────────────
  const [heavyReady, setHeavyReady] = useState(() => _heavyPlugins !== null);

  useEffect(() => {
    if (_heavyPlugins) {
      if (!heavyReady) setHeavyReady(true);
      return;
    }
    const notify = () => setHeavyReady(true);
    _heavyListeners.add(notify);
    _startHeavyLoad(); // Ensure loading (may already be in-flight).
    return () => { _heavyListeners.delete(notify); };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  // eslint-disable-next-line @typescript-eslint/no-explicit-any
  const activePlugins = useMemo<Record<string, any>>(() => {
    if (!heavyReady || !_heavyPlugins) return BASE_PLUGINS;
    return { ...BASE_PLUGINS, ..._heavyPlugins };
  }, [heavyReady]);

  // ── URL transform ──────────────────────────────────────────────────────────
  const urlTransform = useMemo<UrlTransform>(() => {
    return (url, key, node) => {
      // Data-URL images pass through — default transform strips `data:`.
      if (key === "src" && url.startsWith("data:image/")) return url;
      // Remap sandbox `/workspace/<name>` paths to the authenticated file API.
      if (agentId && (key === "src" || key === "href")) {
        let rel: string | null = null;
        if (url.startsWith("/workspace/")) rel = url.slice("/workspace/".length);
        else if (url.startsWith("workspace/")) rel = url.slice("workspace/".length);
        if (rel !== null) {
          return fileUrl(
            agentId,
            decodeWorkspaceURLPath(rel),
            key === "href",
            sessionId ? { sessionId } : undefined,
          );
        }
      }
      return defaultUrlTransform(url, key, node);
    };
  }, [agentId, sessionId]);

  // ── Data-image suppression (via ref for stable closure) ───────────────────
  const dataImageOptsRef = useRef({ surfacedSrcs, suppressAllInlineImages });
  dataImageOptsRef.current = { surfacedSrcs, suppressAllInlineImages };

  // ── Components ─────────────────────────────────────────────────────────────
  const components = useMemo<Components>(
    () => ({
      // Strip the `node` prop before it reaches the DOM.
      a: ({ node, ...props }: ComponentProps<"a"> & { node?: unknown }) => {
        void node;
        return <ExternalAnchor {...props} />;
      },

      /**
       * Custom <img> renderer.
       *
       * Data-URL images (flagged by remarkDataImage via DATA_IMAGE_ATTR, or
       * detected by inspecting `src` as a belt-and-suspenders fallback) are
       * routed through the suppression logic before rendering.
       *
       * Regular file-based images render normally with prose styles.
       */
      img: ({
        node,
        src,
        alt,
        ...props
      }: ComponentProps<"img"> & { node?: unknown }) => {
        void node;

        const isDataUrl =
          (props as Record<string, unknown>)[DATA_IMAGE_ATTR] === DATA_IMAGE_VALUE ||
          (typeof src === "string" && src.startsWith("data:image/"));

        if (isDataUrl) {
          const { surfacedSrcs: srcs, suppressAllInlineImages: suppressAll } =
            dataImageOptsRef.current;
          if (suppressAll || (typeof src === "string" && srcs?.has(src))) {
            // Suppress: already shown as attachedImage or in a prior bubble.
            return null;
          }
          return (
            // eslint-disable-next-line @next/next/no-img-element
            <img
              src={src}
              alt={alt ?? ""}
              className="rounded-lg max-w-full h-auto my-2"
            />
          );
        }

        // eslint-disable-next-line @next/next/no-img-element
        return <img src={src} alt={alt ?? ""} {...props} />;
      },
    }),
    // Empty deps: opts are accessed via ref; components object stays stable.
    [],
  );

  // ── Mermaid helpers ────────────────────────────────────────────────────────
  const onMermaidClick = useCallback((e: ReactMouseEvent<HTMLDivElement>) => {
    const target = e.target as HTMLElement;
    if (target.closest("button, a")) return;
    target
      .closest<HTMLElement>("[data-streamdown=mermaid-block]")
      ?.querySelector<HTMLButtonElement>('button[title*="ull" i], button[aria-label*="ull" i]')
      ?.click();
  }, []);

  const onWheelCapture = useCallback((e: ReactWheelEvent<HTMLDivElement>) => {
    if ((e.target as HTMLElement).closest("[data-streamdown=mermaid-block]")) {
      e.stopPropagation();
    }
  }, []);

  return (
    <div className={PROSE_CLASS} onClick={onMermaidClick} onWheelCapture={onWheelCapture}>
      <Streamdown
        parseIncompleteMarkdown
        plugins={activePlugins}
        urlTransform={urlTransform}
        components={components}
        controls={{
          table: true,
          code: true,
          // Minimal inline mermaid: no pan/zoom (intercepts wheel, blocks chat
          // scroll), no copy/download clutter. Keep fullscreen.
          mermaid: { panZoom: false, copy: false, download: false, fullscreen: true },
        }}
      >
        {text}
      </Streamdown>
    </div>
  );
}
