/**
 * remark-data-image.ts
 *
 * A standard Remark AST plugin that identifies inline `data:image/…` Markdown
 * image nodes and marks them with an hast `data-md-image-type` attribute so the
 * React render layer can intercept them independently of regular <img> elements.
 *
 * WHY THIS PLUGIN EXISTS — replacing splitDataImages + renderContentWithDataImages
 * ─────────────────────────────────────────────────────────────────────────────────
 * The old approach in image-utils.tsx was a hand-rolled string state-machine that
 * pre-processed raw Markdown text before it ever reached a parser. That had several
 * problems:
 *
 *   • It operated on raw strings, making it brittle against edge cases (whitespace
 *     embedded in base64, truncated URIs, missing closing parentheses).
 *   • It forced the render layer to split the content string and spin up multiple
 *     <ChatMarkdown> instances for a single message — wasted ASTs and increased
 *     VDOM pressure.
 *   • The logic was duplicated in ChatMessageList (for tool-output float-up) and in
 *     ChatMessageBubble (for rendering), creating two separate code paths that had
 *     to stay in sync.
 *
 * With this plugin, the standard remark parser tokenises `![alt](data:image/…)`
 * correctly and produces a proper `image` mdast node. The plugin simply inspects
 * `node.url` — which the parser has already fully decoded — and stamps a hast
 * property so the custom `img` component in ChatMarkdown can apply the suppression
 * logic (surfacedSrcs, suppressAllInlineImages) without re-parsing anything.
 *
 * ORDERING NOTE
 * ─────────────
 * Images in standard CommonMark (not GFM-specific) are created by remark-parse
 * before remark-gfm runs. This plugin is injected via `remarkPluginsAfter` in the
 * cjk plugin slot (which runs after remark-gfm) so it is safe to co-locate it with
 * remarkBreaks without worrying about ordering relative to the base parser.
 */
import { visit } from "unist-util-visit";

/**
 * The hast attribute name written by this plugin.
 * React will receive it as-is (data attributes pass through rehype unchanged).
 */
export const DATA_IMAGE_ATTR = "data-md-image-type";

/** The value that identifies a data-URL image. */
export const DATA_IMAGE_VALUE = "data-url";

/**
 * remarkDataImage — the plugin factory.
 *
 * Usage (via streamdown's cjk plugin slot):
 *   const cjkPlugin = { ...cjk, remarkPluginsAfter: [...cjk.remarkPluginsAfter, remarkBreaks, remarkDataImage] };
 */
export function remarkDataImage() {
  // eslint-disable-next-line @typescript-eslint/no-explicit-any
  return (tree: any): void => {
    visit(tree, "image", (node: any) => {
      // `node.url` is fully decoded by the remark parser — no regex needed.
      if (typeof node.url !== "string" || !node.url.startsWith("data:image/")) {
        return;
      }

      // `hProperties` is the standard mdast→hast bridge: any key placed here
      // becomes an HTML attribute on the <img> element produced by remark-rehype.
      node.data ??= {};
      const existing = (node.data.hProperties ?? {}) as Record<string, string>;
      node.data.hProperties = { ...existing, [DATA_IMAGE_ATTR]: DATA_IMAGE_VALUE };
    });
  };
}
